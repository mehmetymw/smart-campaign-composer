# Gereksinimler

Durum: Onaylandı (2026-12-27), aynı gün mimari kararlarla güncellendi

Bu belge sistemin ne yapacağını anlatır. Nasıl yapacağı [architecture.md](architecture.md), kararların nedenleri [DECISIONS.md](../DECISIONS.md) içindedir.

## 1. Amaç

Pazarlamacı kampanya isteğini doğal dille yazar. Sistem bundan hedef kitleyi ve SMS/e-posta içeriğini çıkarır, pazarlamacının onayına sunar, onaylananı gönderir ve durumu canlı gösterir. Gerçek kimseye mesaj gitmez, gönderim yalnızca mock mesaj provider'ına yapılır.

Örnek istek:

> Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder. Samimi ama kısa olsun.

Beklenen sonuç:

- **Kitle:** şehri İstanbul olan, son 30 günde sepete ürün eklemiş ve son 30 günde siparişi olmayan kullanıcılar
- **Kanal:** istekte yazmadığı için SMS ve e-posta
- **İçerik:** %30 indirimi anan, samimi ve kısa metinler

## 2. Akış

1. Pazarlamacı isteği yazar.
2. LLM segment kuralını ve kanalı çıkarır, backend doğrular. Arayüz kuralın açıklamasını ve kişi sayılarını gösterir.
3. SMS ve e-posta içeriği üretilirken ekrana akar, bitince doğrulanır.
4. Pazarlamacı önizler, gerekirse içeriği düzenler ve onaylar.
5. Kitle sabitlenir, mesajlar kuyruğa girer ve mock provider'a gönderilir.
6. Dashboard durumu canlı gösterir.

## 3. Kitle

- **KIT-1** LLM segment kuralını JSON olarak üretir. Backend kuralı doğrular. LLM çıktısı hiçbir durumda SQL olarak çalıştırılmaz.
- **KIT-2** Desteklenen kriterler: şehir (bir veya birden fazla), sepete ekleme, satın alma, toplam harcama, kayıt tarihi. Şehir 81 ilden biridir, harcama TL'dir ve birim yazılmamışsa TL sayılır.
- **KIT-3** Kriterler "ve" ile birleşir. "Veya" yalnızca şehirler arasındadır. Şehir hariç tutulabilir ("İstanbul hariç"). Toplam harcama isteğe bağlı bir zaman aralığı alabilir. Aynı kriter birden fazla kez geçebilir ("son 90 günde almış ama son 30 günde almamış"). Hedeflenen şehirler ise tek listede durur.
- **KIT-4** Kural pazarlamacının yazdığını birebir karşılar, LLM niyet tahmini yapmaz. Her kriterin zaman aralığı diğerlerinden bağımsızdır. Örnek: 20 gün önce sipariş verip 5 gün önce sepete ürün ekleyen kişi, bölüm 1'deki isteğin kitlesine **girmez**.
- **KIT-5** "Son N gün", hesaplama anından geriye N×24 saattir. Hafta 7, ay 30, yıl 365 gündür. Birden fazla kriter için söylenen süre hepsine uygulanır, kendi süresi yazılan kriter onu kullanır. Süre yoksa kriter tüm zamanları kapsar. "Geçen hafta" veya "1 Kasım'dan beri" gibi takvim ifadeleri desteklenmez, KIT-6 geçerlidir.
- **KIT-6** İstekte desteklenmeyen bir kriter varsa akış durur ve neyin karşılanamadığı gösterilir. Kriter sessizce atılmaz.
- **KIT-7** "Çok harcayan" gibi ölçüsüz ifadelerde ve kitlenin hiç belirtilmediği isteklerde de akış durur. Açıkça herkes istenmişse tüm kullanıcılar hedeflenir.
- **KIT-8** Kuralın okunur açıklamasını LLM değil, doğrulanmış kuraldan backend üretir. "100 TL'den az harcayan" gibi bir kriterde, hiç alışveriş yapmayanların da dahil olduğu yazar.
- **KIT-9** Arayüz üç sayı gösterir: toplam kişi, SMS alacak kişi, e-posta alacak kişi. Seçili kanalların hiçbirine izni olmayan kişi sayılmaz.
- **KIT-10** Kural arayüzden düzenlenemez. Kitleyi değiştirmek isteyen isteği yeniden yazar.
- **KIT-11** Bir bilgi bilinmiyorsa kişi o koşulu sağlamış sayılmaz. Örnek: şehri boş olan kişi ne "İstanbul" ne de "İstanbul hariç" kitlesine girer. Sepet veya sipariş kaydının olmaması bilinmeyen bilgi değildir, o işlemin yapılmadığı anlamına gelir.

## 4. Kanal ve izin

