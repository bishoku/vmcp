# Composite REST için v3 geliştirme planı

**Güncel karar — E1 başladı.** Wazero doğrudan data-plane içinde çalışıyor. Tek çalışma modeli, dinamik instance havuzu ve SDK reset. Ölçekleme birimi gateway deployment'ı. C0–C3 worker deneyleri aşağıda tarihçe olarak duruyor. Yeni dağıtım veya worker filosu geliştirmiyoruz.

**Bugünkü durum.** [Gateway kurulum ve geçiş rehberi](docs/composite-embedded.md). Pozitif `VMCP_COMPOSITE_MEMORY_MIB` gömülü yürütmeyi açar. Varsayılan kapalıdır. `VMCP_COMPOSITE_MIN_IDLE` pod içindeki her güvenlik havuzuna uygulanır. Eski worker adresiyle başlatma reddedilir. E2 tamamlanana kadar mevcut ekranda durumu paylaşma izni verilen, kontrol edilmiş ve reset destekleyen paketler çalışır. Eski isolated seçimler bekler.

## Hedef mimari ve işletim

- Virtual server → mevcut yetki ve audit → snapshot'ta hazır yerel yayın → özel kullanıma alınan instance → SDK host callback → mevcut REST executor. Yanıt sırası, maskeleme, adım audit'i ve gönderim öncesi kontrol korunur. Başlamış çağrı yeniden oynatılmaz.
- Doğrudan ve composite REST aynı hedef kotasını ve önceliği paylaşır. Sabit iki paralel adım sınırı kalkar. Plugin'in çağrı başına süre, toplam adım, paralel adım, byte ve bellek bütçeleri korunur. Tool başına sabit concurrency, ayrı CPU kuyruğu veya continuation protokolü planlanmıyor.
- Paket yalnızca arka planda doğrulanıp hazırlanır. Aynı WASM özeti ve uyumlu runtime ayarları için pod içinde derlenmiş kod paylaşılır. İlgisiz revizyonlar derleme veya tekrar paket okuması tetiklemez. Çağrı, reset, havuz bakımı ve metrik toplama yeni SQL üretmez.
- Canlı havuz anahtarı paket kaydı ve sürümü, çalışma ayarları ve güvenlik kapsamını içerir. Tenant, takım, sahiplik dönemi veya veri görünürlüğü farklıysa havuzu ayır. Aynı sınırlar içindeki kardeş tool'lar paylaşabilir. Her çağrı kendi yetkisi, bağımlılık listesi ve callback'i ile çalışır. Kapsam değişiminde eski tanıtıcıyı çek, çağrıları iptal et ve kaynakları boşalt.
- Yalnız denetlenmiş, durumsuz kaynak profiliyle üretilen paketleri kabul et. CLI kontrolü imza veya bellek izolasyonu sağlamaz. SDK context'i geçersizleştirir. `vmcp_reset() i32` ayrı ve kısa bir sürede, REST yetkisi olmadan SDK tamponunu temizler. Sıfır başarıdır. TinyGo heap'i ve global durumun tamamının silindiği garanti edilmez. Bu güven varsayımı karşılanmıyorsa paketi yayınlama.
- Ayrı süreç izolasyonu kalkar. OOM, ağır derleme, runtime hataları ve GC diğer gateway trafiğini etkileyebilir. Hazırlığı sınırla, pod kapasitesinde pay bırak, normal trafiği bağımsız izle. Hazır olmayan composite yayınları keşfe açma. Olağan REST/MCP hazırlığını engelleme.

### HikariCP benzeri yaşam döngüsü

1. Gateway varsayılanları ve sıcak plugin için ayarlanabilir `minIdle` ile başla. Önerilen genel başlangıç 0. Değer her pod ve güvenlik havuzu için ayrı uygulanır. Örneğin aynı havuzdaki beş tool için 2 hedefi pod başına iki hazır instance demektir.
2. Hazırlıkta ve ödünç alındığında eksik sayıyı arka planda tamamla. Boş instance yoksa bütçe dahilinde dinamik oluştur. Aynı instance'a eşzamanlı giriş yok. `minIdle` eşzamanlı çağrı tavanı değildir. Ani yük, başlatma hatası veya yetersiz bellek sırasında geçici açık olabilir.
3. Dağıtım öncesi tüm havuzlar için `Σ(minIdle × instance bellek tavanı)` hesabını göster. Aktif çağrılar ve sürüm geçişi için ek pay gerekir. Hazır sayısı hedefe ulaşmadan sıcak kabul etme. Sürekli açığı ve nedenini göster. Yeni replika hazırlanırken eski kapasiteyi erken çekme.
4. Paylaşılan pod bütçesinden instance üst sınırını oluşturma öncesi ayır. Kapanış bitince iade et. Baskı altında önce hedef üzerindeki boş instance'ları geri kazan. Kapasite hâlâ yetersizse ölçülebilir ret ver. Kod, heap ve HTTP tamponlarına ayrıca pay bırak.
5. Başarılı çağrıda reset çalıştır. Reset hatası veya timeout halinde instance'ı at, tamamlanmış işlemi tekrarlama. Trap, iptal, geçersiz sonuç ve süresi dolan instance da kapanır. Kullanımdaki instance'ı salt yaşı nedeniyle yarıda kesme. Fazla büyümüş belleği havuzda tutma.
6. `idleTimeout` yalnız hedef üzerindeki boş kapasiteyi azaltır. `maxLifetime`, `maxUses` ve `maxRetainedMemory` hedefteki instance'lar için de geçerli. Örnek deney profili 60 sn boşta kalma, 30 dk ömür, 10.000 kullanım ve 100 ms reset süresi. Bunlar henüz ürün varsayılanı değil.

### Ölçümler ve ölçekleme kararı

