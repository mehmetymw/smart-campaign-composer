# Smart Campaign Composer

Pazarlamacının doğal dille yazdığı kampanya isteğini hedef kitleye ve SMS/e-posta içeriğine çeviren, onaya sunan, gönderen ve canlı izleten sistem. Gerçek kimseye mesaj gitmez, gönderim yalnızca mock mesaj provider'ına yapılır.

- [Gereksinimler](docs/requirements.md)
- [Mimari](docs/architecture.md)
- [Kararlar ve nedenleri](DECISIONS.md)
- [Kod yazma planı](docs/plan.md)

## Kullanım

> Kod parça parça yazılıyor, sıra ve durum [docs/plan.md](docs/plan.md) içinde. Şu an kurulum, health check, `make test`, kitle kuralının tamamı ve on örnek istekle uçtan uca akış (canlı içerik, taslak, düzenleme, yeniden üretme, uyarılar, onay, hız sınırıyla gönderim, yeniden deneme, canlı takip), izni geri çekme, metrics ve gerçek LLM çalışıyor. `make eval` henüz yazılmadı, onunla ilgili komutlar tasarımdır.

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

`make test` API key istemez. Testler ayrı bir veritabanı kullanır, demo verisine dokunmaz. Test veritabanı arkada açık kalır, kapatmak için `docker compose -f compose.test.yaml down` yazın. `make eval` key ister ve ücretlidir.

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
