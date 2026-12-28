# Kod yazma planı

Yeni oturum buradan başlar: sıradaki işaretsiz parçayı bul, o parçanın atıf yaptığı mimari bölümlerini oku.

## Çalışma yolu

1. Parçanın kodu yazılır ve çalıştırılarak denenir.
2. Testleri, gereksinimlere ve fonksiyon imzalarına bakan bağımsız bir sub-agent yazar. Hata çıkarsa test gevşetilmez, kod düzeltilir.
3. Parçanın sonunda durulur ve kullanıcıya nasıl deneyeceği yazılır.
4. Kullanıcı kodu ve testleri onaylayınca ikisi de küçük commit'lere bölünüp `main`'e kaydedilir. Onaydan önce hiçbir şey commit'lenmez.
5. Parça bu dosyada işaretlenir.

Ücretli LLM çağrılarından (9. parçadaki deneme, 11. parçadaki `make eval`) önce kullanıcıya sorulur.

## Oturumlar

Birbirine bağlı parçalar aynı oturumda yapılır. Context dolmaya başlarsa parça bitince daha erken bölünür.

| Oturum | Parçalar | Konu |
|---|---|---|
| 1 | 1, 2, 3 | İskelet ve ilk uçtan uca akış |
| 2 | 4, 5 | Gönderim |
| 3 | 6, 9 | Kural ve gerçek LLM |
| 4 | 7, 8 | İçerik ve canlı akış |
| 5 | 10, 11 | Takip, eval, kapanış |

9. parça 7 ve 8'den önce yapılır. Bu yüzden gerçek LLM'in içeriği 9. parçada yalnızca o ana kadar yazılmış kurallarla denetlenir ve ekrana akmaz. İçerik kuralları 7'de, akış ve düzeltme isteği 8'de iki LLM'e birden bağlanır.

## Parçalar

### [x] 1. İskelet ve seed

- **Yazılacak:** Compose, `setup` (tablolar ve 5.000 kullanıcı), `api` ve health uçları, boş `web` sayfası, test ortamı, `Makefile` (mimari 1, 4, 13)
- **Karşıladığı:** SIS-1, 3, 5, 6; GON-3; TKP-5; K-005, 007, 019, 032, 046
- **Bitti:** Sistem `.env` olmadan açılır. Yeniden başlatınca veri çoğalmaz.
- **Testler:** seed sayısı, dağılımı ve tekrarı, benzersizlik, veritabanı kapalıyken health

### [x] 2. İstekten taslağa

- **Yazılacak:** Mock LLM'de yalnızca gereksinimlerin 1. bölümündeki istek; şehir, sepet ve satın alma kriterleri; kuralın doğrulanması, açıklaması ve SQL'i; hazır içerik; sade arayüz (mimari 2, 3, 11)
- **Karşıladığı:** KIT-1, 8, 9, 11; LLM-2, 8; K-029, 030, 047
- **Bitti:** Örnek istek yazılınca kural açıklaması, üç sayı ve içerik görünür.
- **Testler:** kural doğrulama, gerçek PostgreSQL'de kitle, "20 gün önce sipariş, 5 gün önce sepet" kişisi, paket import kuralları

### [x] 3. Onaydan gönderime: ilk uçtan uca akış

- **Yazılacak:** Onay transaction'ı, `worker`, her mesajı kabul eden `mockprovider`, basit durum sayıları, `api` ve `worker` için Compose'da `restart: unless-stopped` (mimari 7, 8). Kampanya sayfası açılışta API'ye ulaşamazsa yeniden dener, kampanya bulunamadıysa durur
- **Karşıladığı:** ONY-1–6; KAN-3, 5; GON-1, 4; TKP-1; SIS-2; K-001, 008, 027, 028, 034, 036
- **Bitti:** Örnek istek onaylanır ve bütün mesajlar "gönderildi" olur. Çöken `api` ve `worker` kendiliğinden kalkar, `docker compose stop worker` ile durdurulan worker kapalı kalır.
- **Testler:** çift onay, eski sürüm, sayı değişince yeniden onay, boş kitle, uçtan uca API akışı, kampanya sayfasının bağlantı hatasında yeniden denemesi
- **Bu parçada olmayanlar:** Yeniden deneme yok, yanıtı alınamayan mesaj "sonucu belirsiz" olur. Worker istek ortasında çökerse veya sonucu veritabanına yazamazsa o mesajlar "gönderiliyor"da kalır. İkisi de 4. parçada, hız sınırı 5. parçada çözülür.

### [x] 4. Gönderim güvenilirliği

- **Yazılacak:** Süreli sahiplenme, idempotency key'in saklanması, yeniden deneme, belirsiz sonuç, izin geri çekme ucu, provider hataları, `mockprovider` için de `restart: unless-stopped` (mimari 8, 9, 13)
- **Karşıladığı:** GON-2, 5, 7, 9, 10; KAN-4, 6; TKP-2, 6; K-002, 012, 026, 039, 050
- **Bitti:** Gönderim sırasında worker öldürülür, hiçbir mesaj kaybolmaz veya iki kez gitmez.
- **Testler:** kabulden sonra kopan bağlantı, istek ortasında öldürülen worker, geç dönen worker, 8 deneme ve 23 saat sınırı, izin çekme
- **Risk:** Testler tek container'da çalışır, worker ayrı süreç olarak başlatılıp öldürülmelidir. Önce bu denenir.

### [x] 5. Hız sınırı ve 429

