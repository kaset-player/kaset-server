// Package update checks and verifies signed kaset-server release manifests.
package update

import (
	"context"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	protocol "github.com/kaset-player/kaset-protocol"
)

// DefaultManifestURL is the official published kaset-server release manifest.
const DefaultManifestURL = "https://github.com/kaset-player/kaset-server/releases/latest/download/latest.json"

var embeddedPublicKeyPEMs = []string{
	"-----BEGIN PUBLIC KEY-----\nMCowBQYDK2VwAyEABFM1iqDqPicdVGQeXnbW50NdDFxW0SdbWEhkgZ40pIo=\n-----END PUBLIC KEY-----\n",
}

// DefaultPublicKeys returns the embedded Ed25519 verification keys for kaset-server.
func DefaultPublicKeys() []ed25519.PublicKey {
	keys := make([]ed25519.PublicKey, 0, len(embeddedPublicKeyPEMs))
	for _, raw := range embeddedPublicKeyPEMs {
		block, _ := pem.Decode([]byte(raw))
		if block == nil {
			continue
		}
		parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
		if err != nil {
			continue
		}
		if pub, ok := parsed.(ed25519.PublicKey); ok {
			keys = append(keys, pub)
		}
	}
	return keys
}

// Manifest is the signed server release metadata.
type Manifest struct {
	Schema      int       `json:"schema"`
	Channel     string    `json:"channel"`
	Version     string    `json:"version"`
	PublishedAt time.Time `json:"published_at"`
	ExpiresAt   time.Time `json:"expires_at"`
	Severity    string    `json:"severity"`
	Compat      struct {
		RecommendedPeer string  `json:"recommended_peer,omitempty"`
		WarnBelowPeer   *string `json:"warn_below_peer"`
		BlockBelowPeer  *string `json:"block_below_peer"`
	} `json:"compat"`
	Notes []string `json:"notes"`
}

var (
	// ErrInvalidSignature indicates Ed25519 signature verification failed.
	ErrInvalidSignature = errors.New("sunucu yayın imzası doğrulanamadı")
	// ErrManifestExpired indicates the manifest is past its expiry time.
	ErrManifestExpired = errors.New("sunucu yayın manifestinin süresi dolmuş")
)

// VerifyManifest verifies the Ed25519 signature, schema, and expiry of a server manifest.
func VerifyManifest(data, sig []byte, keys []ed25519.PublicKey, now time.Time) (Manifest, error) {
	if len(sig) != ed25519.SignatureSize {
		return Manifest{}, ErrInvalidSignature
	}
	validSig := false
	for _, key := range keys {
		if len(key) == ed25519.PublicKeySize && ed25519.Verify(key, data, sig) {
			validSig = true
			break
		}
	}
	if !validSig {
		return Manifest{}, ErrInvalidSignature
	}
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return Manifest{}, fmt.Errorf("manifest JSON geçersiz: %w", err)
	}
	if m.Schema != 1 {
		return Manifest{}, fmt.Errorf("desteklenmeyen manifest şeması: %d", m.Schema)
	}
	if _, err := protocol.ParseVersion(m.Version); err != nil {
		return Manifest{}, fmt.Errorf("manifest sürümü geçersiz: %w", err)
	}
	if m.PublishedAt.IsZero() || m.ExpiresAt.IsZero() || !now.Before(m.ExpiresAt) {
		return Manifest{}, ErrManifestExpired
	}
	return m, nil
}

// Fetch retrieves and verifies the latest kaset-server manifest.
func Fetch(ctx context.Context, manifestURL string, keys []ed25519.PublicKey, allowLocal bool) (Manifest, error) {
	if manifestURL == "" {
		manifestURL = DefaultManifestURL
	}
	if len(keys) == 0 {
		keys = DefaultPublicKeys()
	}
	if !allowedURL(manifestURL, allowLocal) {
		return Manifest{}, fmt.Errorf("izin verilmeyen manifest adresi")
	}
	client := &http.Client{
		Timeout: 5 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 || !allowedURL(req.URL.String(), allowLocal) {
				return fmt.Errorf("izin verilmeyen yönlendirme")
			}
			return nil
		},
	}
	data, err := getBytes(ctx, client, manifestURL, 256<<10)
	if err != nil {
		return Manifest{}, err
	}
	sig, err := getBytes(ctx, client, manifestURL+".sig", 4096)
	if err != nil {
		return Manifest{}, err
	}
	return VerifyManifest(data, sig, keys, time.Now())
}

func getBytes(ctx context.Context, client *http.Client, rawURL string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", res.StatusCode)
	}
	return io.ReadAll(io.LimitReader(res.Body, limit))
}

func allowedURL(raw string, allowLocal bool) bool {
	u, err := url.Parse(raw)
	if err != nil || u.User != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if allowLocal && u.Scheme == "http" && (host == "127.0.0.1" || host == "localhost") {
		return true
	}
	return u.Scheme == "https" && (host == "github.com" || host == "objects.githubusercontent.com" || host == "release-assets.githubusercontent.com")
}
