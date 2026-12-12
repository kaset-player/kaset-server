package room

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kaset-player/kaset-server/internal/version"
)

func TestReservedSunucuUsernameAndOldClientWarningAndNotify(t *testing.T) {
	lobby := NewLobby()
	lobby.SetWarnBelowClient("0.2.2")

	doReq := func(method, path, token, clientVer string, body any) *httptest.ResponseRecorder {
		var rdr *bytes.Reader
		if body != nil {
			b, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			rdr = bytes.NewReader(b)
		} else {
			rdr = bytes.NewReader(nil)
		}
		req := httptest.NewRequest(method, path, rdr)
		req.RemoteAddr = "127.0.0.1:23456"
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if clientVer != "" {
			req.Header.Set(clientVersionHeader, clientVer)
		}
		res := httptest.NewRecorder()
		lobby.ServeHTTP(res, req)
		return res
	}

	// "Sunucu" username is reserved (case-insensitive).
	for _, reserved := range []string{"Sunucu", "sunucu", "SUNUCU"} {
		res := doReq(http.MethodPost, LobbyEndpoint, "", "0.2.2", CreateRoom{
			ClientID: "11111111-1111-4111-8111-111111111111", Username: reserved, Name: "TestOda",
		})
		if res.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for reserved username %q, got %d", reserved, res.Code)
		}
	}

	// Up-to-date owner creates room -> no old-client warning yet.
	res := doReq(http.MethodPost, LobbyEndpoint, "", "0.2.2", CreateRoom{
		ClientID: "11111111-1111-4111-8111-111111111111", Username: "ayse", Name: "TestOda",
	})
	if res.Code != http.StatusOK {
		t.Fatalf("create failed: %d %s", res.Code, res.Body)
	}
	var admA admission
	_ = json.NewDecoder(res.Body).Decode(&admA)
	memberPath := LobbyEndpoint + "/" + admA.ID

	// State carries ServerVersion.
	res = doReq(http.MethodGet, memberPath, admA.Token, "0.2.2", nil)
	var state State
	_ = json.NewDecoder(res.Body).Decode(&state)
	if state.ServerVersion != version.Number || len(state.Chat) != 0 {
		t.Fatalf("unexpected initial state: serverVersion=%q chat=%+v", state.ServerVersion, state.Chat)
	}

	// Old client (0.2.0 < 0.2.2) joins -> triggers one fixed template system notice.
	res = doReq(http.MethodPost, memberPath+"/join", "", "0.2.0", map[string]string{
		"username": "eski1", "client_id": "22222222-2222-4222-8222-222222222222",
	})
	if res.Code != http.StatusOK {
		t.Fatalf("join old1 failed: %d %s", res.Code, res.Body)
	}
	// Second old client joins -> notice must NOT be duplicated.
	res = doReq(http.MethodPost, memberPath+"/join", "", "", map[string]string{
		"username": "eski2", "client_id": "33333333-3333-4333-8333-333333333333",
	})
	if res.Code != http.StatusOK {
		t.Fatalf("join old2 failed: %d %s", res.Code, res.Body)
	}

	res = doReq(http.MethodGet, memberPath, admA.Token, "0.2.2", nil)
	state = State{}
	_ = json.NewDecoder(res.Body).Decode(&state)
	if len(state.Chat) != 1 || !state.Chat[0].System || state.Chat[0].Username != reservedSystemUsername ||
		!strings.Contains(state.Chat[0].Text, "kaset update") {
		t.Fatalf("expected exactly one system warning, got: %+v", state.Chat)
	}

	// Local control socket notify delivers operator system message.
	sock := filepath.Join(t.TempDir(), "control.sock")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cleanup, err := startControlSocket(ctx, sock, lobby)
	if err != nil {
		t.Fatalf("startControlSocket: %v", err)
	}
	defer cleanup()

	notified, err := SendNotify(ctx, sock, "TestOda", "Bakım 5 dakika sonra başlıyor")
	if err != nil || notified != 1 {
		t.Fatalf("SendNotify: notified=%d err=%v", notified, err)
	}
	res = doReq(http.MethodGet, memberPath, admA.Token, "0.2.2", nil)
	state = State{}
	_ = json.NewDecoder(res.Body).Decode(&state)
	if len(state.Chat) != 2 || !state.Chat[1].System || state.Chat[1].Username != reservedSystemUsername ||
		state.Chat[1].Text != "Bakım 5 dakika sonra başlıyor" {
		t.Fatalf("expected notify system message, got: %+v", state.Chat)
	}

	// Critical block_below_peer + rejectOldClients=true rejects new old-client joins with 426
	// without disconnecting existing active members.
	lobby.SetBlockBelowClient("0.2.2")
	lobby.SetRejectOldClients(true)
	res = doReq(http.MethodPost, memberPath+"/join", "", "0.2.0", map[string]string{
		"username": "eski3", "client_id": "44444444-4444-4444-8444-444444444444",
	})
	if res.Code != http.StatusUpgradeRequired {
		t.Fatalf("expected 426 Upgrade Required for blocked old client, got %d %s", res.Code, res.Body)
	}
	// Up-to-date client can still join.
	res = doReq(http.MethodPost, memberPath+"/join", "", "0.2.2", map[string]string{
		"username": "yeni1", "client_id": "55555555-5555-4555-8555-555555555555",
	})
	if res.Code != http.StatusOK {
		t.Fatalf("expected 200 for up-to-date client, got %d %s", res.Code, res.Body)
	}
	// Existing member session stays active.
	res = doReq(http.MethodGet, memberPath, admA.Token, "0.2.0", nil)
	if res.Code != http.StatusOK {
		t.Fatalf("existing active session should not be dropped, got %d", res.Code)
	}
}
