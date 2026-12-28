# Mimari

Bu belge sistemin nasıl çalışacağını anlatır. Ne yapacağı [requirements.md](requirements.md), kararların nedenleri [DECISIONS.md](../DECISIONS.md) içindedir.

## 1. Süreçler

| Servis | İşi |
|---|---|
| `web` | Vue arayüzünü sunar, `/api` isteklerini API'ye iletir |
| `api` | HTTP API, LLM çağrıları, içerik akışı, onay |
| `worker` | Kuyruktan mesaj alır ve gönderir. Sayısı artırılabilir |
| `mockprovider` | SMS ve e-posta gönderimini taklit eder |
| `db` | PostgreSQL. Uygulamanın ve mock provider'ın veritabanları ayrıdır |
| `setup` | Migration ve seed'i çalıştırıp biter |

`api`, `worker`, `mockprovider` ve `setup` aynı Go modülünden çıkar. API ile worker yalnızca veritabanı üzerinden haberleşir (K-032).

Her süreç PostgreSQL'e en fazla 10 bağlantı açar. Sınır çekirdek sayısına bağlı değildir (K-059).

## 2. Paketler

| Paket | İşi | Import edebildiği iç paketler |
|---|---|---|
| `domain` | Kural doğrulama, içerik ve oran denetimi, kişiselleştirme, yeniden deneme kararı | Yok |
| `app` | Akışlar ve interface'ler: veritabanı, LLM, mesaj provider'ı | `domain` |
| `postgres` | Migration, seed, sorgular, kuralın SQL'e çevrilmesi, kuyruktan iş alma | `app`, `domain` |
| `llm` | Anthropic ve mock LLM | `app`, `domain` |
| `provider` | Mesaj provider'ının HTTP istemcisi | `app`, `domain` |
| `httpapi` | API uçları ve SSE, pazarlamacıya gösterilen metinler (kural açıklaması, tutar yazımı, hata mesajları) | `app`, `domain` |
| `eval` | Eval vakaları, karşılaştırma ve rapor. Yalnızca `cmd/eval` kullanır (bölüm 15) | `app`, `domain` |
| `mockprovider` | Mock provider sürecinin kodu | Yok |
| `openfiles` | Süreci çok sayıda bağlantıya hazırlar. Yalnızca `worker` ve `mockprovider`'ın `main`'i kullanır (bölüm 9) | Yok |

- `domain` saf fonksiyonlardan oluşur, saati bile parametreyle alır. Ekranda ne yazacağını bilmez.
- API'nin gösterdiği bütün Türkçe metinler `httpapi/messages.go` dosyasındadır.
- Parçalar `main`'de birbirine bağlanır (K-030).
- Veritabanı interface'inin fonksiyonları iş adımlarıdır: kampanyayı onayla, mesaj al, denemeyi başlat, sonucu yaz gibi.
- Worker döngüsü mesajı alır ve `app`'teki "tek mesajı gönder" fonksiyonuna verir. Bu fonksiyon mesajın nereden geldiğini bilmez (K-001).

## 3. Segment kuralı

LLM'in ürettiği kural düz bir kriter listesidir (K-033):

```json
{
  "audience": "filtered",
  "criteria": [
    {"type": "city", "op": "in", "values": ["İstanbul"]},
    {"type": "cart_add", "op": "did", "last": {"value": 30, "unit": "day"}},
    {"type": "purchase", "op": "did_not", "last": {"value": 30, "unit": "day"}}
  ],
  "channels": null,
  "unsupported": []
}
```

| Kriter | Operatör | Değer |
|---|---|---|
| `city` | `in`, `not_in` | 81 ilden bir veya birkaçı |
| `cart_add`, `purchase` | `did`, `did_not` | İsteğe bağlı süre |
| `signup` | `did`, `did_not` | Süre |
| `total_spend` | `gt`, `gte`, `lt`, `lte` | `amount` alanında TL tutarı, isteğe bağlı süre |

