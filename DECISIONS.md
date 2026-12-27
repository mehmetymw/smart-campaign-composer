# Kararlar

Yeni bir neden olmadan karar değiştirilmez. Değişirse eski kayıt silinmez: durumu "K-xxx ile değişti" yapılır ve yeni karar, değişme nedeniyle birlikte sona eklenir.

Henüz teyit edilmemiş öneriler burada değil, [docs/requirements.md](docs/requirements.md) içinde **[T]** işaretiyle durur.

## K-001 Kuyruk PostgreSQL'de, Kafka yok
2026-12-27 · Geçerli

**Karar:** Kuyruk PostgreSQL üzerinde olacak. İşin kuyruktan alınması ile işlenmesi ayrı duracak, Kafka için soyutlama yazılmayacak.
**Neden:** Kanal başına saniyede 100 mesaj için Kafka gereksiz. Alma ve işleme ayrı olursa ileride Kafka'ya geçişte işleme mantığı değişmez.

## K-002 Çift gönderim, provider'ın idempotency key desteğiyle önlenir
2026-12-27 · Geçerli

**Karar:** Mock provider aynı key ile gelen ikinci isteği yeniden göndermez.
**Neden:** Provider mesajı kabul edip yanıt veremeden bağlantı kopabilir. Gönderen taraf bu durumda mesajın gidip gitmediğini tek başına bilemez.
**Elenen:** Key desteği olmadan sonucu belirsiz mesajı hiç denememek. Çift gönderimi önler ama mesaj kaybettirir.

## K-003 Eval, testlerden ayrı çalışır
2026-12-27 · Geçerli

**Karar:** `make test` eval altyapısını mock ile test eder. LLM doğruluğunu key isteyen `make eval` ölçer.
**Neden:** `make test` key istememeli, mock LLM'e karşı yapılan ölçüm ise gerçek LLM hakkında bir şey söylemez.

## K-004 Karakter sınırı son metne uygulanır, aşan kişiye yedek metin gider
2026-12-27 · Geçerli, K-025 ile tamamlandı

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
2026-12-27 · Geçerli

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
2026-12-27 · Geçerli

**Karar:** Kanal başına en fazla 100 istek. Bütün worker'lar, kampanyalar ve tekrar denemeler toplama dahildir.
**Neden:** Ortalama veya takvim saniyesi üzerinden sayılırsa saniye sınırında kısa sürede 200 istek çıkabilir.

## K-012 Provider'ın kabulü son durumdur
2026-12-27 · Geçerli

**Karar:** Provider kabul edince mesaj "gönderildi" olur, teslim raporu kapsam dışıdır. Geçici hatalar sınırlı sayıda denenir, kalıcı hatalar denenmez.
**Neden:** Mock provider'da gerçek teslim yoktur. Kalıcı hatayı denemek yalnızca hız kotasını harcar.

## K-013 İçerik elle düzenlenir, kural düzenlenmez
2026-12-27 · Geçerli

**Karar:** Kitleyi değiştirmek isteyen isteği yeniden yazar. Onay, ekranda görülen sürüme bağlıdır.
**Neden:** Kitlenin tek kaynağı istek metni olur ve arayüze kural düzenleyici gerekmez. Sürüme bağlı onay, görülmemiş bir içeriğin gönderilmesini önler.
**Elenen:** Kuralı arayüzden düzenletmek.

## K-014 Tek değişken `first_name`
2026-12-27 · Geçerli

**Karar:** İzinli değişkenler kodda tek listede durur, listede olmayan reddedilir.
**Neden:** Şimdilik fazlası gerekmiyor, tek liste sonradan eklemeyi kolaylaştırır.
**Elenen:** `city` değişkenini de baştan desteklemek.

## K-015 Kullanıcı verisi LLM'e gitmez
2026-12-27 · Geçerli

**Karar:** LLM'e yalnızca kampanya isteği ve desteklenen alanların tanımı gönderilir.
**Neden:** Kural ve şablon üretmek için kişisel veri gerekmez. Gönderilmeyen veri, prompt injection ile de sızdırılamaz.

## K-016 Mock LLM'e sessizce geçilmez
2026-12-27 · Geçerli

**Karar:** Key yoksa mock çalışır ve arayüzde belirtilir. Key varken API hata verirse hata gösterilir.
**Neden:** Sessiz geçişte pazarlamacı mock içeriği gerçek LLM çıktısı sanıp onaylayabilir.

## K-017 Kampanya iptali ertelendi
2026-12-27 · Geçerli

**Karar:** İptal şu an kapsam dışı, temel akış bitince vakit kalırsa eklenir. Mesaj durumları bunu zorlaştırmayacak şekilde tasarlanır.
**Neden:** Öncelik temel akışta.

## K-018 İndirim oranı denetlenir
2026-12-27 · Geçerli, K-024 ile genişletildi

