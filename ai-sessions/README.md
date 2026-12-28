# AI oturumları

Bu klasörde projeyi geliştirdiğim Claude Code oturumlarının kayıtları var: 12 ana oturum ve 15 alt agent kaydı.

Teslimden önceki son belge düzeltmelerini (28 Aralık) ayrı bir Claude Code oturumunda yaptırdım. Onun kaydı da burada: `06763997-4d6a-4da0-be11-64dbfc1878e4.jsonl`.

## Burada olmayan oturumlar

**Danışman oturumu (24–28 Aralık).** Projeyle paralel olarak ayrı bir Claude oturumu kullandım. İlk prompt'u ve buradaki mesajlarımın büyük kısmını orada taslak olarak hazırlattım, kararları ve kodu da orada tartışıp incelettim. Kayıtlardaki `<pasted_content>` bölümlerinin neredeyse hepsi oradan geliyor. Oturumu kişisel ve özensiz bir dille yazdığım için paylaşamıyorum.

Önerileri AI'dan aldım, ama son kararları kendim verdim. Projedeki kararların ve kodun sorumluluğu bana ait. Mülakatta hem kararları hem de bu oturumu nasıl kullandığımı anlatabilirim.

**Teslim incelemesi (28 Aralık).** Repoyu teslimden önce ayrı bir Claude oturumunda case'e göre incelettim. Bu dosyanın taslağını da o oturum yazdı.

## Maskelenenler ve çıkarılanlar

E-posta adresleri, bir isim ve başka projelerimin adları `[E-POSTA]`, `[ISIM]` ve `[BASKA-PROJE]` ile değiştirildi.

Claude Code'un otomatik eklediği sistem kayıtları (skill ve agent listeleri, sistem talimatları, hook ve hesap bilgileri), yüklenen skill belgeleri ve `docker` çıktılarında başka projelere ait satırlar çıkarıldı. Bağlantı sınırı oturumunda (`06bf72f2`) maskeleme betiği, onun çıktısı ve bilgisayarımdaki bir program listesi de çıkarıldı. Yanlış yazılmış klasör adı `interviews` olarak düzeltildi.

Kişisel bilgileri kaldırmak için bu klasörün commit'i teslimden önce yenilendi, kod commit'leri değişmedi. Bu temizlik ayrı bir Claude oturumunda yapıldı.

Bunların dışında mesajlarım, AI'ın yanıtları ve tool çağrıları olduğu gibi duruyor.
