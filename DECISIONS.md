# Kararlar

Yeni bir neden olmadan karar değiştirilmez. Değişirse eski kayıt silinmez: durumu "K-xxx ile değişti" yapılır ve yeni karar, değişme nedeniyle birlikte sona eklenir.

## K-001 Kuyruk PostgreSQL'de, Kafka yok
2026-12-27 · Geçerli

**Karar:** Kuyruk PostgreSQL üzerinde olacak. İşin kuyruktan alınması ile işlenmesi ayrı duracak, Kafka için soyutlama yazılmayacak.
**Neden:** Kanal başına saniyede 100 mesaj için Kafka gereksiz. Alma ve işleme ayrı olursa ileride Kafka'ya geçişte işleme mantığı değişmez.

## K-002 Çift gönderim, provider'ın idempotency key desteğiyle önlenir
2026-12-27 · Geçerli, K-039 ile tamamlandı

**Karar:** Mock provider aynı key ile gelen ikinci isteği yeniden göndermez.
**Neden:** Provider mesajı kabul edip yanıt veremeden bağlantı kopabilir. Gönderen taraf bu durumda mesajın gidip gitmediğini tek başına bilemez.
**Elenen:** Key desteği olmadan sonucu belirsiz mesajı hiç denememek. Çift gönderimi önler ama mesaj kaybettirir.

## K-003 Eval, testlerden ayrı çalışır
2026-12-27 · Geçerli, K-048 ile tamamlandı

**Karar:** `make test` eval altyapısını mock ile test eder. LLM doğruluğunu key isteyen `make eval` ölçer.
**Neden:** `make test` key istememeli, mock LLM'e karşı yapılan ölçüm ise gerçek LLM hakkında bir şey söylemez.

## K-004 Karakter sınırı son metne uygulanır, aşan kişiye yedek metin gider
2026-12-27 · Geçerli, K-025 ve K-038 ile tamamlandı

**Karar:** Sınır kişiselleştirilmiş metinde ölçülür. Aşan kişiye yedek metin gider, o da aşıyorsa onay engellenir. 160, düz karakter sayısıdır.
**Neden:** Sınıra sığan şablon, isim yerleşince taşabilir. Yedek metin sayesinde birkaç uzun isim bütün kampanyayı durdurmaz.
**Elenen:** Kitledeki en uzun isim sığmıyorsa onayı doğrudan engellemek.

## K-005 `make` ince bir kabuktur
2026-12-27 · Geçerli

