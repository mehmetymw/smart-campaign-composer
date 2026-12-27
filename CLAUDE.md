# Smart Campaign Composer

Doğal dille yazılan kampanya isteğini kitleye ve SMS/e-posta içeriğine çeviren, onaylatan, mock provider'a gönderen ve canlı izleten sistem.

## Nereye bakılır

- [docs/requirements.md](docs/requirements.md): sistemin ne yapacağı. Bir davranıştan emin değilsen önce buraya bak.
- [docs/architecture.md](docs/architecture.md): sistemin nasıl çalıştığı. Kod yazmadan önce ilgili bölümü oku.
- [DECISIONS.md](DECISIONS.md): kararlar ve nedenleri. Bir tasarımı değiştirmeden önce ilgili kararı oku.
- [docs/plan.md](docs/plan.md): kod yazma sırası ve nerede kalındığı. Kod yazmaya buradan başla.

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
