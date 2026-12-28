# Smart Campaign Composer

Doğal dille yazılan kampanya isteğini kitleye ve SMS/e-posta içeriğine çeviren, onaylatan, mock provider'a gönderen ve canlı izleten sistem.

## Nereye bakılır

- [docs/requirements.md](docs/requirements.md): sistemin ne yapacağı. Bir davranıştan emin değilsen önce buraya bak.
- [docs/architecture.md](docs/architecture.md): sistemin nasıl çalıştığı. Kod yazmadan önce ilgili bölümü oku.
- [DECISIONS.md](DECISIONS.md): kararlar ve nedenleri. Bir tasarımı değiştirmeden önce ilgili kararı oku.
- [docs/plan.md](docs/plan.md): kodun hangi sırayla yazıldığı. Bütün parçalar bitti.

## Komutlar

| İş | `make` | Docker |
|---|---|---|
| Çalıştırma | yok | `docker compose up --build` |
| Bütün testler | `make test` | `docker compose -f compose.test.yaml run --rm --build test` |
| Test ortamını kapatma | yok | `docker compose -f compose.test.yaml down` |
| Eval | `make eval` | `docker compose -f compose.test.yaml run --rm --build eval` |

Eval gerçek LLM'i çağırır ve ücretlidir. Kullanıcıya sormadan çalıştırma.

## Mimari

`cmd/` altındaki her klasör ayrı bir programdır:

- `api`: HTTP API ve LLM çağrıları
- `worker`: kuyruktaki mesajları gönderir
- `mockprovider`: SMS ve e-posta provider'ını taklit eder
- `setup`: migration ve seed'i çalıştırıp biter
- `eval`: gerçek LLM'in doğruluğunu ölçer

`internal/` paketleri:

- `domain`: kural, içerik ve yeniden deneme kuralları, saf fonksiyonlar
- `app`: akışlar ve dış bağımlılıkların interface'leri
- `postgres`: migration, seed, sorgular ve kuyruk
- `llm`: Anthropic istemcisi, mock LLM ve prompt'lar
- `provider`: mesaj provider'ının HTTP istemcisi
- `httpapi`: API uçları, SSE ve kullanıcıya gösterilen Türkçe metinler
- `eval`: eval vakaları, karşılaştırma ve rapor
- `mockprovider`: mock provider'ın kodu
- `openfiles`: süreci çok sayıda bağlantıya hazırlar

Vue arayüzü `web/` altındadır. Hangi paketin hangisini import edebildiği mimari belgesinin 2. bölümündedir.

## Çalışma kuralları

- Belirsiz veya çelişen yerde varsayım yapma, kullanıcıya sor.
- Kararı yeni bir neden olmadan değiştirme. Değişirse eskisini silme, DECISIONS.md'nin başındaki yöntemi uygula.
- Davranışı veya kararı değiştiren commit, ilgili belgeyi de günceller.
- Testleri bağımsız sub-agent'lar yazar.
- Kod da test de kullanıcı görüp onaylamadan commit'lenmez.
- Commit'ler küçük ve İngilizce. Squash, rebase, amend ve force push yok.

## Kod kuralları

- Domain kodu PostgreSQL'i, HTTP'yi, LLM provider'ı ve mesaj provider'ını import etmez.
- `app` veritabanını, LLM'i ve mesaj provider'ını `app`'te tanımlı interface'lerle kullanır, bağlantı `main`'de kurulur. Başka yerde interface yalnızca birden fazla gerçek uygulama varsa.
- İşin kuyruktan alınması ile işlenmesi ayrı. Kafka soyutlaması yazma.
- İş kuralları belirli bir dildeki kelimelere bakmaz.

## Bu dosya

Kısa kalır. Yalnızca her oturumda gereken kurallar ve yönlendirmeler durur, ayrıntı ilgili belgeye yazılır.