**Karar:** Make hedefleri `docker compose` komutlarını çağırır, README bu komutları da verir.
**Neden:** Testler Docker dışında bağımlılık istememeli, `make` ise her makinede (örneğin Windows'ta) kurulu değil.

## K-006 Kanalı LLM istekten çıkarır
2026-12-27 · Geçerli

**Karar:** İstekte kanal yazıyorsa LLM onu çıkarır, yazmıyorsa iki kanal da seçili gelir. Kişi, seçili kanallardan izin verdiklerinin hepsinden mesaj alır.
**Neden:** Kanal yalnızca arayüzden seçilseydi istekteki "sadece SMS" ifadesi yok sayılırdı.
**Elenen:** Kanalı yalnızca arayüzden seçtirmek.

## K-007 Telefon ve e-posta benzersizdir
2026-12-27 · Geçerli

**Karar:** İki kullanıcı aynı telefonu veya e-postayı paylaşamaz.
**Neden:** Kişi başına tekillik, adres başına tekilliği de sağlar. Gönderim sırasında ayrıca adres tekilleştirmek gerekmez.
**Elenen:** Ortak adreslere izin verip kampanya içinde adrese göre tekilleştirmek.

## K-008 Kitle onay anında sabitlenir
2026-12-27 · Geçerli, K-028 ve K-036 ile netleştirildi

**Karar:** Kişi sayısı önizleme ile onay arasında değişirse yeni sayıyla tekrar onay istenir. Onaydan sonra kitle yeniden hesaplanmaz, yalnızca izin yeniden kontrol edilir.
**Neden:** Pazarlamacı gördüğü sayıyı onaylamış olur. İzin geri çekilebildiği için onay anındaki izne güvenilemez.
**Sonucu:** Onaydan sonra alışveriş yapan kişi mesajı yine alır.

## K-009 Kural, yazılanı birebir karşılar
2026-12-27 · Geçerli

**Karar:** LLM niyet tahmini yapmaz. "Son 30 günde sepetine ekleyip alışveriş yapmayan", son 30 günde sepete eklemiş **ve** son 30 günde siparişi olmayan demektir.
**Neden:** Pazarlamacı yazdığının uygulanacağını bilmeli.
**Elenen:** "Sepete ekledikten sonra satın almamış" yorumu.

## K-010 Desteklenmeyen kriter akışı durdurur, açıklamayı backend üretir
2026-12-27 · Geçerli, K-022 ile genişletildi

**Karar:** Kriterler şehir (birden fazla olabilir), sepete ekleme, satın alma, toplam harcama ve kayıt tarihidir. Başka kriter istenirse sistem bunu söyler ve durur. Kuralın okunur açıklamasını backend, doğrulanmış kuraldan üretir.
**Neden:** Sessizce atılan kriter yanlış kitleye gönderim demektir. Açıklamayı LLM yazsaydı çalışan kuraldan farklı bir şey söyleyebilirdi.

## K-011 Hız sınırı her 1 saniyelik pencerede geçerlidir
2026-12-27 · Geçerli, K-040 ile tamamlandı

**Karar:** Kanal başına en fazla 100 istek. Bütün worker'lar, kampanyalar ve tekrar denemeler toplama dahildir.
**Neden:** Ortalama veya takvim saniyesi üzerinden sayılırsa saniye sınırında kısa sürede 200 istek çıkabilir.

## K-012 Provider'ın kabulü son durumdur
2026-12-27 · Geçerli, K-041 ile genişletildi

**Karar:** Provider kabul edince mesaj "gönderildi" olur, teslim raporu kapsam dışıdır. Geçici hatalar sınırlı sayıda denenir, kalıcı hatalar denenmez.
**Neden:** Mock provider'da gerçek teslim yoktur. Kalıcı hatayı denemek yalnızca hız kotasını harcar.

## K-013 İçerik elle düzenlenir, kural düzenlenmez
2026-12-27 · Geçerli

**Karar:** Kitleyi değiştirmek isteyen isteği yeniden yazar. Onay, ekranda görülen sürüme bağlıdır.
**Neden:** Kitlenin tek kaynağı istek metni olur ve arayüze kural düzenleyici gerekmez. Sürüme bağlı onay, görülmemiş bir içeriğin gönderilmesini önler.
**Elenen:** Kuralı arayüzden düzenletmek.

## K-014 Tek değişken `first_name`
2026-12-27 · Geçerli, K-055 ile genişletildi

**Karar:** İzinli değişkenler kodda tek listede durur, listede olmayan reddedilir.
**Neden:** Şimdilik fazlası gerekmiyor, tek liste sonradan eklemeyi kolaylaştırır.
**Elenen:** `city` değişkenini de baştan desteklemek.

## K-015 Kullanıcı verisi LLM'e gitmez
2026-12-27 · Geçerli, K-031 ile genişletildi

**Karar:** LLM'e yalnızca kampanya isteği ve desteklenen alanların tanımı gönderilir.
**Neden:** Kural ve şablon üretmek için kişisel veri gerekmez. Gönderilmeyen veri, prompt injection ile de sızdırılamaz.

## K-016 Mock LLM'e sessizce geçilmez
2026-12-27 · Geçerli, K-047 ile genişletildi

**Karar:** Key yoksa mock çalışır ve arayüzde belirtilir. Key varken API hata verirse hata gösterilir.
**Neden:** Sessiz geçişte pazarlamacı mock içeriği gerçek LLM çıktısı sanıp onaylayabilir.

## K-017 Kampanya iptali ertelendi
2026-12-27 · K-058 ile değişti

**Karar:** İptal şu an kapsam dışı, temel akış bitince vakit kalırsa eklenir. Mesaj durumları bunu zorlaştırmayacak şekilde tasarlanır.
**Neden:** Öncelik temel akışta.

## K-018 İndirim oranı denetlenir
2026-12-27 · Geçerli, K-024 ve K-037 ile genişletildi

**Karar:** LLM istektekinden farklı bir oran yazarsa içerik geçersizdir. Pazarlamacı elle değiştirirse sistem uyarır, engellemez.
**Neden:** LLM'in yanlış yazdığı oran, verilmemiş bir indirimi vaat eder. Pazarlamacı ise oranı bilerek değiştirebilir, son söz onundur.

## K-019 Demo sınırları
2026-12-27 · Geçerli, "mesajlar Türkçe" kısmı K-023, "izin arayüzden" kısmı K-050 ile değişti

**Karar:** Login ve roller yok. İzin, arayüzden ve API'den geri çekilebilir. E-posta düz metin, seed yaklaşık 5.000 kullanıcı, dashboard gecikmesi en fazla 2 saniye. Arayüz, mesajlar ve belgeler Türkçe, kod ve commit'ler İngilizce.
**Neden:** İzin geri çekmenin gönderim sırasında gösterilebilmesi gerekiyor. 5.000 kişi, hız sınırı altında canlı takibi izlemeye yetecek kadar uzun sürer.

## K-020 Arayüzden kanal kapatılır, eklenmez
2026-12-27 · Geçerli, K-035 ile netleştirildi

**Karar:** Pazarlamacı seçili kanalı kapatabilir. İstekte olmayan kanalı eklemek için isteği yeniden yazar.
**Neden:** İçerik yalnızca seçili kanallar için üretilir, sonradan eklenen kanalın içeriği olmaz.

## K-021 Eksik veya ölçüsüz istek tahminle doldurulmaz
2026-12-27 · Geçerli, K-033 ile genişletildi

**Karar:** İstekte süre yoksa kriter tüm zamanları kapsar. "Çok harcayan" gibi ölçüsüz ifadede veya kitle hiç yazılmamışsa akış durur. Açıkça herkes istenmişse tüm kullanıcılar hedeflenir. "Son N gün", hesaplama anından geriye N×24 saattir.
**Neden:** K-009'un devamı: LLM pazarlamacının yazmadığı bir sayı veya kitle uydurmamalı.

## K-022 Kriterler "ve" ile birleşir, şehir hariç tutulabilir
2026-12-27 · Geçerli, K-010'u genişletir, K-033 ile genişletildi

**Karar:** "Veya" yalnızca şehirler arasındadır. "İstanbul hariç" gibi istekler desteklenir.
**Neden:** Düz bir kriter listesini doğrulamak ve okunur biçimde açıklamak, iç içe mantıktan çok daha kolaydır. Şehir hariç tutma bu yapıyı bozmaz.
**Elenen:** Hariç tutmayı desteklememek, serbest "ve/veya" ağacı.

## K-023 İş kuralları dile bağlı değildir
2026-12-27 · Geçerli, K-019'un "mesajlar Türkçe" kısmını değiştirir

**Karar:** İstek başka dilde yazılabilir, içerik isteğin dilinde üretilir. Hiçbir iş kuralı belirli bir dildeki kelimelere bakmaz. Arayüz Türkçe kalır. Arayüz çevirisi, kişiye göre dil ve bir kampanyada birden fazla dil kapsam dışıdır.
**Değişme nedeni:** Mesaj dilini Türkçeye sabitlemek gereksiz bir sınırdı. Kelimeye bakan kurallar her yeni dilde yeniden yazılmak zorunda kalırdı.

## K-024 Oran, kelimeyle değil biçimle denetlenir
2026-12-27 · Geçerli, K-018'i genişletir, K-049 ile genişletildi

**Karar:** Yalnızca `%30` / `30%` biçimi tanınır. İstekte oran varken içerikteki oran farklıysa veya hiç yoksa içerik geçersizdir. İstekte oran bulunamazsa sistem engellemez, uyarır ve uyarıyı ayrıca onaylatır. Uyarı indirimsiz kampanyalarda da çıkar.
**Neden:** Biçim denetimi her dilde çalışır (K-023). İstekteki oran "yarı fiyatına" gibi yazılmış olabilir, bu yüzden bulunamaması hata sayılmaz ama insan gözü gerektirir.
**Elenen:** İstekte oran yokken içerikte oran bulunmasını geçersiz saymak.

## K-025 Yedek, ayrı bir metin değil hitaptır
2026-12-27 · Geçerli, K-004'ü tamamlar

**Karar:** Yedek, yalnızca `{{first_name}}` yerine geçen bir hitaptır ("Değerli müşterimiz" gibi). LLM içerikle birlikte kampanyanın dilinde üretir, pazarlamacı değiştirebilir. İsim boşsa veya isimle sınır aşılıyorsa kullanılır. Hitapla da sınır aşılıyorsa onay engellenir.
**Neden:** Pazarlamacı tek bir metni okuyup onaylar, iki metnin birbirinden farklılaşma riski olmaz. Koda gömülü hitap ise tek dile bağlı kalırdı (K-023).
**Elenen:** Değişkensiz, ayrı bir yedek metin.

## K-026 "Sonucu belirsiz" ayrı bir durumdur
2026-12-27 · Geçerli, K-039 ile genişletildi

**Karar:** Denemeleri biten ama provider'ın kabul edip etmediği bilinmeyen mesaj "başarısız" sayılmaz, "sonucu belirsiz" görünür.
**Neden:** Bu mesaj gitmiş olabilir. "Başarısız" demek pazarlamacıyı aynı kişiye yeniden göndermeye yöneltebilir.

## K-027 Tekillik kampanya içindedir
2026-12-27 · Geçerli

**Karar:** Aynı kampanyada kişi ve kanal başına bir mesaj gider. İçeriği aynı olan iki ayrı kampanya tekrar sayılmaz.
**Neden:** Pazarlamacı aynı hatırlatmayı bilerek yeniden göndermek isteyebilir, her kampanya ayrıca onaylanır.

## K-028 Yeniden onayı sayı değişikliği tetikler
2026-12-27 · Geçerli, K-008'i netleştirir

**Karar:** Toplam, SMS ve e-posta sayılarından biri değişirse yeniden onay istenir. Sayılar aynı kalıp kişiler değiştiyse onay geçerlidir. Mesaj alacak kimse yoksa onay engellenir.
**Neden:** Pazarlamacının gördüğü ve onayladığı şey kişi listesi değil, sayılardır.

## K-029 Bilinmeyen bilgi, koşulu sağlamış sayılmaz
2026-12-27 · Geçerli

**Karar:** Bir bilgi bilinmiyorsa kişi o koşulu sağlamış sayılmaz, koşul olumsuz olsa bile. Şehri boş olan kişi "İstanbul hariç" kitlesine girmez. Seed'de şehri boş kullanıcılar bulunur.
**Neden:** Şehri bilinmeyen kişi İstanbul'da olabilir. Hariç tutulmak istenen birine mesaj göndermek, birini atlamaktan daha kötüdür.
**Sınırı:** Sepet veya sipariş kaydının olmaması bilinmeyen bilgi değildir. Aksi halde "alışveriş yapmayan" koşulunu kimse sağlayamazdı.

## K-030 `app` dış bağımlılıkları interface üzerinden kullanır
2026-12-27 · Geçerli

**Karar:** `app` paketi `postgres`, `llm` ve `provider` paketlerini import etmez. Üçünün interface'i `app` içinde tanımlanır, bağlantı `main`'de kurulur.
- Veritabanı interface'i küçüktür, fonksiyonları tabloya değil iş adımına karşılık gelir. Onaylama gibi tek transaction olması gereken iş tek fonksiyondur.
- `provider` paketi HTTP kodu değil, sonucu döner (kabul edildi, kalıcı ret, bekle, belirsiz gibi).
- Kuyruk, onay ve çift gönderim gerçek PostgreSQL ile test edilir. Testler gerçek mock provider'a HTTP ile bağlanır.

**Değişme nedeni:** Önceki kural interface'i yalnızca birden fazla gerçek uygulaması olan yere ayırıyordu. Mesaj provider'ının ve veritabanının tek uygulaması var, ama akış mantığının altyapı ayrıntılarına bağlanmaması isteniyor.
**Elenen:** Interface'i yalnızca LLM'e yazmak, tablo başına repository.

## K-031 Düzeltme isteğinde önceki çıktı ve hata da LLM'e gider
2026-12-27 · Geçerli, K-015'i genişletir

**Karar:** Geçersiz LLM çıktısı için düzeltme istenirse önceki çıktı ve doğrulama hatası da gönderilir. Kişisel veri yine gitmez.
**Neden:** LLM neyi yanlış yaptığını görmeden aynı hatayı tekrarlayabilir. İkisi de kullanıcı verisinden üretilmez.

## K-032 API, worker ve mock provider ayrı süreçlerdir
2026-12-27 · Geçerli

**Karar:** Üçü aynı Go modülünden çıkan ayrı süreçlerdir. API ile worker yalnızca veritabanı üzerinden haberleşir.
**Neden:** Worker çoğaltılıp öldürülebilir, bu sırada API ve dashboard çalışır. Bağlantı kopması ve zaman aşımı gerçek ağ üzerinden denenir.
**Elenen:** API ve worker'ı tek süreçte çalıştırmak.

## K-033 Segment kuralı düz bir kriter listesidir
2026-12-27 · Geçerli, K-021 ve K-022'yi genişletir

**Karar:** Kriterler "ve" ile birleşir, aynı tür birden fazla kez geçebilir.
- **Kitle:** Filtreli, herkes veya belirtilmemiş olarak ayrı ayrı yazılır. Belirtilmemişse akış durur, bu bir LLM hatası sayılmaz. "Herkes" ile birlikte kriter gelirse kural geçersizdir.
- **Süre:** Gün, hafta (7 gün), ay (30 gün) ve yıl (365 gün) desteklenir. "Geçen hafta" ve "1 Kasım'dan beri" gibi takvim ifadeleri desteklenmez.
- **Ortak süre:** Birden fazla kriter için söylenen süre hepsine uygulanır. Kendi süresi yazılan kriter onu kullanır.
- **Harcama:** Yalnızca TL. Birim yazılmamışsa TL sayılır.
- **Şehir:** LLM adı 81 illik listedeki yazıma çevirir, backend birebir eşleşme arar. İlçe, bölge ve yurt dışı desteklenmez. Hedeflenen şehirler tek listede durur, ikinci bir şehir listesi geçersizdir.

**Neden:** "Son 90 günde almış ama son 30 günde almamış" gibi istekler ek bir yapı gerektirmeden ifade edilir. Takvim ifadeleri saat dilimi ve aralık uçları gibi konuları da getirirdi. Bölgeyi illere açmak niyet tahmini olurdu (K-009). İki şehir listesi "ve" ile birleşseydi kitle boş kalırdı.
**Elenen:** Kesin tarih aralıkları.

## K-034 Mesaj tablosu hem kitledir hem kuyruktur
2026-12-27 · Geçerli

**Karar:** Onay, kişi ve kanal başına bir satır yazar. Ad ve adres satıra kopyalanır, son metin saklanmaz ve gönderirken üretilir. Telefon ve e-posta tek biçimde saklanır. Kampanya ve mesaj kimlikleri UUID'dir.
**Neden:** Onay, satırları tek SQL komutuyla yazabilir. Ad ve şablon değişmediği için her denemede aynı metin çıkar. Sıralı numara kullanılsaydı veritabanı sıfırlanınca yeni mesaj, provider'daki eski bir key ile çakışabilirdi.
**Elenen:** Son metni her satırda saklamak, ayrı kuyruk tablosu.

## K-035 Sürüm ekranda görülen her şeyi kapsar, geçmişi saklanmaz
2026-12-27 · Geçerli, K-020'yi netleştirir

**Karar:** İçerik, hitap, kanal veya kişi sayıları değişince sürüm artar. Düzenleme ve onay sürüm numarasıyla gelir, eskiyse reddedilir. İsteği yeniden yazmak yeni kampanya oluşturur. Kapatılan kanal, içeriği üretilmişse yeniden açılabilir.
**Neden:** Eski bir sekme yeni değişikliğin üzerine yazamaz ve görülmemiş sayıları onaylayamaz. Onaydan sonra değişiklik olmadığı için kayıttaki sürüm zaten onaylanandır.
**Elenen:** Her düzenlemeyi ayrı kayıt olarak saklamak.

## K-036 Onay tek transaction'dır
2026-12-27 · Geçerli, K-008 ve K-028'i netleştirir

**Karar:** Önce kampanya kilitlenir, içerik kilit altında doğrulanır, sonra mesaj satırları yazılır ve sayılar bu satırlardan çıkarılır. Sayılar farklıysa savepoint'e dönülür, yeni sayılar ve sürüm aynı transaction'da yazılır. "Son N gün" onay anına göre hesaplanır.
**Neden:** Doğrulanan ile onaylanan aynı olur ve arada başka bir istek giremez. Veri değişmese de zaman geçtiği için sayı değişebilir, bu kabul edildi.
**Elenen:** Onayda önizlemenin saatini kullanmak. Günler sonra onaylanan taslak eski pencereyle giderdi.

## K-037 Bütün uyarılar ayrıca kabul edilir
2026-12-27 · Geçerli, K-018'i genişletir

**Karar:** Elle değiştirilen oran da ayrı bir onay kutusu ister. Kabul edilmemiş uyarı varsa veya hiç kanal seçili değilse kampanya başlamaz. LLM'in yazdığı yanlış oran engeldir, pazarlamacı içeriği düzenleyince uyarıya döner.
**Neden:** %30 yerine yanlışlıkla %50 yazmak, oranın hiç bulunmamasından daha tehlikelidir. Son söz yine pazarlamacınındır.
**Elenen:** Elle değiştirilen oranda yalnızca uyarı göstermek.

## K-038 Metin, hitapla her zaman sınıra sığmalıdır
2026-12-27 · Geçerli, K-004'ü tamamlar

**Karar:** İçerikte `{{first_name}}` varsa metin, isimlerin hepsi sığsa bile hitapla ölçülür. E-posta konusu isimle taşarsa o kişide konu ve gövdenin ikisinde de hitap kullanılır.
**Neden:** Kontrol kitleye bağlı olmaz ve her kişiye gönderilebilecek bir metin garanti olur.
**Elenen:** Hitabı yalnızca gerektiğinde ölçmek.

## K-039 Mesaj sahiplenme, key ve belirsiz sonuç
2026-12-27 · Geçerli, K-002'yi tamamlar, K-026'yı genişletir

**Karar:** - Mesaj süreli olarak sahiplenilir. Her alışta yeni numara üretilir ve sonraki yazmalar bunu kontrol eder.
- Key, mesajın UUID'sidir. Mock provider yalnızca kabulü ve kalıcı reddi, kendi veritabanında saklar.
- "Sonucu belirsiz bir deneme oldu" bilgisi silinmez. Sonradan izin çekilirse veya denemeler biterse mesaj "sonucu belirsiz" olur.
- İlk isteğinden 23 saat sonra hiçbir mesaj denenmez.

**Neden:** Süresi dolmuş bir worker geç dönerse yeni sahibin sonucunu bozamaz. Geçici hata saklansaydı tekrar denemek hep aynı hatayı dönerdi. Key'in provider'da 24 saat saklandığı varsayılır, daha geç bir deneme ikinci mesajı gönderebilir.
**Elenen:** Key'leri bellekte tutmak. Provider yeniden başlayınca çift gönderim olurdu.

## K-040 Kanal başına saniyede 90 sıra verilir
2026-12-27 · Geçerli, K-011'i tamamlar, K-052 ve K-054 ile tamamlandı

**Karar:** Worker her istekten önce veritabanındaki ortak satırdan çıkış zamanı alır. Sırasını 50 ms'den fazla kaçıran istek gönderilmez, yeni sıra alır.
**Neden:** Tam 100 verilseydi birkaç milisaniyelik gecikme sınırı aşardı. Pay sayesinde sınır hem istek çıkarken hem provider'a varınca tutar. Bedeli, 5.000 mesajın 50 yerine yaklaşık 56 saniyede bitmesidir.
**Elenen:** Son saniyedeki istekleri tek tek sayıp tam 100'e izin vermek.

## K-041 8 deneme yapılır, 429 deneme sayılmaz
2026-12-27 · Geçerli, K-012'yi genişletir

**Karar:** Beklemeler 1, 2, 4, 8, 16, 32 ve 60 saniyedir. 429 bütün kanalı durdurur, sırasını almış istekler de bekler. 1 saatten uzun `Retry-After` 1 saat sayılır.
**Neden:** Provider'ın bir dakikalık kesintisi mesaj kaybettirmemeli. 429'da sorun mesajda değil hızdadır. Sınırsız denemeyi K-039'daki 23 saat önler. Üst sınır olmasaydı tek bir bozuk yanıt kanalı yıllarca durdurabilirdi.
**Elenen:** 6 deneme (yaklaşık 31 saniyede biterdi), 429'da yalnızca o mesajı bekletmek.

## K-042 Kural ve içerik iki ayrı LLM çağrısıdır
2026-12-27 · Geçerli

**Karar:** Kural JSON şemasına bağlı çıktıyla alınır. SMS, e-posta ve hitap tek çağrıda, etiketli düz metin olarak üretilir. Varsayılan model `claude-opus-5-6`, effort kodda açıkça yazılır.
**Neden:** Kitle, içerik beklenmeden gösterilir ve kanalların tonu tutarlı olur. Şemaya bağlı çıktı büyük parçalarla geldiği için akışa uygun değildir.
**Elenen:** İçeriği de JSON olarak almak.

## K-043 Geçersiz çıktı bir kez düzelttirilir, hazırlık 3 dakikayla sınırlıdır
2026-12-27 · Geçerli, K-051 ile netleştirildi

**Karar:** Kural yine geçersizse kampanya başarısız olur. İçerik yine geçersizse taslak engelli açılır, pazarlamacı düzeltir veya yeniden ürettirir. Süre dolunca LLM isteği iptal edilir ve kampanya başarısız olur. Başka modele sessizce geçilmez.
**Neden:** Kural elle düzenlenemez (K-013), içerik düzenlenebilir. Süre sınırı olmasaydı API çökünce kampanya hazırlıkta takılı kalırdı.
**Elenen:** Yeniden üretim olmadan yalnızca elle düzeltme.

## K-044 İçerik SSE ile, dashboard düzenli sorguyla izlenir
2026-12-27 · Geçerli

**Karar:** İçerik API'nin belleğinden SSE ile akar. Dashboard sayıları saniyede bir okur. Sistem tek API süreci varsayar.
**Neden:** Mesaj durumlarını worker değiştirir ve API bunu yalnızca veritabanından görür. SSE kullanılsa da API'nin sürekli sorgu yapması gerekirdi.
**Elenen:** Dashboard için de SSE.

## K-045 Metrics Prometheus formatındadır, Prometheus kurulmaz
2026-12-27 · Geçerli

**Karar:** Kuyruk ve sonuç sayılarını veritabanından yalnızca API verir. Yeniden deneme, 429 ve yanıt süresini her worker kendi belleğinden verir. Worker'a sabit dış port verilmez.
**Neden:** Kuyruk derinliğini her worker verseydi toplamı olduğundan büyük görünürdü. Sabit port, worker çoğaltılınca çakışırdı.
**Elenen:** Compose'a Prometheus eklemek.

## K-046 Seed yalnızca boş veritabanında çalışır
2026-12-27 · Geçerli

**Karar:** Her kurulumda aynı 5.000 kullanıcı, kurulum anına göre hesaplanan tarihlerle oluşur. Compose yeniden başlayınca veri silinmez ve çoğalmaz.
**Neden:** Sabit tarihler zamanla "son 30 gün" kitlesini boşaltırdı.

## K-047 Mock LLM yalnızca hazır örnek istekleri tanır
2026-12-27 · Geçerli, K-016'yı genişletir

**Karar:** Arayüz örnekleri liste olarak gösterir. Başka bir istekte akış durur ve bunun mock modunun sınırı olduğu söylenir.
**Neden:** Kelimelere bakan küçük bir ayrıştırıcı bazı istekleri sessizce yanlış anlardı.
**Elenen:** Basit serbest metni anlayan mock.

## K-048 Eval kuralı önce birebir, sonra kitleye göre karşılaştırır
2026-12-27 · Geçerli, K-003'ü tamamlar, K-057 ile tamamlandı

**Karar:** Kural beklenenle aynı değilse iki kural seed verisinde çalıştırılır. Aynı kullanıcılar seçiliyorsa vaka geçer ama raporda ayrıca görünür. İki kitle de boşsa bu yolla geçmez. Yaklaşık 30 vaka 3'er kez çalışır. Güvenlik vakaları her çalışmada, diğerleri en az %90 geçmelidir.
**Neden:** Aynı kitle farklı kurallarla yazılabilir. Seed'de aynı sonucu vermek kuralların eşdeğer olduğunu kanıtlamaz, bu yüzden ayrıca gösterilir. LLM aynı isteğe farklı yanıt verebildiği için tek çalışma yetmez.
**Elenen:** Yalnızca birebir karşılaştırma.

## K-049 Oranın yazımı değil sayısı karşılaştırılır
2026-12-27 · Geçerli, K-024'ü genişletir

**Karar:** Yüzde işareti sayının önünde veya arkasında, boşluklu veya boşluksuz tanınır: `%30`, `30%`, `30 %`, `%12,5`.
**Neden:** Almanca ve Fransızca gibi dillerde oran boşlukla yazılır, doğru içerik geçersiz sayılırdı (K-023).

## K-050 İzin API'den geri çekilir
2026-12-27 · Geçerli, K-019'un "izin arayüzden" kısmını değiştirir

**Karar:** İzni kapatmak için küçük bir API ucu yeterlidir, arayüzde ekran yapılmaz. Nasıl deneneceği README'de anlatılır.
**Değişme nedeni:** Amaç, iznin gönderim sırasında geri çekilmesini gösterebilmek. Bunun için arayüzde kullanıcı arama ekranı gerekmez.

## K-051 "Yeniden üret" kuralı korur
2026-12-27 · Geçerli, K-043'ü netleştirir, K-056 ile genişletildi

**Karar:** Yeniden üretimde yalnızca içerik çağrısı yapılır, doğrulanmış kural aynen kalır.
**Neden:** Pazarlamacı yalnızca metni beğenmemiştir. LLM aynı isteğe farklı yanıt verebildiği için kural da yeniden üretilseydi kitle habersizce değişebilirdi. Kitleyi değiştirmenin yolu isteği yeniden yazmaktır (K-013).
**Elenen:** Kuralı ve içeriği birlikte yeniden üretmek.

## K-052 Kanallar kuyruktan ayrı alınır, sıra almak diske yazmayı beklemez
2026-12-27 · Geçerli, K-040'ı tamamlar

**Karar:** Worker her kanal için ayrı alma döngüsü çalıştırır ve kanal başına aynı anda en fazla 200 mesaj işler. Biten mesajın yerine hemen yenisi alınır. `send_slots` satırını güncelleyen komut, değişikliğin diske yazılmasını beklemez.
**Neden:** Tek döngüde 429 ile duran veya çok mesajı olan kanal, işlem yerlerini doldurup diğerini bekletirdi. Bir kanalın bütün istekleri aynı satırı sırayla güncellediği için diske yazma süreleri birikiyordu: Windows'taki Docker'da yapılan ölçümde isteklerin yaklaşık dörtte biri 50 ms'yi kaçırdı, beklemeden hiçbiri kaçırmadı.
**Bedeli:** Veritabanı çökerse son sıralar unutulabilir. Worker'lar birkaç saniye ilerisi için sıra tutmuş olabilir, bu yüzden veritabanı hemen geri gelirse aynı ana iki kez sıra verilip sınır kısa süre aşılabilir. Mesajların kendi durumu yine diske yazılarak saklanır. Çöken worker'ın aldığı mesajlar, kanal başına 200'e kadar, sahiplenme bitene kadar bir dakika bekler.
**Elenen:** 50 ms'lik payı büyütmek. Hızı saniyede 90'ın altına düşürmeyi gerektirirdi.

## K-053 Gönderim zamanı içeren istek durur
2026-12-28 · Geçerli

**Karar:** "Yarın gönder", "her pazartesi" gibi ileri tarihli veya tekrarlanan gönderim istenirse akış durur ve o kısım gösterilir. "Hemen gönder" ve "indirim pazara kadar geçerli" gibi ifadeler durdurmaz.
**Neden:** Zamanlanmış gönderim kapsam dışıdır ve mesajlar onaydan hemen sonra gider. Zaman sessizce atlansaydı pazarlamacı kampanyanın yarın başlayacağını sanıp onaylayabilirdi.
**Elenen:** Zamanı yok saymak, taslakta yalnızca uyarı göstermek.

## K-054 Sıra, istek çıkmadan önce veritabanı saatiyle yeniden denetlenir
2026-12-28 · Geçerli, K-040'ı tamamlar

**Karar:** Denemeyi başlatan sorgu, sıranın veritabanı saatine göre 50 ms'den fazla geçip geçmediğine de bakar. Geçmişse istek çıkmaz, deneme sayılmaz ve mesaj yeni sıra alır. Hız saniyede 90 sıra kalır.
**Neden:** Docker'da saatin 544 ms ileri atladığı ölçüldü. Worker'lar aldıkları sırayı kendi sayaçlarıyla beklediği için yeni sıralar eskilerle üst üste bindi ve bir saniyede 143 istek çıktı. Bu sorgu her istekten önce zaten çalışıyor, ek sorgu gerekmiyor.
**Bedeli:** Büyük bir atlamada eldeki sıralar yanar. Kanal, worker'ların önceden aldığı sıralar kadar, worker başına en fazla 2-3 saniye susar. 50 ms'den küçük atlama yakalanmaz: bütün gecikmeler aynı anda en kötü değerindeyse bir saniyede en fazla 104 istek çıkabilir. 40 ms'lik atlamayla yapılan ölçümlerde en fazla 97 çıktı.
**Elenen:** Saniyede 86 sıra vermek. Küçük atlamada da hesap 100'ü aşmazdı ama her gönderim yavaşlardı.

## K-055 Süslü parantez yalnızca değişkende kullanılır
2026-12-28 · Geçerli, K-014'ü genişletir

**Karar:** Metinde `{{first_name}}` dışında, hitapta ise herhangi bir yerde `{` veya `}` varsa onay engellenir.
**Neden:** `{first_name}` gibi yanlış yazılmış bir değişken adla değiştirilmez ve bütün alıcılara olduğu gibi giderdi.
**Bedeli:** Mesajda süslü parantez hiç kullanılamaz.

## K-056 "Yeniden dene" de geçerli kuralı korur
2026-12-28 · Geçerli, K-051'i genişletir

**Karar:** Kural doğrulandıktan sonra içerik çağrısı başarısız olursa yeniden deneme yalnızca içeriği üretir. Kural yoksa veya geçersizse baştan başlar.
**Neden:** Pazarlamacı kitleyi ekranda görmüştür, kural yeniden üretilseydi habersizce değişebilirdi. Bir ücretli çağrı da eksilir.
**Elenen:** Hazırlığı her zaman baştan başlatmak.

## K-057 Eval uygulamanın kendi hazırlık akışını çalıştırır
2026-12-28 · Geçerli, K-048'i tamamlar

**Karar:** Eval kuralı ve içeriği API ile aynı kodla hazırlatır, sonucu veritabanından okur. LLM'e ulaşılamayan çalışma başarısız değil ölçülememiş sayılır, ama eval'in geçmesini engeller.
**Neden:** Prompt'u ayrıca çağıran bir eval, düzeltme isteğini ve doğrulamayı atlar ve pazarlamacının gördüğünden farklı bir şey ölçerdi. API hatası LLM'in doğruluğu hakkında bir şey söylemez, ama eksik ölçüm de geçmiş sayılamaz.

## K-058 Kampanya iptali kapsam dışı
2026-12-28 · Geçerli, K-017'nin yerine

**Karar:** Kampanya iptali eklenmeyecek.
**Neden:** K-017 kararı temel akışın bitmesine bırakmıştı. Akış bitti ve kullanıcı iptalin kapsam dışı kalmasına karar verdi.

## K-059 Veritabanı bağlantılarının sabit bir üst sınırı var
2026-12-28 · Geçerli

**Karar:** Her süreç en fazla 10, testlerdeki her havuz en fazla 4 bağlantı açar. `make test` aynı anda en fazla 2 paketi test eder.
**Neden:** pgxpool'un varsayılan sınırı çekirdek sayısıyla büyür ve PostgreSQL 100 bağlantı kabul eder. 16 çekirdekte paralel test paketleri, 32 çekirdekte API, mock provider ve 3 worker bu sayıyı aşıp "too many clients" hatası aldı.
**Bedeli:** API ve mock provider ile birlikte en fazla 7 worker çalışabilir. Daha fazlası için bu sınır veya PostgreSQL'inki değişmelidir.
**Elenen:** PostgreSQL'in sınırını yükseltmek. Havuzlar çekirdekle büyüdükçe daha büyük makinede sorun geri gelirdi.
