# `kaset-server` İşletmen Kılavuzu

Bu belge, halka açık veya arkadaş grubuna özel bir `kaset-server` örneğini çalıştırmak içindir. Örneklerde yer tutucu alan adı olarak `oda.example.net` kullanılmıştır.

## 1. Kurulum

Son sürüm arşivini indirip imzasını ve SHA-256 özetini doğruladıktan sonra:

```bash
mkdir -p ~/kaset-server-release
tar -xzf kaset-server-0.2.1-linux-amd64.tar.gz -C ~/kaset-server-release
cd ~/kaset-server-release
sudo make install
kaset-server --version
```

## 2. Örnek `systemd` Birimi (`/etc/systemd/system/kaset-server.service`)

```ini
[Unit]
Description=Kaset synchronized listening room server
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=kaset
Group=kaset
RuntimeDirectory=kaset-server
RuntimeDirectoryMode=0700
ExecStart=/usr/local/bin/kaset-server \
  --listen 127.0.0.1:8090 \
  --public-url https://oda.example.net \
  --trust-local-proxy \
  --control-socket /run/kaset-server/control.sock
Restart=on-failure
RestartSec=3
NoNewPrivileges=yes
PrivateTmp=yes
ProtectSystem=strict
ProtectHome=yes

[Install]
WantedBy=multi-user.target
```

İsteğe bağlı bayraklar:
- `--create-key-file /etc/kaset-server/create.key`: oda oluşturmayı anahtarla sınırlar (32–128 karakter).
- `--reject-old-clients`: sunucunun imzalı manifestindeki kritik `block_below_peer` eşiğinin altındaki istemcilerin yeni katılımını reddeder (varsayılan kapalı; açık oturumları kesmez).

## 3. Ters Vekil Örnekleri

### Nginx

```nginx
server {
    listen 443 ssl http2;
    server_name oda.example.net;

    ssl_certificate     /etc/letsencrypt/live/oda.example.net/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/oda.example.net/privkey.pem;

    location / {
        proxy_pass http://127.0.0.1:8090;
        proxy_set_header Host $host;
        proxy_set_header X-Kaset-Peer $remote_addr;
    }
}
```

### Caddy

```caddyfile
oda.example.net {
    reverse_proxy 127.0.0.1:8090 {
        header_up X-Kaset-Peer {remote_host}
    }
}
```

## 4. Yönetim ve Güncelleme

- **Sürüm kontrolü:** `kaset-server version --check` (sunucu ayrıca açılışta ve 24 saatte bir kendi imzalı manifestini kontrol edip günlüğe `UYARI` yazar).
- **Bakım bildirimi:** yerel kontrol soketi üzerinden tüm odalara veya tek bir odaya `Sunucu` bildirimi göndermek için:
  ```bash
  sudo -u kaset kaset-server notify "Sunucu 5 dakika içinde güncellenecek" --control-socket /run/kaset-server/control.sock
  ```
- **Yeniden başlatma:** açık odalar ve sohbet geçmişi yalnızca bellekte tutulur; mümkünse odalar boşken yeniden başlatın.

## 5. Gizlilik Özeti

`kaset-server` medya dosyalarını indirmez veya aktarmaz. Sunucunun çalışma sırasında gördüğü veriler:
- Katılımcı kullanıcı adları ve istemci kimlikleri (UUID),
- İstemci IP adresleri (hız sınırı için bellekte),
- Oda kuyruğundaki video kimlikleri / harici bağlantılar,
- Oda sohbet geçmişi (son 50 mesaj, yalnızca oda açıkken bellekte).
