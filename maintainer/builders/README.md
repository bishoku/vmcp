# Temel imajları hazırlama

Docker Buildx, Python 3 ve Trivy 0.76.1 bulunan, internete bağlı bir
makinede depo kökünden çalıştırın.

```bash
./maintainer/builders/build.sh
for name in builder runtime-core runtime-web; do
  ./maintainer/builders/check.sh "$name" || exit 1
  TRIVY_IMAGE_SRC=docker ./maintainer/builders/scan.sh "$name" \
    "barishoku/vmcp-${name}:local" "artifacts/base-check/$name" || exit 1
done
```

Build betiği boş context ile üç Linux amd64 imajını yerel Docker'a yükler.
Tek imaj için örneğin `./maintainer/builders/build.sh runtime-core` çalıştırın.
Bu komutlar Docker Hub'a imaj göndermez. Tarama, builder için
[geçici güvenlik istisnalarını](BUILDER_SECURITY.md) uygular.

- `barishoku/vmcp-builder:local` Alpine, Go, Node.js, npm, Bash, Python, Git,
  GCC ve musl geliştirme dosyalarını içerir.
- `barishoku/vmcp-runtime-core:local` dokuz Go servisi için Distroless tabanını
  ek dosya katmanı olmadan sağlar. On-prem build için GCR mirror gerekmez.
  Kontrol betiği upstream digest'in `core/Dockerfile` ile aynı olmasını bekler.
- `barishoku/vmcp-runtime-web:local` güncellenmiş Alpine paketlerini ve non-root
  Nginx ayarlarını içerir. Ürün build'i şablonu ve derlenmiş uygulamayı ekler.
  Nginx ve paket güncellemelerini `web/Dockerfile` ile birlikte gözden geçirin.

## Docker Hub yayın hazırlığı

[Maintainer images](../../.github/workflows/maintainer-images.yml) üç imajı
birlikte sürümler. İlk Git etiketi `base-v0.0.1` olacak. Bu etiket
`barishoku/vmcp-builder:v0.0.1`, `barishoku/vmcp-runtime-core:v0.0.1` ve
`barishoku/vmcp-runtime-web:v0.0.1` sürümlerini hedefler. Yalnızca bir imaj
değişse bile üçü için yeni bir ortak sürüm seçin. Ürünlerin `v*` yayın
akışı ayrı kalır. Bu iş akışı Git etiketi veya `latest` oluşturmaz.

Builder için yalnızca npm 12.2.3 ile gelen 23 HIGH bulgusuna 29 Ocak 2027
00.00 UTC'ye kadar geçici izin verilir. Docker Hub açıklamasında imajın
yalnızca güvenilen build ve test işleri için olduğunu belirtin. Bilinen
bulguları, kapsamı ve bitiş tarihini aşağıdaki belgeye bağlantıyla paylaşın.
[Bağımlılık incelemesi ve yeniden değerlendirme adımları](BUILDER_SECURITY.md)

1. Docker Hub'da `barishoku` hesabının [varsayılan depo görünürlüğünü](https://docs.docker.com/docker-hub/settings/)
   kontrol edin. İlk push sırasında Docker Hub eksik depoları bu ayarla
   oluşturabilir. Hedef üç deponun herkese açık olmasıdır. Hesabın varsayılanı
   farklıysa depoları önceden herkese açık oluşturabilirsiniz. Token'ın yeni
   depolara yazabilmesi gerekir.
2. GitHub'da `base-v*` Git etiketlerinin oluşturulmasını yetkili yayıncılara
   sınırlayın, güncelleme ve silmeyi engelleyin. `maintainer-images` ortamında
   yalnızca `base-v*` **etiketlerine** izin verin ve onay kuralını tanımlayın.
   Mevcut repository secret'ı `DOCKERHUB_TOKEN` üç depoda okuma ve yazma
   yetkisine sahip olmalı. Silme gerekmez. Ortam onayı bu workflow'un iki
   yayın işini kapsar. Repository secret'ının diğer workflow'lardaki kullanımını
   sınırlamaz.
3. Workflow varsayılan dala girdikten sonra Actions üzerinden elle çalıştırın.
   Manuel çalıştırma üç imajı yerel olarak üretir, test eder ve tarar.
   Registry'ye yazmaz. Her CRITICAL ve istisna dışı her HIGH yayını engeller.
4. Yayın onayından sonra başarılı `main` CI çalışması bulunan birleşmiş commit
   için yeni bir `base-vMAJOR.MINOR.PATCH` etiketi gönderin. Bu işlem yayını
   başlatır. Var olan Git etiketini taşımayın.

`candidates` işi üç sürüm etiketinin de boş olduğunu kontrol eder. SBOM ve
provenance içeren adayları etiketsiz gönderir, digest üzerinden test eder,
tarar ve Cosign ile imzalar. İlk aday gönderiminden sonra, `promote` işine
onay vermeden önce üç deponun da herkese açık olduğunu doğrulayın.
[Etiket korumasını](https://docs.docker.com/docker-hub/repos/manage/hub-images/immutable-tags/)
sürüm etiketleri için etkinleştirin (örneğin `^v[0-9]+\.[0-9]+\.[0-9]+$`).
Adaylar bu aşamada digest üzerinden erişilebilir.

`promote` işi tüm adayların sürümünü, commit'ini,
imzasını ve etiket çakışmalarını denetler. Builder kararını tekrar doğrular.
Ardından her imaja ortak etiketi ekler ve digest'i kontrol eder.

Üç depo aynı anda güncellenmez. `promote` yarıda kalırsa aynı çalıştırmada
yalnızca başarısız işi yeniden deneyin. `base-candidates` artifact'ındaki
aynı digest'ler kullanılır. Eşleşen etiketler korunur, çakışma yayını durdurur.
Artifact kaybolduysa veya istisna süresi dolduysa durumu inceleyin. Üç imajın
da doğrulaması bitmeden sürümü kullanmayın.

İlk yayın sonrasında `base-candidates` arşivini açtığınız dizinde, depo
kökündeki imza doğrulama betiğinin yolunu kullanarak her adayı doğrulayın.

```bash
repo=/path/to/vmcp
for base in builder runtime-core runtime-web; do
  image=$(jq -er '.image + "@" + .digest' "$base/candidate.json") || exit 1
  "$repo/scripts/verify-image-signature.sh" "$image" \
    'https://github.com/bishoku/vmcp/.github/workflows/maintainer-images.yml@refs/tags/base-v0.0.1' || exit 1
done
```

Doğrulanmış değeri ilgili `BUILDER_IMAGE`, `CORE_RUNTIME_IMAGE` veya
`WEB_RUNTIME_IMAGE` değişkenine atayın. Kurumsal mirror öneki ayrıca
`HUB_PREFIX` ile eklenir. Mirror aynı digest'i sunmalıdır.
Temel imaj güncellendiğinde ürünleri yeniden üretip tarayın.
