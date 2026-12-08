# Pulse — Device Registry

Bir organizasyona bağlı cihazları kaydeden, heartbeat'lerini takip eden ve heartbeat'i kesilen cihazları arka planda `offline` olarak işaretleyen bir Go servisi.

## Çalıştırma

### Servis

Gereken tek şey Docker:

```sh
docker compose up --build
```

Compose üç servisi sırayla başlatır:

1. `db`: Postgres 17. Healthcheck ile bağlantı kabul ettiği doğrulanır.
2. `migrate`: Migration'ları uygular ve çıkar.
3. `app`: Yalnızca migration başarıyla biterse başlar. `http://localhost:8080` adresinden yayın yapar.

Postgres'e bilgisayardan `localhost:5433` ile bağlanılabilir. Yerelde zaten 5432'de çalışan bir Postgres varsa çakışma olmaz.

Org'lar seed migration ile gelir (bkz. [Varsayımlar](#varsayımlar)). Örnek istekler:

```sh
ORG=00000000-0000-0000-0000-000000000001

# Cihaz kaydet
curl -X POST localhost:8080/orgs/$ORG/devices \
  -H 'Content-Type: application/json' \
  -d '{"name":"build-server-01","platform":"linux"}'

# Listele / tek cihaz / sil
curl localhost:8080/orgs/$ORG/devices
curl localhost:8080/orgs/$ORG/devices/<deviceID>
curl -X DELETE localhost:8080/orgs/$ORG/devices/<deviceID>

# Heartbeat
curl -X POST localhost:8080/orgs/$ORG/devices/<deviceID>/heartbeat
```

Hatalar her zaman aynı gövdeyle döner:

```json
{ "error": { "code": "device_limit_reached", "message": "org has reached its device limit" } }
```

| Durum | HTTP | `code` |
|---|---|---|
| Geçersiz UUID, bozuk JSON, boş `name`/`platform` | 400 | `invalid_input` |
| Org yok | 404 | `org_not_found` |
| Cihaz yok ya da başka bir org'a ait | 404 | `device_not_found` |
| İsim org içinde zaten var | 409 | `name_taken` |
| Org cihaz limitine ulaştı | 409 | `device_limit_reached` |

Servis `SIGINT`/`SIGTERM` aldığında yeni istek kabul etmeyi bırakır, devam eden istekleri bitirir, arka plan işinin durmasını bekler ve sonra kapanır (`docker compose down` ya da Ctrl+C).

### Testler

```sh
go test -race ./...
```

