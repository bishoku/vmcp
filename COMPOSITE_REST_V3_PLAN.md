# Composite REST için v3 geliştirme planı

**Durum — Tasarım önerisi.** P0 ve P1 sonrasındaki v3 temel alınmıştır. Aşağıdaki türler, izinler, bütçeler ve aşamalar öneridir. Özelliğin v3.0 ile açılması pilot sonucuna bağlıdır.

## Ürün kararı

Composite REST geliştirmesine başlayabiliriz. İlk önerideki harici Go SDK, kurumsal CI, imzalı paket, sabit sürüm seçimi ve tek MCP sonucu korunmalı. WASM ilk deneyin paket formatı olsun. Gateway içinde çalıştırma kararı ölçüme bağlı kalsın. Yeni bir genel yürütme katmanı hazırlamak için P0/P1'i uzatmaya gerek görmüyorum.

Kullanıcı mevcut virtual server üzerinden tek bir tool çağırır. Örneğin `customer_overview` önce CRM'den hesap numarasını alır, siparişler ve ödemeleri paralel sorgular, gecikme varsa risk servisine gider. Sonuç açık sipariş sayısı, gecikmiş tutar ve gerekiyorsa risk bilgisidir. Üç veya dört HTTP isteği yapılır. Başarı ölçütü aynı işi daha az model turu ve daha az veri paylaşımıyla bitirmektir. Backend yükü ayrıca ölçülür.

İlk pilot aynı tenant, aynı sahiplik ve birlikte veri paylaşımı onaylanmış salt okunur REST hedefleriyle sınırlı olsun. Sıralama, koşul ve sınırlı paralellik yeterli. Kod müşterinin deposunda kalır. vMCP içinde editör, derleyici veya script yok. Yazma, otomatik tekrar, kısmi başarı, kalıcı iş akışı, MCP hedefi ve iç içe composite sonraya kalır. Tek operasyonun alan seçimi için normal REST kullanılmaya devam eder.

## v3 ile değişen tasarım

| Mevcut yapı | Composite için ek iş |
|---|---|
| [Derlenmiş çağrı planı](core/internal/invocation/plan.go) kural ve güvenlik servislerini snapshot'ta çözüyor | Her yayın için bağlı operasyon referanslarını ayrıca derle. Güvenlik servisi adımları ile plugin'in iş adımlarını ayrı tut. Çağırana ait kararları snapshot'a koyma. |
| [Hedef hazırlığı](core/internal/virtual/target.go) ve [dispatch kontrolleri](core/internal/virtual/dispatch.go) ortak | Her hedefi özgün girişten hazırla. Aynı istek içindeki tazelik bilgisini paylaş. Üst onayı ve kardeş hedef header'larını taşıma. |
| [runREST](core/internal/virtual/rest_execution.go) yapılandırılmış sonuç, breaker ve metrik sağlıyor | Çağıranın önceden tamamladığı politika ve audit kabulünü alt hedefte de zorunlu kıl. [REST sonucunu](core/internal/restapi/execute.go) MCP'ye sarılmadan işle. |
| [Protokol gözlemi](core/internal/audit/observation.go) payload kapsamı iki yönde kapalıyken kayıt üretmiyor | Composite adım metadata'sını payload seçiminden bağımsız koru. HTTP sonucu ve iş sonucunu ayrı göster. |
| [v3 şeması](core/migrations/v3/00001_v3.sql) yayın iznini sunucu, upstream ve özgün tool adına bağlıyor | Yayınlanmayan bağımlılığa açık kullanım izni, paket güveni ve sürümlü bağlantı ekle. |

**Tek giriş yolu** — Virtual server → mevcut katalog ve çağıran kontrolleri → yayınlanmış composite tool → sınırlı host işlemi → mevcut REST yürütme → doğrulanmış tek MCP sonucu. Yeni kanal, genel isimle tool çağıran dispatcher veya vMCP'ye geri HTTP çağrısı gerekmiyor. Omni üzerinden erişim varsa aynı yayın ve politika sınırı geçerli. Yönetim önizlemesi yalnızca doğrulama yapar. Canlı test de normal yetkili girişten geçer.

## Paket, bağlantı ve yayın birbirinden bağımsız

