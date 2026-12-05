# vMCP v3 mimari tasarımı ve geliştirme planı

**Durum** — v3.0.0 için tasarım önerisi. Mevcut davranışın referansı `e492bec` (P2-A). Bu belge hedefleri, deneyleri ve henüz karara bağlanmamış seçenekleri ayırır. Faz 1 üretim davranışını değiştirmez.

[Faz 1 takibi](https://github.com/bishoku/vmcp/issues/180) · [Referans sonuçlar](benchmark/audit/README.md) · [Kabul koşulları](maintainer/V3_AUDIT_BASELINE.md)

## Kurulum kararı

**V3 ayrı ve boş bir PostgreSQL veritabanına kurulur.** V2 üzerinde yerinde yükseltme, otomatik veri aktarımı veya aynı veritabanında karma sürüm çalıştırma desteklenmez. V2 verileri ve anahtarları mevcut ortamda kalır. V3 bu geçmişi okuyamaz. Mevcut kurulumlar için bu bilinçli bir uyumluluk kırılmasıdır.

Faz 2 bağımsız [ilk kurulum şeması](core/migrations/v3/00001_v3.sql) ile başlar. İlk adım mevcut çalışma davranışını korur. Audit günlüğünün fiziksel tasarımı sonraki adımdır. V2’nin 49 SQL dosyası geçmiş sürüm testleri için korunur. V3 uygulamalarına yalnızca yeni paketin SQL dosyaları gömülür. Yeni kurulumda kullanıcı tablosu varsa işlem herhangi bir DDL veya veri yazımı öncesinde durur. Bu kontrol diğer şemaları ve migration geçmişi eksik kısmi kurulumları da kapsar. Geçerli v3 kurulumunda yalnızca bekleyen v3 değişiklikleri uygulanır. Kontrol tool çağrısı yoluna SQL eklemez.

[Kurulum ve işletim adımları](docs/Deployment.md#v3-installation-boundary) eski ortamı koruma, yeni kimlik bilgileri ve trafik geçişini kapsar.

## Ürün hedefi

Bir tool çağrısının beklediği veritabanı işini azaltırken hangi işlemin, kimin adına, hangi yetki ve konfigürasyonla kabul edildiğini ve nasıl sonuçlandığını kanıtlayabilmeliyiz. Operatör bir kesintiden sonra sonucu bilinmeyen işlemleri bulabilmeli. Geçmiş erişim sınırları ekip değişikliklerinden etkilenmemeli.

Öneri PostgreSQL üzerinde yalnızca ekleme yapılan bir audit günlüğü, toplu kalıcı yazım ve ayrı okuma modelleridir. Major sürüm veri modelini değiştirmeye izin verir. Mevcut güvenlik garantileri ve geçmiş kanıtlar geçişin kabul koşullarıdır. Composite REST sonraki bir özelliktir. Agent erişimi virtual server üzerinden devam eder.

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

- Strict varsayılandır. Kabul kalıcı olmadan korunan işlem gönderilemez. Sonuç kalıcı olmadan başarı dönülemez. İki aşama arasında veritabanı transaction'ı açık tutulmaz.
- Kabul kaydı yalnızca kabulü kanıtlar. Sonuçsuz kayıt yürüyen veya sonucu bilinmeyen işlemdir. Crash ya da kaybolan commit yanıtı otomatik tool tekrarına neden olamaz. Sabit kimlikle yalnızca kanıt yazımı güvenle tekrarlanabilir.
- Sonuç yazımı istemci iptalinden bağımsız, süre sınırlı çalışır. Başarısızlıkta ilgili protokolün mevcut hata sözleşmesi ve korelasyon kimliği korunur.
- Basit REST'te virtual ve upstream olayları uygun olduğunda aynı kalıcılık aşamasında gruplanabilir. Her sınırın kimliği, görünürlüğü, maskelemesi ve hata bilgisi ayrı kalır. Hazırlık hatası, gönderim, HTTP sonucu ve nihai tool sonucu ayırt edilir.
- Upstream kanıtının daha erken kalıcı olması gerekiyorsa ara commit korunur. Birleştirme için aradaki crash senaryosunda kanıt eşdeğerliği gösterilmelidir. Approval rezervasyonu, tekrar koruması, bağımsız alt işlemler, streaming teslimi ve yönetim mutasyonlarının transaction sınırları ayrı değerlendirilir.
- Strict mod kapasite veya kalıcılık hatasında sessizce daha zayıf moda geçmez. Best effort açık tercihtir. Yalnızca kabulü senkron yazan ara mod ayrı bir ürün kararıdır.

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
| 4. Okuma ve işletim | Audit ekranları, arama, korelasyon, export, makbuzlar, legal hold, retention, anahtar rotasyonu ve arşiv. Gecikme ve yeniden oluşturma tatbikatı. |
| 5. Temiz kurulum ve trafik geçişi | Boş DB kurulumu, tekrar çalıştırma, v2 reddi ve yedekten dönüş tatbikatı. V3 konfigürasyonunu ve yetkilerini yeniden doğrula. V2 işlemlerini tamamla, geçmişi ve saklama yükümlülüklerini ayrı ortamda koru. Geri dönüşte iki taraftaki kanıtları sakla. |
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
gerektiren beş test atlandı. Doygunluk deneyindeki kayıp aşağıda ayrıca kayıtlı.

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

Faz açık. Uzak PostgreSQL, uzun süreli doygunluk, gerçekçi kimlik ve içerik
dağılımları, çok node ve işletim eşikleri ayrıca doğrulanmalı.

## Geliştirme akışı

V3.0.0 boyunca [#182](https://github.com/bishoku/vmcp/issues/182) ortak takip kaydıdır. Fazlar aynı dal ve PR üzerinden ilerleyebilir. Her adımda ilgili yerel testleri çalıştırır, sonucu kaydeder ve küçük commit’lerle devam ederiz. İnceleme için anlamlı bir bütün oluştuğunda değişiklikleri GitHub’a göndeririz.

GitHub kontrollerinin bitmesini ara adımlarda beklemeyiz. Hataları takip ederiz. Merge öncesinde son commit üzerindeki zorunlu kontrollerin tamamı geçmeli ve merge onayı alınmalıdır. Tüm fazlar ve sürüm doğrulamaları tamamlandıktan sonra v3.0.0 ayrıca yayın onayına sunulur.
