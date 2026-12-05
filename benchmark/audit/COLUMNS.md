# Faz 3 öncesi audit_events kolon incelemesi

**Karar.** 44 kolonun 29'u text. Her olay bütün alanları doldurmuyor. Bugün
silinmesini önerdiğim bir kanıt alanı yok. İlk adımda tek başına zaman indeksini
kaldırmak ve sabit uzunluklu alanları öne almak daha düşük riskli. Bu karar
ileride bazı değerlerin aynı operasyon içinde ortak saklanmasına engel değil.

## Alanların kullanım gerekçesi

| Kolonlar | Kullanım ve karar |
|---|---|
| id, ts | Sayfalama ve sıralama için id, zaman filtresi ve saklama için ts. Commit sırasını ikisi de garanti etmez. |
| event_id, operation_id, request_id, parent_operation_id | Tekrar ve teslim kimliği, kabul/sonuç eşlemesi, istek korelasyonu ve alt çağrı ağacı. Basit çağrıda eşit olabilen kimlikler iç içe işlemlerde ayrılır. |
| trace_id, schema_version | Dış iz korelasyonu ve olay biçiminin sürümü. Şema migration sürümü ayrı tutulur. |
| stage, status, duration_ms, reason | Aşama ile başarı/hata farklı bilgiler. Süre ve güvenli hata açıklaması tanı için gerekli. |
| tenant_id, access_class, access_origin | Tenant izolasyonu, geçmiş erişim kararı ve kanıtın kaynağı. Kaynak okuma yetkisi vermez. Sahiplik epoch kayıtları ayrı. |
| config_revision, policy_revision, audit_mode | Konfigürasyon, yakalama politikası ve kayıt garantisi bağımsız değişebilir. |
| actor_type, actor_id, issuer, subject, agent_key, client_ip | Kimlik türü, kalıcı kimlik, sağlayıcı, kullanıcı, okunabilir anahtar adı ve bağlantı adresi. Anahtar adı yeniden kullanılabilir. Kullanıcı ile kimlik bilgisi sahibi farklı olabilir. Erişim ve saklama politikası önemli. |
| virtual_server, upstream, tool | Yayın noktası, gerçek sağlayıcı ve araç adı. Yeniden adlandırma ve silmeden sonra geçmiş anlamı korunur. |
| method, action, target | Protokol metodu, mantıksal işlem ve yönetim hedefi. REST yönetiminde HTTP metodu birçok eylemi kapsar. Omni aynı MCP metodunu farklı eylemlerle kaydeder. |
| scope, boundary, direction | Yakalama politikası kapsamı, gerçekleşen işlem sınırı ve veri yönü. Örneğin omni_diagnostics ile omni_discovery ayrışır. |
| redactions, payload_redactions | Araç trafiğine uygulanan maskeleme ve audit kopyasına uygulanan maskeleme ayrı sayaçlar. |
| payload_state, payload_original_bytes, payload_stored_bytes | İçerik bağımsız silindikten sonra da neyin yakalandığını ve boyutunu açıklar. Şifreli gövde audit_payloads içinde kalır. |
| conversation_id, root_conversation_id, turn_id, conversation_group_id, correlation_status | Arama, üst konuşma, tur, gruplama ve korelasyon sonucu. Sık boş kalırlar. Dolu üç arama/grup anahtarında kısmi indeks var. |
| replay_digest | Hazırlanmış kanıtın tekrar kontrolü. İçerik silindikten sonra da gerekli. Dahili kalmalı. |

Kaynaklar [yazıcı](../../core/internal/audit/journal.go),
[arama ve gruplama](../../core/internal/store/audit.go),
[okuma yetkisi](../../core/internal/store/audit_policy.go),
[export](../../core/internal/audit/export.go) ve
[saklama](../../core/internal/audit/audit.go).

## PostgreSQL maliyeti

PostgreSQL 17 kısa text değerlerini gerçek bayt uzunluğuna göre saklar.
126 bayta kadar veri için kısa biçimde bir bayt başlık yeterlidir. Boş metin de
yer tutar. NULL değer alan verisi taşımaz, satırda NULL varsa bitmap gerekir.
UTF-8 karakter sayısı bayt sayısından farklı olabilir. varchar(n) uzunluk
sınırı sağlar, aynı içerik için genel bir alan veya hız kazancı sağlamaz.

