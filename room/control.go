package room

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

type notifyRequest struct {
	Room string `json:"room,omitempty"`
	Text string `json:"text"`
}

type notifyResponse struct {
	Notified int `json:"notified"`
}

func startControlSocket(ctx context.Context, path string, lobby *Lobby) (func(), error) {
	if path == "" {
		return func() {}, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("kontrol soketi dizini: %w", err)
	}
	_ = os.Remove(path)
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, fmt.Errorf("kontrol soketi açılamadı: %w", err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		_ = ln.Close()
		_ = os.Remove(path)
		return nil, err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/notify", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "yöntem desteklenmiyor", http.StatusMethodNotAllowed)
			return
		}
		var req notifyRequest
		if err := json.NewDecoder(io.LimitReader(r.Body, 8<<10)).Decode(&req); err != nil {
			http.Error(w, "geçersiz istek", http.StatusBadRequest)
			return
		}
		text := cleanChatText(req.Text)
		if text == "" {
			http.Error(w, "mesaj boş olamaz", http.StatusBadRequest)
			return
		}
		count := lobby.Notify(req.Room, text, time.Now())
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(notifyResponse{Notified: count})
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 3 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	cleanup := func() {
		_ = srv.Close()
		_ = ln.Close()
		_ = os.Remove(path)
	}
	context.AfterFunc(ctx, cleanup)
	return cleanup, nil
}

// SendNotify sends an operator system notification to a running kaset-server over its local Unix socket.
func SendNotify(ctx context.Context, socketPath, roomName, text string) (int, error) {
	if socketPath == "" {
		return 0, fmt.Errorf("kontrol soketi yolu gerekli (--control-socket)")
	}
	data, err := json.Marshal(notifyRequest{Room: roomName, Text: text})
	if err != nil {
		return 0, err
	}
	client := &http.Client{
		Timeout: 3 * time.Second,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "unix", socketPath)
			},
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://unix/notify", bytes.NewReader(data))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := client.Do(req)
	if err != nil {
		return 0, fmt.Errorf("sunucu kontrol soketine bağlanılamadı: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(res.Body, 256))
		return 0, fmt.Errorf("bildirim gönderilemedi (%d): %s", res.StatusCode, string(body))
	}
	var out notifyResponse
	if err := json.NewDecoder(io.LimitReader(res.Body, 4096)).Decode(&out); err != nil {
		return 0, err
	}
	return out.Notified, nil
}