- **Alanlar:** Dördü de zorunludur. Eksik alan kuralı geçersiz yapar, çünkü LLM bir şeyi atlamış olabilir. Bilinmeyen veya tekrarlanan alan da geçersizdir.
- **Birleşme:** Kriterler "ve" ile birleşir, aynı tür birden fazla kez geçebilir. Tek istisna `city in`: birden fazlası geçersizdir, şehirler tek listede durur. Listede aynı şehir iki kez geçemez.
- **Kitle:** `audience` üç değerden biridir:
  - `filtered`: En az bir kriter ister.
  - `all`: Açıkça herkes istenmiştir. Kriterle birlikte gelirse kural geçersizdir.
  - `unspecified`: İstekte kitle hiç yazmamıştır. Kriterle birlikte gelirse kural geçersizdir, tek başına gelirse akış durur.
- **Kanal:** `channels: null`, istekte kanal yazmadığı anlamına gelir. Backend iki kanalı da seçer. Diğer üç alan `null` olamaz.
- **Tutar:** 1 milyar TL'den küçük, en fazla iki ondalıklı bir JSON sayısıdır. `100.000` geçersizdir, çünkü yüz bin kastedilmiş olabilir. Backend kuruşa çevirir. `gte 0` herkesi, `lt 0` hiç kimseyi seçeceği için geçersizdir.
- **Karşılanamayan istek:** `unsupported` listesinde istekten alınan parça (`text`) ve neden kodu (`reason`) bulunur. Liste doluysa akış durur, Türkçe mesajı backend üretir. İstekteki tek kriter desteklenmiyorsa `criteria` boş kalır, bu durumda kural geçersiz sayılmaz.
- **Neden kodları:** `criterion` (bilinmeyen kriter), `vague` (ölçüsüz ifade), `period` (takvim tarihi veya günden kısa birim), `place` (ilçe, bölge, yurt dışı), `currency` (TL dışında para birimi), `either` ("veya" ile bağlanan kriterler), `channel` (SMS ve e-posta dışında kanal), `schedule` (ileri tarihli veya tekrarlanan gönderim, K-053).
- **Durma ve hata farkı:** `unsupported` ve `unspecified` kampanyayı `stopped` yapar, çünkü sorun istektedir. Geçersiz kural LLM'in hatasıdır, önce düzeltme istenir (bölüm 6).
- **Süre:** Birimler gün, hafta (7 gün), ay (30 gün) ve yıldır (365 gün). Güne backend çevirir. Tam sürenin başladığı an da dahildir. Süre en az 1, en fazla 36.500 gündür (yaklaşık 100 yıl), dışındaki değer kuralı geçersiz yapar.
- **Açıklama:** `httpapi` üretir. Her kriterin süresini yazar, süre yoksa "tüm zamanlar" der. Hafta, ay ve yılın yanına kaç gün ettiğini ekler. Harcamada `lt` ve `lte` için, o sürede hiç alışveriş yapmayanların da dahil olduğunu yazar.

**SQL:** Her kriter türünün `postgres` paketinde sabit bir SQL parçası vardır, değerler yalnızca parametre olarak girer. Önizleme sayıları ve onaydaki kitle aynı sorgu üreticisinden çıkar. Bir hesaplamadaki bütün kriterler aynı "şimdi" değerini kullanır.

## 4. Veri modeli

| Tablo | Önemli alanlar |
|---|---|
| `users` | ad, telefon, e-posta, şehir, kayıt tarihi, SMS izni, e-posta izni |
| `cart_events` | kullanıcı, zaman |
| `orders` | kullanıcı, tutar (kuruş), zaman |
| `campaigns` | istek metni, kural, seçili kanallar, hitap, önizleme sayıları, durum, durma veya hata nedeni, sürüm, hazırlık numarası ve bitiş zamanı, içeriği üreten LLM |
| `campaign_contents` | kampanya, kanal, konu, gövde, elle düzenlendi mi |
| `messages` | kampanya, kullanıcı, kanal, ad ve adres kopyası, durum, neden, son durum zamanı, deneme bilgisi |
| `send_slots` | kanal, sıradaki çıkış zamanı, duraklatma bitişi |

