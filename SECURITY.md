# Güvenlik Politikası (`kaset-server`)

## Güvenlik Açığı Bildirimi

Güvenlik açıklarını herkese açık issue olarak açmayın. GitHub deposundaki **Security → Advisories → Report a vulnerability** üzerinden özel olarak bildirin.

## Yayın İmza Doğrulaması

Tüm resmi `kaset-server` yayınları ve `latest.json` manifest dosyaları, GitHub dışında saklanan ayrı bir Ed25519 anahtarıyla imzalanır.

- **Ed25519 Genel Anahtar (DER SHA-256 parmak izi):**
  `e54decf788e2fa2b87cc1104ef9be2cc0ec127f84fc77178a0b8ec0e4629dc12`

Doğrulama örneği:

```bash
openssl pkey -pubin -in kaset-server.pub.pem -outform DER | sha256sum
openssl pkeyutl -verify -rawin -pubin -inkey kaset-server.pub.pem \
  -in kaset-server-0.2.1-linux-amd64.tar.gz -sigfile kaset-server-0.2.1-linux-amd64.tar.gz.sig
```