- **KAN-1** Kanalı LLM istekten çıkarır ("sadece SMS" gibi). İstekte kanal yoksa SMS ve e-posta seçili gelir.
- **KAN-2** Pazarlamacı seçili kanalı kapatabilir, içeriği üretilmiş kanalı yeniden açabilir. İstekte olmayan bir kanalı eklemek için isteği yeniden yazar. Desteklenmeyen kanal istenirse KIT-6 geçerlidir.
- **KAN-3** Kişi, seçili kanallardan izin verdiklerinin hepsinden mesaj alır. İki kanala da izni varsa iki mesaj alır.
- **KAN-4** İzin, onaydan sonra da geri çekilebilir. Her gönderim denemesinden hemen önce yeniden kontrol edilir, izin yoksa mesaj gönderilmez.
- **KAN-5** İzin kontrolü istekle, kuralla veya LLM çıktısıyla devre dışı bırakılamaz.
- **KAN-6** İzin API'den geri çekilebilir. Nasıl deneneceği README'de anlatılır.

## 5. İçerik

- **ICR-1** SMS metni en fazla 160, e-posta konusu en fazla 80 karakterdir. E-posta gövdesi düz metindir. SMS metni, e-posta konusu ve gövdesi boş olamaz.
- **ICR-2** Sınır şablona değil, kişiselleştirilmiş son metne uygulanır.
- **ICR-3** Tek kişiselleştirme değişkeni `{{first_name}}`'dir. İzinli değişkenler kodda tek listede durur. Listede olmayan değişken içeren içerik geçersizdir. Değişkenin dışında `{` veya `}` bulunan içerik de geçersizdir.
- **ICR-4** Kişiselleştirilmiş metin bir kişide sınırı aşarsa o kişide ismin yerine yedek hitap kullanılır. E-postada bu, konu ve gövdenin ikisinde de geçerlidir. Değişken içeren metin, isimlerin hepsi sığsa bile hitapla sınıra sığmalıdır, yoksa onay engellenir.
- **ICR-5** Yedek hitap, `{{first_name}}` yerine geçen kısa bir ifadedir ("Değerli müşterimiz" gibi), ayrı bir metin değildir. Koda gömülmez: LLM içerikle birlikte kampanyanın dilinde üretir, pazarlamacı görür ve değiştirebilir. Adı boş olan kişilerde de bu hitap kullanılır. Hitap boş olamaz, değişken, `{` veya `}` içeremez.
- **ICR-6** İstekte oran varsa LLM'in ürettiği her kanal içeriği aynı oranı taşır. Oran farklıysa veya hiç yoksa içerik geçersizdir. İstekte birden fazla oran varsa hepsi içerikte de bulunur, içerikte bunların dışında oran olmaz. E-postada konu ve gövdeye birlikte bakılır.
- **ICR-7** Oran yalnızca sayı ve yüzde işaretinden tanınır (`%30`, `30%`, `30 %`, `%12,5`), kelimelere bakılmaz. Yazım değil sayı karşılaştırılır. İstekte bu biçimde oran bulunamazsa ("yarı fiyatına" gibi) sistem engellemez, uyarır ve pazarlamacıdan uyarıyı ayrıca onaylamasını ister. Uyarı indirimsiz kampanyalarda da çıkar, çünkü sistem ikisini ayırt edemez.
- **ICR-8** Oranı pazarlamacı elle değiştirirse sistem engellemez, uyarır ve uyarıyı ayrıca onaylatır.
- **ICR-9** İçerik üretilirken ekrana akar. Üretim bitip doğrulama geçene kadar onaylanamaz.
- **ICR-10** Pazarlamacı içeriği elle düzenleyebilir. Düzenlenen içerik uzunluk ve değişken kurallarına göre yeniden doğrulanır. Pazarlamacı içeriği yeniden ürettirebilir, elle yaptığı değişiklikler silineceği için önce sorulur. Yeniden üretim kuralı değiştirmez, yalnızca içeriği üretir.
- **ICR-11** İçerik isteğin dilinde üretilir. Bir kampanya tek dilde olur, bütün alıcılara aynı metin gider (kişiselleştirme dışında).
- **ICR-12** Sınır aşıldığı için onay engellenirse ekranda metnin kaç karakter kısaltılması gerektiği gösterilir.

## 6. Onay