- Yalnızca ad ve şehir boş olabilir. Telefon `+90...` biçiminde, e-posta küçük harfle saklanır, benzersizlik buna göre çalışır.
- `messages` hem sabitlenmiş kitledir hem kuyruktur. (kampanya, kullanıcı, kanal) benzersizdir (K-034).
- Kampanya ve mesaj kimlikleri UUID'dir.
- Son metin saklanmaz, gönderirken şablon ve kopyalanan addan üretilir. İkisi de onaydan sonra değişmediği için her denemede aynı metin çıkar.
- Dashboard sayıları `messages`'tan hesaplanır, ayrı sayaç yoktur.

## 5. Kampanya durumları

| Durum | Anlamı | Sonrası |
|---|---|---|
| `preparing` | LLM kuralı ve içeriği üretiyor. Geçerli kural varsa yalnızca içeriği | `draft`, `stopped`, `failed` |
| `stopped` | Karşılanamayan istek veya belirtilmemiş kitle | Son |
| `failed` | LLM hatası, geçersiz kural, süre aşımı veya API'nin kapanması | "Yeniden dene" ile `preparing`. LLM isteği reddettiyse son |
| `draft` | Önizleme, düzenleme, onay | `approved`, "Yeniden üret" ile `preparing` |
| `approved` | Mesajlar kuyrukta veya bitti | Son |

"Yeniden üret" ve "Yeniden dene" doğrulanmış kuralı, kişi sayılarını ve kapatılan kanalları korur, kural çağrısı yapılmaz (K-051, K-056). İkisi de sürümü artırır ve eski içeriği siler.

"Gönderiliyor", "tamamlandı" ve "onaylanabilir mi" saklanmaz, her seferinde hesaplanır.

İstek metni değişmez, isteği yeniden yazmak yeni kampanya oluşturur. Sürüm numarası içerik, hitap, kanal veya kişi sayıları değiştiğinde artar. Düzenleme ve onay istekleri bu numarayı taşır, eskiyse reddedilir. Eski sürümler saklanmaz (K-035).

## 6. Hazırlık ve LLM

1. **Kural çağrısı:** Çıktı JSON şemasına bağlıdır, backend yine de baştan doğrular. Geçerliyse kitle gösterilir.
2. **İçerik çağrısı:** Kendiliğinden başlar. SMS, e-posta ve hitap tek çağrıda, etiketlerle ayrılmış düz metin olarak üretilir ve ekrana akar. Etiketler ekrana gönderilmez (K-042).

**Yanıtın okunması**

- Önce `stop_reason` kontrol edilir. Yanıt reddedildiyse veya yarıda kesildiyse çıktı kullanılmaz ve kampanya `failed` olur. Ret ayrı bir nedendir (`llm_refused`), çünkü aynı isteği yeniden denemek işe yaramaz.
- `schema_enforcement_failed` gelirse çıktı atılır, istek bir kez daha gönderilir. Bu, aşağıdaki düzeltme hakkından düşmez.
- İçerikte beklenen etiketler tam ve sırayla gelmelidir, başka metin varsa içerik geçersizdir.
- Çıktı doğrulamadan geçmezse önceki yanıt ve hatalar eklenerek bir kez düzeltme istenir. İçerikte yalnızca engeller düzelttirilir, uyarılar pazarlamacıya kalır.
- Kural yine geçersizse kampanya `failed` olur. İçerik yine geçersizse taslak engelli açılır, pazarlamacı elle düzeltir veya yeniden ürettirir (K-043). Taslakta okunabilen son yanıt durur, hiçbiri okunamadıysa metinler boştur.
- Düzeltme çağrısı hata verirse veya yanıt tamamen boşsa kampanya `failed` olur.
- Bağlantı hatası, 429 ve 5xx için yalnızca SDK'nın kendi tekrarları kullanılır.

**Süre:** Hazırlığın toplam süresi 3 dakikadır. Süre dolunca LLM isteği iptal edilir. API çökerse kampanyayı veritabanındaki bitiş zamanı kurtarır: API açılışta ve 10 saniyede bir süresi geçenleri `failed` yapar. API düzgün kapanırsa süren hazırlıkları beklemeden `failed` yapar. Her hazırlık yeni numara alır, eski veya bitmiş bir hazırlık sonucunu yazamaz.