Uygulamanın OpenTelemetry sağlayıcısını kullan. [E0 metrik sözlüğü ve örnek sorgular](docs/OBSERVABILITY.md#embedded-wasm-pools) mevcut ölçümleri listeler. Aşağıdaki tablo E3 hedeflerini de içerir. Metrikleri gateway belleğinden üret. Pod etiketi scrape hedefinden gelir. Plugin kırılımında kararlı paket kimliği ve etkin sürüm kullan. Yetki havuzlarını plugin düzeyinde topla. Açıkları havuz bazında hesaplayıp topla, başka bir havuzdaki boş kapasite açığı gizlemesin. İstek, kullanıcı, alias, ham URL, hata metni veya payload etiketi kullanma. Kapanan sürümlerin serilerini kaldır.

| İzlenecek değer | Yorum |
|---|---|
| Plugin başına aktif, boş, oluşturulan, hedef ve eksik instance | Ani yükü karşılayacak sıcak kapasite ve yeniden doldurma süresi |
| Plugin başına toplam, boş ve en büyük doğrusal bellek, ayrılmış üst sınır | İlk ölçüm oluşturma ve iade anındaki son boyuttur. Aktif büyüme gecikebilir. Ölçüm anını belirt. Kod belleğini instance başına yeniden sayma |
| Oluşturma, yeniden kullanım, reset, süre aşımı, trap, büyük bellek, yaş ve kullanım nedeniyle kapatma sayaçları | Sık oluşturma ve emeklilik döngülerini ayır. Soğuk ve sıcak çağrı sürelerini izle |
| Hazırlama, checkout, reset, toplam çağrı ve REST bekleme histogramları, kapasite retleri ve başarısız refill | p95/p99 sapmasının kaynağını bul. Servis hatasını kapasite sorunu olarak yorumlama |
| Pod bütçesi ve rezervasyonu, yüklü modüller, derleme süresi, Go heap/GC, container working set, RSS, OOM ve CPU throttling | Doğrusal bellek RSS değildir. Wazero'nun kesin olarak atfedemediği derlenmiş kod maliyetini plugin başına kesin değer gibi gösterme |

**Yatay büyütme.** Sürekli artan aktif çağrı, CPU doygunluğu, kapasite retleri ve p99 bozulması birlikte görülüyorsa, upstream sağlıklıysa replika ekle. Her replika modül ve sıcak havuzları tekrar yükler. Pod kaybında kalan kapasiteyi ölç.

**Dikey büyütme.** Trafik düşükken bile derlenmiş kod ve sıcak taban bütçeye sığmıyorsa önce gereksiz sıcak kapasiteyi azalt. Gerekirse pod belleğini ve gateway bütçesini birlikte artır. CPU kısıtlamasında request/limit ve GC profilini incele. Yalnız REST beklemesi veya hedef kota reddi artıyorsa önce sağlayıcıyı incele.

**Küçültme ve alarm.** Sürekli açık, ret, reset hatası, yüksek bellek baskısı ve normal tool gecikmesi için dashboard ve süreli alarmlar ekle. Düşük kullanımda replika azaltmadan önce N−1 yükünü ve soğuk başlangıcı doğrula. Eşikler karışık yük testiyle belirlenecek.

### Geliştirme sırası

- **E0 tamamlandı.** Gömülü yürütücü, SDK reset, dinamik havuz, ortak bütçe ve OpenTelemetry ölçümleri gerçek WASM ile sınandı. Gateway bütçesini aşan toplam minIdle talebi reddedilir. Baskıda havuzlar arasında en eski fazla boş instance önce kapatılır. Adaylar toplamda yetersizse gereksiz tahliye yapılmaz. Ödünç alınmış instance ve sıcak taban korunur.
- Hazırlık sırasında reset fonksiyonunun parametre ve dönüş tipi denetiminden sonra bütçeden yer ayrılır. Geçici bir instance üzerinde başlatma ve süreli reset gerçekten çalışır. İstek bilgisi veya REST yetkisi verilmez. Başarısızlıkta hazırlık reddedilir. Deneme instance'ı her durumda kapatılır. Bu denetim reset'in tüm belleği temizlediğini kanıtlamaz. Başarılı hazırlık ile minIdle hedefine ulaşma ayrı durumlardır.
- **E1 başladı.** [Snapshot yöneticisi](core/internal/embedded/manager.go) yayınları arka planda hazırlar. [Gömülü yürütücü](core/internal/wasmhost/embedded.go) aynı paketin metadata kaydını ve uyumlu WASM kodunu paylaşır. Gateway doğrudan Go callback kullanır. Worker bağlantısı, lease ve sabit iki paralel adım sınırı gateway yolundan çıktı.
- Canlı havuz paylaşımında aynı sunucu, üst upstream, yetki ve sahiplik sınırları, maskeleme, tam bağımlılık özeti ve kesintisiz uygunluk başlangıcı aranır. Ayrı grant içeren yayınlar paylaşmaz. Bir üye çekilince grup iptal edilir. Başka sunucular veya farklı REST eşlemeleri aynı kodu kullanabilir.
- PostgreSQL ve TinyGo entegrasyonunda üç yayın için tek arka plan paket okuması gözlendi. Paket tablosu kilitliyken iki public çağrı, ilgisiz revizyon ve yeni sunucu yayını çalıştı. Bellek içi oturum ve relax audit ile bu iki çağrıda ön plan SQL sayısı sıfırdı. Yetki çekilince çalışan REST iptal edildi ve eski tanıtıcı tekrar kullanılamadı.
- **E1 devamı.** Eski pilotun kalan test kapsamını gömülü yola taşı, kullanılmayan worker binary ve protokolünü kaldır. Sürüm geçişi, çoklu pod yakınsaması ve doğrudan REST ile ortak hedef kotası çalışmalarını tamamla.
- **E2.** Tek modeli CLI, kabul doğrulaması, ilk v3 migration, API ve admin ekranına taşı. Kaynak kontrolünü standartlaştır. Eski paketler için yeniden derleme mesajı göster. Mod seçimi, paylaşım onayı ve sabit pool boyutunu kaldır. minIdle, toplam sıcak bütçe ve yaşam döngüsü ayarlarını göster.
- **E3.** Mevcut OpenTelemetry ölçümlerini hazırlık, çağrı ve REST bekleme süreleriyle genişlet. Hazır olma bilgisi, Grafana panelleri ve alarm kurallarını tamamla. Ölçekleme kılavuzu, alarm ve Helm ayarlarını güncelle. Worker'a özgü panelleri kaldır.
- **E4.** 100 farklı TinyGo artifact, beşer tool, toplam 250 TPS, dengesiz trafik ve ani yük ile test et. Normal REST/MCP referansı, eşit toplam kaynak, gerçek gecikmeli hedefler, cold start, bellek baskısı, iptal, reset hatası, sürüm geçişi ve pod kaybını ölç. Kabul için normal SQL bütçeleri sabit, yetki ve audit doğru, kapasite reddi görünür olmalı. p95/p99, düşen audit ve bellek sonuçlarını yayın kararına ekle.

### E0 yerel doğrulama

Havuz testleri küçük gerçek WASM modülleriyle harici araç olmadan çalışır. İki depoyu birlikte doğrulamak için güncel vmcp-tools şablonunu oluştur, yerel SDK sürümüne bağla ve geçiş süresince `vmcp-tools build --pooled` ile derle. `vmcp-tools mock --package plugin.vmcp` sonrasında core dizininde aşağıdaki komutu çalıştır. Değişken verilmezse iki tool arasında gerçek SDK tekrar kullanım testi atlanır.

```sh
VMCP_TEST_RESET_PLUGIN=/absolute/path/plugin.vmcp go test -race -count=1 ./internal/wasmpool ./internal/wasmhost ./internal/embedded
```

## Ürün kararı

Geliştirici Go SDK ve CLI ile kendi deposunda bir paket üretir. Admin bu paketi vMCP ekranından yükler, kaynak depo URL'sini girer ve kullanım kapsamını seçer. Yetkili upstream yöneticisi paket sürümünü seçer, kullanacağı tool’ları işaretler ve her birinin bağımlılıklarını REST operasyonlarına bağlar. İlk sürümde yerel derleme yeterlidir. Kurumsal CI, imza, yayıncı doğrulaması ve ayrı paket onayı zorunlu değildir. Go kaynakları vmcp-tools ile derlenir. Gateway hazır WASM paketini Wazero ile yükler.

Kullanıcı mevcut virtual server üzerinden tek bir tool çağırır. Örneğin `customer_overview` önce CRM'den hesap numarasını alır, siparişler ve ödemeleri paralel sorgular, gecikme varsa risk servisine gider. Sonuç açık sipariş sayısı, gecikmiş tutar ve gerekiyorsa risk bilgisidir. Üç veya dört HTTP isteği yapılır. Başarı ölçütü aynı işi daha az model turu ve daha az veri paylaşımıyla bitirmektir. Backend yükü ayrıca ölçülür.

İlk pilot aynı tenant içinde sahiplik kapsamına giren salt okunur REST hedefleriyle sınırlı olsun. Sıralama, koşul ve sınırlı paralellik yeterli. Kod müşterinin deposunda kalır. vMCP içinde editör, derleyici veya script yok. Yazma, otomatik tekrar, kısmi başarı, kalıcı iş akışı, MCP hedefi ve iç içe composite sonraya kalır. Tek operasyonun alan seçimi için normal REST kullanılmaya devam eder.

## v3 ile değişen tasarım

| Mevcut yapı | Composite için ek iş |
|---|---|
| [Derlenmiş çağrı planı](core/internal/invocation/plan.go) kural ve güvenlik servislerini snapshot'ta çözüyor | Her yayın için bağlı operasyon referanslarını ayrıca derle. Güvenlik servisi adımları ile plugin'in iş adımlarını ayrı tut. Çağırana ait kararları snapshot'a koyma. |
| [Hedef hazırlığı](core/internal/virtual/target.go) ve [dispatch kontrolleri](core/internal/virtual/dispatch.go) ortak | Her hedefi özgün girişten hazırla. Aynı istek içindeki tazelik bilgisini paylaş. Üst onayı ve kardeş hedef header'larını taşıma. |
| [runREST](core/internal/virtual/rest_execution.go) yapılandırılmış sonuç, breaker ve metrik sağlıyor | Çağıranın önceden tamamladığı politika ve audit kabulünü alt hedefte de zorunlu kıl. [REST sonucunu](core/internal/restapi/execute.go) MCP'ye sarılmadan işle. |
| [Protokol gözlemi](core/internal/audit/observation.go) payload kapsamı iki yönde kapalıyken kayıt üretmiyor | Composite adım metadata'sını payload seçiminden bağımsız koru. HTTP sonucu ve iş sonucunu ayrı göster. |
| [v3 şeması](core/migrations/v3/00001_v3.sql) yayın iznini sunucu, upstream ve özgün tool adına bağlıyor | Alt operasyonun sahiplik kapsamını, paket kapsamını ve sürümlü bağlantıyı doğrula. |

**Tek giriş yolu** — Virtual server → mevcut katalog ve çağıran kontrolleri → yayınlanmış composite tool → sınırlı host işlemi → mevcut REST yürütme → doğrulanmış tek MCP sonucu. Yeni kanal, genel isimle tool çağıran dispatcher veya vMCP'ye geri HTTP çağrısı gerekmiyor. Omni üzerinden erişim varsa aynı yayın ve politika sınırı geçerli. Yönetim önizlemesi yalnızca doğrulama yapar. Canlı test de normal yetkili girişten geçer.

## Paket, bağlantı ve yayın birbirinden bağımsız

| Nesne | İçerik ve değişim kuralı |
|---|---|
| Paket sürümü | İsim, ürün sürümü, SDK ve ABI sürümleri, WASM, tool bazında girdi/çıktı şemaları, mantıksal bağımlılıklar, istenen context alanları ve limitler. vMCP yüklenen paketin özetini hesaplar. |
| `composite_rest` upstream | Seçilen kapsamlı paket kaydına ve digest değerine sabitlenir, birden fazla tool sunabilir. Her tool için mantıksal ad → kararlı REST upstream ID + özgün operasyon + beklenen sözleşme özeti eşlemesi taşır. Ortam ayarları gizli bilgi içermez. |
| Yayın | Virtual server hangi üst tool'u hangi alias ile sunacağını mevcut yöntemle seçer. Aynı paket başka ortamda farklı hedeflere bağlanabilir. |
| Bağımlılık kapsamı | Takımın composite upstream’i kendi REST kaynaklarını, takımsız composite upstream aynı tenant içindeki tüm uygun REST kaynaklarını bağlayabilir. Ayrı sağlayıcı onayı gerekmez. |
| Çalışma planı | Snapshot paket kapsamını, bağlantıyı, yayını ve izinleri doğrular, hedeflere ve etkin politikalara salt okunur referanslar üretir. Guest yalnızca o tool'un mantıksal adlarını kullanabilir. |

Örneğin risk operasyonu katalogda görünmeden `customer_overview` tarafından kullanılabilir. Aynı paketteki başka bir tool bu operasyonu ancak kendi manifestinde tanımlı bir bağımlılığa açıkça eşlenmişse kullanabilir. Virtual server üzerinden üst tool yayınlama ve çağırma yetkileri mevcut kurallara tabidir.

Sözleşme özeti deterministik olarak yöntem, yol, parametreler, varsayılanlar, tipler ve **projeksiyon sonrası** veri şeklinden üretilsin. Gizli değer içerebilen iç kaynak hash'i dış sözleşme olarak kullanılmasın. İlk sürümde tam eşleşme aranır. Hedef adresi, sahiplik, yetki kapsamı, paylaşılan alanlar veya kod değişirse yeniden inceleme gerekir. Aynı kimliğin sır rotasyonu planı yeniler. Görünen alias değişimi hedefi değiştirmez.

Yayın sırasında tüm olası dallar kontrol edilir. Eksik koşullu bağımlılık da yayını engeller. Ters bağımlılık indeksiyle silme, proje devri, operasyon değişimi ve revoke etkisi bulunur. Geçersiz yayın katalogdan, keşiften ve mevcut oturumların çağrı yolundan çıkarılır. İlgisiz tool'lar çalışır. Yönetici nedenini görür. Eski snapshot'a sessiz dönüş yapılmaz.

## Bir çağrının güven sınırı

1. Üst tool için normal kimlik, yetki, kota, gerekiyorsa onay ve audit uygulanır. Host, sabit planı, son tarihi ve ortak tüketim sayaçlarını çağrıya bağlar. Yeni revizyona yarıda geçilmez.
2. Her adımda host mantıksal adı çözer. Hem REST operasyonu hem etkin işletmeci kuralı açıkça salt okunur olmalı ve yöntem GET olmalı. Boş plan, annotation veya guest beyanı izin sağlamaz. Hedef devre dışıysa, çağıranın kısıtları karşılanmıyorsa ya da sahiplik kapsamı değişmişse istek çıkmaz.
3. Hedefe özgü kimlik, header ve argümanlar doğrulanır. Gerçek parametrelerle uygulanamayan politikalar reddedilir. İlk sürümde ayrı doğrulayıcı, etkileşimli onay veya step-up gerektiren alt hedefleri bağlamada ve çalışırken reddet. Üst tool onayı alt işlem için kullanılamaz.
4. Host hedef kotasını ve audit kabulünü uygular. Kuyruk ve OAuth beklemelerinden sonra, gönderimden hemen önce güncellik, iptal ve yetki tekrar sınanır. Paralel dallar yalnızca karar döndürür. Dış yanıtı tek sahibi yazar.
5. Hedef yanıtı doğrulanır, projekte edilir, izinli alanlara indirilir ve maskelenir. Guest'e verilen şekil yeniden doğrulanır. Dönüştürülmüş sonraki giriş, hata, log ve son çıktı için de veri politikası uygulanır. Gerekli alan bozulduysa durulur. Sonuç yayına ait şemadan ve normal dış kontrollerden geçer.
6. İlk zorunlu hatada yeni işler durur, kardeşler iptal edilir ve sonuçları toplanır. Gönderilmiş HTTP isteğinin geri alındığı varsayılmaz. Yetki, süre, zorunlu audit ve veri ihlali host için kalıcı hatadır. Guest bunları yakalayıp başarı üretemez.

**Veri aktarımı** — Kod gördüğü bilgiyi dönüştürüp başka bir argümana gömebilir. Salt alan filtreleri kaynak takibi garantisi vermez. Eşlemeyi yapan yönetici, tüm görünür girdilerin bağlı hedeflere ve son tüketiciye aktarılabileceğini değerlendirmeli. Bu kabul edilemiyorsa bağlantı reddedilmeli. Aynı tenant tek başına yeterli değildir. Kullanıcı bazlı veri sınırı olan hedeflerde kimlik ve kaynak kapsamını host veya hedef zorlamalı. Geniş servis hesabıyla bu sınır garanti edilemiyorsa operasyon uygun değildir.

## İki depo, tek paket sözleşmesi

| Depo | Sorumluluk |
|---|---|
| `vmcp` | Admin ekranı ve API, paket saklama, kapsam ve yetki, snapshot, WASM host, REST yürütme ve audit. Desteklenen paket biçimi, manifest şeması ve host ABI tanımının esas kopyası burada sürümlenir. |
| `vmcp-tools` | Go SDK ve CLI birlikte geliştirilir. Proje şablonu, yerel sahte hedefler, örnek plugin, paketleme, sözleşme testleri ve geliştirici dokümantasyonu burada tutulur. |
| Ekiplerin kendi depoları | Plugin kaynak kodu ve iş kuralları burada yaşar. Yüklemede istenen URL bu depoyu gösterir. |

`init` örnek plugin ve üç senaryolu `mock.json` oluşturur. `test` yerel Go testlerini çalıştırır. `mock` güncel kaynağı geçici olarak derler ve gerçek WASM kodunu çalıştırır. Böylece TinyGo derleme hataları, farklı build tag seçimleri ve örnek girdilerdeki JSON davranışı geliştirme sırasında görülebilir. `build` paketi üretir, `validate` biçimi ve ABI'yi denetler. Yüklenecek dosyanın aynısı `mock --package plugin.vmcp` ile tekrar sınanabilir.

Reset destekleyen paketlerde senaryolar aynı instance üzerinde sırayla çalışır. Eski paketlerde her senaryo yeni instance kullanır. Sıralı çağrılar ve paralel gruplar için mantıksal ad, argüman ve projekte edilmiş sahte yanıt tanımlanır. Eksik veya beklenmeyen çağrı, trap ve yanlış nihai sonuç testi durdurur. CLI ve runtime aynı [WASM mesajlaşma kodunu](experiments/composite/contract/exchange.go) kullanır. Gerçek HTTP eşlemeleri, yetki, audit ve havuzda durum taşınması ayrıca entegrasyon testi gerektirir.

İlk sürümde CLI için vMCP hesabı, sunucu bağlantısı veya otomatik yayın komutu gerekmez.

SDK ve CLI aynı araç sürümüyle yayınlanabilir. vMCP bağımsız sürümlenir. Uyumluluk paket biçimi ve ABI sürümü üzerinden belirlenir. Araç deposu sözleşmenin sabit bir sürümünü kullanır. İki depo aynı geçerli ve geçersiz örneklerle test edilir. CLI çıktısı değiştirilmeden admin ekranına yüklenebilmelidir. Host desteklemediği sürümü açık hatayla reddeder. vMCP derlemesi araç deposunun yerel kopyasına, SDK da vMCP'nin iç Go paketlerine bağımlı olmaz.

## C0 deneylerinin sonucu

[İlk karışık yük deneyi](experiments/composite/MIXED_LOAD.md) CPU yoğun guest kodunun normal trafiği etkileyebildiğini gösterdi. Ayrı worker ek CPU aldı ve o deneyde gerçek RPC yoktu. Bu nedenle sonucu eşit kaynakla tekrarlayacağız. [Kod paylaşımı deneyi](experiments/composite/SHARING.md) aynı artifact için fayda gösterdi. 100 farklı plugin ayrıca ölçülecek. [Eski pilot kılavuzu](docs/composite-worker.md) yalnız geçiş öncesi kurulumu anlatır.

## Admin ekranı ve kullanım kapsamı

1. Admin **Plugin'ler → Yükle** ekranında paket dosyası, zorunlu kaynak repo URL'si ve kapsam seçer. Takım kapsamı seçilirse takım da zorunludur. Tenant mevcut yönetim bağlamından gelir. Ad, sürüm ve tool listesi manifestten okunur. Admin önerilen limitleri kabul edebilir veya aynı ekranda değiştirebilir.
2. Sunucu admin yetkisini, tenant ve takım ilişkisini, URL biçimini, boyutları, paket yapısını, şemaları, ABI ve izinli WASM import'larını kontrol eder. Hatalı paket kaydedilmez. Başarılı yükleme hemen ilgili kapsamda seçilebilir. Ek onay ekranı yoktur.
3. Liste ad, sürüm, kapsam, repo bağlantısı, yükleyen, tarih ve etkinlik durumunu gösterir. Detayda içerik özeti ve kullanan upstream'ler görülebilir. Admin kapsamı değiştirmeden veya paketi devre dışı bırakmadan önce etkilenen upstream'leri görür.
4. Composite upstream ekranı seçili upstream'in sahipliğine uygun etkin paketleri listeler. Kullanıcı ad ve sürümle seçim yapar, digest girmesi gerekmez. Yeni yükleme mevcut bağlantıları otomatik güncellemez.

Repo URL'si adminin kaynak beyanıdır. vMCP depoya bağlanmaz, kod çekmez ve paketin o kaynaktan üretildiğini iddia etmez. Özel depolar erişim anahtarı verilmeden kaydedilebilir. URL içine gömülü parola ve token kabul edilmez. Arayüzde imza veya kaynak doğrulaması izlenimi verilmez. İçerik özeti saklanan baytların bütünlüğünü izler. Host yüklenen kodu kısıtlı ortamda çalıştırır.

| Paket kapsamı | Aynı tenant, A takımının upstream'i | Aynı tenant, B takımının upstream'i | Aynı tenant, takımsız upstream | Başka tenant |
|---|---|---|---|---|
| Tenant geneli | Evet | Evet | Evet | Hayır |
| Yalnız A takımı | Evet | Hayır | Hayır | Hayır |

Tablo mevcut upstream düzenleme yetkisine ek koşuldur. “Herkes” aynı tenant içindeki yetkili upstream yöneticilerini kapsar. Birden fazla takıma üye kullanıcı ve admin için de belirleyici olan [upstream'in güncel sahibi](core/internal/store/ownership_snapshot.go). Pilotun REST hedef sahipliği ve veri aktarım kuralları ayrıca geçerlidir. Plugin kapsamı tek başına tool yayınlama, çağırma, alt hedefe erişme veya paket indirme yetkisi vermez.

- Kapsamı listeleme, doğrudan ID ile erişim, kaydetme, kopyalama, import ve snapshot derlemede sunucu uygular. Başka takımın özel repo bilgisi seçim ekranına sızmaz.
- Upstream devri, kapsam daraltma, takım silme veya devre dışı bırakma sonrasında uyumsuz bağlantılar çalışamaz. Takım silinince paket kendiliğinden tenant geneline açılmaz. Uygun paket seçilene kadar neden yönetimde görünür.
- Kurumsal CI zorunluluğu, imza politikaları, kaynak kanıtı, registry entegrasyonu ve otomatik yayın ileride ihtiyaç olursa ayrıca ele alınır.

## Admin tarafından yönetilen çalışma limitleri

Limitler yüklenen kapsamlı paket kaydına aittir. Aynı dosya iki takım için ayrı kaydedilirse farklı limitler verilebilir. Bir kayda bağlı tüm upstream'ler aynı sınırları paylaşır. Admin yüklerken veya sonradan detay ekranında düzenleyebilir. Yeniden paketleme gerekmez. Plugin kendi yetkisini veya limitini yükseltemez.

| Alan | C0 örnek değeri | Uygulama |
|---|---:|---|
| WASM doğrusal belleği | 64 MiB | Her yeni instance için sayfa üst sınırı. Host belleği ayrıca izlenir. |
| Toplam REST çağrısı | 4 | Bir üst çağrı boyunca tüm dallar birlikte sayılır. Sığmayan grup hiç başlamaz. |
| Paralel REST çağrısı | 2 | Fazla işler kalan süre içinde bekler. Toplam çağrı sınırını aşamaz. |
| Toplam süre | 2 saniye | Kuyruk, guest ve hedef süreleri dahil. Daha kısa üst süre geçerlidir. |
| Toplam veri | 1 MiB | Girdi, çift yönlü ara mesajlar ve çıktı birlikte sayılır. Mesaj başına ayrıca platform sınırı vardır. |

Havuz ayarları üstteki yaşam döngüsünü izler. Tablodaki C0 değerleri pilot örnekleridir. Pilotun iki paralel adım sınırı gateway yolundan kaldırıldı.

Kapsam daraltma, erişim iptali ve devre dışı bırakma güncel revizyon takibini kullanır. Kademeli dağıtımda iki pod farklı revizyonlardayken iptal ve yakınsama ayrıca sınanmalıdır.

## Saklama ve etkinleştirme

- Paket kaydı tenant, açık kapsam türü, gerektiğinde takım ID'si, repo URL'si, ad, sürüm, digest, yükleyen, zaman ve etkinlik durumunu taşır. Aynı kapsamda aynı ad ve sürüm farklı içerikle ezilemez. Yeni içerik yeni sürüm olarak yüklenir. Kapsam değişiminde de çakışma kontrol edilir. Aynı içerik farklı kapsamlarda ayrı kullanım kayıtlarıyla bulunabilir. Digest tek başına erişim anahtarı olamaz.
- Pilot için sınırlı boyutlu dosyaları PostgreSQL'de ayrı saklamayı öneriyorum. Snapshot yalnızca referans taşır. Node etkinleştirmeden önce içeriği alır, özetini kontrol eder ve hazırlar. Hazır olmayan node ilgili yayına trafik kabul etmez.
- Yükleme, kapsam ve durum değişimleri yönetim audit'ine girer. Paket, sahiplik, bağlantı ve izin değişimleri config revizyonunu ilerletir. Yetki snapshot'ta çözülür. Çağrı sırasında kapsam için ek SQL yoktur. Ortamlar arası import hedefte mevcut paketi, kapsamı ve izinleri yeniden kontrol eder.
- İptalde yeni çağrı reddedilir, çalışanlar iptal edilir, sonraki gönderim ve sonuç teslimi engellenir. Kopuk node güncel revizyonu teyit edemezse composite erişimini durdurur. İlk pilot hedefi iptalin en geç 5 saniyede uygulanmasıdır. İki node üzerinde ölçülür. Bu süre oturum kontrolünden bağımsızdır.
- Sürüm değiştirme ve önceki sürüme dönüş aynı seçim ekranından yapılır. Güncel kapsam, sözleşme ve bağımlılık izinleri yeniden değerlendirilir. Kullanımdaki paket silinemez. Acil kapatma anahtarı tüm composite yürütmesini durdurur.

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

- Yeni bağımlılık, kota, paket veya politika SELECT'i çağrı başına **0** olmalı. Normal tool yolunda paket yükleme, registry erişimi veya instance tahsisi yok. Plansız hedef için DB'ye geri düşme yok.
- Uzun çağrıda mevcut istek içi 5 saniyelik oturum kontrolü yenilenebilir. JWT, onay, ret, kopma ve ilave protokol denemelerinin maliyetini ayrı ölç. Tazelik kurallarını SQL hedefi için zayıflatma.
- Relax arka plan yazıları, WAL, kuyruk yaşı, kayıp, pool beklemesi, node revizyon yenilemesi ve snapshot yükü ayrı raporlanır. Composite olmayan mevcut iki snapshot fixture'ında 13 SELECT korunur. Composite konfigürasyonu varsa toplu yükle, bağımlılık sayısıyla sorgu sayısı artmasın.
- [Bütçe testlerine](core/internal/e2e/tool_sql_test.go) 1, 3, 4 ve limit kadar adım, paralel akış, payload açık/kapalı ve iki audit modu ekle. Gerçek PostgreSQL ile SQL ve bağlantı edinimini say. Süre aşan ve reddedilen akışlar için ayrı beklenti yaz.

## Tarihçe — C0–C3 pilotu ve o dönemin çıkış koşulları

Aşağıdaki worker ve iki mod kararlarının yerini yukarıdaki E0–E4 planı aldı.

vMCP çalışmaları mevcut dalda sürer. SDK ve CLI çalışmaları ayrı araç deposunda yürütülür. Aşamalar ayrı issue gerektirmez. Özellik varsayılan kapalı kalır. Ara aşamalarda üretime açık geçici yürütme yolu eklenmez.

| Aşama | Teslim | Geçiş koşulu |
|---|---|---|
| C0 — Sözleşme ve deney | vMCP host deneyi ve ortak örnekler, araç deposunda SDK ve paketleyen CLI prototipi | Yerel paket host tarafından okunuyor, 3/4 çağrı doğru, iptal ve izolasyon ile iki modun maliyeti ölçülmüş |
| C1 — Tek bağımlılık (tamamlandı) | Test içi sabit plan ve sahte guest ile gerçek virtual çağrısı, tek gizli REST hedefi, adım audit'i ve CLI üzerinde derlenmiş paket testi | Yetkisiz durumda sıfır HTTP, izinli durumda tek HTTP ve tek MCP sonucu, normal tool SQL bütçeleri aynı |
| C2 — Admin yükleme ve kapsam | v3 şeması, yükleme, çalışma modu ve limit düzenleme ekranı ve API, kapsamlı paket seçimi, kullanım izinleri, snapshot ve ters indeks | İmzasız yerel paket URL ile yükleniyor. Eksik URL, yetkisiz yükleme, ID ile kapsam aşımı ve uyumsuz bağlantı reddediliyor. Devir ve daraltma testleri, temiz kurulum ve v2 reddi geçiyor |
| C3 — Gerçek paket | Worker protokolü, dağıtım ve yerleştirme, paket modunun yayın başına uygulanması, yayın hazırlığında admin limitleri, paralellik ve node hazırlığı. Araç deposunda aynı senaryoların worker ile karşılaştırılması | CLI çıktısı admin ekranından yüklenip uçtan uca çalışıyor. Uyumsuz ABI, kötü paket, iptal, race, audit arızası ve SQL matrisi test ediliyor |
| C4 — Yayın ve pilot | Bağlantı ve izin farkı, yayın, adım görünümü, devre dışı bırakma, sürüm değiştirme ve iki depo için kullanım kılavuzu | İki node, ağ kopması, kapsam kaybı, yük ve geri dönüş tatbikatı başarılı. Pilot faydası ve maliyeti raporlu |

**C0 sonucu.** Aynı örnek paket iki modda çalışıyor. Dört eşzamanlı çağrıda, gecikmesiz sahte hedeflerle dört instance havuzu saniyede yaklaşık 7,7 kat fazla çağrı tamamladı. Hedef başına 5 ms beklemede kazanç yaklaşık %8 oldu. İki instance ile bekleme süresi arttı. Bunlar yerel ölçümlerdir. Karışık yük ve boş havuz ölçümleri ayrı worker kararına dayanak oldu.

**C1 sonucu.** [Virtual server testi](core/internal/virtual/single_test.go) sabit bir yayın ve sahte guest kullanır. Yalnız üst tool listelenir. Sabit eşleme, uygun sahiplik, aynı tenant, aynı snapshot ve iki açık salt okunur beyanı gerekir. Host tek GET çalıştırır. Guest projekte edilmiş, maskelenmiş sonucu alır. Yetki veya revizyon değişirse sonuç üretemez. Snapshot yükleyicisi C2’de eklendi. Üretim worker bağlantısı C3 kapsamındadır.

[Adım kaydı](core/internal/audit/step.go) üst operasyonla ilişkilidir. Payload kapalıyken de kabul ve sonuç yazılır. Protokol kanıtı istenirse adımın altında ayrı tutulur. Strict adım kabulü başarısızsa HTTP çıkmaz. İzin çözümleme snapshot üzerindedir. Strict moddaki yeni adım yazıları yalnız composite çağrıya aittir.

PostgreSQL 16 üzerinde [mevcut SQL bütçe testi](core/internal/e2e/tool_sql_test.go) değişmeden geçti. Sıcak oturumlu ve stateless çağrılar sırasıyla relax modunda 1 ve 0, strict metadata ile 3 ve 2, strict protokol kaydıyla 5 ve 4 SQL çalıştırdı. Bu sayılar arka plan toplu yazılarını ve uzun çağrılardaki süreye bağlı oturum yenilemesini içermez.

### C1 güvenlik ve kaynak kontrolleri

- [Bağımlılık sözleşmesi](core/internal/restapi/contract.go) yayın hazırlanırken hesaplanır. Sürümlü SHA-256 özeti yöntem, yol, parametre eşlemesi, gerçek varsayılan kullanımı, girdi şeması, başarı kodları, yanıt biçimi ve projekte edilmiş çıktı şemasını kapsar. Nesne anahtarları, zorunlu alanlar ve başarı kodları sıralanır. Tüm eşdeğer JSON Schema ifadelerini aynı kabul eden bir karşılaştırma yapılmaz. Gizli sabit parametreler ayrı bir iç özetle eşlemeye bağlanır. Bu özet dışarı verilmez. Kimlik bilgileri ve bağlantı adresi dış sözleşmeye girmez. Adres ve sahiplik değişiklikleri C2 bağlantı revizyonunda ayrıca izlenmelidir.
- [Çağrı doğrulaması](core/internal/virtual/single.go) beklenen sözleşme ile hedef uyuşmazsa yayını hazırlamaz. Maskeleme uygulanacak argümanlar önce doğrulanır. REST yürütücüsü gönderilecek son argümanları da denetler. Guest yalnız projeksiyon ve maskeleme sonrasında şemaya uyan yanıtı alır. Üst tool için çıktı şeması zorunludur. Maskelenmiş MCP sonucu bu şemaya uymalı ve metinle yapılandırılmış içerik aynı JSON değerini taşımalıdır.
- [Hedef kotası](core/internal/virtual/step_limits.go) tenant ve kararlı REST upstream kimliğiyle paylaşılır. Bir hedefin farklı operasyonları ve composite yayınları aynı kotayı tüketir. Doğrudan tool çağrısı bu ek kotayı tüketmez. Eşzamanlılık pod içinde sınırlıdır. Dakikalık kota Redis varsa pod'lar arasında ortaktır, aksi halde yereldir. Dolu hedef kuyruk oluşturmadan 429 döner. Paylaşımlı sayaç arızasında composite adım 503 ile durur. Mevcut çağrıların Redis hata politikası korunur. Kota reddi adım ve üst kayda yazılır, HTTP denemesi üretilmez.
- C1 tek adıma izin verir. Üst süre sınırı, hedefin kendi zaman aşımı, mesaj başına 256 KiB ve toplam veri bütçesi uygulanır. Toplamda girdi, mantıksal ad, argümanlar, guest'e dönen değer ve nihai guest çıktısı sayılır. C1 sahte guest süre iptalini Go context üzerinden alır. Gerçek WASM sonlandırma, protokol çerçevesi, çoklu adım ve süreç belleği C3 worker sınırında ayrıca uygulanır.

### C2 durumu — paket kaydı, yönetim API’si ve kalıcı bağlantılar

[İlk v3 migration](core/migrations/v3/00001_v3.sql) artık geliştirme şeması 7’yi kurar. Önceki v3 geliştirme veritabanı korunmalı ve ayrı, boş bir veritabanıyla başlanmalıdır. v2 üzerine kurulum ve eski v3 şemasını otomatik dönüştürme yoktur.

- `plugin_artifacts` özgün paket baytlarını tenant ve SHA-256 ile tekilleştirir. `plugin_versions` değişmez paket kimliğini, kaynak beyanını, yükleyeni ve değiştirilebilir yönetim ayarlarını taşır. `plugin_changes` her revizyondaki aktör, kapsam ve ayarları aynı transaction içinde saklar. Paket içeriği katalog ve yönetim audit payload'ına girmez.
- [Admin API](docs/REST-API.md#composite-plugin-catalog-v3-development) yükleme, liste, detay, güncelleme ve geçmişi destekler. Kaynak için kimlik bilgisi içermeyen HTTPS repo URL'si gerekir. Kontrol düzlemi depoya bağlanmaz. C0 ve C1 manifestlerini, WASM biçimini, ABI ve import imzalarını doğrular. Yüklenen modülü başlatmaz. Pooled kullanımında kaynak kontrolü beyanı ve adminin açık durum paylaşımı kabulü gerekir. Bu beyan imzasızdır.
- Etkin kapsam değişikliği config revizyonunu ilerletir. `settingsRevision` yalnız çalışma ayarları değiştiğinde ilerler ve istenen ayarları gösterir. Worker etkinleştirme onayı C3'te gelecek. Takım referansı varken silme engellenir. [Kapsam kontrolü](core/internal/store/plugins.go) yetkisi önceden doğrulanmış upstream'in güncel sahibini esas alır. Seçim sorgusu yönetim API’sinde çalışır. Mevcut tool çağrılarına sorgu eklenmedi.
- C0 paketleri katalogda saklanabilir. Mevcut manifest tool şeması taşımadığından tek başına yayın oluşturmaz. CLI ve kontrol düzlemi sözleşmelerinin aynı kaldığı deney doğrulama betiğinde karşılaştırılır.

#### Bir WASM paketinde birden fazla tool

- Paket birlikte sürümlenir. C1 manifestindeki her tool kendi adını, açıklamasını, girdi ve çıktı şemalarını ve mantıksal REST bağımlılıklarını taşır. CLI ve yükleyici her ad için parametresiz ve dönüşsüz `vmcp_tool_<ad>` export'unu arar. Eski C0 paketleri için `bindingEligible=false` döner.
- Örnekte `overview` müşteri, sipariş, ödeme ve risk verilerini kullanır. Aynı WASM içindeki `account` yalnız müşteri verisini okuyabilir. Paket genelindeki birleşik liste bilgi amaçlıdır. Bir tool'un sağlayıcı izni diğerine geçmez.
- Upstream tanımında aynı sabit sürümden istenen alt küme seçilir. Her eşleme sürüm kimliği, tool adı ve mantıksal bağımlılık adıyla belirlenir. Dışarıya yayınlanan ad değişse bile çağrılacak export sabittir. İstemci argümanları export seçemez.
- Mevcut upstream için `GET /api/v1/upstreams/{slug}/plugin-options` okuma ve bağlantı düzenleme yetkisi ister. Liste ve doğrudan ID çözümleme aynı takım filtresini kullanır. Seçim yayın veya sağlayıcı izni vermez.
- Deney worker'ında uyumlu yayınlar derlenmiş modülü paylaşır. Isolated her çağrıda yeni instance açar. Pooled her yayına ayrı havuz ayırır. Çok sayıda tool için havuz ve bellek bütçesi pod genelinde uygulanır. Paket kapsamı ve admin limitleri sürüme aittir.

#### Kalıcı composite upstream tanımı

Örneğin `account.customer` bağımlılığı `crm-api/lookup`, aynı paketteki `overview.customer` ise `crm-api/summary` operasyonuna bağlanabilir. Geliştirici mantıksal adı SDK içinde kullanır. Ortama özgü hedefi upstream yöneticisi belirler. Pod yeniden başladığında bu seçim korunur. Yeni plugin yüklemek mevcut bağlantıyı değiştirmez.

- [Yönetim API’si](docs/REST-API.md#composite-rest-publication) oluşturma öncesi takım kapsamlı seçim, kayıt, okuma ve ETag ile tam değiştirme sağlar. Sahiplik bu aşamada sabittir. Silme mevcut upstream API’sinden yapılır. Web arayüzü oluşturma, eşleme düzenleme ve etkinleştirmeyi destekler.
- [Kayıt işlemi](core/internal/store/composite.go) tek transaction içinde upstream kimliğini, seçilen sürümü ve tüm eşlemeleri kaydeder. `composite_bindings` sürüm kimliğini SHA-256 ile birlikte sabitler. `composite_dependencies` her tool ve bağımlılık için hedef UUID, özgün operasyon, sahiplik dönemi, yapılandırma ve güvenlik revizyonları ile dış ve iç sözleşme özetlerini saklar. İç özet API’ye veya audit payload’ına girmez.
- Her hedefte okuma ve katalog yetkisi gerekir. Hedef kapsamını composite upstream’in sahibi belirler. Seçilen tool’un koşullu dalları dahil tüm bağımlılıkları birer kez bağlanır. GET ve iki ayrı salt okunur sınıflandırması ile kimlik, ek doğrulama ve onay kısıtları [ortak kuralla](core/internal/composite/policy.go) denetlenir.
- Hedef silme, bağlantı kaldırılana kadar engellenir. Hedef operasyonun düzenlenmesi veya plugin’in kapatılması kaydedilmiş seçimi değiştirmez. Sonraki yayın adımı güncel uygunluğu ve izinleri yeniden doğrulamalıdır. Ayrı bir sağlayıcı onay kaydı oluşturulmaz.
- `composite_rest` taslağı veritabanında kapalıdır. Etkinleştirilene kadar snapshot’a girmez. GitOps desteği gelene kadar export ve prune bu kayıtları kapsam dışı bırakır. Önceki geliştirme şemaları için ayrı boş veritabanı gerekir.

#### Sahiplik ve hedef kotası

Paket kapsamı hangi upstream’in paketi seçebileceğini belirler. Hangi REST hedeflerine bağlanılacağını composite upstream’in sahibi belirler. Örneğin tenant genelinde yüklenmiş bir paket CRM takımının upstream’inde kullanıldığında yalnız CRM kaynaklarına bağlanabilir.

| Composite sahibi | CRM hedefi | Satış hedefi | Takımsız hedef | Başka tenant |
|---|---|---|---|---|
| CRM | Evet | Hayır | Hayır | Hayır |
| Takımsız (tenant geneli) | Evet | Evet | Evet | Hayır |

- Kapsam içindeki operasyonlar arasından yönetici seçim yapar. Plugin’e serbest keşif veya dinamik hedef seçimi verilmez. Tenant genelindeki bir tanıma takım hedefi eklemek için düzenleyicinin tenant düzeyinde `upstreams.rest.manage` yetkisi olmalıdır. Böylece yalnız takımsız alanı yöneten bir kullanıcı kapsamını genişletemez.
- Paket kapanırsa, kapsam daralırsa veya hedefin sahiplik dönemi, yapılandırması ya da güvenlik revizyonu değişirse API `needsReview` döndürür. Ekran bu durumu gösterir. Yeniden kayıt güncel eşlemeyi doğrular. Bu gösterge tek başına yayın yetkisi sağlamaz.
- [Hedef kotası API’si](docs/REST-API.md#composite-provider-quotas) ve REST detay ekranı hedef başına pod içinde eşzamanlılık ve dakikalık çağrı bütçesi tanımlar. Başlangıç değerleri 8 ve 600’dür. Üretim yüküyle tekrar değerlendirilecektir. Dakikalık bütçe sürekli dolar ve kapasitesi kadar ani yük kabul edebilir.
- Kota kendi revizyonuyla düzenlenir. Mevcut snapshot sorgusu iki limit değerini de okur. Değişiklik sonraki snapshot ile geçerli olur. Sayaç anahtarı sabit kalır. Yeniden eşleme veya pod restartı gerekmez. Deney çağrı yolu kapsam ve kotayı snapshot’tan denetler. Üretim snapshot’ında composite yayınları henüz etkin değildir.

[SQL bütçe testi](core/internal/e2e/tool_sql_test.go) mevcut sıcak REST çağrılarında aynı sayıları doğruladı. Oturumlu ve oturumsuz çağrılar sırasıyla relax modda 1 ve 0, strict metadata kaydında 3 ve 2, strict payload kaydında 5 ve 4 SQL işlemi yapıyor. Bu sayılar çağrı sırasında beklenen işlemleri ölçer. Arka plandaki audit yazımları ve gelecekteki composite çağrılar bu ölçümün dışındadır.

### C2 snapshot yayını

- Kaydetme işlemi seçilen manifest araçlarını aynı transaction içinde yönetim kataloğuna yazar. `PATCH /upstreams/{slug}` yalnız `enabled` alanını kabul eder. Sanal sunucu seçimi, alias, politika ve sahip onayı mevcut akışı izler. Yeniden kaydetme etkinlik durumunu korur. Paket veya sabit eşleme değişirse etkilenen araçların bekleyen ve onaylı izinleri geri çekilir.
- [Snapshot yükleyicisi](core/internal/store/snapshot_composite.go) etkin composite varsa iki toplu SELECT çalıştırır. Paket baytlarını okumaz. Aynı hedef operasyonu snapshot başına bir kez hazırlar. Normal çağrı yolunda ek SQL yoktur.
- Her tool için kapsam, dönem, iki revizyon, iki sözleşme özeti, salt okunurluk, eksiksiz eşleme ve kota doğrulanır. Tek eşleme hatası ilgili tool’u kapatır. Sağlayıcı revizyonları upstream düzeyindedir. Değiştiklerinde o sağlayıcıyı kullanan tüm eşlemeler yeniden incelenir.
- Ters indeksler paket ve hedef operasyondan kaynak tool’a, oradan sanal sunucu ve alias bilgisine gider. Geçersiz eşlemeler de izlenir. Her revizyonda tutarlı snapshot yeniden kurulur.
- Geçerli yayın önce bekler. Worker geçerli yayın kimliği için hazır olduğunu bildirdiğinde keşfe açılır. Pod içi hazır durumu değişirse aynı DB revizyonunda yeniden yükleme istenebilir. Worker yapılandırılmamışsa araçlar bekler. Derlenmiş modülün yeniden kullanımı bu yayın onayından bağımsızdır.

[PostgreSQL 17 entegrasyon testi](core/internal/controlplane/composite_snapshot_test.go) kapalı composite ile 13 SELECT, bir ve iki etkin composite ile 15 SELECT ölçtü. Bunlar snapshot yükleme maliyetidir. [Mevcut çağrı bütçesi](core/internal/e2e/tool_sql_test.go) sıcak oturumlu ve stateless çağrılarda sırasıyla relax için 1/0, strict metadata için 3/2 ve strict payload için 5/4 kaldı. Arka plan audit yazıları bu sayılara dahil değildir.

### C2 yönetim ekranları

- **Upstreams → Manage plugins** üzerinden platform yöneticisi CLI paketini ve zorunlu HTTPS depo adresini kaydeder. Kapsam, etkinlik, isolated veya pooled çalışma biçimi ve limitler sürüm bazında düzenlenir. Pooled seçiminde paylaşılan durum riski açıkça kabul edilir. Ekran geçmiş revizyonları ve etkilenen yayınları gösterir.
- **Upstreams → Add composite REST** ile sahip, sürüm ve tool seçilir. Her bağımlılık ayrı eşlenir. Seçenekler, kayıt ve sözleşme incelemesi aynı REST uygunluk kontrolünü kullanır. Kaydetme sırasında yetki ve revizyon tekrar doğrulanır.
- Composite detayı geçersiz bağımlılıkları ve erişilebilen sanal sunuculardaki yayın kararlarını gösterir. REST sağlayıcısı ekranında etkilenen eşlemeler listelenir. Bu bilgiler yönetim isteği sırasında okunur. Mevcut tool çağrıları ve snapshot sorguları değişmez.
- Yönetim durumu istenen konfigürasyonu gösterir. Pod üzerinde çalışan sürüm ve limitlerin doğrulanması C3 worker entegrasyonuna bağlıdır.

Yerel tarayıcı doğrulamasında Nginx, kontrol düzlemi ve PostgreSQL üzerinden iki tool içeren TinyGo paketi yüklendi. Pooled moda geçildi, bir tool eşlendi ve sanal sunucudaki alias yönetim ekranında doğrulandı. Bu test WASM yürütmesini kapsamıyor.

## C3 ilk uygulama

- Gateway paketi arka planda yükler. Worker mTLS ve HTTP/2 üzerinden hazırlık onayı verir. Çağrı sırasında paket okunmaz. Mevcut REST ve MCP çağrıları bu yola girmez.
- Uyumlu yayınlar derlenmiş kodu paylaşır. Isolated her çağrıya yeni instance verir. Pooled yalnız aynı yayında, tek çağrıya tahsis edilen instance’ları tekrar kullanır.
- Worker yalnız mantıksal ad ve argüman gönderir. Gateway eşlemeyi, yetkiyi, kotayı ve şemayı kontrol eder. Paralel adımların sonuçlarını maskeleyip istek sırasıyla döndürür. Bağlantı koparsa çağrıyı baştan çalıştırmaz.
- İlk pilotta gateway başına tek worker, iki yayın, toplam 128 MiB doğrusal bellek rezervasyonu, bir etkin çağrı, sekiz bekleyen çağrı ve iki paralel REST adımı vardır.

**SQL regresyon kontrolü**

[SQL bütçe testi](core/internal/e2e/tool_sql_test.go) worker bağlantısı tanımlıyken normal araçların hazır durumunu bile sorgulamadığını kontrol eder. Isınmış çağrıda, oturum doğrulama penceresi içinde gözlenen ön plan SQL sayıları aşağıdadır. Arka plan yazımları bu ölçüme dahil değildir.

| Audit | Oturumlu REST / MCP | Stateless REST / MCP |
|---|---:|---:|
| Relax, payload açık veya kapalı | 1 / 1 | 0 / 0 |
| Strict, yalnız metadata | 3 / 3 | 2 / 2 |
| Strict, payload açık | 5 / 5 | 4 / 6 |

[Composite entegrasyon testi](core/internal/controlplane/composite_worker_test.go) paket tablosu okumaya kilitliyken aynı paketten iki tool çağırır. Bu kontrol paket okumasının çağrı yoluna taşınmasını yakalar. Çok adımlı çağrının toplam audit ve yetki SQL maliyeti ayrıca ölçülecek.

**C3 gözlemlenebilirliği**

- Data-plane `/readyz` yanıtındaki `composite` alanı yerel yayınları, bekleme nedenlerini ve son worker kapasite ölçümünü gösterir. Worker arızası tek başına normal trafiği durdurmaz. Hazırlık onayı ile gözlem örneği birbirinden bağımsızdır.
- Worker kapasitesi arka planda mTLS üzerinden alınır. Geçersiz veya eski ölçüm gizlenir. Metrikler ve ek hazır durum alanı belleği kullanır. Mevcut temel hazır durum sorguları değişmedi.
- Grafana ve Prometheus kuralları erişim kaybı, bekleyen yayın ve çağrı reddini izler. Yayın ayrıntıları gateway loglarında kalır. [İşletim kılavuzu](docs/composite-worker.md).
- Composite REST adımları data-plane üzerinde hedef upstream’in TLS ayarlarıyla çalışır. [Kurum CA kurulumu](docs/Upstream-TLS.md) için Linux sistem deposu ve upstream’e özel CA yolları entegrasyon testine eklendi.

**C3 yayınların yeniden kullanımı**

- Her snapshot güncel yetkileri ve REST eşlemelerini doğrular. Yayın kesintisiz uygun kaldıysa ve kimliği değişmediyse mevcut worker onayı korunur. İlgisiz upstream değişikliği paketi tekrar okutmaz, pooled instance’ı düşürmez ve keşifte kesinti oluşturmaz.
- Yayın kimliği tenant, sanal sunucu, alias, tool, sahiplik dönemleri, kimlik doğrulama, maskeleme, izin sürümü, composite upstream sürümü, plugin ve ayar revizyonları ile doğrulanmış bağımlılıklara bağlıdır. Composite upstream sürümü ortak olduğu için tanımın düzenlenmesi aynı upstream’deki diğer tool’ları da yeniden hazırlatabilir.
- Hedef kotası gateway’de güncel plandan uygulanır. Worker onayı süreli kalır. Bir snapshot’ta erişimi kesilmiş yayın daha sonra geri geldiğinde eski onayı devralmaz. Böylece arka plan işlemi ara değişikliği kaçırsa bile eski pooled durumuna dönülmez.
- Paket okuması ve devam eden çağrıların gönderim kontrolleri güncel genel revizyona bağlıdır. Çağrı sırasında revizyon değişirse işlem yine kesilebilir. Yeni çağrılar yeni planı kullanır.
- Entegrasyon testi paket tablosu kilitliyken bağımsız upstream ekler ve sağlayıcı kotasını değiştirir. İki yayın aynı worker onayıyla çalışır. Ayar değişikliği eski onayları düşürür. Kapasite doluyken eklenen üçüncü yayın bekler.

**Worker kaybı ve geri dönüş (C3)**

- Yenileme başarısız olduğunda gateway yayını keşiften çeker, eski çağrı tanıtıcısını kapatır ve çalışan REST isteklerini iptal eder. Kesilen çağrı otomatik tekrarlanmaz. Sağlayıcı işlemi tamamlamış olabilir. Gateway bu belirsizliği 503 yanıtında ve audit kaydında belirtir.
- Bağlantı geri geldiğinde hâlâ istenen yayının aynı makbuzu doğrulanırsa paket okunmadan yeni yerel tanıtıcı oluşturulur. `vmcp_composite_leases_recovered_total` bu dönüşleri sayar. Worker makbuzu kaybettiyse hazırlık arka planda tekrarlanır. Tool çağrı yoluna SQL eklenmez.
- Ayrı worker süreciyle aktif ve kuyruktaki çağrılar, bağlantının kapanması, tek yönde sessiz veri kaybı ve trafiksiz yeniden başlatma sınanır. Süreler ve işletim ayrıntıları [worker kılavuzunda](docs/composite-worker.md).

**Devam planı** üstteki E0–E4 sırasıdır. Çok adımlı SQL bütçesi ve strict protokol kaydının mantıksal adımla birleştirilmesi de izlenecek.

**Yayın kararı** — Aynı müşteri özetini ayrı tool’larla alan agent’a göre görev başarısı, tur, token, HTTP sayısı ve toplam süreyi raporla. Güvenlik veya normal trafik bütçesi sağlanmazsa özelliği açma. [v3 planındaki](VMCP_V3_ARCHITECTURE.md) sürüm öncesi trafik ve dayanıklılık işleri ayrıca izlenir.