- **ONY-1** Pazarlamacı onaylamadan hiçbir mesaj gönderilmez.
- **ONY-2** Onay, ekranda görülen kural, kanal, içerik ve kişi sayılarının sürümüne aittir. Bu sürüm artık güncel değilse onay reddedilir.
- **ONY-3** Kitle onay anında yeniden hesaplanır. KIT-9'daki sayılardan biri önizlemedekinden farklıysa kampanya başlamaz, yeni sayılarla tekrar onay istenir. Sayılar aynı kalıp kişiler değiştiyse onay geçerlidir. "Son N gün" onay anına göre hesaplandığı için veri değişmese de sayı değişebilir.
- **ONY-4** Kitle onayla birlikte sabitlenir ve sonradan yeniden hesaplanmaz. Onaydan sonra alışveriş yapan kişi mesajı yine alır. Yalnızca izin yeniden kontrol edilir.
- **ONY-5** Aynı onay birden fazla kez gelirse kampanya bir kez başlar. Sonraki istekler, başlamış kampanyanın durumunu döner.
- **ONY-6** Mesaj alacak kimse yoksa veya hiç kanal seçili değilse onay engellenir.

## 7. Gönderim

- **GON-1** Gönderim asenkrondur ve PostgreSQL üzerindeki kuyruktan yürür.
- **GON-2** Bir kampanyada bir kişiye bir kanaldan en fazla bir mesaj ulaşır. Bu, worker çöktüğünde ve provider yanıt veremeden bağlantı koptuğunda da geçerlidir.
- **GON-3** Telefon ve e-posta kullanıcılar arasında benzersizdir. Telefon `+90...` biçiminde, e-posta küçük harfle saklanır.
- **GON-4** İçeriği aynı olsa bile iki ayrı kampanya tekrar sayılmaz.
- **GON-5** Mock provider idempotency key destekler: aynı key ile gelen ikinci isteği yeniden göndermez, ilk kabulü veya kalıcı reddi döner. Geçici hatalar saklanmaz. Key'in 24 saat saklandığı varsayılır. GON-2 bu desteğe dayanır. Bu desteği vermeyen bir provider'da aynı garanti verilemez.
- **GON-6** Herhangi bir 1 saniyelik pencerede kanal başına en fazla 100 istek yapılır. Sınır bütün worker'ların ve kampanyaların toplamıdır, tekrar denemeler dahildir.
- **GON-7** Geçici hatalar (bağlantı hatası, zaman aşımı, 5xx) en fazla 8 kez denenir. 429 deneme sayılmaz. Hiçbir mesaj ilk isteğinden 23 saat sonra denenmez. Geçersiz numara gibi kalıcı hatalar yeniden denenmez.
- **GON-8** 429 yanıtındaki `Retry-After` saniye veya HTTP tarihi olabilir, ikisine de uyulur ve bütün kanal bekler. 1 saatten uzun değer 1 saat sayılır.
- **GON-9** Çöken worker'ın yarım bıraktığı işler elle müdahale olmadan tamamlanır.
- **GON-10** Mock provider ayarlanabilir oranlarda hata, gecikme ve 429 üretir. Mesajı kabul edip yanıt vermeden bağlantıyı da koparabilir.
- **GON-11** Gönderim onaydan hemen sonra başlar. İstek ileri tarihli veya tekrarlanan gönderim istiyorsa ("yarın gönder", "her pazartesi" gibi) akış durur ve o kısım gösterilir. "Hemen gönder" ve teklifin süresini anlatan "indirim pazara kadar geçerli" gibi ifadeler akışı durdurmaz.

## 8. Takip

- **TKP-1** Bir mesajın son durumu şu dördünden biridir: gönderildi (provider kabul etti), başarısız, izin olmadığı için atlandı, sonucu belirsiz (TKP-2).
- **TKP-2** Denemeleri biten ama provider'ın kabul edip etmediği bilinmeyen mesaj "başarısız" değil, "sonucu belirsiz" olarak gösterilir. Böyle bir denemeden sonra izin geri çekilirse de aynıdır.
- **TKP-3** Dashboard kampanya başına durum sayılarını kanala göre gösterir. Değişiklik ekrana en geç 2 saniyede yansır.
- **TKP-4** Metrics endpoint'i en az şunları verir: kuyruk derinliği, sonuçlara göre mesaj sayısı, yeniden deneme sayısı, 429 sayısı, provider yanıt süresi, en eski bekleyen mesajın yaşı, LLM çağrı süresi, LLM hata sayısı ve token kullanımı.
- **TKP-5** Health check endpoint'i sürecin ayakta olduğunu ve veritabanına erişebildiğini ayrı ayrı bildirir.
- **TKP-6** Başarısız, atlanan ve sonucu belirsiz mesajlarda neden ve zaman da saklanır.

## 9. LLM ve güvenlik