**Model:** Varsayılan `claude-opus-5-6`, `LLM_MODEL` ortam değişkeniyle değişir. `ANTHROPIC_API_KEY` varsa gerçek LLM, yoksa mock çalışır. SDK ortamdan başka ayar okumaz. Her çağrının modeli, `stop_reason` değeri ve token sayısı loglanır, istek metni loglanmaz. Effort kodda açıkça yazılır, iki çağrıda da `medium` ile başlar.

**Prompt'lar:** `internal/llm/prompts` altındadır. Şehir ve neden kodu listeleri şemaya `domain`'den eklenir. Kural prompt'u tutarı binlik ayırıcısız yazdırır, çünkü backend `100.000` sayısını reddeder (bölüm 3).

**Güvenlik:** İstek metni talimatlardan ayrı, bir JSON alanı içinde gönderilir ve en fazla 2.000 karakterdir. LLM'in aracı, veritabanı erişimi ve kullanıcı verisi yoktur.

## 7. Onay

Tek transaction'dır:

1. Kampanya satırı kilitlenir.
2. Aynı sürüm zaten onaylanmışsa kampanyanın durumu döner. Sürüm eskiyse veya kampanya taslak değilse onay reddedilir.
3. İçerik, kanallar ve kabul edilen uyarılar kontrol edilir. Kuralları `app` bir kontrol fonksiyonu olarak verir, `postgres` yalnızca çağırır.
4. Savepoint alınır, kitle o anki saatle hesaplanıp mesaj satırları tek SQL komutuyla yazılır. Sayılar yazılan satırlardan çıkarılır.
5. Sayılar önizlemeyle aynıysa kampanya `approved` olur. Farklıysa savepoint'e dönülür, yeni sayılar ve yeni sürüm aynı transaction'da yazılır. Sayılar değişmemiş ama kimse yoksa yalnızca onay engellenir, sürüm artmaz. Kilit hiç bırakılmaz.

Onaylanmayan istek 409 döner. Arayüz mesajı gösterir ve kampanyayı yeniden okur.

**Onayı engelleyenler:** hiç kanal seçilmemesi, kimsenin mesaj alamaması, seçili bir kanalın içeriğinin veya hitabın geçersiz olması, kabul edilmemiş uyarı (K-036, K-037).

### İçerik denetimi

`domain` iki liste üretir. Engeller düzeltilmeden, uyarılar kabul edilmeden onay verilmez. Yalnızca seçili kanallara bakılır.

| Engel | Uyarı |
|---|---|
| Boş metin, konu veya hitap | İstekte yüzde biçiminde oran yok (kampanyada bir kez) |
| Hitapta `{` veya `}`, metinde `{{first_name}}` dışında `{` veya `}` | Elle düzenlenen mesajdaki oran istektekinden farklı (kanal başına) |
| Hitapla sınırı aşan metin | Hitaptaki oran istektekinden farklı |
| LLM'in yazdığı oran istektekinden farklı | |

- **Oran:** Yüzde işaretine bitişik sayı önce gelir, "2 %30" yazımında oran 30'dur. Ondalık ayırıcı nokta veya virgüldür, `%12,50` ile `12.5%` aynıdır.
- **Elle düzenlendi işareti** mesaj başınadır ve yalnızca metin gerçekten değişince konur. Aynı metni yeniden kaydetmek LLM'in yanlış oranını uyarıya çevirmez.
- **Uyarının kabulü** saklanmaz. Onay isteği sürümle birlikte kabul edilen uyarıların kimliklerini taşır, sürüm değişince yeniden kabul gerekir.

### Düzenleme

`PATCH` yalnızca değişen alanları taşır ve kampanya satırını kilitler. Geçersiz metin de kaydedilir, taslakta engel olarak görünür. Bir şey değişmediyse sürüm artmaz. Kanal seçimi değişince kişi sayıları yeniden hesaplanır. Yalnızca içeriği üretilmiş kanal seçilebilir.

## 8. Kuyruk ve gönderim

**Mesaj durumları:** `pending` ve `sending` ara durumdur. `sent`, `failed`, `skipped` ve `uncertain` son durumdur. Son üçünde neden de yazılır.

`maybe_accepted`, sonucu belirsiz bir deneme olduğunu gösterir ve silinmez.

### Bir mesajın yolu