**Karar:** LLM istektekinden farklı bir oran yazarsa içerik geçersizdir. Pazarlamacı elle değiştirirse sistem uyarır, engellemez.
**Neden:** LLM'in yanlış yazdığı oran, verilmemiş bir indirimi vaat eder. Pazarlamacı ise oranı bilerek değiştirebilir, son söz onundur.

## K-019 Demo sınırları
2026-12-27 · Geçerli, "mesajlar Türkçe" kısmı K-023 ile değişti

**Karar:** Login ve roller yok. İzin, arayüzden ve API'den geri çekilebilir. E-posta düz metin, seed yaklaşık 5.000 kullanıcı, dashboard gecikmesi en fazla 2 saniye. Arayüz, mesajlar ve belgeler Türkçe, kod ve commit'ler İngilizce.
**Neden:** İzin geri çekmenin gönderim sırasında gösterilebilmesi gerekiyor. 5.000 kişi, hız sınırı altında canlı takibi izlemeye yetecek kadar uzun sürer.

## K-020 Arayüzden kanal kapatılır, eklenmez
2026-12-27 · Geçerli

**Karar:** Pazarlamacı seçili kanalı kapatabilir. İstekte olmayan kanalı eklemek için isteği yeniden yazar.
**Neden:** İçerik yalnızca seçili kanallar için üretilir, sonradan eklenen kanalın içeriği olmaz.

## K-021 Eksik veya ölçüsüz istek tahminle doldurulmaz
2026-12-27 · Geçerli

**Karar:** İstekte süre yoksa kriter tüm zamanları kapsar. "Çok harcayan" gibi ölçüsüz ifadede veya kitle hiç yazılmamışsa akış durur. Açıkça herkes istenmişse tüm kullanıcılar hedeflenir. "Son N gün", hesaplama anından geriye N×24 saattir.
**Neden:** K-009'un devamı: LLM pazarlamacının yazmadığı bir sayı veya kitle uydurmamalı.

## K-022 Kriterler "ve" ile birleşir, şehir hariç tutulabilir
2026-12-27 · Geçerli, K-010'u genişletir

**Karar:** "Veya" yalnızca şehirler arasındadır. "İstanbul hariç" gibi istekler desteklenir.
**Neden:** Düz bir kriter listesini doğrulamak ve okunur biçimde açıklamak, iç içe mantıktan çok daha kolaydır. Şehir hariç tutma bu yapıyı bozmaz.
**Elenen:** Hariç tutmayı desteklememek, serbest "ve/veya" ağacı.

## K-023 İş kuralları dile bağlı değildir
2026-12-27 · Geçerli, K-019'un "mesajlar Türkçe" kısmını değiştirir

**Karar:** İstek başka dilde yazılabilir, içerik isteğin dilinde üretilir. Hiçbir iş kuralı belirli bir dildeki kelimelere bakmaz. Arayüz Türkçe kalır. Arayüz çevirisi, kişiye göre dil ve bir kampanyada birden fazla dil kapsam dışıdır.
**Değişme nedeni:** Mesaj dilini Türkçeye sabitlemek gereksiz bir sınırdı. Kelimeye bakan kurallar her yeni dilde yeniden yazılmak zorunda kalırdı.

## K-024 Oran, kelimeyle değil biçimle denetlenir
2026-12-27 · Geçerli, K-018'i genişletir

**Karar:** Yalnızca `%30` / `30%` biçimi tanınır. İstekte oran varken içerikteki oran farklıysa veya hiç yoksa içerik geçersizdir. İstekte oran bulunamazsa sistem engellemez, uyarır ve uyarıyı ayrıca onaylatır. Uyarı indirimsiz kampanyalarda da çıkar.
**Neden:** Biçim denetimi her dilde çalışır (K-023). İstekteki oran "yarı fiyatına" gibi yazılmış olabilir, bu yüzden bulunamaması hata sayılmaz ama insan gözü gerektirir.
**Elenen:** İstekte oran yokken içerikte oran bulunmasını geçersiz saymak.

## K-025 Yedek, ayrı bir metin değil hitaptır
2026-12-27 · Geçerli, K-004'ü tamamlar

**Karar:** Yedek, yalnızca `{{first_name}}` yerine geçen bir hitaptır ("Değerli müşterimiz" gibi). LLM içerikle birlikte kampanyanın dilinde üretir, pazarlamacı değiştirebilir. İsim boşsa veya isimle sınır aşılıyorsa kullanılır. Hitapla da sınır aşılıyorsa onay engellenir.
**Neden:** Pazarlamacı tek bir metni okuyup onaylar, iki metnin birbirinden farklılaşma riski olmaz. Koda gömülü hitap ise tek dile bağlı kalırdı (K-023).
**Elenen:** Değişkensiz, ayrı bir yedek metin.

## K-026 "Sonucu belirsiz" ayrı bir durumdur
2026-12-27 · Geçerli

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