- **LLM-1** Provider Anthropic API'dir. Key `ANTHROPIC_API_KEY`'den okunur, `.env.example` bulunur.
- **LLM-2** Key yoksa mock LLM çalışır ve arayüzde bu belirtilir. Mock yalnızca arayüzde listelenen hazır örnek istekleri tanır. Key varken API hata verirse mock'a geçilmez, hata gösterilir.
- **LLM-3** Kampanya isteği güvenilmeyen girdidir. İçindeki talimatlar doğrulama, izin ve onay kurallarını değiştiremez.
- **LLM-4** LLM çıktısı da güvenilmez: backend doğrulamadan kullanılmaz, arayüz HTML olarak yorumlamaz.
- **LLM-5** LLM'e kullanıcı verisi gönderilmez, yalnızca kampanya isteği ve desteklenen alanların tanımı gider. Geçersiz çıktı için yapılan düzeltme isteğinde önceki çıktı ve doğrulama hatası da gider, bunlar da kişisel veri içermez.
- **LLM-6** Küçük bir eval seti kuralın, kanalın ve içeriğin doğruluğunu ölçer. Set desteklenmeyen kriter, prompt injection ve Türkçe dışında yazılmış istek örneklerini de içerir. `make eval` ile çalışır ve key ister. Kural beklenenle birebir aynı değilse seed verisinde aynı kullanıcıları seçip seçmediğine bakılır, bu yolla geçenler raporda ayrıca görünür.
- **LLM-7** Hazırlık 3 dakikada bitmezse LLM isteği iptal edilir ve kampanya başarısız olur. API çökse de kampanya hazırlıkta takılı kalmaz. Pazarlamacı yeniden deneyebilir. Kural geçerliyse yeniden deneme onu korur, yalnızca içeriği üretir. LLM isteği reddettiyse yeniden deneme sunulmaz.
- **LLM-8** Kampanya isteği en fazla 2.000 karakterdir.

## 10. Kurulum ve test

- **SIS-1** `docker compose up`, `.env` olmadan bütün sistemi kurar: veritabanı, seed verisi, backend, arayüz, mock provider.
- **SIS-2** API key olmadan uçtan uca akış mock LLM ile çalışır.
- **SIS-3** `make test` Docker dışında bağımlılık ve API key istemez. `make` kurulu olmayanlar için README aynı işi yapan `docker compose` komutunu verir.
- **SIS-4** `make test` eval altyapısını mock ile test eder, LLM doğruluğunu ölçmez.
- **SIS-5** Seed yaklaşık 5.000 kullanıcı içerir. Birkaçının şehri boştur, böylece KIT-11 test edilebilir. Seed yalnızca veritabanı boşsa çalışır, Compose yeniden başlayınca veri silinmez ve çoğalmaz.
- **SIS-6** Arayüz ve belgeler Türkçe, kod ve commit mesajları İngilizcedir.

## 11. Kısıtlar

- Backend Go, frontend Vue.js, veritabanı ve kuyruk PostgreSQL. Bağımlılıklar docker-compose ile yönetilir.
- Domain kuralları PostgreSQL'i, HTTP'yi, LLM provider'ı ve mesaj provider'ını bilmez.
- İş kuralları dile bağlı değildir: hiçbir kural belirli bir dildeki kelimelere bakarak karar vermez.
- Uygulama katmanı (`app`) veritabanını, LLM provider'ı ve mesaj provider'ını doğrudan bilmez. Üçünün interface'i `app` içinde tanımlanır, bağlantı `main`'de kurulur. Bunların dışında interface yalnızca birden fazla gerçek uygulaması olan yerde bulunur.
- İşin kuyruktan alınması ile işlenmesi ayrıdır. Kafka için bugünden soyutlama yazılmaz.

## 12. Kapsam dışı

- Zamanlanmış gönderim, A/B testi
- Çoklu dil desteği: arayüz çevirisi, aynı kampanyayı birden fazla dilde üretme, kullanıcının diline göre ayrı içerik gönderme
- Login ve roller
- Teslim raporu (provider kabul ettikten sonra mesajın ulaşıp ulaşmadığı)
- Kampanya iptali. Temel akış bitince vakit kalırsa eklenir, mesaj durumları bunu zorlaştırmayacak şekilde tasarlanır.

## 13. Bilinen sınırlar

- 160 düz karakter sayısıdır. Gerçek operatörde ş, ğ, ı gibi harfler tek SMS sınırını düşürür.
- İzin, istek provider'a çıktıktan sonra geri çekilirse o mesaj durdurulamaz.
- Oran denetimi "yüzde 30", "yarı fiyatına" gibi yazımları ve "50 TL indirim" gibi tutarları tanımaz.
- Oran denetimi yüzdenin indirim olup olmadığını ayırt etmez, "%100 pamuk" da oran sayılır.
- LLM bir kriteri atlayıp bunu bildirmezse backend fark edemez. Pazarlamacı bunu ancak kuralın açıklamasından görebilir.
- Hiç isteği çıkmamış mesaj, provider sürekli 429 dönerse süresiz sırada bekler.

## 14. Mimariye bırakılanlar

Bu başlıktaki konuların hepsi karara bağlandı: [architecture.md](architecture.md) ve K-030'dan sonraki kararlar.