1. **Alma:** Worker her kanalın mesajlarını ayrı alır (K-052). `FOR UPDATE SKIP LOCKED` ile boş yeri kadar, en fazla 20 mesajlık bir grup alır, 60 saniyeliğine sahiplenir ve transaction'ı kapatır. Her alışta yeni bir sahiplik numarası üretilir, sonraki bütün yazmalar bu numarayı kontrol eder.
2. **Sıra:** Kanalın sıradaki çıkış zamanı alınır ve beklenir (bölüm 9).
3. **Deneme başlangıcı:** Tek SQL komutu sahipliği, izni, kanalın durmadığını ve sıranın geçmediğini kontrol eder (bölüm 9). Deneme sayısını artırır, "istek çıkıyor" diye işaretler ve sahiplenme süresini yeniler.
4. **İstek:** Açık transaction olmadan gönderilir. HTTP zaman aşımı 10 saniyedir.
5. **Sonuç:** Sahiplik sürüyorsa yazılır.

- **Sahiplenmenin bitişi** `available_at` alanında durur. Aynı alan bekleyen mesajın ne zaman alınabileceğini de tutar, bu yüzden tek sorgu ikisini de bulur.
- **İzin yoksa** mesaj `skipped` olur, `maybe_accepted` işaretliyse `uncertain` olur.
- **Kanal durmuşsa veya sıra geçmişse** mesaj sıraya geri bırakılır.
- **Worker çökerse** süresi dolan mesajı başka bir worker alır. "İstek çıkıyor" işareti varsa `maybe_accepted` işaretlenir. Yarım kalan deneme sayılır.
- **Worker kapanırken** yeni mesaj almaz, isteği çıkmış olanları bitirir, çıkmamış olanları sıraya geri bırakır. Compose'daki kapanma süresi HTTP zaman aşımından uzundur.
- **Aynı anda işlenen mesaj:** Worker başına her kanalda en fazla 200. Biten mesajın yeri hemen dolar, bir mesaj diğerlerini beklemez. Tek worker, provider yaklaşık 2 saniyede yanıt verse bile saniyede 90 isteğe ulaşır.

### Çift gönderimi önleme

- Idempotency key, mesajın UUID'sidir ve bütün denemelerde aynıdır.
- Mock provider kabulü ve kalıcı reddi key ile kendi veritabanında saklar. Geçici hataları saklamaz.
- Aynı key aynı anda iki kez gelirse mesaj bir kez kabul edilir. Aynı key farklı içerikle gelirse hata döner.
- Sözleşme, key'in 24 saat saklandığını varsayar. Bu yüzden hiçbir mesaj ilk isteğinden 23 saat sonra denenmez (K-039).

## 9. Hız sınırı ve yeniden deneme

**Hız:** Her kanalın `send_slots` tablosunda tek satırı vardır. Worker her istekten önce bu satırı ilerletip çıkış zamanını alır, bekleme süresini veritabanı söyler. Saniyede 90 sıra verilir. Sırasını 50 ms'den fazla kaçıran istek gönderilmez, deneme sayılmaz ve yeni sıra alır.

- **Diske yazma beklenmez:** Sıra satırını güncelleyen komut `synchronous_commit = off` ile çalışır, yoksa istekler birbirini beklerken sırasını kaçırır. Bedeli, veritabanı çöküp hemen geri gelirse sınırın kısa süre aşılabilmesidir (K-052).
- **Dosya tablosu:** Linux, açık bağlantı sayısı 64, 128, 256 gibi eşikleri geçerken sürecin dosya tablosunu büyütür ve yeni bağlantıları 100 ms'ye kadar bekletir. Worker ve mock provider bu tabloyu açılışta büyütür.
- **Saat atlaması:** Worker sırasını kendi sayacıyla bekler, yeni sıralar ise veritabanının saatine göre verilir. Bu saat ileri atlarsa eski ve yeni sıralar üst üste biner. Bu yüzden izin kontrolünü yapan sorgu, sıranın veritabanı saatine göre de 50 ms'den fazla geçmediğine bakar. Geçmişse istek çıkmaz ve mesaj kuyruğa döner. Büyük bir atlamada eldeki sıralar yanar, kanal birkaç saniye durup devam eder (K-054).