| Nesne | İçerik ve değişim kuralı |
|---|---|
| Paket sürümü | İsim, ürün sürümü, SDK ve ABI sürümleri, WASM, tool bazında girdi/çıktı şemaları, mantıksal bağımlılıklar, istenen context alanları ve limitler. İmza tüm içeriğin değişmez özetini kapsar. |
| `composite_rest` upstream | Tek digest seçer, birden fazla tool sunabilir. Her tool için mantıksal ad → kararlı REST upstream ID + özgün operasyon + beklenen sözleşme özeti eşlemesi taşır. Ortam ayarları gizli bilgi içermez. |
| Yayın | Virtual server hangi üst tool'u hangi alias ile sunacağını mevcut yöntemle seçer. Aynı paket başka ortamda farklı hedeflere bağlanabilir. |
| Bağımlılık kullanım izni | Sağlayıcı, belirli sunucu + composite upstream + özgün üst tool + digest + bağlantı revizyonu için belirli hedef operasyonun kullanımını onaylar. Tam bağlantı kümesi incelemeye sunulur. |
| Çalışma planı | Snapshot bu dört kaydı doğrular, hedeflere ve etkin politikalara salt okunur referanslar üretir. Guest yalnızca o tool'un mantıksal adlarını kullanabilir. |

Örneğin risk operasyonu katalogda görünmeden yalnızca `customer_overview` tarafından kullanılabilir. Aynı paketteki başka bir tool, başka bir sunucu veya eski digest bu izni devralamaz. Genel yayın izni de otomatik kullanım izni sağlamaz. İlgili açık ret ve iptal kararları önceliklidir. Sağlayıcı iptal ekranında doğrudan ve dolaylı tüketicileri birlikte görebilmeli ve tümünü durdurabilmelidir.

Sözleşme özeti deterministik olarak yöntem, yol, parametreler, varsayılanlar, tipler ve **projeksiyon sonrası** veri şeklinden üretilsin. Gizli değer içerebilen iç kaynak hash'i dış sözleşme olarak kullanılmasın. İlk sürümde tam eşleşme aranır. Hedef adresi, sahiplik, yetki kapsamı, paylaşılan alanlar veya kod değişirse yeniden inceleme gerekir. Aynı kimliğin sır rotasyonu planı yeniler. Görünen alias değişimi hedefi değiştirmez.

Yayın sırasında tüm olası dallar kontrol edilir. Eksik koşullu bağımlılık da yayını engeller. Ters bağımlılık indeksiyle silme, proje devri, operasyon değişimi ve revoke etkisi bulunur. Geçersiz yayın katalogdan, keşiften ve mevcut oturumların çağrı yolundan çıkarılır. İlgisiz tool'lar çalışır. Yönetici nedenini görür. Eski snapshot'a sessiz dönüş yapılmaz.

## Bir çağrının güven sınırı

1. Üst tool için normal kimlik, yetki, kota, gerekiyorsa onay ve audit uygulanır. Host, sabit planı, son tarihi ve ortak tüketim sayaçlarını çağrıya bağlar. Yeni revizyona yarıda geçilmez.
2. Her adımda host mantıksal adı çözer. Hem REST operasyonu hem etkin işletmeci kuralı açıkça salt okunur olmalı ve yöntem GET olmalı. Boş plan, annotation veya guest beyanı izin sağlamaz. Hedef devre dışıysa, çağıranın kısıtları karşılanmıyorsa ya da grant geçersizse istek çıkmaz.
3. Hedefe özgü kimlik, header ve argümanlar doğrulanır. Gerçek parametrelerle uygulanamayan politikalar reddedilir. İlk sürümde ayrı doğrulayıcı, etkileşimli onay veya step-up gerektiren alt hedefleri bağlamada ve çalışırken reddet. Üst tool onayı alt işlem için kullanılamaz.
4. Host hedef kotasını ve audit kabulünü uygular. Kuyruk ve OAuth beklemelerinden sonra, gönderimden hemen önce güncellik, iptal ve yetki tekrar sınanır. Paralel dallar yalnızca karar döndürür. Dış yanıtı tek sahibi yazar.
5. Hedef yanıtı doğrulanır, projekte edilir, izinli alanlara indirilir ve maskelenir. Guest'e verilen şekil yeniden doğrulanır. Dönüştürülmüş sonraki giriş, hata, log ve son çıktı için de veri politikası uygulanır. Gerekli alan bozulduysa durulur. Sonuç yayına ait şemadan ve normal dış kontrollerden geçer.
6. İlk zorunlu hatada yeni işler durur, kardeşler iptal edilir ve sonuçları toplanır. Gönderilmiş HTTP isteğinin geri alındığı varsayılmaz. Yetki, süre, zorunlu audit ve veri ihlali host için kalıcı hatadır. Guest bunları yakalayıp başarı üretemez.

