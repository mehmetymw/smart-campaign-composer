# Smart Campaign Composer

Pazarlamacının doğal dille yazdığı kampanya isteğini hedef kitleye ve SMS/e-posta içeriğine çeviren, onaya sunan, gönderen ve canlı izleten sistem. Gerçek kimseye mesaj gitmez, gönderim yalnızca mock mesaj provider'ına yapılır.

- [Gereksinimler](docs/requirements.md)
- [Mimari](docs/architecture.md)
- [Kararlar ve nedenleri](DECISIONS.md)

## Kullanım

> Kod henüz yazılmadı. Buradaki komutlar tasarımdır, ilgili parça yazılınca denenip kesinleşecek.

Windows PowerShell'de `curl` yerine `curl.exe` yazın.

### Çalıştırma

```
docker compose up --build
```

Arayüz `http://localhost:8080` adresinde açılır. API key gerekmez: key yoksa mock LLM çalışır ve yalnızca arayüzdeki örnek istekleri tanır. Gerçek LLM için `.env.example` dosyasını `.env` olarak kopyalayıp `ANTHROPIC_API_KEY` değerini yazın.

Seed yalnızca veritabanı boşsa çalışır. Tarihleri kurulum anına göre olduğu için veri haftalar içinde eskir. Her şeyi silip baştan kurmak için önce şunu, sonra yukarıdaki komutu çalıştırın:

```
docker compose down -v
```

### Testler

| `make` | Docker karşılığı |
|---|---|
| `make test` | `docker compose -f compose.test.yaml run --rm --build test` |
| `make eval` | `docker compose -f compose.test.yaml run --rm --build eval` |

`make test` API key istemez. `make eval` key ister ve ücretlidir.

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

### Metrics

- API: `http://localhost:8081/metrics`
- Worker: Portu Docker seçer. `docker compose port --index 1 worker 9100` adresi gösterir, sonuna `/metrics` ekleyin. Birden fazla worker varsa `--index` değerini değiştirin.

En eski bekleyen mesajın yaşı sürekli artıyorsa worker durmuş veya kanal 429 yüzünden bekliyor olabilir.

## Sınırlamalar

- Bir kampanya tek dilde olur ve bütün alıcılara aynı metin gider. Kullanıcının diline göre ayrı içerik gönderilmez.
- Siparişlerde iptal ve iade yoktur. Kayıtlı her sipariş satın alma sayılır ve toplam harcamaya girer.
- Provider 1 saatten uzun bir `Retry-After` verirse 1 saat sayılır. Böylece tek bir bozuk yanıt kanalı süresiz durduramaz.
- API key varken kampanya isteğinin metni Anthropic'e gönderilir ve varsayılan model (Claude Opus 5.6) gereği orada 30 gün saklanır. Kullanıcı verisi gönderilmez, istek metnine kişisel veri yazılmamalıdır.
- Sistem tek API süreciyle çalışır, çünkü üretilmekte olan içerik o sürecin belleğinde tutulur. Worker sayısı artırılabilir.