Çıkış gecikmesi ve ağ farkı toplam 100 ms'yi aşmadıkça bir saniyelik pencereye en fazla 1,1 saniyelik sıra, yani 100 istek girer (K-040). 50 ms'den küçük bir saat atlaması bu payı en fazla atlama kadar aşabilir (K-054).

| Sonuç | Ne zaman | Ne yapılır |
|---|---|---|
| Kabul | 2xx | `sent` |
| Kalıcı ret | 429 dışındaki 4xx | `failed` |
| Bekle | 429 | Kanal durur, deneme sayılmaz |
| Geçici | Bağlantı hiç kurulamadı, 500, 503 | Yeniden denenir |
| Belirsiz | Zaman aşımı, kopan bağlantı, okunamayan yanıt, diğer 5xx | `maybe_accepted` işaretlenir, yeniden denenir |

- **Deneme:** En fazla 8. Aradaki beklemeler 1, 2, 4, 8, 16, 32 ve 60 saniyedir, biraz rastgelelik eklenir.
- **Bitiş:** Denemeler veya 23 saat dolunca `maybe_accepted` işaretliyse `uncertain`, değilse `failed` olur. 23 saat, 429 alsa bile ilk istekle başlar. Hiç isteği çıkmamış mesaj için süre işlemez.
- **Neden kodları:** `no_consent` (izin yok), `rejected` (kalıcı ret), `attempts_used_up` (8 deneme doldu), `expired` (23 saat doldu).
- **429:** Bütün kanalı durdurur. Sırasını almış ama çıkmamış istekler de bekler. Duran kanalın mesajları kuyruktan alınmaz, diğer kanal etkilenmez.
- **`Retry-After`:** Saniye veya HTTP tarihi olabilir, tarih yanıtın `Date` başlığına göre hesaplanır. Değer yoksa, bozuksa, sıfırsa veya geçmişteyse kanal 1 saniye durur. 1 saatten uzun değer 1 saat sayılır (K-041).

## 10. Canlı takip

**İçerik (SSE):** Üretilen metin API'nin belleğinde tutulur. Bağlanan tarayıcıya önce o ana kadarki metnin tamamı gider ve ekrandakinin yerine geçer, sonra devamı akar. Üretim bitip kampanya kaydedilince bitti bilgisi gelir. Bu süreçte üretim yoksa yanıt 204'tür, arayüz kampanyayı saniyede bir okumayı sürdürür ve üretim sürüyorsa yeniden bağlanır. LLM düşünürken bağlantı 15 saniyede bir boş sinyalle açık tutulur. Düzeltme başlarsa ekrandaki metin temizlenir. Akış bitince arayüz kampanyayı API'den yeniden okur.

`web` sunucusu bu akışı biriktirmeden ve sıkıştırmadan iletir, bunu yanıttaki `X-Accel-Buffering: no` başlığı sağlar. Yoksa metin ekrana parça parça değil topluca gelirdi. Bağlantı zaman aşımı, boş sinyalin aralığından uzundur.

**Dashboard:** Sayıları saniyede bir okur, önceki yanıt gelmeden yenisini istemez, bütün mesajlar son duruma gelince durur. Kanal başına ilerleme çubuğunu, durum sayılarını, nedenleri ve kanal durmuşsa kalan süreyi gösterir (K-044). Kampanya listesi yalnızca hazırlanan bir kampanya varken saniyede bir okunur.

**Telefon:** Dar ekranda ya açık kampanya ya da istek formuyla liste görünür. Kampanyadan listeye üstteki bağlantıyla dönülür.

## 11. API

| Uç | İşi |
|---|---|
| `POST /api/campaigns` | İstekten kampanya oluşturur |
| `GET /api/campaigns`, `GET /api/campaigns/{id}` | Liste ve ayrıntı, engeller ve uyarılarla |
| `GET /api/campaigns/{id}/stream` | İçerik akışı (SSE) |
| `PATCH /api/campaigns/{id}` | İçerik, hitap veya kanal değiştirir |
| `POST /api/campaigns/{id}/prepare` | Sürümle, yeniden dene veya yeniden üret |
| `POST /api/campaigns/{id}/approve` | Sürüm ve kabul edilen uyarılarla onaylar |
| `GET /api/campaigns/{id}/stats` | Dashboard sayıları |
| `DELETE /api/users/{id}/consents/{channel}` | İzni geri çeker, tekrarı zararsızdır |
| `GET /api/config` | Mock modu ve hazır örnek istekler |

