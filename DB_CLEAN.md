# v2 veritabanını v3 kurulumu için temizleme

Bu rehber PostgreSQL üzerinde şemayı, sahibini ve şema izinlerini korur. V2 verileri taşınmaz. Silinen nesnelere özel izinler kaybolur.

**Yedek yoksa COMMIT sonrasında geri dönüş yoktur.** Yalnızca içeriği silinebilen vMCP ortamlarında uygula. CASCADE başka şemalardaki bağımlı nesneleri de silebilir. Paylaşılan veritabanında ayrı bir boş veritabanı kullan.

## 1. Ortamı doğrula

V2 servislerini ve otomatik migration görevlerini durdur. Her ortam için ayrı bir psql oturumu aç. Adımları aynı oturumda bölüm bölüm çalıştır. Nesneleri silmek için sahiplik veya eşdeğer yetki gerekir.

~~~sql
SELECT current_database(), current_user, current_schema(), inet_server_addr();
SHOW search_path;
~~~

Birinci ortam için aşağıdaki satırı çalıştır.

~~~psql
\set hedef public
~~~

İkinci ortam için bunun yerine şu satırı çalıştır.

~~~psql
\set hedef vmcp
~~~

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

Aşağıdaki blok yalnızca komut üretir. Extension üyelerini doğrudan seçmez. Tabloya bağlı indeksler, kısıtlar ve tetikleyiciler de silinir. Önizleme CASCADE ile dolaylı silinecek nesneleri göstermez.

~~~sql
BEGIN;
SET LOCAL search_path = pg_catalog;
SET LOCAL lock_timeout = '5s';

CREATE TEMP TABLE temizleme ON COMMIT DROP AS
WITH nesne(katalog,id,ns,ad,tur,ek,sira) AS (
    SELECT 'pg_class'::regclass, oid, relnamespace, relname,
           CASE relkind WHEN 'v' THEN 'VIEW'
             WHEN 'm' THEN 'MATERIALIZED VIEW'
             WHEN 'f' THEN 'FOREIGN TABLE'
             WHEN 'S' THEN 'SEQUENCE' ELSE 'TABLE' END,
           '', CASE WHEN relkind = 'S' THEN 3 ELSE 2 END
    FROM pg_class WHERE relkind IN ('v','m','f','S','r','p')
    UNION ALL
    SELECT 'pg_proc'::regclass, oid, pronamespace, proname, 'ROUTINE',
           '(' || pg_get_function_identity_arguments(oid) || ')', 1
    FROM pg_proc WHERE prokind IN ('f','p','w')
    UNION ALL
    SELECT 'pg_type'::regclass, oid, typnamespace, typname, 'TYPE', '', 4
    FROM pg_type WHERE typtype IN ('e','d')
)
SELECT sira, format('DROP %s IF EXISTS %I.%I%s CASCADE',
                    tur,n.nspname,ad,ek) AS komut
FROM nesne x JOIN pg_namespace n ON n.oid = x.ns
WHERE n.nspname = :'hedef' AND n.nspname IN ('public','vmcp')
  AND NOT EXISTS (
    SELECT FROM pg_depend d WHERE d.classid = x.katalog
      AND d.objid = x.id AND d.deptype = 'e'
  );

SELECT komut FROM pg_temp.temizleme ORDER BY sira, komut;
~~~

## 4. Komutları uygula ve doğrula

Liste uygunsa aynı psql oturumunda aşağıdaki satırı çalıştır. Sonuna noktalı virgül ekleme.

~~~psql
SELECT komut FROM pg_temp.temizleme ORDER BY sira, komut \gexec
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

Gerekirse aşağıdaki örneklerden yalnızca ortamına uygun olanı uygula. Rol ve veritabanı adlarını değiştir. Ayar yeni bağlantılarda geçerlidir. VMCP_DATABASE_URL seçenekleri bu ayarı geçersiz kılabilir.

~~~sql
-- Birinci ortam
ALTER ROLE vmcp IN DATABASE vmcp SET search_path TO public;

-- İkinci ortam
ALTER ROLE vmcp IN DATABASE vmcp SET search_path TO vmcp, public;
~~~

Yeniden bağlanıp current_schema() değerini doğrula. V3 kurulumunu normal [migrator](core/migrations/v3/migrate.go) üzerinden çalıştır. V2 servislerini kapalı tut. Kurulumdan sonra hedef şemayı ve major = 3 değerini doğrula.

~~~sql
SELECT current_schema(), major, version, baseline FROM vmcp_schema;
~~~
