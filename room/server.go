package room

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"time"
)

// Options describes the listener and the public invitation origin.
type Options struct {
	Listen, PublicURL, CertFile, KeyFile, CreationKeyFile string
	TrustLocalProxy                                       bool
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