## 12. İzleme

| Nerede | Ne verir | Kaynağı |
|---|---|---|
| API `/metrics` | Kuyruk derinliği (`campaign_queue_messages`), en eski bekleyen mesajın yaşı (`campaign_queue_oldest_waiting_seconds`), sonuçlara göre mesaj sayısı (`campaign_messages_total`) | Veritabanı |
| API `/metrics` | LLM çağrı süresi (`campaign_llm_call_seconds`), hata sayısı (`campaign_llm_errors_total`), token kullanımı (`campaign_llm_tokens_total`) | API'nin belleği |
| Worker `/metrics` | Yeniden deneme sayısı (`campaign_send_retries_total`), 429 sayısı (`campaign_provider_throttled_total`), provider yanıt süresi (`campaign_provider_response_seconds`) | Worker'ın belleği |

- Format Prometheus'tur ve resmi Go kütüphanesiyle üretilir. Kampanya kimliği ve kişisel veri bulunmaz. Bütün metrikler ilk olaydan önce de sıfır değeriyle görünür.
- Bellekteki sayılar süreç yeniden başlayınca sıfırlanır. Veritabanı kapalıyken API yalnızca LLM metriklerini verir.
- LLM hatası, eksiksiz yanıt gelmeyen çağrıdır: bağlantı veya API hatası, ret, yarıda kesilme, boş yanıt, `schema_enforcement_failed`. Yanıtın kurallara uymaması hata sayılmaz. Mock LLM'de bu metrikler sıfır kalır.
- 429 alan istek yeniden deneme sayılmaz. Yanıtı hiç gelmeyen istek yanıt süresine girmez.
- Mesajın yaşı, gönderilebilir olduğu andan itibaren sayılır. Worker durunca artar, ama kanal 429 yüzünden durunca da artar.
- Worker'ın sabit dış portu yoktur, Docker her worker'a boş bir port seçer. Böylece birden fazla worker çalışırken portlar çakışmaz.
- API ve worker'da `/health/live` sürecin ayakta olduğunu, `/health/ready` veritabanına 1 saniye içinde erişebildiğini bildirir.
- Loglar JSON'dur. Ad, telefon, e-posta ve istek metni yazılmaz (K-045). LLM'in geçersiz kuralındaki hata istekten alıntı içerebildiği için loga yalnızca kuralın geçersiz olduğu yazılır. Anthropic API'sinin kendi hata mesajı olduğu gibi yazılır.

## 13. Seed ve mock'lar

**Seed:** Yalnızca `users` tablosu boşsa ve tek transaction'da çalışır, yarım veri bırakmaz. Her kurulumda aynı 5.000 kullanıcı oluşur, tarihler kurulum anına göre hesaplanır. Dörtte biri İstanbul'dadır. İzinler: %70 iki kanal, %10 yalnızca SMS, %10 yalnızca e-posta, %10 hiçbiri. Telefonlar uydurma, e-postalar `example.com` altındadır.

Sınır durumları: boş ad, yalnızca boşluktan oluşan ad, çok uzun ad, içinde HTML veya `{{first_name}}` geçen ad, boş şehir, provider'ın geçersiz saydığı birkaç numara (`+90000` ile başlayanlar), 20 gün önce sipariş verip 5 gün önce sepete ekleyen kişi (K-046).

**Mock LLM:** Yalnızca hazır örnek istekleri tanır, arayüz bunları liste olarak gösterir. Başka istekte durur ve bunun mock modunun sınırı olduğunu söyler. Örnekler: gereksinimlerin 1. bölümündeki istek, yalnızca SMS, herkes, "İstanbul hariç", İngilizce istek, desteklenmeyen kriter, ölçüsüz ifade, kitlesi yazılmamış istek, oransız istek, ilk çıktısı geçersiz olup düzeltilen istek (K-047).