**Veri aktarımı** — Kod gördüğü bilgiyi dönüştürüp başka bir argümana gömebilir. Salt alan filtreleri kaynak takibi garantisi vermez. Pilot onayı, tüm görünür girdilerin tüm bağlı hedeflere ve son tüketiciye aktarılabilmesini kapsamalı. Bu kabul edilemiyorsa bağlantı reddedilmeli. Aynı tenant tek başına yeterli değildir. Kullanıcı bazlı veri sınırı olan hedeflerde kimlik ve kaynak kapsamını host veya hedef zorlamalı. Geniş servis hesabıyla bu sınır garanti edilemiyorsa operasyon uygun değildir.

## SDK ve çalışma ortamı deneyi

Go geliştiricisi tipli girdi alır, izinli context alanlarını okur, `Call` ve `Parallel` ile mantıksal adlara erişir, tipli sonuç veya güvenli hata döndürür. Yerel sahte hedeflerle aynı akış sınanır. Serbest URL, ham header, credential, dosya, ortam, socket, DB ve doğrudan log çıkışı verilmez. Host izinli import'ları ve mesaj sınırlarını denetler.

İlk deneyde Go ile derlenen WASM ve wazero aday. Küçük, sürümlü JSON ABI kullan. Öncelik bloklayan tekil çağrı ve toplu çağrı import'unda. Host toplu işi sınırlar ve sonuçları istek kimliğiyle eşler. Aynı instance'a paralel giriş yapılmaz. İptal veya izolasyon sorunluysa guest'in her turda istek grubu ya da nihai sonuç döndürdüğü modeli karşılaştır. SDK'yı bu deneyden önce sabitleme.

- Derlenmiş modül paylaşılabilir. Her çağrı temiz instance kullanır. Paket limiti, işletmeci limiti ve kalan çağrı bütçesinin en küçüğü geçerlidir.
- Host toplam adım, eşzamanlılık, kuyruk, duvar süresi, CPU, bellek, toplam taşınan bayt ve sonuç boyutunu sınırlar. Paralel iş başlamadan bütçeyi atomik ayırır. Tenant ve node kapasitesini de korur.
- Aynı sahte servislerle doğrudan Go referansı, gömülü WASM ve gerekirse ayrı worker karşılaştırılır. Soğuk derleme, sıcak instance açılışı, p95/p99 ek süre, RSS, throughput ve eşzamanlı normal tool gecikmesi ayrı raporlanır.
- Sonsuz döngü, bellek büyümesi, bozuk pointer, büyük batch, iptal ve tenant'lar arası kalıntı test edilir. Ölçümden önce pilot donanımı, trafik ve kabul edilebilir ek gecikme/bellek sınırı kaydedilir. İptalde kaynaklar geri alınamıyorsa veya gateway sınırları korunamıyorsa gömülü seçenek elenir. Ağsız, işletim sistemi kotalı worker aynı sınırlı host API'sini kullanır. İki seçenek de başarısızsa yayın durur.

## Dağıtım ve veri modeli

1. Müşteri CI süreci test, sözleşme kontrolü, tarama, derleme, SBOM ve kaynak/build kanıtı üretir. Manifest tüm dosya özetlerini içerir. İmza manifest üzerinde ayrı taşınır. İlk teslim imzalı çevrimdışı paket ve otomasyona uygun import API'sidir. OCI daha sonra aynı doğrulayıcıya bağlanabilir.
2. Import boyut, içerik, imza, güvenilen yayıncı ve CI kimliği, ABI ve izinleri doğrular. Yükleme, güven onayı, bağlama, sağlayıcı izni ve yayın ayrı RBAC işlemleridir. Tümü yönetim audit'ine girer. Aynı isim ve sürüm farklı içerikle üzerine yazılamaz.
3. Pilot için sınırlı boyutlu paketleri PostgreSQL'de digest anahtarlı ayrı depoda tutmayı öneriyorum. Boyut, yedekleme ve node başlangıç yükünü ölç. Büyük dağıtımda aynı digest üzerinden nesne deposuna geçilebilir. Snapshot yalnızca referans taşır. Her node etkinleştirmeden önce eksik içeriği alır, doğrular ve hazırlar. Hazır olmayan node ilgili yayına trafik kabul etmez.
4. Paket, güven kararı, bağlantı, izin ve iptal değişimleri config revizyonunu ilerletir. İzinler ve onaylar ortama aittir. Config export/import sırları, güveni veya onayları taşımaz. Bağlantılar hedef ortamda yeniden doğrulanır.
5. İptalde yeni çağrı reddedilir, çalışanlar iptal edilir, sonraki gönderim ve sonuç teslimi engellenir. Kopuk node güven tazeliğini kanıtlayamazsa kapanan kapsam composite olur. İlk pilot hedefi iptalin en geç 5 saniyede uygulanmasıdır. Bunu node başına paylaşılan revizyon takibi ve süreli tazelikle iki node üzerinde ölç. Bu süre oturum kontrolünden bağımsızdır. Hedef sağlanmadan yayın açılmaz.
6. Yükseltme yeni digest ve izin farklarının incelenmesiyle atomik etkinleşir. Geri dönüş de güncel güven ve izinlerden geçer. Kullanımdaki sürüm silinemez. Acil kapatma anahtarı tüm composite yürütmesini durdurur.

