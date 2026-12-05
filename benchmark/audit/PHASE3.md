# Faz 3 ölçümleri

[Son strict karşılaştırması ve sunucu içi ölçümler](PHASE3_COMPARISON.md) aşağıdaki ilk deneyleri tamamlıyor.

## İstek sırasında SQL

Varsayılan relax modunda audit yazıcısının tek bağlantısını test boyunca
meşgul tuttuk. REST ve MCP çağrıları tamamlandı. Bağlantıyı geri verdikten
sonra kuyruk kayıpsız boşaldı. Test hem başarılı hem hatalı REST yanıtlarını,
MCP çağrılarını ve içerik yakalamanın açık ve kapalı durumlarını kapsar.

| Isınmış çağrı | Relax, istek sırasında | Strict, doğrudan REST |
|---|---:|---:|
| Oturumlu, metadata | 1 | 3 |
| Oturumlu, içerik | 1 | 5 |
| Stateless, metadata | 0 | 2 |
| Stateless, içerik | 0 | 4 |

Oturum doğrulaması uzun çağrılarda yenilenebilir. Özel teslim ve onay
akışları ek SQL kullanabilir. Relax yazıcısı PostgreSQL'e arka planda yazar.
Kuyrukta beklemek kalıcılık garantisi vermez. Beklenmeyen kapanışta, kuyruk
dolduğunda veya yazım hatalarında yönetim kayıtları dahil kanıt kaybolabilir.

## Yerel yük

PostgreSQL 17.11, 2 CPU, 2 GiB, fsync açık, ortak bağlantı havuzu. Her profil
için dört saniyelik iki koşunun aritmetik ortalaması. SQL, arka plan yazımları
ve son kuyruğun boşaltılması dahil başarılı çağrı başına istemci ifadesidir.
Gecikme istemcinin yanıtı almasına kadardır. Strict yanıtta kalıcı kayıt bekler.

| Profil | Mod | Çağrı/s | p99 ms | SQL/çağrı |
|---|---|---:|---:|---:|
| session | strict | 753 | 2,52 | 3,000 |
| session | relax | 2609 | 1,48 | 1,010 |
| stateless | strict | 975 | 2,14 | 2,000 |
| stateless | relax | 7747 | 0,38 | 0,010 |
| fixed | strict | 1199 | 16,91 | 2,194 |
| fixed | relax | 1200 | 1,92 | 1,020 |

Fixed profilinde strict olay başına ortalama grup beklemesi 0,59 ms.
Relax koşularında trafik kesildikten sonra son kayıtların yazılması yaklaşık
bir saniye sürdü. Kısa yerel ölçümler kapasite taahhüdü oluşturmaz.

## Havuz ve yük altında davranış

Varsayılan ortak havuz korunuyor. VMCP_DB_AUDIT_CONNS ile mevcut bağlantı
bütçesinden bir veya iki bağlantıyı ayırmak mümkün. Testte genel havuzun
tamamı doluyken ayrı havuz kullanılabildi. Ayrım genel havuz kapasitesini
azaltır. Tek tenant için ayrı veritabanı kullanan mevcut modelde süreç içi
tenant zamanlayıcısı eklemedik. Ortak PostgreSQL sunucusundaki CPU ve disk
rekabeti ayrıca ölçülmeli.

Strict için kuyrukta bekleme, grup sayısı, reddedilen kabul, başarısız sonuç
ve havuz bekleme sayaçlarını izleyin. Kapasite reddinde yeni kabul hemen
başarısız olur. Sonuçlara ayrılan ortak alan ve süreli tekrar denemeleri
korunur. Havuz kilitlendiğinde erken başarı dönülmediğini, serbest bırakılınca
16 işlemin kabul ve sonuçlarının tamamlandığını entegrasyon testi doğrular.

## Büyük içerik ve ortak metadata

Maskeleme sonrası her gövdeyi bağımsız sıkıştırıyoruz. 4096 bayt altındaki
veya küçülmeyen veriler eski JSON biçiminde şifrelenir. Daha küçük çıkan
Zstandard çerçevesi olay kimliğine bağlı şifreli içeriğin içinde kalır.
Okuyucular doğrulamadan sonra en fazla 1 MiB açabilir. Anahtar rotasyonu
çerçeveyi korur. Okuyucuları ve exporter'ları yazıcılardan önce güncelleyin.

128 KiB tekrarlı yanıtta strict WAL çağrı başına yaklaşık 429 KB'den 8,5 KB'ye
indi. Önceki iki koşu üçer saniye, yeni koşu dört saniye sürdü. Aynı metnin
tekrarlanması sıkıştırmayı özellikle kolaylaştırır. Strict grup doluluğu da
değişti. Ortalama SQL 2,31'den 3,42'ye çıktı. Tekil çağrı bütçesi değişmedi.
Rastgele baytların base64 gösteriminde strict WAL yaklaşık 289 KB kaldı.

### Metadata önceliğinden önceki doygunluk sınırı

İlk denemede yalnızca olay sayısına göre grup oluşturmak büyük içeriklerde
32 MiB kuyruğun dolmasına katkıda bulundu. Relax yazıcısı artık yaklaşık
2 MiB, 200 olay veya bir saniyelik zamanlayıcıdan ilkine göre yazıyor.
Bu eşik kalıcılık garantisi sağlamaz. İlk sıkıştırma denemesinde 4270 kayıp
görüldü. Bayt eşiğiyle iki tekrarda 2858 ve 2950 kayıp kaldı. Son sürümde
Zstandard kullanıyoruz. Her koşuda trafik hızı değiştiği için bu sayılar
tek başına iyileşme oranı vermez.

