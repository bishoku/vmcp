# Composite REST ile ilk manuel test

Bu ortam boş bir v3 veritabanıyla başlar. Upstream, plugin, anahtar veya virtual
server oluşturmaz. Bütün portlar yalnızca yerel makineye açıktır. Örnek servisler
sentetik veri kullanır ve kimlik doğrulaması istemez.

## 1. Konsola gir

Ortam zaten çalışıyorsa [web konsolunu](http://127.0.0.1:15173) aç.
**Admin token** alanına aşağıdaki komutun çıktısını yapıştır. Bu token yalnızca
yönetim içindir. MCP Inspector'a verme ve upstream header'larına ekleme.

```sh
cd $HOME/devel/vmcp/deploy/manual
sed -n 's/^LAB_ADMIN_TOKEN=//p' .env
```

[Control-plane](http://127.0.0.1:18081/readyz) ve
[data-plane](http://127.0.0.1:18080/readyz) ayrı süreçlerdir.
İlk açılışta `composite.configured=true` ve `readyPublications=0` beklenir.
Tek gateway, 512 MiB WASM bütçesi, havuz başına bir sıcak instance,
5 saniyelik yetki güncelliği ve relax audit kullanılır.

## 2. Upstream'leri kendin oluştur

Konsolda **Upstreams** bölümünü aç. İlk denemede tüm tanımları takım
seçmeden tenant kapsamında tut. URL alanlarına Docker içindeki adresleri yaz.
Tarayıcı bağlantıları yalnızca Mac üzerinden doğrudan deneme içindir.

| Önerilen ad | Tür | Konsola yazılacak URL | Mac üzerinden deneme |
|---|---|---|---|
| demo-mcp | MCP, Streamable HTTP | `http://fixture-mcp:9100/mcp` | [MCP POST adresi](http://127.0.0.1:19100/mcp) |
| customers | REST | `http://customers:8000` | [Müşteri A](http://127.0.0.1:19101/customer?id=A) |
| billing | REST | `http://billing:8000` | [D hesabının borcu](http://127.0.0.1:19102/payments?account=D) |

MCP keşfinde `echo`, `add`, `fail` ve `whoami` görünür. İlk denemede
`echo` ve `add` yeterli. `whoami` aldığı Authorization başlığını geri döndürür.
Bu fixture'a gerçek kimlik bilgisi gönderme.

Her REST upstream için aşağıdaki adımları uygula.

1. **Import OpenAPI / Swagger** ile ilgili yerel dosyayı seç.
   [customers.json](customers.json) ve [billing.json](billing.json) bu README ile
   aynı dizinde. İçeriği [customers](http://127.0.0.1:19101/openapi.json)
   veya [billing](http://127.0.0.1:19102/openapi.json) servisinden de kopyalayabilirsin.
2. İki operasyonu da seç. İsimleri ve query parametrelerini koru. Her operasyonu
   etkinleştir ve **Read-only operation** kutusunu işaretle. İçe aktarma GET
   işlemlerinde bile bu kararı otomatik vermiyor. Yanıtı yeniden şekillendirme.
3. **Invocation security** altında ikinci bir işaretleme gerekmez. Tool kuralı
   upstream kuralından önce gelir. İkisi de boşsa REST seçimi geçerlidir.
   Etkin kural **Not read-only** ise veya kimlik, ek doğrulama ya da onay
   gerekiyorsa operasyon listelenmez.
4. Kaydet ve upstream'in etkin olduğunu doğrula. Composite eşlemesine geçmeden
   önce bu işlemleri tamamla. Sağlayıcı revizyonu sonradan değişirse eşlemeleri
   tekrar inceleyip kaydetmen gerekebilir.

İstersen önce `demo` adında bir virtual server oluşturup yalnızca `echo`,
`add` ve REST operasyonlarını yayınla. Aşağıdaki Inspector adımıyla bunları
bağımsız deneyebilirsin. Composite kullanmak için alt operasyonları ayrıca
virtual server'da yayınlamak zorunlu değil.

## 3. Kendi Go plugin projenle başla

Go 1.27.4 veya üzeri, TinyGo 0.45.0 ve Binaryen 134.a kullan.
`tinygo` ve `wasm-opt` komutlarını PATH üzerinden erişilebilir hale getir.
Yerel laboratuvar araçlarını kurduysan aşağıdaki PATH bunları da içerir.
Örnek SDK v1.0.0 kullanır. Sıfırdan başlamak için `vmcp-tools composite-rest initialize` ve `vmcp-tools composite-rest tool add` kullanabilirsin.

```sh
export VMCP_LAB=$HOME/devel/vmcp/deploy/manual
export GOBIN="$(go env GOBIN)"
export GOBIN="${GOBIN:-$(go env GOPATH)/bin}"
export PATH="$GOBIN:$VMCP_LAB/.local/tools:$VMCP_LAB/.local/tools/tinygo/bin:$PATH"
tinygo version
wasm-opt --version
go install github.com/bishoku/vmcp-tools/cli/cmd/vmcp-tools@v1.1.0
vmcp-tools version

cd "$HOME/devel"
cp -R "$VMCP_LAB/../../tests/composite/customer" customer-demo
cd customer-demo
go mod tidy
```

Bu örnek, bu iki servise uygun **iki tool içeren tek WASM** üretir. İlk denemede
olduğu gibi kullanabilir veya aşağıdaki dosyaları değiştirebilirsin.

| Dosya | Ne yapacaksın |
|---|---|
| `plugin.json` | Paket adı ve sürümü, tool isimleri, bağımlılıklar, giriş ve çıkış şemaları. Her tool kendi bağımlılıklarını bildirir. |
| `main.go` | İş mantığı. `c.Call` ile önce hesabı bul. `c.Parallel` ile sipariş ve borcu birlikte al. Borç pozitifse risk iste. URL veya credential kodlama. |
| `entry_wasip1.go` | Her tool için `vmcp_tool_<isim>` export'u ve `sdk.Run` çağrısı gerekir. `vmcp_reset` içinde `sdk.Reset()` çağrısını koru. |
| `main_test.go` | Native Go testleri. |
| `mock.json` | Derlenmiş modülü gerçek servise gitmeden deneyecek fixture'lar. Her senaryonun yanıtı bağımsızdır. Canlı testteki müşteri kimlikleriyle aynı olmak zorunda değildir. |

Örneğin kendi üçüncü tool'unu eklemek istersen `balance` adıyla
`customer` ve `payments` bağımlılıklarını bildir. `customer` yanıtındaki
`account` değerini `payments` girdisine geçir. Handler'ın döndürdüğü değeri
gateway `result` içine koyar. Çıkış şemasında bu sarmalayıcıyı tanımla,
mock dosyasındaki `want` alanına doğrudan handler sonucunu yaz.

Çağrı verisini global değişkende saklama. Aynı instance farklı kullanıcılara
sırayla hizmet verebilir. SDK reset işlemi tüm WASM belleğini temizleme garantisi
vermez. Yalnızca incelediğin kodu yükle.

## 4. Derle ve yükle

Proje dizininde komutları sırayla çalıştır. Her adımın başarılı olduğunu kontrol et.
Başarısız bir derlemeden sonra önceki artifact diskte kalabilir.

```sh
vmcp-tools composite-rest test
vmcp-tools composite-rest check
vmcp-tools composite-rest mock
vmcp-tools composite-rest build
vmcp-tools composite-rest validate plugin.vmcp
vmcp-tools composite-rest mock --package plugin.vmcp
```

Varsayılan derleyici TinyGo. Son komut yükleyeceğin dosyayı doğrudan sınar.
`--pooled` parametresi yok. Yeni içerik yüklerken paket sürümünü artır.

1. **Upstreams → Manage plugins → Upload plugin** ekranını aç.
2. Kaynak kodunun HTTPS repo adresini gir. Değiştirilmemiş SDK şablonunun
   kaynağı `https://github.com/bishoku/vmcp`. Kendi kodunda kendi repo
   adresini kullan. Bu bilgi izlenebilirlik için kaydedilir.
3. `customer-demo/plugin.vmcp` dosyasını seç. Ham `.wasm` yükleme.
4. İlk denemede varsayılanları koru. `overview` en fazla dört REST çağrısı
   yapar ve iki çağrıyı paralel çalıştırır. Bellek tavanı 64 MiB, sıcak
   instance hedefi gateway'den devralındığında bu ortamda 1'dir.
5. **Upload package** ile yükle. Sürüm detayında tool ve bağımlılıkları kontrol et.
   Daha sonra **View version → Edit settings** üzerinden erişimi ve limitleri
   değiştirebilirsin. Paket yüklemek tek başına tool yayınlamaz.

## 5. Composite upstream ve virtual server

**Upstreams → Add composite REST** ile örneğin `summary` oluştur.
Yüklediğin sürümü ve iki tool'u seç. Aynı isimli bağımlılığı her tool için eşle.

| Tool | Bağımlılık | REST upstream | Operasyon | Gelen değer |
|---|---|---|---|---|
| account | customer | customers | customer | `{"account":"B"}` |
| overview | customer | customers | customer | `{"account":"D"}` |
| overview | orders | customers | orders | JSON sayı |
| overview | payments | billing | payments | JSON sayı |
| overview | risk | billing | risk | JSON metin |

**Save** ile kaydet. Yeni upstream devre dışı başlar. Detay ekranında
**Edit upstream → Enabled → Save** ile etkinleştir ve onayla. Virtual server'a `account` ve
`overview` ekle. İsim çakışırsa alias kullan. Virtual server'ı kaydet ve
etkinleştir. Kimlik doğrulaması açıksa bu sunucuya yetkili bir agent key oluştur.
İlk hazırlık sırasında tool kısa süre görünmeyebilir. [Gateway durumunda](http://127.0.0.1:18080/readyz)
`composite.readyPublications` ve `pendingReasons` alanlarını kontrol et.

## 6. MCP Inspector ile dene

Inspector'ı Mac üzerinde aç. **Streamable HTTP** ve Inspector proxy bağlantısını
seç. Örnek virtual server adresi `http://127.0.0.1:18080/mcp/v1/virtual/demo`.
Kendi slug veya endpoint adresini konsoldan kopyalayabilirsin. Kimlik doğrulaması
açıksa `Authorization: Bearer <agent-key>` kullan. Inspector'ın kendi proxy
oturum belirteci ayrı bir bilgidir. Bağlan ve **List Tools** çalıştır.

| Tool | Girdi | Beklenen sonuç |
|---|---|---|
| echo | `{"message":"merhaba"}` | merhaba |
| add | `{"a":2,"b":3}` | 5 |
| account | `{"id":"A"}` | `{"account":"B"}` |
| overview | `{"id":"A"}` | `{"orders":2,"overdue":0}`, risk çağrısı yok |
| overview | `{"id":"C"}` | `{"orders":3,"overdue":7,"risk":"high"}` |
| overview | `{"id":"X"}` | Müşteri bulunamaz. Sonraki adımlar çalışmaz. |

Composite sonuçları tabloda `result` içindeki değerlerle gösterildi.
A, C, A sırasıyla çağırarak risk alanının bir sonraki sonuca taşınmadığını
kontrol edebilirsin. Başka terminalde REST çağrılarını izle.

```sh
cd $HOME/devel/vmcp/deploy/manual
docker compose logs -f customers billing
```

**Audit Log → Virtual MCP calls → Details** ekranında zaman çizelgesini aç.
Relax modda `overview` için A girdisi üç bağımlılık çalıştırır ve toplam dört
işlem, sekiz audit olayı üretir. Mor çubuk kabul ile sonuç arasını, yeşil
çubuk HTTP süresini gösterir. Bir satır seçerek ayrıntıları ve yetkin varsa
kaydedilmiş gövdeleri inceleyebilirsin. Eski kayıtlar ve protokol yakalayan
strict çağrılar ayrı HTTP satırları gösterir.

[Gateway metriklerinde](http://127.0.0.1:18080/metrics) ilk çağrıdan sonra
`vmcp_wasm_invoke_seconds` ve `vmcp_wasm_rest_wait_seconds` histogramlarını,
yayın hazırlanırken `vmcp_wasm_prepare_seconds` histogramını incele.
[Ölçüm kapsamı](../../docs/OBSERVABILITY.md#embedded-wasm-pools).

## Ortamı yönet

Bu dizinde `python3 check.py` servisleri ve OpenAPI önizlemesini kontrol eder.
vMCP tanımı oluşturmaz. `docker compose ps` durumları gösterir.
`docker compose stop` ile durdur, `docker compose up -d --wait` ile yeniden başlat.
PostgreSQL verisi Docker volume içinde kalır. `.env` anahtarlarını koru.
`down -v` veritabanını siler.

Yeni bir checkout'ta Docker Compose, Go, Node ve OpenSSL gerekir. Repo kökünde
`npm ci --prefix web` çalıştır. Ardından `deploy/manual/start.sh` uygulamaları
derler, ilk kurulumda yerel sırları üretir ve ortamı başlatır. Kod değiştiğinde
aynı betik servisleri yeniden oluşturur. Plugin projesi ve CLI kurulumu ayrıdır.

## Yönetilen sertifikaları deneme

Settings → Certificates sayfasında tek sertifika veya Chrome’dan zincir olarak dışa aktarılan PEM dosyasını yükleyin. Zincirde kaydetmek istediğiniz sertifikaları seçip adlandırın. Her seçim ayrı kayıt olur. Details düğmesi sertifika bilgilerini modalda açar. İzin verilen HTTPS hedeflerinin sunduğu sertifikaları da inceleyebilirsiniz. Manuel ortamda özellik açıktır. Veritabanı mevcut `pgdata` volume’unda kalır. Kaydedilmiş güven değişikliğini uygulamak için bu dizinde `./start.sh` çalıştırın. Script migration ve hazırlık adımlarından sonra servisleri yeniden oluşturur. Uygulama verilerini korumak için volume silme işlemi gerekmez.

## Değişiklik yönetimini deneme

`deploy/manual` dizininde `VMCP_CHANGE_MANAGEMENT_ENABLED=true ./start.sh` çalıştır.
İlk oturumda admin token ile bir upstream değişikliği oluştur. Gerekçe, tarih
ve saat gir. İkinci oturumda yalnızca `change_requests.manage` yetkisine sahip
bir restricted token ile [Change Requests](http://127.0.0.1:15173/change-requests)
sayfasını aç. Talebi onayla ve planlanan saate kadar canlı kaydın değişmediğini
kontrol et. Tarih geçtiyse hemen uygulama uyarısını doğrula.

`./start.sh` varsayılan olarak doğrudan kaydı açar. Bekleyen talepler kaynaklarını
kilitlemeye devam eder ve onaylı talepler planlandığı saatte uygulanır.