Docker dışında bir şey gerekmez. Testler [testcontainers](https://golang.testcontainers.org/) ile kendi Postgres container'larını başlatır, gerçek migration'ları uygular ve bitince container'ı siler. Compose'un ayakta olmasına gerek yoktur.

Testler iş kurallarını gerçek veritabanına karşı sınar: isim benzersizliği (büyük/küçük harf ve eşzamanlı istekler dahil), cihaz limiti (20 eşzamanlı istekte tam 5 kayıt), 60 saniye eşiği (59 sn online kalır, 61 sn offline olur), worker'ın context iptal edilince durması, org'lar arası izolasyon ve HTTP hata kodları. Hata yönetimi de ayrıca test edilir: beklenmeyen hatalar ve panic'ler tutarlı bir `500 internal_error` gövdesiyle döner, iç hata detayı istemciye sızmaz.

### Docker olmadan yerelde

`server.dev.yml`, `localhost:5432`'deki bir Postgres'e bağlanır:

```sh
make migrate-up   # migration'ları uygular
make run          # servisi başlatır
```

Başka bir config dosyası için: `make run CONFIG=baska.yml`.

### Konfigürasyon

| Alan | Varsayılan | Açıklama |
|---|---|---|
| `device.max_per_org` | `5` | Bir org'un sahip olabileceği en fazla cihaz sayısı |
| `device.offline_after` | `60s` | Bu süre boyunca heartbeat göndermeyen cihaz `offline` olur |
| `device.check_interval` | `10s` | Arka plan işinin kontrol aralığı |

Değerler geçersizse (sıfır, negatif ya da eksik) servis açılışta hangi alanın hatalı olduğunu söyleyerek durur.

## Teknoloji seçimi

### HTTP: Fiber v3

**Neden:** Hafif, routing ve middleware API'si sade. Merkezi bir hata işleyicisi (`ErrorHandler`) sunduğu için handler'lar sadece `error` döner. Hatanın HTTP koduna ve JSON gövdesine çevrilmesi tek bir yerde ([internal/httpx/errors.go](internal/httpx/errors.go)) yapılır.

**Maliyeti:**
- Fiber `net/http` değil, fasthttp üzerine kurulu. Standart `http.Handler` middleware'leri (OpenTelemetry, ekosistemdeki hazır middleware'ler) doğrudan takılamaz. HTTP testleri `httptest.NewRecorder` yerine Fiber'ın `app.Test`'i ile yazılır.
- fasthttp istek arabelleklerini yeniden kullanır. `c.Params()` ya da `c.Body()`'den gelen bir değer handler bittikten sonra da saklanacaksa kopyalanması gerekir. Bu servisteki değerler hemen `uuid.Parse` ya da `json.Unmarshal` ile kopyalandığı için sorun çıkmıyor, ama dikkat isteyen bir nokta.
- v3 yeni bir major sürüm olduğu için internetteki örneklerin çoğu v2'ye ait ve API'ler farklı.

### Veritabanı: pgx v5 (düz SQL)

**Neden:** Sorgu sayısı az ve her sorgu tam olarak ne yaptığı görülecek şekilde elle yazılmış. Postgres'e özgü özellikler doğrudan kullanılıyor: `RETURNING`, `SELECT ... FOR UPDATE`, partial index, `make_interval`. Ayrıca unique violation, constraint adına göre (`pgconn.PgError`) yakalanıp `name_taken` hatasına çevriliyor. Satırları struct'a eşlemek için `pgx.RowToStructByName` yeterli.

**Maliyeti:**
- SQL derleme zamanında kontrol edilmiyor. Bir yazım hatası, ancak o sorgu çalıştığında Postgres'ten syntax error olarak döner. Geliştirme sırasında heartbeat sorgusunda bunu yaşadım (`status 'online'`, `= &2`). Bu yüzden testlerin gerçek veritabanına karşı çalışması önemli.
- Kolon listeleri ve scan kodu elle yazılıp tekrarlanıyor.

### Mimari: katmanlı yapı

`handler → service → repository` katmanları:

- **Handler:** Sadece HTTP ile ilgilenir: parametreleri parse eder, yanıtı yazar.
- **Service:** İş kurallarını uygular. Cihaz limiti kontrolü burada, bir transaction içinde yapılır.
- **Repository:** Sadece SQL çalıştırır.

**Neden:** Bu yapıyı daha önce kullandım ve kullanışlı buluyorum. Her katmanın tek bir sorumluluğu olduğu için bir değişikliğin nereye yapılacağı belli. Yeni bir iş kuralı service'e, yeni bir sorgu repository'ye, yeni bir endpoint handler'a girer. Her katman kendi başına okunup test edilebilir.

**Maliyeti:** Bu boyutta bir servis için fazladan dosya ve tekrar getiriyor. Service'teki metotların çoğu (`GetAll`, `GetById`, `DeleteByID`, `Heartbeat`) repository'yi doğrudan çağırıyor. Gerçek bir iş kuralı taşıyan tek metot `Create`. Daha sade bir alternatif, handler'ların SQL'i doğrudan çalıştırmasıydı. Ama cihaz limiti gibi transaction gerektiren bir kuralın HTTP kodunun içinde durmasını istemedim. Servis büyüdükçe bu katmanların değeri artar.

