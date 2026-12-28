# Smart Campaign Composer

Pazarlamacının doğal dille yazdığı kampanya isteğini hedef kitleye ve SMS/e-posta içeriğine çeviren, onaya sunan, gönderen ve canlı izleten sistem. Gerçek kimseye mesaj gitmez, gönderim yalnızca mock mesaj provider'ına yapılır.

- [Gereksinimler](docs/requirements.md)
- [Mimari](docs/architecture.md)
- [Kararlar ve nedenleri](DECISIONS.md)
- [Kod yazma planı](docs/plan.md)

## Mimari

| Süreç | İşi |
|---|---|
| `web` | Vue arayüzünü sunar, `/api` isteklerini `api`'ye iletir |
| `api` | LLM'i çağırır, çıktısını doğrular, onayı alır, durumu gösterir |
| `worker` | Onaylanan mesajları kuyruktan alıp gönderir |
| `mockprovider` | SMS ve e-posta gönderimini taklit eder |
| `db` | PostgreSQL: hem veri hem kuyruk. Tabloları ve seed'i açılışta `setup` kurar |

- **Bir isteğin yolu:** `api` isteği LLM'e verir, önce kitle kuralını sonra içeriği alır ve taslağı gösterir. Pazarlamacı onaylayınca kitle sabitlenir ve her mesaj kuyruğa bir satır olarak yazılır. `worker` mesajları `mockprovider`'a gönderip sonucu aynı satıra yazar, arayüz sayıları saniyede bir yeniler.
- **LLM çıktısı:** İstek metni de LLM çıktısı da güvenilmeyen girdidir. Kural, şemaya bağlı JSON olarak alınır ve backend onu baştan doğrular. LLM çıktısı SQL olarak çalışmaz: SQL parçaları kodda sabittir, kuraldaki değerler yalnızca parametre olur.
- **İçerik neden JSON değil:** Case yapılandırılmış (JSON) çıktı istiyor, kural böyle alınıyor. İçerikte ise bilerek etiketli düz metin (`<sms>...</sms>`) seçildi, çünkü şemaya bağlı JSON büyük parçalarla geliyor ve metnin ekrana akmasına uymuyor (K-042). Backend etiketlerin tam ve sıralı olduğunu, boş metni, uzunluğu, değişkenleri ve indirim oranını denetler. Geçersiz içerik bir kez düzelttirilir, yine geçersizse pazarlamacı düzeltmeden onaylanamaz.
- **Çift gönderim:** Bir mesajın bütün denemeleri aynı idempotency key'i taşır, provider aynı key'i ikinci kez göndermez (K-002, K-039).
- **Hız sınırı:** Bütün worker'lar her istekten önce veritabanındaki ortak satırdan sıra alır. Kanal başına saniyede 90 sıra verilir, 100 istek sınırına pay kalır (K-040).
- **429:** Bütün kanal `Retry-After` kadar durur ve bu istek deneme sayılmaz (K-041).

Ayrıntılar [mimari belgesinde](docs/architecture.md), nedenler [kararlarda](DECISIONS.md).

## Kullanım

Windows PowerShell'de `curl` yerine `curl.exe` yazın.

### Çalıştırma

```
docker compose up --build
```

Arayüz `http://localhost:8080` adresinde açılır. API key gerekmez: key yoksa mock LLM çalışır ve yalnızca arayüzdeki örnek istekleri tanır. Gerçek LLM için `.env.example` dosyasını `.env` olarak kopyalayıp `ANTHROPIC_API_KEY` değerini yazın ve `docker compose up -d api` çalıştırın. Her kampanya iki ücretli çağrı yapar. Geçersiz bir yanıt için bir düzeltme çağrısı eklenebilir, "Yeniden üret" de en az bir çağrıdır.

Seed yalnızca veritabanı boşsa çalışır. Tarihleri kurulum anına göre olduğu için veri haftalar içinde eskir. Her şeyi silip baştan kurmak için önce şunu, sonra yukarıdaki komutu çalıştırın:

```
docker compose down -v
```

### Testler

| `make` | Docker karşılığı |
|---|---|
| `make test` | `docker compose -f compose.test.yaml run --rm --build test` |
| `make eval` | `docker compose -f compose.test.yaml run --rm --build eval` |

`make test` API key istemez. Testler ayrı bir veritabanı kullanır, demo verisine dokunmaz. Test veritabanı arkada açık kalır, kapatmak için `docker compose -f compose.test.yaml down` yazın.

`make eval` gerçek LLM'in doğruluğunu ölçer, key ister ve ücretlidir: 32 vaka 3'er kez çalışır. 28 Aralık 2026'daki çalıştırma yaklaşık 2,3 $ tuttu ve bir buçuk dakika sürdü. Rapor ekrana ve `eval-report/report.md` dosyasına yazılır. Demo verisine dokunmaz.