- **Yazılacak:** `send_slots`, kanalı durdurma, `Retry-After` (mimari 9). Worker şu an 20 mesaj alıp hepsinin bitmesini bekliyor, tek yavaş yanıt diğerlerini de bekletiyor. Biten mesajın yerine hemen yenisi alınacak
- **Karşıladığı:** GON-6, 8; K-011, 040, 041
- **Bitti:** Birden fazla worker varken hiçbir 1 saniyelik pencerede kanal başına 100 istek aşılmaz.
- **Testler:** provider'daki varış zamanları, saniye ve tarih biçimli `Retry-After`, bozuk ve çok uzun değerler, provider yavaş yanıt verirken worker'ın 20'lik grubun bitmesini beklememesi, veritabanı saati atlayınca da sınırın aşılmaması
- **Risk:** 50 ms'lik pay Windows'taki Docker'da dar gelebilir. Parça küçük bir ölçümle başlar.

### [x] 6. Kuralın tamamı

- **Yazılacak:** Harcama, kayıt tarihi, "hariç", süre birimleri, kanal çıkarma, durma nedenleri, kitle ve kanalla ilgili mock örnekleri (mimari 3, 13)
- **Karşıladığı:** KIT-2–7, 10; KAN-1; K-006, 009, 010, 021, 022, 033
- **Bitti:** Kitle ve kanalla ilgili her hazır örnek beklenen kitleyi verir veya doğru nedenle durur.
- **Testler:** her kriter ve operatör, geçersiz kural türleri, bilinmeyen şehir, "şu kadardan az harcayan" açıklaması

### [x] 7. İçerik kuralları ve düzenleme

- **Yazılacak:** Uzunluk, değişken, hitap ve oran denetimi; düzenleme; kanal açma ve kapama; uyarı kutuları (mimari 5, 7)
- **Karşıladığı:** ICR-1–8, 12; ICR-10'un düzenleme kısmı; KAN-2; K-004, 013, 014, 018, 020, 024, 025, 035, 037, 038, 049
- **Bitti:** Uzun metin onayı engeller. Elle değiştirilen oran, uyarı kabul edilmeden onaylanamaz.
- **Testler:** sınırdaki uzunluklar, oran yazımları, boş, uzun ve HTML içeren adlar, iki sekmede düzenleme

### [x] 8. Canlı içerik ve hazırlık süreci

- **Yazılacak:** SSE, düzeltme isteği, 3 dakika sınırı, yeniden dene ve yeniden üret (mimari 5, 6, 10)
- **Karşıladığı:** ICR-9; ICR-10'un yeniden üretme kısmı; LLM-7; K-043, 044, 051
- **Bitti:** Metin parça parça akar, sayfa yenilenince kaldığı yerden sürer. API öldürülürse kampanya takılı kalmaz. "Yeniden üret" kuralı değiştirmez.
- **Testler:** yeniden bağlanma, süre aşımı, eski hazırlığın sonuç yazamaması, yeniden üretimde kuralın korunması
- **Risk:** `web` sunucusu metni biriktirirse akış görünmez. Önce sahte metinle denenir.
- **Sorulacak:** Kural geçerliyken içerik çağrısı başarısız olursa "Yeniden dene" de kuralı korusun mu?

### [x] 9. Gerçek LLM

- **Yazılacak:** Anthropic istemcisi, iki çağrının prompt'ları, `.env.example` (mimari 6)
- **Karşıladığı:** LLM-1, 3, 4, 5; ICR-11; K-015, 016, 023, 031, 042
- **Bitti:** Örnek istek gerçek modelle çalışır. Bu deneme ücretlidir.
- **Testler:** sahte sunucuyla ret, yarıda kesilme, 429 ve 5xx; key varken mock'a geçilmemesi
- **Risk:** Belgedeki `schema_enforcement_failed`, model adı ve 30 gün saklama bilgisi önce resmi belgeden doğrulanır.

### [x] 10. Dashboard ve metrics

- **Yazılacak:** Saniyelik yenileme, nedenler, kanalın kalan bekleme süresi, `/metrics`, kişisel veri içermeyen loglar (mimari 10, 12)
- **Arayüz düzenlemesi:** Listede tarih ve kişi sayısı, renkli durum etiketleri, SMS ve e-posta önizlemesi, ilerleme çubuğu, mobil görünüm. UI kütüphanesi eklenmez. Başlamadan önce taslak kullanıcıya gösterilir.
- **Karşıladığı:** TKP-3, 4; K-045
- **Bitti:** Değişiklik en geç 2 saniyede ekranda görünür, iki worker ayrı ayrı izlenir.
- **Testler:** sayıların doğruluğu, istenen metriklerin varlığı, loglarda kişisel veri olmaması

### [ ] 11. Eval ve kapanış

- **Yazılacak:** Yaklaşık 30 vaka, karşılaştırma ve rapor, eval kodunun yerinin mimarideki paket tablosuna eklenmesi, sıfırdan kurulum denemesi (mimari 15)
- **Karşıladığı:** LLM-6; SIS-4; K-003, 048
- **Bitti:** Rapor K-048'deki eşikleri karşılar. `make eval` ücretlidir.
- **Testler:** eval altyapısı mock ile. Vakaları ve beklenen kuralları da kullanıcı onaylar.

Kampanya iptali (K-017) plana dahil değildir, sonunda ayrıca konuşulur.

## README komutları

README'deki "Kullanım" bölümünün başındaki not, henüz denenmemiş komutları sayar. 11. parçada tamamen kalkar.

| Komut | Kesinleştiği parça |
|---|---|
| `docker compose down -v`, `make test` ve Docker karşılığı | 1 |
| `docker compose up --build` ile tam akış | 3 |
| İzni geri çekme adımları | 4 |
| `.env` ile gerçek LLM | 9 |
| Metrics adresleri | 10 |
| `make eval` ve Docker karşılığı | 11 |
