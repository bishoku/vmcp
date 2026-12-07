# v2 veritabanını v3 kurulumu için temizleme

Bu rehber PostgreSQL üzerinde şemayı, sahibini ve şema izinlerini korur. V2 verileri taşınmaz. Silinen nesnelere özel izinler kaybolur.

**Yedek yoksa COMMIT sonrasında geri dönüş yoktur.** Yalnızca içeriği silinebilen vMCP ortamlarında uygula. Eski sürümdeki CASCADE komutlarını kullanma. Paylaşılan veritabanında ayrı bir boş veritabanı kullan.

## 1. Ortamı doğrula

V2 servislerini ve otomatik migration görevlerini durdur. Her ortam için IntelliJ Database Console içinde ayrı ve yeni bir PostgreSQL konsolu aç. Adımları aynı oturumda bölüm bölüm çalıştır. Nesneleri silmek için sahiplik veya eşdeğer yetki gerekir.

~~~sql
SELECT current_database(), current_user, current_schema(), inet_server_addr();
SHOW search_path;
~~~

Yeni konsolda Tx:Auto kullan. Aşağıdaki BEGIN işlemi açık tutar. Aynı bağlantıda kal, blokları ayrı ayrı seçerek çalıştır ve her DO bloğunu kapanış etiketiyle birlikte tek ifade olarak gönder. Tüm dosyayı birlikte çalıştırma. Hata alırsan dur, bu temizlik oturumunda ROLLBACK çalıştır ve baştan başla. Açık başka çalışmaların olduğu bağlantıyı kullanma.

Hedefi 3. bölümde set_config satırında seç. Birinci ortam için 'public', ikinci ortam için 'vmcp' yaz. IntelliJ şema seçicisi bu değeri değiştirmez.

## 2. Kurulumu engelleyen tabloları listele

[V3 kurulum kontrolü](core/migrations/v3/00001_v3.sql) tüm kullanıcı şemalarını tarar. Normal, bölümlenmiş ve yabancı tabloları sayar. TRUNCATE veya yalnızca goose_db_version tablosunu silmek yeterli değildir.

~~~sql
SELECT n.nspname, c.relname, c.relkind
FROM pg_catalog.pg_class c
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
WHERE c.relkind IN ('r','p','f')
  AND n.nspname !~ '^pg_'
  AND n.nspname <> 'information_schema'
ORDER BY 1, 2;
~~~

## 3. Silme komutlarını önizle

Aşağıdaki blok yalnızca komut üretir. Extension üyelerini doğrudan seçmez. Tabloya bağlı indeksler, kısıtlar ve tetikleyiciler de silinir. Komutlar RESTRICT kullanır. Aynı şemadaki tablolar birlikte silinir, böylece aralarındaki yabancı anahtarlar engel oluşturmaz. Bağımlılık hatasında CASCADE ekleme.

Önceki sürüm ilgisiz view, sequence ve kalıtım kayıtlarını da engelliyordu. Önceki deneme hata verdiyse aynı temizlik konsolunda ROLLBACK çalıştır. Ardından aşağıdaki salt okunur tanı sorgularıyla olay tetikleyicilerini ve şemalar arası ilişkileri incele. Bunlar 2. bölümdeki tablo sorgusunda görünmez. Boş sonuç mümkündür.

~~~sql
SELECT evtname, evtevent, evtenabled, evttags, evtfoid::regprocedure
FROM pg_catalog.pg_event_trigger WHERE evtenabled <> 'D';

SELECT inhparent::regclass AS parent, inhrelid::regclass AS child
FROM pg_catalog.pg_inherits;

SELECT conname, conrelid::regclass AS source, confrelid::regclass AS target
FROM pg_catalog.pg_constraint WHERE contype = 'f';
~~~

Etkin DDL olay tetikleyicileri özel kod çalıştırabildiği için temizlik durur. Yönetilen servislerde bunlar sağlayıcıya ait olabilir. Devre dışı bırakma. Etkisini DBA ile incele veya ayrı boş veritabanı kullan. Hedefle başka şema arasında kalıtım ya da yabancı anahtar varsa da durulur. İlgisiz view ve sequence engel değildir. Başka kullanıcı şemasında tablo varsa v3 zaten kurulamaz. Bakım sırasında eşzamanlı DDL çalıştırma. Dinamik uygulama referansları otomatik tespit edilemez.

Aşağıdaki önizlemede hedefi seç.

~~~sql
BEGIN;
SET LOCAL search_path = pg_catalog;
SET LOCAL lock_timeout = '5s';

SELECT set_config('vmcp.clean_target', 'public', true);
DO $guard$
DECLARE
    sorun text;
    h text := current_setting('vmcp.clean_target');