v3 yayınlanana kadar yeni tabloları, tür kısıtlarını, indeksleri, RBAC ve revizyon tetikleyicilerini ilk migration içinde geliştir. v2 tabloları varsa yazmadan reddetme kuralı korunur. Daha önce kurulmuş geliştirme DB'lerinde değişen ilk migration kendiliğinden uygulanmaz. Testler temiz DB ile yapılır. v3 önce yayınlanırsa sonraki değişiklik ayrı migration gerektirir.

## Audit ve SQL bütçesi

Üst kayıt tek kullanıcı çağrısını temsil eder. Digest, bağlantı ve politika revizyonu burada sabitlenir. Mantıksal adım kimliği, sıra, üst işlem, gerçek sağlayıcı, süre ve sonuç ayrı izlenir. Paralel tamamlanma sırası bağımlılık sırası sayılmaz. Gönderim öncesi ret, gönderildiği belirsiz istek, HTTP hatası, HTTP 200 sonrası projeksiyon hatası ve iptal ayırt edilir. Guest'in hiç istemediği koşullu dal için HTTP kaydı uydurulmaz.

İlk sürümde tekrar olmadığı için gönderilen adımın kabul ve sonuç çiftine protokol bilgisini ekle. Aynı HTTP için ikinci çift yazma. Ret gibi gönderimsiz sonuçları ayrıca ilişkilendir. Eksik sonuçlu kabul belirsiz kalır. Genel `audit_events` tablosunu her çağrıda yeni kolonlarla genişletmeden, mevcut işlem bağlantısı ve gerekirse yalnız ilgili kayıtlara ait ek tablo kullan. Strict yazımında aynı SQL içinde atomik ekleme, relax yazımında mevcut batch hedeflenir. Arama, sağlayıcı ve tüketici görünürlüğü, saklama, hukuki koruma ve export test edilir. Üst kayda erişim alt payload erişimi vermez. Replay güncel izinleri atlayamaz, pilotta composite replay kapalıdır.

Varsayılan relax modda önce metadata korunur. Yükte bırakılan payload nedeni kayıt üzerinde görülür. Politika gereği kapalı payload ayrı gösterilir. Kuyruk tamamen dolarsa metadata kaybı da sayaç ve alarm üretir. Kayıpsızlık gerektiren kurulum strict kullanır. Strict kabul kalıcı olmadan HTTP çıkmaz, zorunlu sonuç yazılamazsa başarı dönülmez.

[Mevcut ölçüm](benchmark/audit/INVOCATION.md) sıcak agent key, sabit snapshot, harici onay ve teslimat olmayan çağrı içindir. Aşağıda ilk sayı oturumlu, ikinci sayı stateless çağrıdaki ön plan SQL adedidir.

| Profil | Mevcut tekil tool için korunacak sınır | Composite hedefi |
|---|---|---|
| Relax | 1 / 0 | 1 / 0 |
| Strict, metadata | 3 / 2 | (3 + 2N) / (2 + 2N) |
| Strict, iki sınırda payload | 5 / 4 | (3 + 2N) / (2 + 2N) |

**N** başarıyla yürütülen REST adımı sayısıdır. Composite sütunu ölçüm öncesi hedeftir. Üst çift ve adım başına tek kalıcı çift varsayar. Dört adımda strict 11 / 10 eder. Metadata açıkken bu maliyet bilinçli bir dayanıklılık tercihidir. Paralellik toplam yazımı azaltmaz. Daha düşük maliyet gerekiyorsa önce aynı paralel grubun kabullerini tek kalıcı yazımda toplama deneyini ölç. Kalıcılığı gevşetme.