Transaction context üzerinden taşınır ([internal/database/tx.go](internal/database/tx.go)). Service, `TxManager.WithinTx` ile bir transaction açar. Repository `conn(ctx)` ile context'te bir transaction varsa onu, yoksa pool'u kullanır. Böylece service katmanı pgx'i hiç görmez. İkisini ortak bir arayüzün (`DBTX`) arkasına koymak gerekiyor, çünkü pool ve transaction farklı tiplerde.

### Eşzamanlılık

- **Cihaz limiti:** `COUNT` ardından `INSERT` tek başına güvenli değildir. İki istek aynı anda 4 sayıp ikisi de ekleyebilir. Bu yüzden service, transaction içinde önce org satırını `SELECT ... FOR UPDATE` ile kilitler. Aynı org'a gelen kayıt istekleri sıraya girer, farklı org'lar birbirini beklemez. Kilit kaldırıldığında eşzamanlılık testinde 20 istekten 10-12'si limiti aşıyor. Kilitle her zaman tam 5'i geçiyor.
- **İsim benzersizliği:** Uygulamada kontrol edilmez, `(org_id, lower(name))` üzerindeki unique index ile veritabanında uygulanır.
- **Heartbeat ve worker aynı satıra yazarsa:** Postgres iki UPDATE'i sıraya koyar. READ COMMITTED seviyesinde bekleyen UPDATE, kilidi aldığında `WHERE` koşulunu satırın güncel hali üzerinde yeniden değerlendirir. Heartbeat önce yazdıysa worker'ın `last_seen_at < now() - 60s` koşulu artık sağlanmaz ve cihaz offline yapılmaz. Worker önce yazdıysa heartbeat cihazı hemen tekrar online yapar. Bunun için worker'ın koşulu ayrı bir `SELECT`'te değil, UPDATE'in kendi `WHERE`'inde tutuluyor.

## Varsayımlar

Case dokümanında net olmayan noktalarda yaptığım varsayımlar:

### Org'lar

- **Org'lar seed migration ile oluşturulur.** Org yönetimi kapsam dışı olduğu için `migrations/00003_seed_orgs.sql` sabit ID'li 5 org ekler (`00000000-0000-0000-0000-000000000001` … `…005`). API'yi denerken bu ID'ler doğrudan kullanılabilir.
- **Seed her ortamda çalışır.** Migration olduğu için `migrate-up` hangi ortamda çalıştırılırsa org'lar orada da oluşur. Org'ların sisteme girmesinin tek yolu bu olduğu için bunu kabul edilebilir buldum. Gerçek bir sistemde seed, yalnızca geliştirme ortamında çalışan ayrı bir adım olurdu.
- **Org silinirse cihazları da silinir** (`ON DELETE CASCADE`). Org silme API'si olmadığı için pratikte yalnızca seed geri alındığında (`migrate-down`) tetiklenir.
- **Olmayan bir org'un cihaz listesi `200 []` döner.** Listeleme org'un var olup olmadığını ayrıca kontrol etmez. Kayıt (`POST`) ise org yoksa `404 org_not_found` döner.

### Cihazlar

- **ID'ler UUID'dir ve veritabanı üretir** (`gen_random_uuid()`).
- **Cihaz adı org içinde büyük/küçük harf duyarsız olarak benzersizdir.** `Build-01` varken aynı org'a `build-01` eklenemez. Kullanıcı açısından bunlar aynı cihaz gibi görüneceği için duyarsız olanı seçtim. Kural `(org_id, lower(name))` üzerindeki unique index ile veritabanında uygulanır, böylece eşzamanlı isteklerde de geçerlidir.
- **`name` ve `platform`'un başındaki ve sonundaki boşluklar kırpılır,** boş kalırlarsa istek reddedilir. `" build-01 "` ile `build-01` aynı isim sayılır.
- **Yeni kaydedilen cihaz `offline` başlar ve `last_seen_at` alanı `null` olur.** Kayıt işlemi heartbeat sayılmaz. Cihaz ilk heartbeat'ini gönderdiğinde `online` olur.
- **`status` yalnızca `online` veya `offline` olabilir.** Bu, veritabanında bir `CHECK` constraint ile de korunur.
- **Başka bir org'a ait cihaz `404 device_not_found` döner.** Her sorgu `org_id` ile filtrelenir. `403` yerine `404` seçtim, böylece bir cihaz ID'sinin başka bir org'da var olup olmadığı dışarıya sızmaz.