Satır başlığı, hizalama boşlukları, sayfa işaretçileri ve boş sayfa alanı da
maliyete dahildir. Geniş satır sayfaya daha az kayıt sığdırır. Değişken alanlar
arasındaki sabit alanlar hizalama boşluğu yaratabilir. Satır yeterince büyürse
TOAST sıkıştırma veya ayrı depolama kullanabilir. Ek okuma ve CPU maliyeti
sorgunun seçtiği alanlara bağlıdır. İndekslerde uzun anahtarların kendi boyut
sınırları vardır. JSONB'ye topluca taşımak tip, filtre ve bütünlük denetimlerini
zorlaştırır. Anahtar isimleri de alan tüketir.

[Karakter tipleri](https://www.postgresql.org/docs/17/datatype-character.html),
[sayfa düzeni](https://www.postgresql.org/docs/17/storage-page-layout.html),
[TOAST](https://www.postgresql.org/docs/17/storage-toast.html) ve
[B-tree tarama yönü](https://www.postgresql.org/docs/17/indexes-ordering.html).

## Ölçüm

İzole PostgreSQL 17 üzerinde core dizininde çalıştırılır. Test veritabanı
oluşturma yetkisi olan VMCP_TEST_DATABASE_URL gerekir.

```sh
VMCP_AUDIT_LAYOUT=1 VMCP_AUDIT_BENCH_SECONDS=5 go test -tags auditbench -count=3 -v -run '^TestAuditBaseline$/^(concurrent|fixed|large)$' ./internal/e2e
```

Ölçüm sonrasında aynı olaylar farklı düzenlerde normal PostgreSQL tablolarına
kopyalanır. Deney transaction sonunda geri alınır. Satır boyutu pg_column_size,
heap ve indeks alanı ayrılmış sayfalardan, WAL ise küme LSN farkından hesaplanır.
WAL yalnızca kopyalama aralığına aittir. Trigger, yan tablolar, şifreleme ve
uygulama commit maliyeti bu karşılaştırmaya dahil değildir. Kodlama deneyi on
etiketi sabit smallint ile temsil eder. Sadece potansiyel satır boyutunu gösterir.

PostgreSQL 17.11 üzerinde üç koşunun medyanı, olay başına bayt. original_ts
Faz 2 düzenini ve 13 indeksi kullanır. original yalnız ayrı ts indeksini çıkarır.
packed ayrıca sabit alanları öne alır. Kopyalarda benzersiz indeksler korunur.

| Profil | Düzen | Satır | Heap | İndeks | WAL |
|---|---|---:|---:|---:|---:|
| concurrent | original_ts | 383.0 | 398.6 | 358.9 | 1166.6 |
| concurrent | original | 383.0 | 398.6 | 319.1 | 1085.4 |
| concurrent | packed | 365.8 | 390.2 | 319.1 | 1069.3 |
| concurrent | codes_size_only | 328.0 | 341.4 | — | — |
| large | original_ts | 383.0 | 399.3 | 410.4 | 1194.3 |
| large | original | 383.0 | 399.3 | 365.0 | 1114.0 |
| large | packed | 367.0 | 391.0 | 365.0 | 1099.9 |
| large | codes_size_only | 328.0 | 341.3 | — | — |
| fixed | original_ts | 383.0 | 391.8 | 359.4 | 1200.0 |
| fixed | original | 383.0 | 391.8 | 318.5 | 1119.2 |
| fixed | packed | 367.8 | 390.4 | 318.5 | 1105.1 |
| fixed | codes_size_only | 328.0 | 341.4 | — | — |

Metadata profilinde heap ve indeks toplamı 757,5 bayttan 709,3 bayta düştü.
Satır ölçüsündeki kazanç sayfa doluluğuna bire bir yansımadı. Sadece ts indeksi
çıkarıldığında bile yaklaşık 40 bayt/olay tasarruf var. PostgreSQL son 50 olayı
zaman sırasıyla almak için (ts,id) indeksini geriye taradı. Retention aynı
indeksi ileri yönde kullanabiliyor. Üretimde sıklık ve planlar değişebilir.

Kısa etiketlerin kodlanması ayrı bir aday. Deneyde on alanı smallint yapmak
satırı 328 bayta indirdi. Gerçek uygulamada yeni değerlerin yönetimi, filtreler,
dışa aktarma ve tip dönüşümleri de maliyet getirir. Önce stage, status ve
direction gibi sınırlı kümeleri değerlendirmek gerekir. Değişken etiketlere
sözlük sorgusu eklemiyoruz.

Örnekte beş konuşma alanı boşken toplam beş bayt değer taşıdı. Sırf bu durum
için ek tablo ve yazım gereksiz. Uzun konuşma kimlikleri ve gerçek OIDC
değerleriyle ayrıca ölçülmeli. actor_id örnekte 37 bayt tuttu. Bazı aktörler
UUID biçiminde olsa da tüm aktörleri UUID'ye zorlamak geçersiz olur.

Sonraki aday aynı operasyonun değişmeyen kimlik alanlarını paylaşmaktır.
Bağımsız retler, mutation olayları, farklı sağlayıcılar, geç sonuçlar, saklama
ve geçmiş yetki kontrolleri korunmalı. Faz 2 büyük içerik profilinde çağrı
başına yaklaşık 430 KB WAL üretildi. Metadata düzeni bu maliyetin küçük bir
kısmını etkiler. Büyük içerik için şifreleme öncesi boyut ve tekrarlar ayrıca
incelenmeli. Export alanları da fiziksel kolonlardan bağımsız seçilmeli.

## Faz 3 ilk uygulama ve uçtan uca sonuç

İlk v3 kurulum SQL'inde kolonları yeniden sıraladık ve ayrı ts indeksini
kaldırdık. Export için açık alan listesi kullanıyoruz. Yeni gönderimlere
replay_digest girmiyor. Önceden dondurulmuş içeriklerin baytları değişmiyor.

[Faz 2 yöntemiyle](JOURNAL.md) da2e56c ve yeni strict yazıcıyı aynı yerel
PostgreSQL 17.11 üzerinde dönüşümlü çalıştırdık. Her profil için üç adet
üç saniyelik koşunun medyanları aşağıda. Solda eski, sağda yeni değer var.
SQL, WAL ve tüm ölçülen tablo ve indekslerin alan artışı başarılı çağrı
başınadır. Aynı SQL birden çok çağrının olaylarını taşıyabilir.

| Profil | Çağrı/s | p95 ms | p99 ms | SQL | WAL bayt | Alan bayt |
|---|---:|---:|---:|---:|---:|---:|
| concurrent | 5293 → 5307 | 15,4 → 16,0 | 17,3 → 19,3 | 1,063 → 1,063 | 3160 → 2963 | 1960 → 1853 |
| concurrent-capture | 2190 → 2139 | 34,4 → 35,3 | 37,9 → 40,9 | 1,126 → 1,126 | 8524 → 8152 | 5352 → 5139 |
| large | 202 → 202 | 49,3 → 49,9 | 58,7 → 55,5 | 2,339 → 2,350 | 429581 → 429191 | 415266 → 415048 |
| fixed | 1199 → 1198 | 11,4 → 9,3 | 19,0 → 17,0 | 2,183 → 2,200 | 8655 → 8289 | 5243 → 5054 |

Metadata yükünde çağrı başına WAL yaklaşık %6,2 ve alan %5,5 azaldı.
Büyük içerikte WAL farkı %0,1'in altında. İki eşzamanlı profilde p99 arttı,
içerik açıkken işlem hızı yaklaşık %2,3 düştü. Kısa koşular kalıcı bir
gecikme etkisini ayırt etmeye yetmiyor. Havuz ve kuyruk beklemesini daha
uzun testlerde ayrı ölçmek gerekiyor. Strict yola yeni sorgu eklenmedi.
Grup doluluğu değiştiğinde çağrı başına ortalama SQL değişebilir.

Relax yazıcının ayrı entegrasyon testi 200 olaylık başarılı grubu ve aynı
grubun tekrarını birer Exec ile doğruluyor. Önceki yol grup başına 203
istemci ifadesi kullanıyordu. Hatalı grupta tekil denemeler ek SQL üretir.
Yukarıdaki strict ölçümler bu kazanımı içermez.

Ek olarak sürüm başına tek 20 saniyelik fixed koşusunda iki taraf da yaklaşık
1200 çağrı/s taşıdı. p95 9,50 → 8,52 ms, p99 16,83 → 16,86 ms oldu.
Çağrı başına SQL 2,121 → 2,198, WAL 8721 → 8354 bayt ve alan
5285 → 5129 bayt ölçüldü. Tüm karşılaştırma koşularında hata ve düşen
çağrı sayısı sıfırdı. Beklenen audit kayıtları doğrulandı.