- Yeni bağımlılık, grant, paket veya politika SELECT'i çağrı başına **0** olmalı. Normal tool yolunda paket yükleme, registry erişimi veya instance tahsisi yok. Plansız hedef için DB'ye geri düşme yok.
- Uzun çağrıda mevcut istek içi 5 saniyelik oturum kontrolü yenilenebilir. JWT, onay, ret, kopma ve ilave protokol denemelerinin maliyetini ayrı ölç. Tazelik kurallarını SQL hedefi için zayıflatma.
- Relax arka plan yazıları, WAL, kuyruk yaşı, kayıp, pool beklemesi, node güven yenilemesi ve snapshot yükü ayrı raporlanır. Composite olmayan mevcut iki snapshot fixture'ında 13 SELECT korunur. Composite konfigürasyonu varsa toplu yükle, bağımlılık sayısıyla sorgu sayısı artmasın.
- [Bütçe testlerine](core/internal/virtual/budgets_test.go) 1, 3, 4 ve limit kadar adım, paralel akış, payload açık/kapalı ve iki audit modu ekle. Gerçek PostgreSQL ile SQL ve bağlantı edinimini say. Süre aşan ve reddedilen akışlar için ayrı beklenti yaz.

## Geliştirme sırası ve çıkış koşulları

Her aşama aynı geliştirme dalında bağımsız doğrulanabilir. Aşamalar ayrı issue gerektirmez. Özellik varsayılan kapalı kalır. Ara aşamalarda üretime açık geçici yürütme yolu eklenmez.

| Aşama | Teslim | Geçiş koşulu |
|---|---|---|
| C0 — Sözleşme ve deney | Örnek paket, sahte CRM akışı, ABI deneyi, tehdit modeli, başlangıç ölçümleri | 3/4 çağrı doğru, iptal ve izolasyon kanıtlı, runtime ve kaynak sınırları gerekçeli |
| C1 — Tek bağımlılık | Test içi sabit plan ve sahte guest ile gerçek virtual çağrısı, tek gizli REST hedefi, adım audit'i | Yetkisiz durumda sıfır HTTP, izinli durumda tek HTTP ve tek MCP sonucu, normal tool SQL bütçeleri aynı |
| C2 — Kalıcı plan | v3 şeması, imzalı import, güven ve kullanım izinleri, snapshot derleme, ters indeks, kapalı yönetim API'si | Eksik izin, sürüm kayması, silme, sahiplik değişimi ve tenant ihlali engelleniyor. Temiz kurulum ve v2 reddi geçiyor |
| C3 — Gerçek paket | Seçilen runtime, Go SDK, mock testleri, CI örneği, host bütçeleri, paralellik, node hazırlığı | İmzalı örnek baştan sona çalışıyor. Kötü paket, iptal, race, audit arızası ve SQL matrisi geçiyor |
| C4 — Yönetim ve pilot | Paket seçimi, bağlantı ve izin farkı, yayın, adım görünümü, revoke, rollback, operasyon kılavuzu | İki node, ağ kopması, güven iptali, yük ve geri dönüş tatbikatı başarılı. Pilot faydası ve maliyeti raporlu |

**İlk çalışma paketi** — C0 için aynı girdiler ve beklenen çıktılarla deterministik örnek oluştur. Risk çağrısının yapılmadığı dalı, paralel sonuçların ters sırada gelişini ve iptali kapsa. Aynı örneği C1'in test verisi olarak kullan. C0'ın runtime deneyi ile C1'in yetki ve audit testleri bağımsız ilerleyebilir. Kalıcı ABI, şema ve yönetim ekranı kararlarını bu sonuçlardan sonra sabitle.

**Yayın kararı** — Normal trafikle karışık yükte p95/p99, hata oranı, SQL, CPU, bellek ve audit kaybını özellik kapalı temel ile karşılaştır. Aynı müşteri özetini ayrı tool'larla alan agent'a göre görev başarısı, tur, token, HTTP sayısı ve toplam süreyi raporla. Güvenlik veya normal trafik bütçesi sağlanmazsa özellik kapalı kalır. [v3 planındaki](VMCP_V3_ARCHITECTURE.md) sürüm öncesi trafik ve dayanıklılık işleri ayrıca izlenir.
