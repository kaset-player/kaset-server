# kaset-server

`kaset-server --version` ile kurulu sürümü görebilirsin.

Kaset istemcileri için senkron oynatma ve oda sohbeti sunucusu.

## Kurulum

Paketleri [Releases](https://github.com/kaset-player/kaset-server/releases) sayfasındaki **Assets** bölümünden indir.

Linux arşivini aç. Kaynaktan kuruyorsan önce `make build` çalıştır. `make install PREFIX="$HOME/.local"` ile kullanıcı hesabına kurabilir veya sistem kurulumu için `sudo make install` kullanabilirsin.

```sh
kaset-server --listen 127.0.0.1:8090 --public-url https://oda.example.net
```

HTTPS ters vekili `/rooms/v1` ve alt yollarını yerel dinleyiciye yönlendirmeli ve `Authorization` başlığını aktarmalı. Tek odalı eski davet bağlantıları için `/room/v1` yolunu da yönlendir. TLS doğrudan sunucuda sonlanıyorsa `--tls-cert` ve `--tls-key` birlikte verilir.

Oda oluşturma varsayılan olarak açıktır. Kısıtlamak için `--create-key-file` ile 32–128 karakterlik bir anahtar dosyası belirt. `--trust-local-proxy` yalnızca güvenilen vekil `X-Kaset-Peer` başlığını istemciden gelen değerin üzerine yazıyorsa kullanılmalı.

Sunucu bağlantı adresini, oda kullanıcı adlarını ve paylaşılan medya bağlantılarını işler. Sohbet geçmişi ve kuyruk bellekte tutulur. Oda kapanınca geçmiş silinir.

## Lisans

MIT Lisansı. Ayrıntılar için [LICENSE](LICENSE) dosyasına bak.
