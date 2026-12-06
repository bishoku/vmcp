# vMCP v3 mimari tasarımı ve geliştirme planı

**Durum** — V3.0.0 kapsamı sabitlendi. [R0–R5 yayın hazırlığı](#v300-kapsamı-ve-yayın-planı) sürüyor.
İlk referans `e492bec` (P2-A).
[Yazıcı karşılaştırması](benchmark/audit/PHASE3_COMPARISON.md) ve
[okuma ölçümleri](benchmark/audit/PHASE4.md) ayrı yükleri kapsıyor.

[Faz 1 takibi](https://github.com/bishoku/vmcp/issues/180) · [Referans sonuçlar](benchmark/audit/README.md) · [Kabul koşulları](maintainer/V3_AUDIT_BASELINE.md)

## Kurulum kararı

**V3 ayrı ve boş bir PostgreSQL veritabanına kurulur.** V2 üzerinde yerinde yükseltme, otomatik veri aktarımı veya aynı veritabanında karma sürüm çalıştırma desteklenmez. V2 verileri ve anahtarları mevcut ortamda kalır. V3 bu geçmişi okuyamaz. Mevcut kurulumlar için bu bilinçli bir uyumluluk kırılmasıdır.

Faz 2 bağımsız [ilk kurulum şeması](core/migrations/v3/00001_v3.sql) ile başlar. İlk adım mevcut çalışma davranışını korur. Audit günlüğünün fiziksel tasarımı sonraki adımdır. V2’nin 49 SQL dosyası geçmiş sürüm testleri için korunur. V3 uygulamalarına yalnızca yeni paketin SQL dosyaları gömülür. Yeni kurulumda kullanıcı tablosu varsa işlem herhangi bir DDL veya veri yazımı öncesinde durur. Bu kontrol diğer şemaları ve migration geçmişi eksik kısmi kurulumları da kapsar. Geçerli v3 kurulumunda yalnızca bekleyen v3 değişiklikleri uygulanır. Kontrol tool çağrısı yoluna SQL eklemez.

[Kurulum ve işletim adımları](docs/Deployment.md#v3-installation-boundary) eski ortamı koruma, yeni kimlik bilgileri ve trafik geçişini kapsar.

## Ürün hedefi

Bir tool çağrısının beklediği veritabanı işini azaltırken hangi işlemin, kimin adına, hangi yetki ve konfigürasyonla kabul edildiğini ve nasıl sonuçlandığını kanıtlayabilmeliyiz. Operatör bir kesintiden sonra sonucu bilinmeyen işlemleri bulabilmeli. Geçmiş erişim sınırları ekip değişikliklerinden etkilenmemeli.

Öneri PostgreSQL üzerinde yalnızca ekleme yapılan bir audit günlüğü, toplu kalıcı yazım ve ayrı okuma modelleridir. Major sürüm veri modelini değiştirmeye izin verir. Mevcut güvenlik garantileri ve geçmiş kanıtlar geçişin kabul koşullarıdır. Agent erişimi virtual server üzerinden devam eder.

## Neden değiştiriyoruz?

Oturumlu, küçük, doğrudan REST çağrısında strict audit içerik kaydı kapalıyken 13, açıkken 31 istemci SQL işlemi ölçüldü. Bunların sırasıyla 12 ve 30'u audit kaynaklı. İçerik kaydını kapatmak metadata kaydını kapatmaz. Normal agent key kontrolü bellekteki snapshot'ı kullanır. Oturumlu yol PostgreSQL'den oturumu doğrular. Geciken işlemler ek doğrulama gerektirebilir.

Mevcut sistem zaten eşzamanlı yazımları grupluyor. 64 eşzamanlı istemciyle kısa deneyde ortalama SQL sayısı 1,38 ve 1,88'e düştü. Buna rağmen içerik kaydı açıkken p95 yaklaşık 44 ms oldu. SQL sayısı, sunucu içi trigger çalışması, kalıcı commit sayısı, havuz erişimi ve ağ beklemesi ayrı ölçülmelidir.

Faz 1 ölçümünde saniyede 1.200 çağrı hedefiyle 20 saniyede 24.000 çağrı hatasız tamamlandı. İçerik kaydı açıkken p95 25,63 ms, ortalama SQL sayısı 3,32 oldu. Seri çağrıda DB bağlantısının her yazımına 2 ms eklendiğinde p95 10,11 ms’den 81,70 ms’ye çıktı. Bu sentetik sonuçlar önce yazım yolunu incelemeyi destekliyor. Son yetki kontrollerini kaldırmak için gerekçe sunmuyor.

### Faz 1 öncesindeki deneyin kanıt sınırı

PostgreSQL 17, 2 CPU, 2 GiB, tek gateway, küçük sentetik REST cevabı, strict ve içerik kaydı açık. Ayrı koşularda 20 saniye boyunca saniyede 1.200 çağrı planlandı. İki koşuda da 24.000 çağrı tamamlandı.

| Ölçüm | v2 tabanı | Geçici sade yazıcı |
|---|---:|---:|
| p50 / p95 / p99 (ms) | 18,59 / 24,74 / 33,46 | 3,47 / 5,71 / 7,07 |
| SQL / çağrı | 3,38 | 2,92 |
| Havuz erişimi / çağrı | 1,34 | 2,92 |
| Yaklaşık WAL baytı / çağrı | 9.425 | 7.134 |

Deneyde tüm mevcut kalıcılık aşamaları korundu. Tek statement ile batch yazıldı. JSON metadata, ayrı şifreli içerik ve az indeks kullanıldı. Tam ownership doğrulaması, arama, exporter, saklama ve hukuki koruma özellikleri eksikti. Daha hızlı yazıcı daha küçük gruplar oluşturdu. Bu sonuçlar yön gösterir. Üretim kapasitesi, güvenlik eşdeğerliği veya v3 hız garantisi çıkarılamaz. Geçici prototip dağıtıma dahil değildir.

## Tasarım kararı

Şema strict modundaki kalıcılık sınırlarını gösterir. Varsayılan relax modunda yazıcı arka planda çalışır.

```text
Virtual Server → erişim, kota, politika ve gerekiyorsa işlem onayı
       ↓
Kalıcı kabul onayı → son yetki kontrolü → upstream çağrısı
       ↓
Kalıcı sonuç onayı → normal istemci yanıtı

Kabul ve sonuç → sınırlı toplu yazıcı → PostgreSQL audit günlüğü
                                         ├─ şifreli içerik
                                         ├─ güncel eksik işlem sorgusu
                                         └─ asenkron arama, rapor, export ve arşiv
```

### Kalıcılık sınırları

Aşağıdaki kalıcılık koşulları strict için geçerlidir.

- Kabul kalıcı olmadan korunan işlem gönderilemez. Sonuç kalıcı olmadan başarı dönülemez. İki aşama arasında veritabanı transaction'ı açık tutulmaz.
- Kabul kaydı yalnızca kabulü kanıtlar. Sonuçsuz kayıt yürüyen veya sonucu bilinmeyen işlemdir. Crash ya da kaybolan commit yanıtı otomatik tool tekrarına neden olamaz. Sabit kimlikle yalnızca kanıt yazımı güvenle tekrarlanabilir.
- Sonuç yazımı istemci iptalinden bağımsız, süre sınırlı çalışır. Başarısızlıkta ilgili protokolün mevcut hata sözleşmesi ve korelasyon kimliği korunur.
- Basit REST'te virtual ve upstream kanıtları ayrı kalır. Yazıcı aynı anda hazır olan kayıtları gruplayabilir. Her sınırın kimliği, görünürlüğü, maskelemesi ve hata bilgisi ayrı kalır. Hazırlık hatası, gönderim, HTTP sonucu ve nihai tool sonucu ayırt edilir.
- Upstream kanıtının daha erken kalıcı olması gerekiyorsa ara commit korunur. Birleştirme için aradaki crash senaryosunda kanıt eşdeğerliği gösterilmelidir. Approval rezervasyonu, tekrar koruması, bağımsız alt işlemler, streaming teslimi ve yönetim mutasyonlarının transaction sınırları ayrı değerlendirilir.
- Strict mod kapasite veya kalıcılık hatasında sessizce daha zayıf moda geçmez. Yalnızca kabulü senkron yazan ara mod ayrı bir ürün kararıdır.

### Faz 2 uygulaması

V3 yayımlanana kadar [ilk SQL dosyası](core/migrations/v3/00001_v3.sql) doğrudan güncellenir. Uyumsuz değişikliklerde başlangıç şeması işareti değişir. Önceki geliştirme veritabanları korunmalı ve yeni kurulum boş bir veritabanında yapılmalıdır.

İlk journal uygulaması erişim sınıfını ve kaynağını olay satırına taşır. Tenant ve revizyon aynı satırdan okunur. Böylece ayrı context tablosu, indeksi ve bu tabloya yapılan yazım kalkar. Geçmiş sahiplik bilgileri olayın domain kayıtlarında kalır. Provider kaydı consumer erişimi vermez. Şifreli içerik bağımsız silinebilir.

Tekil ve toplu yazım aynı SQL yolunu kullanır. Her kalıcılık aşaması kendi commit onayını bekler. Aynı olay kimliğiyle farklı kanıt gönderilirse yazım reddedilir. İçeriği silinmiş olayın tekrarı içeriği geri getiremez. Ayrıntılar [kalıcılık sözleşmesinde](docs/AUDIT_DURABILITY.md#v3-journal-writes) bulunur.

### Fiziksel veri modeli adayları

| Kaynak | Saklanacak bilgi ve kural |
|---|---|
| Audit günlüğü | Sabit event, operation, parent, request ve tenant kimlikleri, aşama, zaman ve şema sürümü. Kabulde aktör, hedef, politika ve konfigürasyon revizyonları. Sonuçta durum, süre ve hata sınıfı. Bağımsız ret ve yönetim olayları da temsil edilir. |
| Erişim kanıtı | Güvenilen snapshot'tan gelen değişmez consumer, provider ve target epoch referansları. Ortak alanlar aynı operasyon içinde paylaşılabilir. Değişen sınırlar kendi erişim kanıtını taşır. |
| İçerik | Event, kapsam ve yön başına ayrı şifreli kayıt. Anahtar sürümü ve son kullanma zamanı tutulur. Tenant, event ve içerik türü kriptografik olarak bağlanır. Metadata ile atomik yazılır. |
| Okuma modeli | Arama ve raporlama için yeniden oluşturulabilir indeksler. Gecikme görünürdür. Güncel eksik işlem sorgusu doğrudan güvenilir kaynağa dayanır. |

Kimlik ve bütünlük için tipli kolonlar, değişken ayrıntılar için sürümlü veri kullanılabilir. Tek geniş JSON belgesini zorunlu kılmıyoruz. İlk aday ortak erişim kanıtını admission'da tutar. Alternatif, konfigürasyon değişiminde üretilen değişmez erişim kaydına referanstır. Karar WAL, doğrulama maliyeti, silme ve geçmiş erişim testleriyle verilir.

Tek mutable satır yerine admission ve outcome ayrı kanıt olarak kalır. Event kimliği ve operasyon başına aşama benzersizliği veritabanında korunur. Aynı kimlik ve aynı içerik idempotent olmalı. Çelişen içerik sessizce kabul edilmemeli. Retry geçmiş kayda sonradan payload veya sahiplik ekleyemez. Partition kararı global benzersizlik, geç gelen sonuçlar ve saklama birlikte çözülene kadar açıktır.

### Yazım, yük ve güvenlik

- Tek veya çok olay aynı atomik yazım yolunu kullanır. Batch sınırları süre, olay sayısı ve bayt üzerinden uygulanır. Başarı bildirimi yalnızca commit onayından sonra verilir. Bozuk kayıt diğer tenant'ları süresiz bekletemez.
- Ayrı audit havuzu, tamamlanmış işlemler için kapasite rezervasyonu, tenant adaleti ve sınırlı bekleme ölçülür. Tüm node'ların toplam bağlantı bütçesi gözetilir. Kuyruk doluyken yeni kabul reddedilir.
- Yerel WAL kalıcılığı ile replika onayı ayrı garantilerdir. Havuz, proxy ve failover altında commit ayarları doğrulanır. Daha az SQL uğruna senkron kalıcılık kaldırılmaz.
- Writer'ın güncelleme ve silme yetkisi sınırlandırılır. Export, retention ve okuma rolleri ayrılır. Veritabanı tenant/epoch bağını doğrular. Provider olmak consumer içeriğine erişim vermez. Geçmiş bağlam ile güncel okuyucu yetkisi birlikte denetlenir. Eksik erişim kanıtı izin sağlamaz.
- Hassas veri yazımdan önce politika kapsamında maskelenir. Ayrı payload süresi, şifreli saklama, anahtar rotasyonu ve erişim denetimi korunur. Gerekiyorsa imzalı batch özetleri ayrı güven alanında arşivlenir. Append-only tablo tek başına kurcalama kanıtı değildir.
- Export sabit kimlikle en az bir kez teslimi, geç commit edilen düşük sıra numaralarını, retry ve dead-letter kayıtlarını destekler. Yalnızca en yüksek sıra numarasını saklamak kayıp yaratabilir. Eksik işlemler, legal hold ve aktif tüketici makbuzları retention tarafından korunur.
- Agent key, politika ve hedef çözümü snapshot üzerinden devam eder. Oturum geçerliliği authoritative kalır. İptal ve son gönderim kontrolleri ölçüm gerekçesi olmadan gevşetilmez. Onay rezervasyonu ve consume sırası değişmez.

PostgreSQL ilk tercihtir. Replicated broker sıcak audit SQL'ini sıfırlayabilir ancak replikasyon onayı, erişim kontrolü, replay ve işletim maliyeti getirir. Node yerel WAL ise volume kaybı ve kurtarma sorumluluğu ekler. İkisi de ilk sürüm için zorunlu değildir.

## Ölçülebilir hedefler

Isınmış seri doğrudan REST, agent key, ek approval veya delivery olmadan, strict modda istemci SQL sayıları aşağıdadır. Batching ortalamaları bu sayılarla karıştırılmamalıdır.

| Yol | v2 | v3 hedefi | Faz 2 ölçümü |
|---|---:|---:|---:|
| Oturumlu, metadata | 13 | 3 | 3 |
| Oturumlu, içerik açık | 31 | 3–5 | 5 |
| Stateless, metadata | 12 | 2 | 2 |
| Stateless, içerik açık | 30 | 2–4 | 4 |

Alt sınır iki kalıcı yazım ve varsa bir oturum okumasını varsayar. Üst sınır bağımsız upstream kanıtlarını korur. [Faz 2 karşılaştırması](benchmark/audit/JOURNAL.md) sonrasında SQL bütçeleri ölçülen sınırlara indirildi. Bu sayılar istemci SQL ifadelerini kapsar. Trigger çalışması ve WAL maliyeti ayrıca değerlendirilmelidir.

## Geliştirme ve geçiş sırası

| Faz | Teslim ve çıkış koşulu |
|---|---|
| 1. Sözleşme ve referans ölçümü | [Karar ve güvenlik sözleşmesi](maintainer/V3_AUDIT_BASELINE.md), [tekrarlanabilir benchmark](benchmark/audit/README.md). Küçük/büyük içerik, uzak DB gecikmesi, sabit trafik, yük, SQL, WAL, alan ve hata ölçümleri. Mevcut garanti ve belirsizlikler kayıtlı. |
| 2. Temiz kurulum ve journal | Şema, yazıcı ve okuma yetkisi prototipi. Replay, tenant izolasyonu, erişim transferi, şifreleme ve crash testleri geçmeden varsayılan yapılmaz. |
| 3. Sıcak yol | Aynı güvenlik sınırında atomik batch, havuz ve backpressure. Eşdeğerliği kanıtlanan yazımlar gruplanır. Faz 1 ile aynı yükte karşılaştırılır. |
| 4. Okuma ve işletim | Audit ekranları, arama, korelasyon, export, makbuzlar, legal hold, retention, anahtar rotasyonu ve PostgreSQL yedeğinden dönüş. İlave ölçümler ve harici arşiv tatbikatı aşağıdaki backlog’da. |
| 5. Temiz kurulum ve trafik geçişi (sürüm öncesi backlog) | Boş DB kurulumu, tekrar çalıştırma, v2 reddi ve yedekten dönüş tatbikatı. V3 konfigürasyonunu ve yetkilerini yeniden doğrula. V2 işlemlerini tamamla, geçmişi ve saklama yükümlülüklerini ayrı ortamda koru. Geri dönüşte iki taraftaki kanıtları sakla. |
| 6. v3.0.0 | Çok node, uzak DB, büyük payload, uzun yük ve arıza tatbikatları. Sürüm PR'ında metadata, breaking changes, temiz kurulum ve geri dönüş rehberi, ölçümler ve RC değerlendirmesi. Yayın yalnızca ayrıca onaylanmış, doğrulanmış birleşik commit üzerinden yapılır. |

## Faz 3 ilerlemesi

[Kolon incelemesi ve ölçümler](benchmark/audit/COLUMNS.md) sonucunda 44 alanı
koruduk. İlk v3 migration dosyasında sabit alanlar öne alındı ve tek kolonlu
zaman indeksi kaldırıldı. Bu fiziksel değişiklikler önceki uyumlu geliştirme
veritabanlarına otomatik uygulanmaz. Aynı düzeni ölçmek için ayrı, boş bir
veritabanı kurun. Dışa aktarma artık alanları açıkça seçiyor.

Strict yazıcıda sonuçlar için 32 MiB bütçenin son 4 MiB bölümünü ayırdık.
Bu ilk değer yük altında doğrulanmalı. Relax yazıcı başarılı bir grubu tek
SQL ifadesiyle kaydediyor. Kabul ve sonuç için ayrı kalıcılık sınırları sürüyor.

Yerel doğrulamada PostgreSQL ve Redis ile Go race testleri, SDK uyumluluk
matrisi, SQL bütçeleri ve auditbench etiketli go vet geçti. Kritik testler dört
kez tekrarlandı. Helm testleri, Compose doğrulaması, web biçim kontrolleri,
lint, build ve 35 audit arayüz testi geçti. Kafka, RabbitMQ ve WireMock
gerektiren beş test geçici servislerle geçti. Doygunluk deneyindeki kayıp aşağıda ayrıca kayıtlı.

[Faz 3 sıcak yol sonuçları](benchmark/audit/PHASE3.md) varsayılan mod,
havuz izolasyonu, kuyruk baskısı, içerik sıkıştırması ve ortak metadata
kararlarını kapsar. Her iki düzlemde varsayılan artık **relax**. Açık politika
önceliklidir. Kalıcı kabul ve yönetim değişikliğiyle atomik audit gereken
kurulumlar strict seçmelidir. Relax modunda kuyruk dolması veya süreç kaybı
audit boşluklarına yol açabilir.

Genel bağlantı bütçesinden isteğe bağlı olarak bir veya iki bağlantı ayrılabilir.
Strict yeni kabul için kapasite yoksa hemen reddeder. Relax büyük grupları
yaklaşık 2 MiB'de yazar. Büyük maskelenmiş gövdeler küçülüyorsa şifreleme
öncesi Zstandard ile sıkıştırılır. Ortak kimlik tablosu şimdilik eklenmedi.

**Relax modunda metadata önceliği.** Önceki doygunluk testinde 2794 olay
kaybolmuştu. Yazıcı artık kuyruk baskısında yeni olayın gövdesinden vazgeçip
`payload_state=omitted_overload` kaydediyor. Kabul ve sonuç bilgileri, erişim
bağlamı, orijinal boyut ve maskeleme sayısı korunuyor. İşlem durumu değişmiyor.
Karar ilk yazımdan önce veriliyor ve tekrar denemelerinde değişmiyor.
Mevcut durum kolonu yeterli. Yeni migration veya istek sırasında ek SQL yok.

Sekiz istemciyle 20 saniyelik tekrarda ısınma dahil 45648 olayın tamamı
saklandı. 12744 gövde atlandı. Normal yükte ve strict kontrolünde gövde
kaybı olmadı. Bu sonuç kalıcılık garantisi vermez. Metadata da sığmazsa,
veritabanı uzun süre yazamazsa veya süreç kapanırsa olay kaybı hâlâ mümkün.

### Faz 3 yerel çıkış değerlendirmesi

[Faz 1 karşılaştırması ve PostgreSQL ölçümleri](benchmark/audit/PHASE3_COMPARISON.md)
aynı strict yüklerini ve tetikleyici maliyetini ayrı gösteriyor. Isınmış seri
çağrıda oturumlu SQL bütçesi içerik kapalı/açık için 3/5, oturumsuz için
2/4. Relax ön planda sırasıyla 1 ve 0 SQL kullanıyor. Arka plan yazımları
ayrıca sürüyor. Virtual Server ve upstream kabul ve sonuçlarını birleştirmiyoruz.
Aradaki bir süreç kaybında hangi işlemin gönderilmiş olabileceğini ayırt etmek
ve bağımsız erişim kapsamlarını korumak gerekiyor.

- Strict grupları en fazla 64 olay ve yaklaşık 2 MiB ile sınırlı. Kuyruk
  bütçesine sığan tek büyük olay ayrı yazılabiliyor.
- Her iki yazıcı da hatalı veriyi grubu ikiye bölerek ayırıyor. Ortak bir
  veritabanı hatasında bölme duruyor. Relax yalnızca çözülemeyenleri bekletiyor.
- Tenant ve geçmiş sahiplik doğrulamasını satır bazında koruduk. İlk v3 SQL
  dosyasında bu iki hataya açık bir kısıt ihlali kodu verdik. Yazıcı önceki
  geliştirme kurulumlarının hata mesajlarını da tanır. Ek migration yok.
- İki düzlem aynı sayaçları yayımlıyor. [Alarm rehberi](docs/AUDIT_OPERATIONS.md)
  gövde atlama, olay kaybı, engellenen kabul ve doğrulanamayan sonucu ayırıyor.

**Toplu doğrulama deneyi.** Bir erişim kaydı olan 64 olayda tek istemci
SQL ve tek commit korunurken PostgreSQL içinde ölçülen ifade sayısı 321'den
132'ye indi. Ancak saniyede 1200 çağrıda üç kısa eşleştirmenin tamamında
strict p99 arttı. Medyan 20,86 ms'den 29,12 ms'ye çıktı. İlk 60 saniyelik
eşleştirmede de artış görüldü. Ters sırada p99 benzerdi. Satır bazlı koşuda
yük üreticisi 8 isteği gönderemediği için test başarısız sayıldı. Gönderilen
71992 çağrının tüm kayıtları doğrulandı. Toplu sürümde tutarlı bir gecikme
kazancı göremediğimiz için deneysel tetikleyiciyi çıkardık.
Son kodla 60 saniyelik tekrarda
72000 çağrının tamamı geçti. p99 20,09 ms oldu. Yeni bir denemede kuyruk,
commit ve disk gecikmelerini birlikte izlemek gerekir.

Son relax kontrolünde 1200 çağrı/sn yükte 12000 çağrı eksiksiz tamamlandı.
p99 2,00 ms oldu. Rastgele 128 KiB yükte ısınma dahil 21804 metadata
kaydı korundu. 5580 gövde atlandı ve işaretlendi. Olay kaybı gözlenmedi.

Gerçekçi kimlik ve içerik dağılımları, uzak PostgreSQL, çok düğüm,
uzun doygunluk, arıza tatbikatları ve alarm eşiklerinin kalibrasyonu sürüm
öncesinde açık. Yerel sonuçlar üretim kapasitesi taahhüdü vermiyor.

## Faz 4 ilerlemesi

İlk adımda olay ve konuşma listelerini, sayfalamayı, aktivite filtresini ve
ilişkili işlem sorgusunu ele aldık. [Ölçüm raporu](benchmark/audit/PHASE4.md)
100 bin ve 1 milyon olaylık sorgu planlarını, gecikmeleri, eşzamanlı yazımı
ve indeks maliyetini karşılaştırıyor.

Bir milyon olaylık yerel deneyde 10 kayıtlık ilk sayfanın p95 süresi
0,78 ms, ilişkili işlemin 0,55 ms, konuşma özetinin 2,21 ms oldu.
Ölçüm okuma katmanını kapsıyor. HTTP ve istek yetkilendirmesi ayrıca
maliyet getiriyor. Veri dağılımı düzenli ve okuyucu tenant genelinde yetkili.

- Olay sayfası ve kaydın tarihsel erişim bilgisi aynı SQL sorgusundan geliyor.
  API her kayıt için yetkileri yine kontrol ediyor. Erişim alanları ve şifreli
  gövde liste yanıtına girmiyor. Isınmış kontrol API testinde olay listesi
  9 komuttan 8'e indi. Konuşma listesi 8'de kaldı. Tool çağrısına SQL eklenmedi.
- Konuşma sırasını filtreye uyan son görünür kayıt belirliyor. Sayfa imleci
  eski kayıtları toplamlardan çıkarmıyor. Kimlik göstermek için gruptaki
  bütün eşleşmelerde yetki gerekiyor.
- Üst işlem, alt işlem ve eksik sonuç sorguları tenant sınırını da kontrol
  ediyor. Başka bir tenant'ın eski kaydı yerel işlemin sınıfını veya sonucunu
  değiştiremiyor.
- İlk v3 SQL dosyasında kabul ve sonuç indeksini koruduk. İşlem kimliği
  taşıyan diğer olaylar için ayrı bir kısmi indeks ekledik. Normal kabul ve
  sonuç yazımları bu indekse satır eklemiyor. Daha geniş tek indeks adayını
  alan maliyeti ve değişken yazım gecikmesi nedeniyle çıkardık. Eski geliştirme
  veritabanına otomatik uygulanmıyor. Özellikle aktivite sorgularının yeni
  indeksi kullanabilmesi için ölçümlerde boş veritabanından kurulum yapın.

Son sabit yük karşılaştırmasında her sürüm üç koşuda toplam 54.000 çağrıyı
eksiksiz tamamladı. Çağrı başına medyan WAL yaklaşık %0,18 arttı. Bu yükte
yeni kısmi indekse kayıt düşmüyor. Yönetim değişikliklerinin yoğun olduğu
kurulumlarda indeks boyutu ayrıca ölçülmeli.

### Faz 4 ikinci ölçüm ve kurtarma

99.998 olayın yalnızca en eski 18'ini görebilen ekip için liste medyanı
95,23 ms'den 4,51 ms'ye indi. Önce eşleşen adayları buluyoruz. Kayıtta
yetkinin kapsamadığı tek bir tüketici veya hedef varsa kaydı eliyoruz.
50 bin olaylık tek konuşmayı kimliğiyle özetleme medyanı 482,69 ms'den
60,88 ms'ye indi. Eksik işlemleri bulmak hâlâ geniş tarama gerektirebiliyor.
Bu değişiklikler yazma yoluna sorgu veya indeks eklemiyor.

Ekip devri ve yetki iptalinde geçmiş erişim bağlamını liste, detay ve
gövde üzerinden sınadık. Dışa aktarma ayrı bir servis yetkisi kullanıyor.
Kuyruğa alma ve teslim için seçme sırasında kurulumun tenant sınırı uygulanıyor.
Gövde başka bir tenant'a aitse okuma ve teslim engelleniyor.

[Yedekten dönüş testi](docs/AUDIT_OPERATIONS.md) teslim onayı kaybolduğunda
saklama korumasını, anahtar rotasyonunu, yetki iptalini ve yeniden teslimi
aynı senaryoda doğruluyor. PostgreSQL yedeği teslim durumunu da içeriyor.

### Faz 4 backlog

Bu işler çağrı altyapısındaki iyileştirmeleri engellemiyor. Faz 6 sürüm değerlendirmesinde
yük ve kurtarma sonuçlarını yeniden gözden geçireceğiz.

- [ ] **B4.1 — Büyük günlüklerde sorgu maliyeti.** Hedef hacimde eksik
  sonuçları ve uzun konuşmaları ölç. Okuma ve eşzamanlı yazma için p95/p99,
  taranan satır ve SQL sayılarını karşılaştır. Gönderilemeyen istekleri
  audit kaybından ayrı raporla.
- [ ] **B4.2 — Kesinti sonrası teslimat.** Birden çok düğüm yazarken
  exporter'ı durdurup yeniden başlat. Geç commit ve saklama temizliğini
  aynı yükte çalıştır. Beklenen olay kimliklerini makbuzlarla karşılaştır,
  kayıp ve tekrarları say, birikimin erime süresini kaydet.
- [ ] **B4.3 — Harici arşivden kurtarma.** Değiştirilemez arşivden izole
  ortama dön. Bütünlüğü ve eksik kayıtların tespitini doğrula. Ölçülen veri
  kaybını ve dönüş süresini önceden belirlenen hedeflerle karşılaştır.
  PostgreSQL yedek testi bu senaryoyu kapsamıyor.

## Çağrı altyapısı

P0 ve P1 mevcut virtual server, REST, MCP ve yönetim akışlarını kapsıyor.
Agent erişimi virtual server üzerinden devam ediyor.

### P0 — Yetki, oturum ve hedef hazırlığı

1. [Dispatch kontrolü](core/internal/virtual/dispatch.go) ve
   [çağrı politikası](core/internal/virtual/invocation_security.go) ret
   kararını çağırana döndürüyor. HTTP, SSE ve Omni yürütme kodu aynı
   yanıta paralel yazmıyor. OAuth challenge ve MCP hata bilgisi korunuyor.
   Onaylanan kural yürütmede tekrar kullanılıyor.
2. PostgreSQL oturumu her yeni istekte okunuyor. Tek istekte başarılı
   oturum doğrulaması en fazla **5 saniye** paylaşılıyor. Başka düğümde
   kapatılan oturum devam eden istekte bu süre boyunca geçerli görünebilir.
   Yerel silme, snapshot tazeliği, revizyon, anahtar ve token süresi ile
   step-up bu pencereye bağlı değil. MCP bağlantı kurulumu ve tekrar deneme
   yeni kontrol gerektiriyor. JWT iptal kontrolünün kısa penceresi 50 ms.
   [Yetki tutarlılığı](docs/AUTHORIZATION_CONSISTENCY.md) ayrıntıları içeriyor.
3. [Hedef hazırlığı](core/internal/virtual/target.go) her hedefin metadata
   ve header seçimini orijinal girdiden yapıyor. Onay ve iletim aynı seçimi
   kullanıyor. Hedef çağrısı üst süre sınırına ve iptaline uyuyor.
   [runREST](core/internal/virtual/rest_execution.go) sağlayıcıyı hedef
   üzerinden belirliyor. Kimlik doğrulanmış çağırandan geliyor. Mevcut PII
   kontrolleri tool sınırında kalıyor.

[SQL bütçe testi](core/internal/e2e/tool_sql_test.go) normal REST ve MCP
çağrılarında mevcut sınırları koruyor. Isınmış agent key çağrısında relax
için ön planda oturumlu 1, stateless 0 SQL var. Arka plan audit yazımları
ayrı. Strict REST metadata için 3/2, içerik açıkken 5/4 SQL ölçüldü.
Uzun çağrılarda süre dolumu, yeniden bağlantı, tekrar deneme ve JWT iptal
sorguları ek okuma gerektirebilir.

### P1 — Bağımlılıklar, yetki kuralları ve işlem kayıtları

- **Yayın yetkisi.** Snapshot yükleyicisi güncel ekip sahipliğini upstream
  ve proje ile birlikte okuyor. Tool izni, virtual server kimliği, upstream
  kimliği ve orijinal operasyon adı üzerinden eşleşiyor. Alias değişikliği
  izni taşımıyor. Bir tool için verilen izin aynı upstream'in diğer
  tool'larını, katalog nesnelerini veya talimatlarını açmıyor. Tarihsel audit
  erişimi ayrı kalıyor. Tool indeksi filtrelemeden sonra bir kez kuruluyor.
- **Çağrı yetkisi.** [Yetki planı](core/internal/invocation/plan.go) her
  snapshot için üst kural ile operasyon kuralını birleştiriyor. Katalog,
  SSE ön kontrolü ve çağrı aynı kurala bakıyor. Salt okunur sınıflandırması
  önce tool, ardından upstream kuralından geliyor. İkisi de boşsa snapshot
  REST operasyonundaki seçimi kullanıyor. Composite için GET ve operasyon
  işareti her durumda zorunlu. Ek SQL yok. Kimlik servisi ilk sırada çalışıyor.
  Aynı servis onay da veriyorsa her aşamada bir kez çağrılıyor. Diğer
  servisler ham caller context almıyor. Kullanıcı kimliği, step-up, onay
  kararı ve tekrar koruması her çağrıda değerlendiriliyor.
- **REST hazırlığı.** Kaynak doğrulandıktan sonra tenant, URL, header ve
  kaynak özeti değişmemişse derlenen REST tanımı korunuyor. Yetki planı
  yine yenileniyor. [İstek hazırlığı](core/internal/restapi/execute.go)
  operasyonu bir kez seçiyor. Önizleme ve audit, doğrulanmış gövdeyi
  HTTP akışından geri okumadan kullanıyor.
- **İşlem kaydı.** [Ortak audit yaşam döngüsü](core/internal/audit/observation.go)
  her gerçek protokol denemesine ayrı işlem kimliği veriyor. Üst işlem,
  sağlayıcı ve politika revizyonu korunuyor. REST durum kodunu doğrudan
  bildiriyor. MCP kendi sonucunu aynı modele çeviriyor. İlgili kapsamda
  iki yön de kapalıysa ek kayıt veya payload hazırlığı yok. Tek yön açıkken
  kabul ve sonuç birlikte kalıyor. Yeni zorunlu SQL yazımı eklenmedi.

[Ölçümler ve tekrar çalıştırma](benchmark/audit/INVOCATION.md) snapshot
yenileme maliyetini, çağrı başına SQL sınırlarını ve yerel mikro ölçümleri
ayrı gösteriyor.

### Ayrı ürün çalışması

[Composite REST geliştirme planı](COMPOSITE_REST_V3_PLAN.md) bu altyapıyı
kullanarak virtual server üzerinden bağlı REST operasyonlarının nasıl
çalıştırılacağını ele alıyor. Data-plane artık [gömülü Wazero](docs/composite-embedded.md), dinamik instance havuzu ve SDK reset kullanıyor. Worker kaldırıldı. E2 ile CLI, API ve yönetim ekranı tek havuz modeline geçti. Plugin sürümüne özel sıcak kapasite ve yaşam döngüsü ayarları mevcut snapshot üzerinden uygulanır. Yönetim ekranı pod başına sıcak bellek hedefini tahmin eder. Şema işareti 8 oldu. Önceki geliştirme kurulumları için ayrı, boş veritabanı gerekir. Ölçekleme birimi data-plane deployment'ı. Doğrudan ve composite REST aynı [hedef kotasını](docs/REST-API.md#rest-target-quotas) kullanır. E3 ile hazırlık, çağrı ve REST bekleme süreleri mevcut OpenTelemetry sağlayıcısına eklendi. Ölçümler SQL çalıştırmaz. Sıradaki adım [manuel fonksiyonel doğrulama](deploy/manual/README.md). Yük testi hazırlığı ertelendi.

## Faz 5 backlog — Sürüm öncesi trafik geçişi

[Kurulum komutunu](core/cmd/migrate/main_test.go) boş PostgreSQL 17
veritabanında sınadık. Aynı hedefte tekrar kurulum başarılı oldu. Yanlış
tenant ile deneme reddedildi. İki durumda da tenant kimliği ve örnek audit
kaydı korundu. Tam ve kısmi v2 kurulumlarını reddetme ve başarısız kurulumu
yeniden deneme dahil seçili testler iki kez `-race` ile geçti.

Bu kontrolleri son veri modeli ve dağıtım paketiyle, yayın kararından önce
tamamla. [Geçiş rehberi](docs/Deployment.md#v3-installation-boundary) geçerlidir.

- [ ] **B5.1** Nihai şemayla boş kurulum, tekrar çalıştırma, v2 reddi ve
  yedekten dönüş testlerini tekrarla.
- [ ] **B5.2** V3 yapılandırmasını, izinleri, yeni kimlik bilgilerini ve
  audit teslimini trafik açmadan doğrula.
- [ ] **B5.3** Ayrı v2 ve v3 ortamlarında geçiş ve geri dönüşü sına.
  Bekleyen işleri ve yinelenen dış etkileri kontrol et. İki taraftaki
  kanıtları, anahtarları ve saklama yükümlülüklerini koru.

## Composite audit ve operasyon zaman çizelgesi

Relax modda her bağımlılık çağrısı ayrı bir işlem kimliğiyle iki olay üretir. İstek hazır olduğunda, dış çağrıdan önce kabul kaydı kuyruğa girer. Sonuç maskeleme, bütçe ve çıktı doğrulamasından sonra yazılır. HTTP öncesi ret de kabul ve sonuç üretir. Yakalama kapalıyken gövde serileştirmeden metadata tutulur. Aynı hedefe tekrarlanan çağrılar ve paralel adımlar birbirinden bağımsızdır.

| Üç GET çalıştıran bir tool | Üst işlem | Üç adım | Ayrı HTTP olayları | Toplam |
| --- | ---: | ---: | ---: | ---: |
| Relax | 2 | 6 | 0 | 8 |
| Strict, protokol yakalama açık | 2 | 6 | 6 | 14 |
| Strict, protokol yakalama kapalı | 2 | 6 | 0 | 8 |

- V3 başlangıç şeması 9, `audit_events.step_detail` alanını ekler. Yalnızca birleşik olaylarda doludur. HTTP yöntemi, gönderim girişimi, başlangıç farkı, süre, varsa yanıt kodu ve hata aşaması saklanır. Gönderim girişimi teslim garantisi vermez. HTTP 200 sonrasında adım başarısız olabilir.
- Sağlayıcının erişim alanı, yön bazlı gövde izinleri, şifreleme, maskeleme, saklama ve yük altında gövde atlama kuralları korunur. HTTP kodu ve hata aşaması için ayrıntı okuma izni gerekir. Export birleşik olaylarda aynı alanı taşır.
- Birleştirme çağrı bağlamında yapılır. Ek SELECT veya geçmiş kayda UPDATE yoktur. Satır azalması SQL sayısına birebir yansımaz. Relax yazıcı toplu çalışır.
- Relax modda süreç hazırlık sırasında ölürse başlangıç henüz kuyruğa girmemiş olabilir. Yanıt geldikten sonra adım tamamlanmadan süreç ölürse ayrı HTTP sonuç kanıtı yoktur. Strict modun kalıcı kabul ve bağımsız protokol kayıtları korunur.
- Yönetim ekranı yalnızca yüklenmiş ve görünür olayları işlem ve üst işlem kimlikleriyle ilişkilendirir. Eski kayıtlar dönüştürülmez. Zaman çizelgesi kabul ile sonuç arasındaki duvar saati farkını mikrosaniye çözünürlüğünde gösterir. HTTP aralığı monotonic saatle ölçülür. Eksik çiftler tek nokta olarak görünür. Farklı makinelerin saat sapması sıralamayı etkileyebilir. Gövdeler seçimden sonra açık istekle yüklenir. Harici trace deposu gerekmez.

## Composite yönetim ekranları

Plugin listesi, yükleme, sürüm özeti ve ayarlar ayrı adresler kullanır. Liste filtreleri URL içinde korunur. Sürüm özeti araçları, kullanım yerlerini, limitleri ve geçmişi gösterir. Composite upstream diğer upstream türleriyle aynı başlığı ve taslak kaydetme çubuğunu kullanır. Durum değişikliği kayıtta onay ister. Kapatma önce, açma eşlemelerden sonra uygulanır. İki ayrı yazma işlemi aynı transaction içinde değildir. Kısmi başarıda son kayıtlı revizyonla devam edilir. Bu değişiklikler yönetim ekranıyla sınırlıdır.

## Yönetim ayarları

Settings, kullanıcının okuyabildiği bölümleri iki grupta listeler. Her bölümün ayrı adresi vardır. Yalnızca açılan bölümün verisi yüklenir. Token oluşturma ve ayrıntı inceleme gibi kısa işlemler aynı sayfadaki pencerelerde kalır. Audit kuralları ve konfigürasyon önizlemesi kendi sayfalarında düzenlenir. Mevcut kaydetme, yetki ve taslak koruma akışları kullanılır. Tool çalıştırma yolu değişmez.

Audit ayarları depolama, gövde kaydı, maskeleme, önizleme, Omni tanılama ve dışa aktarma bölümlerine ayrılır. Bölümler tek taslağı paylaşır ve aynı politika revizyonuyla birlikte kaydedilir. Önizleme düzenlenen kuralları kullanır. Sunucu listeleri ancak önizleme açıldığında yüklenir.

## REST operasyonları ve sanal sunucu kataloğu

REST listesi ile sanal sunucunun seçili araçları ve kayıtlı yetenekleri, yüklenmiş veri üzerinde filtrelenir ve 20 satırlık sayfalarda gösterilir. REST editöründeki MCP önizlemesi taslağı kullanır. Listeden test paneline geçiş kayıtlı operasyonu seçer. Gerçek istek ayrıca onaylanır.

Sanal sunucuda araç düzenlemeleri kaynak ve araç kimliğiyle eşleşir. Filtreler ve sayfalama kaydedilen seçimi daraltmaz. Filtreler temizlendiğinde sürükleme veya sıra numarasıyla taşıma kullanılabilir. Kayıtlı yetenekler görünümü keşif, açıklama değişikliği ve onay durumlarını gösterir. Çalışma anındaki erişim denetimi değişmez.

Operasyon düzenleyicisinde parametre filtreleri yalnızca görünümü değiştirir. İstek ve yanıt şemaları örnek JSON, alan ağacı veya JSON Schema üzerinden düzenlenebilir. Yanıtta araca dönecek alanlar ayrı seçilir. Önizleme mevcut alan seçimi kurallarını kullanır. Son seçimin kaldırılması kendiliğinden tam yanıta geçmez. Şema değişiklikleri önce operasyon taslağına uygulanır ve upstream kaydedildiğinde yayımlanır. Bu düzenlemeler çağrı yoluna SQL erişimi eklemez.

## V3.0.0 kapsamı ve yayın planı

**5 Aralık 2026 — Feature freeze.** V3.0.0 için yeni ürün özelliği eklemiyoruz.
Güvenlik ve doğruluk hataları, regresyonlar, performans sorunları, kurulum,
test, dokümantasyon ve sürüm hazırlığı kapsamda. Yeni talepleri sonraki
sürüm için kaydederiz. Kapsamı ancak açık bir ürün kararıyla genişletiriz.
Bu karar ilk migration dosyasını henüz kilitlemez. Yayına kadar temiz kurulum
kuralı geçerlidir. Yayından sonra ilk SQL değişmez ve yeni migration eklenir.

Faz 1–3, çağrı altyapısı ve [Composite REST E0–E3](COMPOSITE_REST_V3_PLAN.md)
uygulandı. Faz 4, Faz 5 ve E4 için kalan doğrulamaları aşağıdaki sırayla
ele alıyoruz. Önceki ölçümler karşılaştırma içindir. Her aşamanın sonucunu
denenen commit, ortam, ölçüm ve açık risklerle birlikte kaydederiz.

| Sıra | Öncelik | İş ve tamamlanma koşulu |
|---|---|---|
| R0 | P0 | Kapsamı sabitle. SDK sözleşmesini, TinyGo paketini, Linux entegrasyonunu ve iki pod testini CI'a bağla. Atlanan testleri hata saymaya devam et. İki depodaki revizyonları ve ortak PR durumunu doğrula. |
| R1 | P0 | vmcp-tools deposunu yayın öncesi incele, herkese aç ve bağımsız sürüm hazırla. CLI, SDK ve ABI uyumluluğunu belirt. Temiz bir makinede yerel replace olmadan init, test, mock, build ve validate çalıştır. CI referansını doğrulanmış SDK commit’ine sabitle. Araç yayını ayrıca onay gerektirir. |
| R2 | P0 | Compose, Helm, Kustomize ve işletim rehberini eşleştir. Kapalı runtime, pod bellek bütçesi, minIdle, hazır olma, kurum CA'ları ve alarm örneklerini doğrula. V2 migration talimatlarını ayır. Relax kayıp sınırını, strict seçimini ve GitOps kapsamını açıkla. |
| R3 | P0 | Nihai şema ve dağıtım paketleriyle B5.1–3'ü doğrula. Boş ve tekrarlı kurulum, tam ve kısmi v2 reddi, uyumsuz geliştirme şeması, roller, ayrı yedek ve anahtarlarla geri dönüşü sına. Trafik dönüşünde bekleyen işleri ve audit kanıtlarını koru. |
| R4 | P1 | Manuel işlev kontrolünden sonra E4 ve audit ölçümlerini yap. 100 plugin, 500 tool, toplam 250 TPS, dengesiz yük ve ani artışları çok pod ve uzak PostgreSQL ile karşılaştır. Önceden kabul sınırlarını belirle. SQL bütçeleri, p95/p99, RSS, havuz bekleme ve retleri, WAL, kuyruk, metadata kaybı ve işaretli payload atlamalarını ayrı raporla. B4.1–3 için kalan riski kaydet. |
| R5 | P0 | Tenant ve takım sınırları, yetki iptali, ortak kota, maskeleme, TLS, reset hatası, sürüm değişimi, pod kaybı ve DB/Redis/exporter kesintilerini doğrula. Varsayılan relax ve strict garantilerini ayrı değerlendir. Bağımlılık ve imaj taramalarını incele. |
| R6 | P0 | OpenAPI, üretilmiş sözleşmeler, Helm ve sürüm notlarını eşleştir. Breaking changes, temiz kurulum, geri dönüş ve bilinen sınırları yayıma hazırla. RC kanıtını değerlendir. Son PR commit’inde zorunlu kontroller, onaylı merge ve doğrulanmış main commit’i üzerinden ayrı yayın onayı gerekir. |

P1 ölçümlerinin sonucu veya gerekçeli erteleme kararı RC değerlendirmesine
girer. Güvenlik, veri bütünlüğü veya SQL bütçesi regresyonu açıkken yayın
önermeyiz. Ortama özgü HA ve kurtarma kabulü için ayrıca
[üretim rehberi](docs/PRODUCTION_DEPLOYMENT.md) geçerlidir.

### R0 — Doğrulama düzeni

- Aynı SDK sürümünden tek bir gerçek TinyGo paketi üret. CLI ve sözleşme
  kontrollerinden geçen paketi Linux ve Kubernetes işlerinde paylaş.
- Linux race çalışmasında atlanan testlere izin verme. SDK reset, paket kabulü,
  gateway ve sistem CA testlerinin gerçekten geçtiğini isimleriyle doğrula.
- Yalıtılmış cluster gerektiren testi ayrı derle. İki pod testinde açık başarı
  kaydı ve başarılı pod çıkışı ara. Bu iş, SDK ve Linux işi birlikte mevcut
  zorunlu `core` kontrolünü belirler. Eksik iş kanıtı release için kullanılamaz.
- SDK artık herkese açık. Fork PR'larına özel erişim anahtarı verilmez.
- 5 Aralık yerel doğrulamasında vMCP `5f12a77` üzerine R0 değişiklikleri
  ve vmcp-tools `f3dd82f` kullanıldı. TinyGo 0.45.0 ve Binaryen 134.a ile
  üretilen paket mock kontrollerini geçti. Linux arm64, Go 1.27.4, PostgreSQL
  17, Redis 7, Kafka, RabbitMQ, WireMock ve Node 22 ile race çalışmasında
  62 pakette 1.235 test geçti. Atlanan test yok. Dört composite kontrolü ve
  hedef kotası açık ve kapalı SQL bütçeleri geçti. Ayrı kind kümesinde iki
  gateway ile iptal, toparlanma ve ortak kota testi geçti.
- Yerel komutlar [geliştirme rehberinde](maintainer/Development.md).
  R0 kabulü için mevcut PR başındaki tüm zorunlu GitHub kontrolleri geçmelidir.

### R1 — SDK ve CLI yayın adayı

[vmcp-tools #2](https://github.com/bishoku/vmcp-tools/pull/2) üzerinde
Apache 2.0 lisansı, NOTICE, sürüm notları, kurulum provası ve CI hazırlandı.
Gateway doğrulaması `e28c2c0c4e3a41e84fd496ebe9458dd08c578dfb` sürümüne
sabitlendi. Temiz modül önbelleğiyle public commit indirildi. Yerel replace
olmadan init, tidy, verify, test, check, mock, build, validate ve yükleme
paketiyle mock geçti. Ayrı geçici dosya proxy'si v1.0.0 etiketli kurulumu
taklit etti. Gerçek etiket yayımlanmadı. Onaylı merge ve yayından sonra
gerçek etiketle kurulumu yinele ve gateway referansını gözden geçir.

### R2–R5 — Yayın öncesi kanıtlar

[Doğrulama raporu](maintainer/V3_PRE_RELEASE.md) kurulum, geri dönüş, kapasite,
audit ve hata senaryolarını ortam sınırlarıyla birlikte kaydeder.
[İki gateway ile kapasite testi](benchmark/composite/README.md) isteğe bağlı
çalışır. Ölçüm sorguları yalnızca test kümesine gider. R6 öncesi incelemede
özellikle uzak veritabanı, arşiv ve kuruma özgü kurtarma hedeflerini değerlendir.
Bu kayıt merge, etiket veya yayın onayı vermez.

### R6 öncesi inceleme ve düzeltme sırası

Kapsam donduruldu. #182 üzerinde aşağıdaki sırayla ilerleyeceğiz.
Her adımda kota açık ve kapalı normal tool çağrılarının ön plan SQL
bütçesini yeniden doğrulayacağız. Arka plan işlerini ayrıca ölçeceğiz.

1. **Audit saklama ve kapasite.** Operasyon bütünlüğünü koruyan sayfalama,
   kilitli ve korumalı sayfalardan sonra ilerleme, yük varken sürekli temizleme,
   boşta seyrek çalışma ve OpenTelemetry ölçümleri uygulandı.
   [İşletim rehberi](docs/AUDIT_OPERATIONS.md) ve
   [yerel deney](maintainer/V3_PRE_RELEASE.md#retention-under-concurrent-writes)
   sınırları açıklıyor. B4.1 ve B4.2 için büyük veri, gerçek payload,
   exporter ve çoklu temizleyici altında WAL, vacuum ve gecikme ölçümü açık.
   Sonucu eksik relax kayıtlarını otomatik silmeden önce ayrı saklama kararı al.
2. **WASM çalışma sözleşmesi.** Gateway ve CLI aynı c1 çalıştırıcısını
   kullanıyor. Güvenli rastgelelik, gerçek duvar saati, monoton saat ve iptal
   edilebilir bekleme doğrulandı. CI iki depodaki çalıştırıcı ve regresyon
   testlerinin eşitliğini denetliyor. [Çalışma sözleşmesi](docs/composite-embedded.md#wasi-services-and-deadlines)
   mevcut paketlerin yeniden test edilmesi gereken durumları açıklar.
   [Varsayılan 64 MiB denemesinde](maintainer/V3_PRE_RELEASE.md#two-pods-with-the-default-64-mib-ceiling)
   100 plugin ve 500 tool ile 250 TPS hedefi karşılandı. Lineer bellek tavanı
   pod RSS sınırı sağlamaz. Güvenilir plugin varsayımı sürüyor. Toplu sürüm
   değişiminde tepe bellek ölçümü hedef ortam için açık.
3. **Katalog bütünlüğü.** Uygulandı. Cursor, revizyonla birlikte sunucuya,
   liste türüne ve maskelenmiş sıralı içeriğin SHA-256 özetine bağlı.
   Eski cursor ile kalan sayfaları birleştirmeden ilk sayfadan tekrar başla.
   İki gerçek gateway poduyla revizyon 24 değişmeden toparlanan podun
   değişikliğinin diğer poddaki açık SSE bağlantısına ulaştığı doğrulandı.
   [Bildirim sözleşmesi](docs/MCP_DELIVERY.md#discovery-and-shutdown) aynı
   değişiklik için birden fazla yenileme sinyali alınabileceğini açıklar.
4. **Arka plan SQL maliyeti.** Katalog, SSE, yerel hazırlık, audit, abonelik, sağlık ve discovery yolları güncellendi.
   Aşağıdaki ölçümler ve açık işler ayrı izleniyor.
5. **Düşük öncelikli JWT zamanlaması.** Session bekleme süresinin iptal
   yayılımını uzatabildiği pencereyi kabul ediyoruz. Bu madde tek başına R6
   engeli değil. Mutlak token süresi ve yetki iptal kontrolleri korunacak.
   Omni üzerinden JWT ile paralel REST adımlarında yinelenen iptal sorgularını
   ayrıca ön plan maliyeti olarak ölç. İstekler arasında yetki sonucu paylaşma.

#### Arka plan SQL incelemesi

| Sıra | Bugünkü erişim | Ölçüm ve karar |
|---|---|---|
| 1 | Delivery, değişen liste veya yeni stream yoksa yayın için bağlantı almıyor. Süresi dolan kayıtlar tek SQL ifadesinde sınırlı gruplarla işleniyor. | Mutation geçmişi taraması kaldırıldı. Replay ve audit aynı transaction içinde yazılıyor. Yeni indeks veya migration yok. |
| 2 | Aynı revizyonda yerel WASM hazırlığı değişince revizyon kontrolü korunuyor. Uygun planlardan görünüm bellekte yeniden kuruluyor. | Test fixture’ında tam yükleme 15 SELECT. Yerel değişimde yalnızca revizyon okuması gerekiyor. Yeni revizyonda tam yükleme ve iptal bariyeri korunuyor. Soğuk açılış ve toplu sürüm değişimi ayrıca ölçülecek. |
| 3 | Eksik audit sayısı ve en eski kaydın yaşı tek sorguyla hesaplanır. | PostgreSQL görünürlük istatistiğine göre aynı kesin sonucu veren iki plandan biri çalışır. Maliyet yükselince ölçüm seyrekleşir. Tool çağrısında özet tablosu güncellenmez. |
| 4 | Exporter yeni kayıtlar ve geç commit edilen kayıtlar için sınırlı aralıkları kontrol eder. Retention boş turda indeks üzerinden tek varlık kontrolü yapar. | Teslim makbuzu, lease, legal hold ve payload koruması sürer. Dolu retention turunun başında bir ek kontrol vardır. [İşletim ayrıntıları](docs/AUDIT_OPERATIONS.md). |
| 5 | Açık akış ve aboneliklerde oturum ve lease kontrolü birleşti. Health sonuçları ve discovery işleri gruplandı. | Yetki kontrol sıklığı aynı. Oturum temizliği aynı kesim zamanıyla transaction başına 200 oturuma bölündü. |

**Katalog yayın ölçümü.** Yerel PostgreSQL 17, tek yayıncı, tek bağlantı,
önceden oluşturulmuş GET stream kayıtları ve aynı revizyonda bir tool listesi
değişimi. Her satır tek koşudur. HTTP bağlantısı, ağ gecikmesi, istemcinin
yeniden listelemesi ve diğer bakım işleri ölçüm dışında. Son boş sayfa ve
transaction komutları sayıya dahil.

| Stream | Üst düzey SQL | Havuzdan alış | Süre | WAL bayt |
|---:|---:|---:|---:|---:|
| 0 | 3 | 1 | 0,73 ms | 0 |
| 100 | 9 | 2 | 8,36 ms | 145.262 |
| 1.000 | 63 | 11 | 67,08 ms | 1.515.627 |

Tekrar ölçmek için geçici PostgreSQL üzerinde pg_stat_statements yükle,
`VMCP_TEST_DATABASE_URL` tanımla ve core altında
`VMCP_TEST_CATALOG_STATS=1 go test -count=1 -v -run TestCatalogPublicationBudget ./internal/delivery`
çalıştır. Değişmeyen listede üç senaryoda da yayın SQL sayısı sıfır.
Her pod kendi geçişini duyurabildiği için toplam yazma maliyeti pod sayısına
ve aynı anda değişen liste türlerine bağlıdır. Yeniden başlatmada mevcut
stream’ler için üç tür de yenilenir. Büyük kümelerde bu dalgayı ayrıca ölç.

Boş GET bildirim stream’i için replay okuma sıklığı yaklaşık 4/s’den 1/s’ye
indi. Bu, 1.000 bağlantıda teorik olarak saniyede yaklaşık 3.000 daha az
okuma demek. Oturum, yetki ve lease kontrolleri devam ediyor. Diğer poddan
gelen bildirimin görünmesi bir sonraki kontrole kalabilir. İşlem yanıtları
ve devam ettirilen işlem akışları 250 ms aralığını korur.

#### Audit ve bağlantı bakımının ölçümü

Yerel PostgreSQL 17 üzerinde 100.000 tamamlanmış operasyon ve 200.000
journal satırıyla alınan örnek EXPLAIN ANALYZE sonuçları aşağıda. Tampon
erişimi aynı bloğun tekrar okunmasını da sayar. Süreler tek koşuya ait.

| Sorgu | Önce | Sonra | Paylaşılan tampon isabeti |
|---|---:|---:|---:|
| Eksik audit, yeni yazılmış günlük | 19,99 ms | 20,48 ms | 10.418 → 10.366 |
| Eksik audit, VACUUM sonrası | 14,97 ms | 16,90 ms | 5.904 → 1.411 |
| Teslim edilmiş günlükte exporter kuyruk doldurma | 45,99 ms | 5,70 ms | 7.198 → 13.184 |

Eksik audit sayımında süre kazancı gözlenmedi. Yeni yazılmış sayfalarda
gruplama geçici dosyaya taştığı için eski anti-join korunuyor. PostgreSQL
istatistiklerinde sayfaların en az %90’ı tüm işlemlere görünürse mevcut
lifecycle indeksinde gruplama yapılıyor. Bu eşik bir maliyet tercihi.
İstatistik eski olsa da iki yol aynı anlık görüntüden kesin sonuç verir.
Her replica ölçümden sonra sorgu süresinin 30 katı kadar, en az 30 ve en
fazla 120 saniye bekler. Beş saniyede bitmeyen örnek hata sayılır.
Büyük günlükte maliyet hâlâ geçmişle artar. Kalıcı sayaç eklemedik.

Exporter’ın boş turunda claim, fill ve tekrar claim yerine iki sorgu yeterli.
Yeni fill daha çok kısa indeks erişimi yaptı, ancak geçmişin tamamını taramadı
ve geçici dosya kullanmadı. İlerleme konumu süreç belleğindedir. Çok sık
restart eski eksik makbuzların bulunmasını geciktirebilir. En eski teslim
edilmemiş kaydın yaşını izle. Dakikalık istatistik bir defa hesaplanıp log ve
metrik arasında paylaşılır. En eski kaydın kesin yaşı hâlâ pahalı olabilir.

İki exporter aynı tüketici adına çalışırken retention ile 600 kaydı işledik.
Onay bekleyen kayıtlar korundu. Teslimden sonra 599 kayıt silindi, kalan
kayıt ancak legal hold kaldırılınca silindi. Eşit deneme zamanına sahip
kayıtları UUID ile sıralamayı kaldırıp mevcut vade indeksini kullandık.
604 claim için tampon isabeti 1.292.518’den 17.047’ye indi. Aynı yerel
deneyde toplam süre 1,99 saniyeden 0,30 saniyeye indi. Son koşuda ölçüm
aralığındaki üst düzey ifadeler yaklaşık 691 KB WAL üretti. Testte ağ
hedefi yerine bellekte onay veren bir alıcı var. Uzak broker, disk baskısı,
yüksek replica sayısı ve uzun kesinti sonrası toparlanma ayrıca ölçülmeli.

Tekrar için pg_stat_statements etkin geçici PostgreSQL 17 üzerinde
`VMCP_TEST_DATABASE_URL` tanımla ve core altında çalıştır.

```sh
VMCP_TEST_BACKGROUND_PLANS=1 go test -count=1 -v \
  -run 'TestBackgroundSQLPlans|TestExportersAndRetentionShareJournal' ./internal/audit
```

| Bakım işi | Önce | Sonra |
|---|---|---|
| Boş GET akışında saniyelik temel SQL | Oturum, lease ve replay ayrı | Oturum ve lease birlikte, replay ayrı. 3 → 2 |
| Aktif abonelik kontrolü | 2 sorgu/sn | 1 sorgu/sn |
| Lease satırı yenileme | Yaklaşık 1 yazma/sn | Yaklaşık 1 yazma/5 sn. Kurulum sırasında saniyelik yenileme sürer |
| Health sonuçları | Her uzak MCP upstream için bir yazma | En çok 64 sonuç tek ifadede. Kısmi grup 100 ms arayla veya tur sonunda yazılır |
| Discovery | Boşta 2 claim/sn ve iş başına ayrı revizyon okuması | Boşta 1 claim/sn. En çok iki iş ve revizyon aynı ifadede |

GET için sayı yalnızca standart PostgreSQL oturum deposu ve boş akış içindir.
JWT, özel yetki kontrolleri, olay trafiği ve yeniden bağlanma ek maliyet
getirebilir. Oturum ve lease sahipliği her saniye denetlenir. Süresi geçmiş
lease yenilenmez. İşlem iptali ve çalışan tool heartbeat sıklığı değişmedi.
Yeni migration, indeks veya tool çağrısı başına ek sorgu yok.

Ölçüm için izole PostgreSQL üzerinde pg_stat_statements farklarını, sorgu
planlarını ve mevcut OpenTelemetry sinyallerini kullan. İstemci çağrısı,
SQL statement, ağ turu ve WAL ayrı ölçülerdir. Ölçüm sorgularını üretim
isteklerine veya metrik okuma yoluna ekleme.

### Sonraki sürümlere ayrılan işler

Composite GitOps taşıma, plugin imzalama ve registry, kademeli plugin yayını,
yazma operasyonları ve yeni UI özellikleri kapsam dışında. GitOps export
composite kaynakları taşımaz. Hedefte bunları referans veren sanal sunuculardan
önce hazırlamak gerekir. İleri sorgu optimizasyonları ve harici arşiv tatbikatı
için Faz 4 backlog’u korunur. V2 üzerinden otomatik migration planlanmıyor.

## Geliştirme akışı

V3.0.0 boyunca [#182](https://github.com/bishoku/vmcp/issues/182) ortak takip kaydıdır. Fazlar aynı dal ve PR üzerinden ilerleyebilir. Her adımda ilgili yerel testleri çalıştırır, sonucu kaydeder ve küçük commit’lerle devam ederiz. İnceleme için anlamlı bir bütün oluştuğunda değişiklikleri GitHub’a göndeririz.

GitHub kontrollerinin bitmesini ara adımlarda beklemeyiz. Hataları takip ederiz. Merge öncesinde son commit üzerindeki zorunlu kontrollerin tamamı geçmeli ve merge onayı alınmalıdır. Tüm fazlar ve sürüm doğrulamaları tamamlandıktan sonra v3.0.0 ayrıca yayın onayına sunulur.