### Heartbeat ve offline

- **Heartbeat `200` ile güncel cihazı döner.** `UPDATE ... RETURNING` satırı zaten getirdiği için istemci yeni `status` ve `last_seen_at` değerlerini ek bir istek atmadan görür. Heartbeat tek bir sorgudur, önce cihazı aramak için ayrı bir `SELECT` yapılmaz. Hiç satır güncellenmezse cihaz bulunamamış demektir ve `404` döner.
- **Zaman veritabanından gelir.** `last_seen_at` için `now()` kullanılır ve worker da aynı saatle karşılaştırır. Saat tek bir kaynaktan geldiği için uygulama sunucusunun saati kayık olsa bile karşılaştırmalar tutarlıdır.
- **Bir cihaz son heartbeat'inden 60 ile 70 saniye sonra `offline` olur, tam 60. saniyede değil.** Worker 10 saniyede bir kontrol ettiği için eşiği geçen cihaz bir sonraki kontrole kadar `online` görünebilir. `check_interval` kısaltılarak bu gecikme azaltılabilir, karşılığında sorgu daha sık çalışır.
- **Heartbeat geçmişi tutulmaz.** Online/offline kararı için `last_seen_at` yeterli. Her heartbeat'i ayrı bir satır olarak saklamak, tabloyu çok hızlı büyütür, temizlik işi ve fazladan index gerektirirdi.

### Konfigürasyon

- **Cihaz limiti tüm org'lar için tek bir değerdir** (`device.max_per_org`, varsayılan 5). Org bazında farklı limit tanımlanamaz.
- **Her ortamın tek bir YAML config dosyası vardır** ve dosya `-config` flag'i ile seçilir (varsayılan `server.dev.yml`). Servis (`cmd/server`) ve migration aracı (`cmd/migrate`) aynı dosyayı okur, böylece veritabanı bilgisi tek bir yerde durur. Docker için ayrı bir `server.docker.yml` vardır. Tek farkı veritabanı host'unun `db` olmasıdır.
- **`server.dev.yml` ve `server.docker.yml` içindeki kimlik bilgileri yalnızca yerel geliştirme içindir** ve bilerek repoda tutulur.

## Bir karar: sqlc yerine elle yazılmış pgx

sqlc'yi değerlendirdim. SQL dosyalarından tip güvenli Go kodu üretiyor ve yukarıda bahsettiğim maliyetin büyük kısmını ortadan kaldırırdı. SQL derleme zamanında kontrol edilir, kolon listeleri ve scan kodu elle yazılmaz.

Seçmememin sebebi şu: servisteki sorgu sayısı az (toplam sekiz). sqlc bir kod üretim adımı, bir config dosyası ve repoda tutulan üretilmiş kod getiriyor. Bu ölçekte üretilmiş kodun kalabalığı ve fazladan araç, sağladığı faydadan fazla geldi. Ayrıca repository'deki her sorgunun Go kodunun hemen yanında, düz SQL olarak okunabilmesini istedim.

Bu kararın bedeli derleme zamanı kontrolünün olmaması. Bunu testlerin gerçek Postgres'e karşı çalışmasıyla telafi ettim: bütün sorgular testlerde en az bir kez çalışıyor. Sorgu sayısı arttıkça ya da ekip büyüdükçe sqlc'ye geçmek mantıklı olur. Repository katmanı ayrı durduğu için bu geçiş service ve handler'ı etkilemez.

