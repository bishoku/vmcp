# vmcp-builder için geçici yayın istisnaları

29 Aralık 2026 tarihli yerel Trivy taramasında 23 HIGH ve 0 CRITICAL bulundu.
Tamamı Node 26.15.1 üzerindeki npm CLI 12.2.3 ile gelen
`/usr/local/lib/node_modules/npm/node_modules` altında. Uygulamanın
`web/package-lock.json` dosyasını değiştirmek bu bağımlılıkları güncellemez.

## Bağımlılık yolları

- `npm ci → @npmcli/arborist → pacote → tar@7.5.22` yolunda paket arşivleri
  açılır. 22 bulgu arasında kaynak tüketimi, arşiv metadata işleme ve sembolik
  bağlantı denetimi sorunları var. Bu yolun çalışması 22 açığın tamamının
  mevcut ayarlarla tetiklenebildiğini göstermez.
  [Örnek upstream duyurusu](https://github.com/isaacs/node-tar/security/advisories/GHSA-7c32-79xj-j3jp)
- `npm init → init-package-json@9.0.0 → promzard@4.0.0` yolunda
  [CVE-2026-127109](https://www.kb.cert.org/vuls/id/685399) var.
  Risk, şablonun context alan adlarının dışarıdan kontrol edilmesine bağlı.
  Mevcut init-package-json çağrısı sabit alan adları kullanıyor. Test ve
  build adımlarımız doğrudan npm init çağırmıyor. Trivy düzeltme sürümü
  bildirmediği için bulgu açık kalıyor.

## Ayrı paket denemeleri

Aynı Trivy veritabanı ve HIGH/CRITICAL filtresiyle iki geçici npm kilit dosyası
tarandı. Bu deneyler npm CLI uyumluluk testi değildir.

| tar sürümü | tar HIGH | promzard 4.0.0 HIGH |
| --- | ---: | ---: |
| 7.5.22 (mevcut imaj) | 22 | 1 |
| 7.5.24 | 21 | 1 |
| 8.2.3 | 0 | 1 |

7.5.24 yalnızca CVE-2026-140242 bulgusunu giderdi. npm, pacote, libnpmdiff
ve node-gyp tar 7.x istiyor. 8.x'i zorla yerleştirmek bu sürüm aralıklarını
ihlal eder. Ayrı bir global tar kurulumu npm'in kendi kopyasını değiştirmez.

## Yayın kuralları

[İstisna listesi](builder-exceptions.json) yalnızca `barishoku/vmcp-builder`
için 30 Aralık 2026 00.00 UTC dahil, 29 Ocak 2027 00.00 UTC hariç geçerli.
Bu süre 30 günü aşamaz. Süre bitince yayın otomatik olarak durur. Daha önce
yayımlanmış imajlar geri çekilmez. Açıklar giderilmedi. Bu imajı yalnızca
güvenilen kaynaklar, gözden geçirilmiş bağımlılıklar, izole agent'lar ve
kısa ömürlü, salt okunur paket erişimiyle kullanın.

- Trivy'nin HIGH ve CRITICAL raporu değişmeden saklanır. Her istisna için
  npm sürümü, CVE, HIGH seviyesi, paket adı, sürümü ve dosya yolu eşleşmelidir.
  Beklenmeyen bulgu, eksik envanter, hatalı rapor veya tarama hatası yayını
  engeller. Runtime ve ürün imajlarına bu liste uygulanmaz.
- GitHub Actions yerel imajı registry oturumundan önce tarar. Ardından
  etiketsiz adayı digest üzerinden tekrar tarar. Sürüm etiketi eklenmeden
  önce karar, rapor özeti, digest ve geçerlilik süresi tekrar doğrulanır.
  `linux-amd64.json` tam taramayı, `builder-decision.json` kabul edilen ve
  engellenen CVE'leri içerir. Raporları Actions artifact'larından alın.
- `./build.sh scan bases` kurumun kendi risk kararını verebilmesi için katı
  kalır. Bu istisnalar yalnızca maintainer yayın kontrolüne aittir.

## Yerel doğrulama ve süre sonu

Docker, Python 3 ve Trivy 0.76.1 bulunan makinede depo kökünden çalıştırın.

```bash
./maintainer/builders/build.sh builder
./maintainer/builders/check.sh builder
TRIVY_IMAGE_SRC=docker ./maintainer/builders/scan.sh builder \
  barishoku/vmcp-builder:local artifacts/builder-policy
python3 -m unittest discover -s maintainer/builders -p 'test_*.py'
```

Yeni [npm sürümü](https://registry.npmjs.org/npm/latest) çıktığında veya süre
dolmadan önce raporu yeniden inceleyin. Düzeltme varsa Dockerfile.builder
sürümünü güncelleyin ve çözülen CVE'leri listeden çıkarın. Kalan risklerin
yeniden kabulü açık bir inceleme gerektirir. Tüm bulgular giderildiğinde
geçici politikayı kaldırıp builder için standart katı taramayı kullanın.
Güncellemeden sonra `./build.sh`, `./build.sh scan` ve yayın kapalıyken
Maintainer images kontrolünü çalıştırın.
