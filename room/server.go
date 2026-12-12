package room

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	protocol "github.com/kaset-player/kaset-protocol"
	"github.com/kaset-player/kaset-server/internal/update"
	"github.com/kaset-player/kaset-server/internal/version"
)

// Options describes the listener and the public invitation origin.
type Options struct {
	Listen, PublicURL, CertFile, KeyFile, CreationKeyFile, ControlSocket string
	TrustLocalProxy, RejectOldClients                                    bool
}

// Serve starts a private room until ctx ends.
func Serve(ctx context.Context, id string, options Options, announce func(string, string, string) error) error {
	base, err := BaseURL(options.PublicURL)
	if err != nil {
		return err
	}
	host, _, err := net.SplitHostPort(options.Listen)
	if err != nil {
		return fmt.Errorf("dinleme adresi geçersiz: %w", err)
	}
	if (options.CertFile == "") != (options.KeyFile == "") {
		return fmt.Errorf("TLS sertifikası ve anahtarı birlikte verilmeli")
	}
	if options.CertFile == "" && !LocalHost(host) {
		return fmt.Errorf("dış bağlantılarda TLS gerekli; HTTPS ters vekil için 127.0.0.1 adresinde dinle")
	}
	if options.CertFile != "" && !strings.HasPrefix(base, "https://") {
		return fmt.Errorf("TLS etkin olduğunda davet adresi HTTPS olmalı")
	}
	var tlsConfig *tls.Config
	if options.CertFile != "" {
		cert, err := tls.LoadX509KeyPair(options.CertFile, options.KeyFile)
		if err != nil {
			return fmt.Errorf("oda TLS sertifikası: %w", err)
		}
		tlsConfig = &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{cert}}
	}
	mux := http.NewServeMux()
	lobby := NewLobby()
	if options.TrustLocalProxy && !LocalHost(host) {
		return fmt.Errorf("yerel vekil güveni yalnızca loopback dinleyicisinde kullanılabilir")
	}
	lobby.trustProxy = options.TrustLocalProxy
	lobby.SetRejectOldClients(options.RejectOldClients)
	if options.CreationKeyFile != "" {
		data, err := os.ReadFile(options.CreationKeyFile)
		if err != nil {
			return fmt.Errorf("oda oluşturma anahtarı okunamadı: %w", err)
		}
		lobby.creationKey = strings.TrimSpace(string(data))
		if len(lobby.creationKey) < 32 || len(lobby.creationKey) > 128 {
			return fmt.Errorf("oda oluşturma anahtarı 32 ile 128 karakter olmalı")
		}
	}
	cleanupControl, err := startControlSocket(ctx, options.ControlSocket, lobby)
	if err != nil {
		return err
	}
	defer cleanupControl()
	go watchServerUpdates(ctx, lobby)
	mux.Handle(LobbyEndpoint, lobby)
	mux.Handle(LobbyEndpoint+"/", lobby)
	var guest, owner string
	if id != "" {
		private, err := New(id)
		if err != nil {
			return err
		}
		mux.Handle(Endpoint, private)
		guest, owner = private.Links(base)
	}
	var config net.ListenConfig
	listener, err := config.Listen(ctx, "tcp", options.Listen)
	if err != nil {
		return fmt.Errorf("oda dinleyicisi: %w", err)
	}
	defer func() { _ = listener.Close() }()
	if err := announce(base, guest, owner); err != nil {
		return err
	}
	server := &http.Server{
		Handler: mux, MaxHeaderBytes: 16 << 10, TLSConfig: tlsConfig, ReadHeaderTimeout: 3 * time.Second,
		ReadTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second, IdleTimeout: 15 * time.Second,
	}
	stop := context.AfterFunc(ctx, func() { _ = server.Close() })
	defer stop()
	if tlsConfig != nil {
		err = server.ServeTLS(listener, "", "")
	} else {
		err = server.Serve(listener)
	}
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func watchServerUpdates(ctx context.Context, lobby *Lobby) {
	checkOnce := func() {
		checkCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		manifest, err := update.Fetch(checkCtx, "", nil, false)
		if err != nil {
			return
		}
		if manifest.Compat.WarnBelowPeer != nil {
			lobby.SetWarnBelowClient(*manifest.Compat.WarnBelowPeer)
		}
		if manifest.Severity == "critical" && manifest.Compat.BlockBelowPeer != nil {
			lobby.SetBlockBelowClient(*manifest.Compat.BlockBelowPeer)
		} else {
			lobby.SetBlockBelowClient("")
		}
		if cmp, err := protocol.CompareVersion(manifest.Version, version.Number); err == nil && cmp > 0 {
			slog.Warn("UYARI: yeni kaset-server sürümü mevcut",
				"current", version.Number,
				"latest", manifest.Version,
				"url", "https://github.com/kaset-player/kaset-server/releases/latest",
			)
		}
	}
	checkOnce()
	ticker := time.NewTicker(24 * time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			checkOnce()
		}
	}
}