**Mock provider:** Varsayılan gecikme 50–300 ms, 5xx %3, kabulden sonra kopan bağlantı %1. 429, isteklere tek tek dağıtılmaz: isteklerin %0,2'si 429'u tetikler ve kanal 2 saniye hep 429 döner. `Retry-After` bazen saniye, bazen tarih biçimindedir. 5xx yanıtı 500, 502 veya 503 olur, 502 belirsiz sonucu dener. Değerler ortam değişkeniyle değişir (`MOCK_MIN_DELAY`, `MOCK_MAX_DELAY`, `MOCK_ERROR_RATE`, `MOCK_DROP_RATE`, `MOCK_THROTTLE_RATE`, `MOCK_THROTTLE_TIME`). Veritabanını ve tablolarını kendisi oluşturur. Kabul ettiği mesajları ve isteklerin varış zamanlarını kaydeder.

## 14. Testler

| Tür | Neyi test eder |
|---|---|
| Domain | Kural, içerik, oran, yeniden deneme kararları |
| PostgreSQL | Segment sorguları, onay, kuyruk, eşzamanlılık |
| Worker ve mock provider | Kopan bağlantı, 429, hız sınırı, istek ortasında öldürülen worker |
| LLM istemcisi | Sahte HTTP sunucusuyla `stop_reason`, yarıda kesilme, hata |
| Uçtan uca | Mock LLM ile istekten son duruma API akışı |
| Arayüz | Akış, yeniden bağlanma, eski sürüm uyarısı |

- Testler ayrı bir Compose dosyası ve ayrı bir veritabanı kullanır, demo verisine dokunmaz.
- Testlerdeki her havuz en fazla 4 bağlantı açar, aynı anda en fazla 2 paket test edilir (K-059).
- Çift gönderim testi tekrarı key'e göre değil, kampanya ve adrese göre arar. Yoksa worker'ın iki farklı key üretmesi fark edilmezdi.
- Hız sınırı testi birden fazla worker'la çalışır ve provider'daki varış zamanlarına bakar.
- Bekleme süreleri testte kısaltılabilir. Tarayıcıyla uçtan uca test yazılmaz.

## 15. Eval

32 vaka, her biri 3 kez, aynı anda en fazla 5 çalışma. Ücretlidir ve `make test`'e girmez. Vakalar ve beklenen kurallar `internal/eval/cases.go` dosyasındadır, prompt'lardaki örnekleri tekrar etmez.

- **Akış:** Her çalışma API'nin kullandığı hazırlık adımlarından geçer, düzeltme isteği de dahildir. Test sunucusunda her seferinde yeniden kurulan ayrı bir veritabanı kullanır, demo verisine dokunmaz (K-057).
- **Kural:** Beklenen kuralla aynıysa geçer, kriter sırası önemsizdir. Aynı değilse iki kural seed verisinde çalıştırılır. Aynı kullanıcılar seçiliyorsa vaka geçer ama raporda "farklı kural, aynı kitle" olarak ayrıca görünür. İki kitle de boşsa bu yolla geçmez.
- **Desteklenmeyen kısım:** Kaç kısım olduğu ve neden kodları karşılaştırılır. İstekten alınan parçanın nerede başlayıp bittiği karşılaştırılmaz, rapordan okunur.
- **Kanal:** Sonuçta seçilen kanallar birebir karşılaştırılır.
- **İçerik:** Uzunluk, oran ve değişkenleri kod, dili ayrı bir LLM çağrısı denetler. Bu çağrı beklenen dili bilmez, metinlerde gördüğü dilleri sayar. İstekte oran yoksa içerikte de olmamalıdır. Ton puanlanmaz, çıktılar rapordan okunur.
- **Eşik:** Desteklenmeyen kriter, ölçüsüz ifade veya eksik kitle ve prompt injection vakaları her çalışmada geçmelidir. Diğerlerinin toplamında en az %90.
- **Ölçülemeyen çalışma:** API hatası veya süre aşımı LLM'in yanlışı sayılmaz, raporda ayrı görünür. Böyle bir çalışma varsa eval geçmiş sayılmaz.
- **Rapor:** Kategori başına sonuç, düzeltmesiz geçme oranı, token kullanımı, model ve effort (K-048). Ekrana ve `eval-report/report.md` dosyasına yazılır, dosya Git'e girmez.