O çalıştırmanın [raporu](docs/eval-report-2026-12-28.md) ve yapıldığı [Claude oturumunun kaydı](ai-sessions/aead221c-8c9d-4455-acf1-ddb77f71f0da.jsonl) repodadır.

### Onaydan sonra izni geri çekme

Mesajlar hızlı gittiği için önce worker'ı durdurun:

1. `docker compose stop worker`
2. Arayüzden bir kampanya oluşturup onaylayın. Mesajlar sırada bekler.
3. Bekleyen bir mesajın kullanıcısını bulun:
   ```
   docker compose exec db psql -U campaign -c "SELECT user_id, channel FROM messages WHERE status = 'pending' LIMIT 1"
   ```
4. O kullanıcının iznini kapatın (`42` yerine kullanıcı, `sms` yerine kanal):
   ```
   curl -X DELETE http://localhost:8080/api/users/42/consents/sms
   ```
5. `docker compose start worker`

Dashboard'da o mesaj "izin olmadığı için atlandı" olarak görünür, provider'a gitmez.

### Provider hatalarını deneme

Mock provider isteklerin bir kısmında bilerek hata verir. Oranları değiştirmek için `.env` dosyasına yazıp `docker compose up -d mockprovider` çalıştırın:

| Değişken | Varsayılan | Anlamı |
|---|---|---|
| `MOCK_MIN_DELAY`, `MOCK_MAX_DELAY` | `50ms`, `300ms` | Yanıt süresinin alt ve üst sınırı |
| `MOCK_ERROR_RATE` | `0.03` | 5xx dönen isteklerin oranı |
| `MOCK_DROP_RATE` | `0.01` | Mesaj işlendikten sonra yanıtsız kopan bağlantıların oranı |
| `MOCK_THROTTLE_RATE` | `0.002` | Kanalı 429'a geçiren isteklerin oranı |
| `MOCK_THROTTLE_TIME` | `2s` | Kanalın 429 döndüğü süre |

Mock provider ara sıra 429 döndüğü için büyük kampanyada gönderim birkaç saniye durup kendiliğinden devam eder. "Tüm kullanıcılar" örneği (8.000 mesaj) yaklaşık 1,5 dakika sürer.

Gönderim sırasında worker'ı çökertmek için:

```
docker compose exec worker kill -ABRT 1
```

Worker kendiliğinden yeniden başlar. Yarım kalan mesajlar bir dakika "Gönderiliyor" görünür, sonra tamamlanır.

### Health check

- `http://localhost:8081/health/live`: API süreci ayakta mı
- `http://localhost:8081/health/ready`: API veritabanına erişebiliyor mu

### Metrics

- API: `http://localhost:8081/metrics`
- Worker: Her worker kendi sayılarını verir ve portunu Docker seçer. `docker compose ps worker` adresleri `127.0.0.1:55001->9100/tcp` biçiminde gösterir, örnekteki adres `http://localhost:55001/metrics` olur.

İki worker çalıştırmak için `docker compose up -d --scale worker=2` yazın. API key yokken LLM metrikleri sıfır kalır, çünkü mock LLM çağrı yapmaz.

En eski bekleyen mesajın yaşı sürekli artıyorsa worker durmuş veya kanal 429 yüzünden bekliyor olabilir.

## Sınırlamalar

- Bir kampanya tek dilde olur ve bütün alıcılara aynı metin gider. Kullanıcının diline göre ayrı içerik gönderilmez.
- Siparişlerde iptal ve iade yoktur. Kayıtlı her sipariş satın alma sayılır ve toplam harcamaya girer.
- Provider 1 saatten uzun bir `Retry-After` verirse 1 saat sayılır. Böylece tek bir bozuk yanıt kanalı süresiz durduramaz.
- API key varken kampanya isteğinin metni Anthropic'e gönderilir ve varsayılan model (Claude Opus 5.6) gereği orada 30 gün saklanır. Kullanıcı verisi gönderilmez, istek metnine kişisel veri yazılmamalıdır.
- Sistem tek API süreciyle çalışır, çünkü üretilmekte olan içerik o sürecin belleğinde tutulur. Worker sayısı artırılabilir.
- Veritabanı saati ileri atlarsa 429 sonrası bekleme erken bitebilir, çünkü beklemenin bitişi bu saate göre tutulur. Provider yine 429 dönerse kanal yeniden durur.
- Gerçek LLM bazen istekte olmayan bir koşul yazabilir. Eval'de "sepetine hiç ürün eklememiş" kitlesine "ilk alışverişin için" dedi, oysa bu kişiler daha önce alışveriş yapmış olabilir. Eval üslubu ölçmez ve bunu yakalamadı. Pazarlamacı metni onaydan önce görüp düzenleyebilir.
- Anthropic API'sinin hata mesajı loga olduğu gibi yazılır ve istekten alıntı içerebilir.
- Kapsam dışı bırakılanlar: kampanya iptali, zamanlanmış gönderim, A/B testi, CI.
