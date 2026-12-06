package room

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestCleanChatText(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{"\x1b[31mTürkçe 🙂\x1b[0m\r\n\t\x00", "Türkçe 🙂"},
		{"önce\x1b]52;c;YQ==\x07sonra", "öncesonra"},
		{"önce\u009d52;c;YQ==\u009csonra", "öncesonra"},
		{"önce\x1b]8;;https://example.com\x1b\\bağ\x1b]8;;\x1b\\", "öncebağ"},
		{"önce\x1b]52;c;unterminated", "önce"},
		{"\u202esatır\u2028\u2029", "satır"},
		{"👩‍💻", "👩‍💻"},
	} {
		if got := cleanChatText(tc.input); got != tc.want {
			t.Errorf("cleanChatText(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

func TestLobbyChatHistoryRateAndLength(t *testing.T) {
	lobby := NewLobby()
	entry := &lobbyRoom{}
	sender := membership{username: "Deniz", clientID: uuid.New()}
	now := time.Now()
	if code, _ := lobby.postChat(entry, sender, strings.Repeat("ş", 501), now); code != http.StatusBadRequest {
		t.Fatalf("501 characters: got HTTP %d", code)
	}
	for i := 0; i < 55; i++ {
		when := now.Add(time.Duration(i/5) * 10 * time.Second)
		if code, reason := lobby.postChat(entry, sender, strings.Repeat("ş", 500), when); code != http.StatusOK {
			t.Fatalf("message %d: HTTP %d %s", i, code, reason)
		}
		if i%5 == 4 {
			if code, _ := lobby.postChat(entry, sender, "limit", when.Add(time.Second)); code != http.StatusTooManyRequests {
				t.Fatalf("sixth message: got HTTP %d", code)
			}
		}
	}
	if len(entry.chat) != 50 || entry.chat[0].ID != 6 || entry.chat[49].ID != 55 ||
		entry.chat[49].Username != "Deniz" || entry.chat[49].SentAt.IsZero() {
		t.Fatal("history did not retain exactly the last 50 authenticated messages")
	}
}

func TestLobbyChatLateJoinAndKick(t *testing.T) {
	lobby := NewLobby()
	send := func(method, path, token, body string, status int, response any) {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		res := httptest.NewRecorder()
		lobby.ServeHTTP(res, req)
		if res.Code != status {
			t.Fatalf("%s %s: HTTP %d, want %d: %s", method, path, res.Code, status, res.Body)
		}
		if response != nil {
			if err := json.Unmarshal(res.Body.Bytes(), response); err != nil {
				t.Fatal(err)
			}
		}
	}
	var host, guest admission
	send("POST", LobbyEndpoint, "", `{"client_id":"00000001-1111-4111-8111-111111111111","name":"Sohbet","username":"Deniz"}`, 200, &host)
	path := memberPath(host.ID)
	send("POST", path, host.Token, `{"action":"chat","text":"\u001b]52;c;YQ==\u0007merhaba\u001b[0m"}`, 200, nil)
	send("POST", path+"/join", "", `{"client_id":"00000002-1111-4111-8111-111111111111","username":"Ada"}`, 200, &guest)
	var state State
	send("GET", path, guest.Token, "", 200, &state)
	if !state.SupportsChat() || len(state.Chat) != 1 || state.Chat[0].Text != "merhaba" || state.Chat[0].Username != "Deniz" {
		t.Fatalf("late join history: %+v", state.Chat)
	}
	send("POST", path, guest.Token, `{"action":"chat","text":"selam"}`, 200, nil)
	body, err := json.Marshal(Command{Action: "kick", MemberID: state.Members[1].ID})
	if err != nil {
		t.Fatal(err)
	}
	send("POST", path, host.Token, string(body), 200, nil)
	send("POST", path, guest.Token, `{"action":"chat","text":"reddedilmeli"}`, 401, nil)
	send("DELETE", path, host.Token, "", 204, nil)
	if len(lobby.rooms[0].chat) != 0 {
		t.Fatal("history retained after room closed")
	}
}