- Küçük içerikle 1200 çağrı/s sabit yükte 20 saniyede 24000 çağrı tamamlandı.
  Kayıp yoktu. p99 1,85 ms, arka plan dahil ortalama SQL 1,020 oldu.
- Zor sıkıştırılan içerikle dört saniye boyunca 100 çağrı/s hızında her iki
  modda tüm kayıtlar doğrulandı. Relax ile 20 saniyelik tekrarda 2000 çağrı
  kayıpsız tamamlandı. p99 14,89 ms, arka plan dahil ortalama SQL 1,14 oldu.
- Aynı içerikle sekiz istemcinin beklemeden yeni istek gönderdiği relax
  testinde 2371 çağrı tamamlandı ve **2794 audit olayı düştü**. Kanıt
  kontrolü beklendiği gibi başarısız oldu. Bu koşuyu başarılı kapasite
  ölçümü olarak kullanmayın. Strict koşusu yaklaşık 259 çağrı/s taşıdı
  ve tüm kayıtları korudu. Relax yaklaşık 591 çağrı/s yanıt verdi.
- Kayıp kabul edilemiyorsa strict seçin. Relax kullanırken dropped sayacını,
  bekleyen baytları ve en eski kayıt yaşını izleyin. Sürekli aşırı yükte
  yalnızca belleği artırmak kaybı geciktirir. İçeriği sessizce atıp tam
  yakalama yapılmış gibi kayıt üretmiyoruz.

Aynı operasyonun birebir eşit aktör, sağlayıcı, kullanıcı, anahtar, IP ve
tenant alanlarını tekilleştirmenin brüt üst sınırı iki concurrent profilinde
olay başına 36,42 bayt çıktı. Ortak satır, indeks, okuma ve silme maliyeti
henüz düşülmedi. Bu nedenle yeni tablo eklemedik. Uzun gerçek OIDC değerleri
ile ölçüm tekrarlanmalı. Bağımsız ret ve geç gelen sonuçlar korunmalı.

## Gecikme deneyi ve tekrar

Son yazıcıyla üç saniyelik ek koşularda PostgreSQL istemcisinin her soket
yazımına 2 ms ekledik. Oturumlu metadata p99 strict için 13,98 ms, relax
için 4,62 ms oldu. İçerik açıkken sırasıyla 21,17 ve 4,72 ms ölçüldü.
Bu deney gerçek ağ koşullarını bütünüyle temsil etmez. Gecikme eklenmeyen
fixed tekrarında iki mod da 3600 çağrının kanıtlarını korudu. p99 sırasıyla
16,21 ve 2,01 ms oldu. İlk kısa karşılaştırma tablosu küçük içeriklerle,
son bayt eşiği ve codec seçimi öncesinde alınmıştı.

[Çalıştırma rehberi](README.md) ve [kolon ölçümleri](COLUMNS.md) aynı dizinde.
## Metadata önceliği sonrasında

Aynı kaynak sınırları ve 128 KiB rastgele içerikle sekiz istemciyi 20 saniye
çalıştırdık. Relax saniyede yaklaşık 570 çağrı tamamladı. p99 20,17 ms oldu.
11404 ölçülen çağrı ve sekiz ısınma çağrısının her birinde dört olay bekledik.
Kabul, sonuç, üst işlem ve erişim bağlamı denetimlerinde eksik kayıt çıkmadı.

| Profil | Süre | Metadata | Saklanan gövde | İşaretli atlama | Kaybolan olay |
|---|---:|---:|---:|---:|---:|
| Relax, large-random, tekrar 1 | 4 sn | 9196 | 6827 | 2369 | 0 |
| Relax, large-random, tekrar 2 | 4 sn | 8864 | 6826 | 2038 | 0 |
| Relax, large-random | 20 sn | 45648 | 32904 | 12744 | 0 |
| Relax, large-random-fixed, 100 çağrı/sn | 4 sn | 1632 | 1632 | 0 | 0 |
| Relax, fixed, 1200 çağrı/sn | 4 sn | 19456 | 19456 | 0 | 0 |
| Strict, large-random | 4 sn | 4056 | 4056 | 0 | 0 |

Sayılar ısınmayı içerir. Yirmi saniyelik koşuda tam içerik oranı yaklaşık
%72 oldu. Önceki dört saniyelik deneyle aynı sürede iki tekrar da metadata
kaybı olmadan tamamlandı. Kapalı çevrimde çağrı sayısı koşudan koşuya değişir.
Normal testler tüm gövdeleri bekler. Yalnızca bu doygunluk deneyinde
`VMCP_AUDIT_ALLOW_OMISSIONS=1` kullanıyoruz. Her işaretli olayda sıfır
saklanan bayt ve gövde satırının yokluğu kontrol edilir. Süreç sayacı ile
veritabanı sayısı eşleşmelidir. Eksik metadata her durumda testi düşürür.

İlk eşikler 16 MiB veya 1024 olaydır. Kuyruk her iki eşiğin altına indiğinde
4 KiB ve daha küçük şifreli gövdeler yeniden kabul edilebilir. Daha büyükleri
için 8 MiB ve 256 olaya kadar boşalma beklenir. İşlem bazında karar
verilmediğinden aynı çağrının isteği saklanırken yanıtı atlanabilir.
[İşletim ayrıntıları](../../docs/AUDIT_DURABILITY.md) sayaçları ve kalan
kayıp riskini açıklar.