BEGIN
    IF h NOT IN ('public','vmcp') OR to_regnamespace(h) IS NULL THEN
        RAISE EXCEPTION 'Geçersiz hedef şema';
    END IF;
    SELECT string_agg(format('%I (%s)', evtname, evtevent), ', ')
      INTO sorun FROM pg_event_trigger
      WHERE evtenabled <> 'D' AND evtevent <> 'login';
    IF sorun IS NOT NULL THEN
        RAISE EXCEPTION 'Etkin DDL olay tetikleyicisi: %', sorun;
    END IF;
    SELECT string_agg(format('%I.%I', n.nspname,c.relname), ', ')
      INTO sorun FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
      WHERE n.nspname <> h AND n.nspname !~ '^pg_'
        AND n.nspname <> 'information_schema' AND c.relkind IN ('r','p','f');
    IF sorun IS NOT NULL THEN
        RAISE EXCEPTION 'V3 kurulumunu engelleyen hedef dışı tablo: %', sorun;
    END IF;
    SELECT string_agg(format('%s (%s, %s)', k.tur,a.oid::regclass,b.oid::regclass), ', ')
      INTO sorun
      FROM (SELECT 'kalıtım' AS tur, inhparent AS x, inhrelid AS y FROM pg_inherits
            UNION ALL
            SELECT 'yabancı anahtar', conrelid, confrelid FROM pg_constraint WHERE contype='f') k
      JOIN pg_class a ON a.oid=k.x JOIN pg_class b ON b.oid=k.y
      WHERE a.relnamespace <> b.relnamespace
        AND to_regnamespace(h)::oid IN (a.relnamespace,b.relnamespace);
    IF sorun IS NOT NULL THEN
        RAISE EXCEPTION 'Şemalar arası bağımlılık: %', sorun;
    END IF;
END
$guard$;

CREATE TEMP TABLE temizleme ON COMMIT DROP AS
WITH nesne(katalog,id,ns,ad,tur,ek,sira) AS (
    SELECT 'pg_class'::regclass, oid, relnamespace, relname,
           CASE relkind WHEN 'v' THEN 'VIEW'
             WHEN 'm' THEN 'MATERIALIZED VIEW'
             WHEN 'f' THEN 'FOREIGN TABLE'
             WHEN 'S' THEN 'SEQUENCE' ELSE 'TABLE' END,
           '', CASE WHEN relkind = 'S' THEN 3 WHEN relkind IN ('v','m') THEN 0 ELSE 2 END
    FROM pg_class WHERE relkind IN ('v','m','f','S','r','p')
    UNION ALL
    SELECT 'pg_proc'::regclass, oid, pronamespace, proname, 'ROUTINE',
           '(' || pg_get_function_identity_arguments(oid) || ')', 5
    FROM pg_proc WHERE prokind IN ('f','p','w')
    UNION ALL
    SELECT 'pg_type'::regclass, oid, typnamespace, typname, 'TYPE', '', 6
    FROM pg_type WHERE typtype IN ('e','d')
)
SELECT sira, format('DROP %s IF EXISTS %s RESTRICT', tur,
       string_agg(format('%I.%I%s',n.nspname,ad,ek), ', ')) AS komut
FROM nesne x JOIN pg_namespace n ON n.oid = x.ns
WHERE n.nspname = current_setting('vmcp.clean_target') AND n.nspname IN ('public','vmcp')
  AND NOT EXISTS (
    SELECT FROM pg_depend d WHERE d.classid = x.katalog
      AND d.objid = x.id AND d.deptype = 'e'
  )
GROUP BY sira, tur;

SELECT komut FROM pg_temp.temizleme ORDER BY sira, komut;
~~~

## 4. Komutları uygula ve doğrula

Önizlemede şema adını ve tüm komutları doğrula. Liste boşsa veya hedef yanlışsa ROLLBACK çalıştır. Liste uygunsa aynı konsolda aşağıdaki bloğun tamamını çalıştır. Geçici tablo bulunamadıysa bağlantı veya işlem kapanmış olabilir. Önizlemeden yeniden başla.

~~~sql
DO $clean$
DECLARE
    r record;
BEGIN
    FOR r IN SELECT komut FROM pg_temp.temizleme ORDER BY sira, komut
    LOOP
        EXECUTE r.komut;
    END LOOP;
END
$clean$;
~~~

Silme bildirimlerini incele ve **2. bölümdeki sorguyu tekrar çalıştır**. Sıfır satır beklenir. Başka şemada veya extension içinde tablo kalırsa nedenini araştır. Betik özel bileşik tipler gibi tüm PostgreSQL nesnelerini kapsamaz. İsim çakışmalarını ayrıca incele.

Hata, beklenmeyen bağımlılık veya kalan tablo varsa geri al. Yetki hatasında nesne sahibiyle çalış.

~~~sql
ROLLBACK;
~~~

Yalnızca sonuç uygunsa ROLLBACK yerine aşağıdakini çalıştır.

~~~sql
COMMIT;
~~~

## 5. V3 bağlantısını doğrula

Migration ve uygulama bağlantılarında 1. bölümdeki SQL sorgularını tekrarla. current_schema() hedef şemayı göstermeli. Kurulum rolünün burada USAGE ve CREATE yetkileri olmalı.

Gerekirse yalnızca v3 bağlantısının search_path ayarını hedef şemaya (public veya vmcp) sabitle. Paylaşılan rol veya veritabanı varsayılanlarını değiştirme. Başka kullanıcı şemalarında tablo kalması v3 kurulumunu engeller. Bu durumda diğer şemaları koruyarak ayrı boş veritabanı kullan.

Yeniden bağlanıp current_schema() değerini doğrula. V3 kurulumunu normal [migrator](core/migrations/v3/migrate.go) üzerinden çalıştır. V2 servislerini kapalı tut. Kurulumdan sonra hedef şemayı ve major = 3 değerini doğrula.

~~~sql
SELECT current_schema(), major, version, baseline FROM vmcp_schema;
~~~