## Eksikler

Daha fazla zamanım olsa:

- **Offline worker'ı toplu kopmaya karşı parçalara bölerdim.** Worker şu an tek bir `UPDATE` çalıştırıyor. Partial index (`WHERE status = 'online'`) sayesinde sadece eşiği geçmiş cihazları okuyor, sağlıklı cihazlara dokunmuyor. Ama bir ağ kesintisinde 100 bin cihaz aynı anda düşerse tek UPDATE bu satırların hepsini tek bir transaction'da kilitler. Geri gelen cihazların heartbeat'leri de bu kilitlerde bekler. Çözüm, `LIMIT 1000 FOR UPDATE SKIP LOCKED` ile küçük parçalar halinde güncellemek ve 0 satır kalana kadar döngüde çalıştırmak.
- **Birden fazla instance için tek worker:** Servis birden fazla kopya halinde çalışırsa her kopya kendi worker'ını çalıştırır. Sonuç yine doğru olur, çünkü UPDATE idempotent: ikinci worker güncelleyecek satır bulamaz. Ama gereksiz iş yapılır. `pg_try_advisory_lock` ile her kontrolde yalnızca bir worker'ın çalışması sağlanabilir.
- **Heartbeat yazma yükü:** Her heartbeat bir `UPDATE` ve `last_seen_at` index'li bir kolon. Çok sayıda cihazda (örneğin 1 milyon cihaz × 30 saniyede bir ≈ saniyede 33 bin yazma) asıl darboğaz worker değil, bu yazma yükü olur. Bu ölçekte heartbeat'ler Redis gibi bir yerde tutulur, veritabanına yalnızca durum değişiklikleri yazılır.
- **Durum geçmişi:** Gerçekten bir geçmiş istenirse her heartbeat'i değil, yalnızca durum değişikliklerini ("şu saatte offline oldu, şu saatte geri geldi") tutan küçük bir tablo eklerdim.
- **Heartbeat logları:** Request logger her heartbeat'i `INFO` seviyesinde yazıyor. Çok cihazda loglar bununla dolar. Heartbeat route'unu `DEBUG` seviyesine çekerdim.
- **Olmayan org için liste:** Listeleme de kayıttaki gibi `404 org_not_found` dönebilir. Bu, ek bir sorgu ya da `orgs` ile join gerektiriyor.
- **Konfigürasyonu ortam değişkenleriyle ezme:** Şu an her ortam için ayrı bir YAML dosyası var. Kimlik bilgilerinin dosyada değil, ortam değişkeninde ya da bir secret yöneticisinde durması gerekir.
- **Sayfalama:** Org başına en fazla 5 cihaz olduğu için listelemede sayfalama yok. Limit büyürse gerekir.

## AI kullanımı

Claude Code (VS Code eklentisi) kullandım:

- **Tasarım ve açıklamalar:** Katman yapısı, transaction'ın context üzerinden taşınması, worker ve heartbeat'in eşzamanlı çalışması, düzgün kapanma gibi konuları tartışmak ve anlamak için. Uygulama kodunu çoğunlukla AI'ın verdiği örneklerden yola çıkarak kendim yazdım.
- **Kod incelemesi:** Yazdığım kodun kontrolü. Örneğin heartbeat sorgusundaki yazım hatalarını ve eksik route kaydını bu şekilde yakaladık.
- **Docker:** Dockerfile ve compose için örnekler. Compose'un ilk çalıştırmasındaki config dosyası hatasını AI düzeltti.
- **Testler:** Test dosyalarını AI yazdı. Testlerin gerçekten hata yakaladığını doğrulamak için org kilidini geçici olarak kaldırıp eşzamanlılık testinin kırmızıya döndüğünü gördük.
- **Config doğrulaması:** `offline_after` ve `check_interval` kontrolünü ve testini AI ekledi.
- **README:** Taslağı AI yazdı, ben düzenledim.
