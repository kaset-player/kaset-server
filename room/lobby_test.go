package room

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestLobbyPasswordPermissionsAndSuccession(t *testing.T) {
	for _, policy := range []struct{ add, control bool }{{false, false}, {true, false}, {false, true}, {true, true}} {
		everyone := policy.add
		lobby := NewLobby()
		raw, err := json.Marshal(CreateRoom{ClientID: "00000001-1111-4111-8111-111111111111", Name: "Akşam", Username: "Yönetici", Password: "oda", Everyone: everyone, EveryoneControls: policy.control})
		if err != nil {
			t.Fatal(err)
		}
		request := func(method, path, token, body string, status int) *httptest.ResponseRecorder {
			t.Helper()
			req := httptest.NewRequest(method, path, strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", "Bearer "+token)
			response := httptest.NewRecorder()
			lobby.ServeHTTP(response, req)
			if response.Code != status {
				t.Fatalf("%s %s: %d %s", method, path, response.Code, response.Body)
			}
			return response
		}
		decode := func(response *httptest.ResponseRecorder, data any) {
			t.Helper()
			if err := json.Unmarshal(response.Body.Bytes(), data); err != nil {
				t.Fatal(err)
			}
		}
		var host, first, second admission
		decode(request("POST", LobbyEndpoint, "", string(raw), 200), &host)
		path := memberPath(host.ID)
		request("POST", path+"/join", "", `{"client_id":"00000002-1111-4111-8111-111111111111","username":"Bir","password":"yanlış"}`, 403)
		decode(request("POST", path+"/join", "", `{"client_id":"00000002-1111-4111-8111-111111111111","username":"Bir","password":"oda"}`, 200), &first)
		decode(request("POST", path+"/join", "", `{"client_id":"00000003-1111-4111-8111-111111111111","username":"İki","password":"oda"}`, 200), &second)
		var state State
		decode(request("GET", path, first.Token, "", 200), &state)
		if state.Owner || state.CanAppend != everyone || state.CanControl != policy.control {
			t.Fatalf("unexpected access: %+v", state)
		}
		status := 403
		if everyone {
			status = 200
		}
		request("POST", path, first.Token, `{"action":"append","tracks":[{"video":"aaaaaaaaaaa"}]}`, status)
		controlStatus := 403
		if policy.control {
			controlStatus = 200
		}
		request("POST", path, first.Token, `{"action":"play"}`, controlStatus)
		request("DELETE", path, host.Token, "", 204)
		request("POST", path, first.Token, `{"action":"play"}`, 200)
		request("POST", path, second.Token, `{"action":"pause"}`, controlStatus)
		lobby.rooms[0].members[0].seen = time.Now().Add(-memberTTL - time.Second)
		request("POST", path, second.Token, `{"action":"pause"}`, 200)
		request("DELETE", path, second.Token, "", 204)
		var list []Listing
		decode(request("GET", LobbyEndpoint, "", "", 200), &list)
		if len(list) != 0 {
			t.Fatalf("empty room was retained: %+v", list)
		}
	}
}

func TestLobbyRemovesTimedOutLastMember(t *testing.T) {
	lobby := NewLobby()
	create := httptest.NewRecorder()
	req := httptest.NewRequest("POST", LobbyEndpoint, strings.NewReader(`{"client_id":"00000001-1111-4111-8111-111111111111","name":"Geçici","username":"Yönetici"}`))
	req.Header.Set("Content-Type", "application/json")
	lobby.ServeHTTP(create, req)
	if create.Code != 200 || len(lobby.rooms) != 1 {
		t.Fatalf("create: %d %s", create.Code, create.Body)
	}
	lobby.rooms[0].members[0].seen = time.Now().Add(-memberTTL - time.Second)
	list := httptest.NewRecorder()
	lobby.ServeHTTP(list, httptest.NewRequest("GET", LobbyEndpoint, nil))
	if list.Code != 200 || strings.TrimSpace(list.Body.String()) != "[]" || len(lobby.rooms) != 0 {
		t.Fatalf("list: %d %s", list.Code, list.Body)
	}
}

func TestPublicRoomCreationRequiresKeyAndJSON(t *testing.T) {
	lobby := NewLobby()
	lobby.creationKey = strings.Repeat("a", 32)
	for _, tc := range []struct {
		key, content string
		code         int
	}{
		{"", "text/plain", 415},
		{"", "application/json", 403},
		{lobby.creationKey, "application/json", 200},
	} {
		data, err := json.Marshal(CreateRoom{ClientID: "00000001-1111-4111-8111-111111111111", Name: "Deneme", Username: "Yönetici", CreationKey: tc.key})
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest("POST", LobbyEndpoint, strings.NewReader(string(data)))
		req.Header.Set("Content-Type", tc.content)
		res := httptest.NewRecorder()
		lobby.ServeHTTP(res, req)
		if res.Code != tc.code {
			t.Fatalf("HTTP %d, want %d: %s", res.Code, tc.code, res.Body)
		}
	}
}

func TestRateCounterExpiresAndSourceTrust(t *testing.T) {
	lobby := NewLobby()
	now := time.Now()
	if !lobby.allow("test", 1, time.Minute, now) || lobby.allow("test", 1, time.Minute, now) ||
		!lobby.allow("test", 1, time.Minute, now.Add(time.Minute)) {
		t.Fatal("unexpected rate counter lifecycle")
	}
	req := httptest.NewRequest("GET", LobbyEndpoint, nil)
	req.RemoteAddr = "192.0.2.2:9999"
	req.Header.Set("X-Kaset-Peer", "192.0.2.3")
	lobby.trustProxy = true
	if lobby.source(req) != "192.0.2.2" {
		t.Fatal("accepted an untrusted forwarded address")
	}
	req.RemoteAddr = "127.0.0.1:9999"
	if lobby.source(req) != "192.0.2.3" {
		t.Fatal("ignored the configured local proxy")
	}
}

func TestRoomMemberManagement(t *testing.T) {
	lobby := NewLobby()
	request := func(method, path, token, body string, want int) []byte {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)
		res := httptest.NewRecorder()
		lobby.ServeHTTP(res, req)
		if res.Code != want {
			t.Fatalf("%s %s: %d, want %d: %s", method, path, res.Code, want, res.Body)
		}
		return res.Body.Bytes()
	}
	decode := func(data []byte, dst any) {
		t.Helper()
		if err := json.Unmarshal(data, dst); err != nil {
			t.Fatal(err)
		}
	}
	var owner, guest admission
	request("POST", LobbyEndpoint, "", `{"name":"Oda"}`, 400)
	decode(request("POST", LobbyEndpoint, "", `{"client_id":"00000001-1111-4111-8111-111111111111","name":"Oda","username":"Aslı","everyone_controls":true}`, 200), &owner)
	path := memberPath(owner.ID)
	request("POST", path+"/join", "", `{"client_id":"00000002-1111-4111-8111-111111111111","username":"ASLI"}`, 409)
	request("POST", path+"/join", "", `{"client_id":"00000002-1111-4111-8111-111111111111","username":"\u202e"}`, 400)
	decode(request("POST", path+"/join", "", `{"client_id":"00000002-1111-4111-8111-111111111111","username":"Can"}`, 200), &guest)

	raw := request("GET", path, guest.Token, "", 200)
	var state State
	decode(raw, &state)
	if len(state.Members) != 2 || state.Members[0].Username != "Aslı" ||
		!state.Members[0].Owner || state.Members[1].Username != "Can" {
		t.Fatalf("unexpected member list: %+v", state.Members)
	}
	for _, member := range []admission{owner, guest} {
		if strings.Contains(string(raw), member.Token) {
			t.Fatal("member list leaked authentication credentials")
		}
	}
	kick := func(token, target string, want int) {
		t.Helper()
		data, err := json.Marshal(Command{Action: "kick", MemberID: target})
		if err != nil {
			t.Fatal(err)
		}
		request("POST", path, token, string(data), want)
	}
	kick(guest.Token, state.Members[0].ID, 403)
	kick(owner.Token, state.Members[0].ID, 400)
	kick(owner.Token, state.Members[1].ID, 200)
	request("GET", path, guest.Token, "", 401)
	request("POST", path+"/join", "", `{"client_id":"00000002-1111-4111-8111-111111111111","username":"Can"}`, 403)
	request("POST", path+"/join", "", `{"client_id":"00000002-1111-4111-8111-111111111111","username":"Farklı"}`, 403)
	request("POST", path+"/join", "", `{"client_id":"00000003-1111-4111-8111-111111111111","username":"CAN"}`, 403)
	request("POST", path+"/join", "", `{"username":"Eski İstemci"}`, 400)
	request("POST", path+"/join", "", `{"client_id":"00000001-1111-4111-8111-111111111111","username":"Çift Oturum"}`, 409)
	var next admission
	decode(request("POST", path+"/join", "", `{"client_id":"00000004-1111-4111-8111-111111111111","username":"Ece"}`, 200), &next)
	request("DELETE", path, owner.Token, "", 204)
	var current State
	decode(request("GET", path, next.Token, "", 200), &current)
	if len(current.Members) != 1 || !current.Owner || !current.Members[0].Owner {
		t.Fatalf("ownership was not transferred: %+v", current)
	}
}

func TestClientRoomAndAuthenticatedRequestLimits(t *testing.T) {
	lobby := NewLobby()
	const client = "00000001-1111-4111-8111-111111111111"
	request := func(method, path, token, body, source string, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.RemoteAddr = source + ":8888"
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)
		res := httptest.NewRecorder()
		lobby.ServeHTTP(res, req)
		if res.Code != want {
			t.Fatalf("%s %s: %d, want %d: %s", method, path, res.Code, want, res.Body)
		}
		return res
	}
	var memberships []admission
	for i, name := range []string{"Bir", "İki", "Üç", "Dört"} {
		body, err := json.Marshal(CreateRoom{Name: name, Username: "Ada", ClientID: client})
		if err != nil {
			t.Fatal(err)
		}
		source := "192.0.2." + string(rune('1'+i))
		if i == maxClientRooms {
			request("POST", LobbyEndpoint, "", string(body), source, 429)
			break
		}
		res := request("POST", LobbyEndpoint, "", string(body), source, 200)
		var member admission
		if err := json.Unmarshal(res.Body.Bytes(), &member); err != nil {
			t.Fatal(err)
		}
		memberships = append(memberships, member)
	}
	lobby.rates["member:"+client] = rateCounter{time.Now(), maxClientRequests - 1}
	first, second := memberships[0], memberships[1]
	request("GET", memberPath(first.ID), first.Token, "", "192.0.2.1", 200)
	request("GET", memberPath(second.ID), "wrong", "", "192.0.2.2", 401)
	request("GET", memberPath(second.ID), second.Token, "", "192.0.2.2", 429)
	request("DELETE", memberPath(second.ID), second.Token, "", "192.0.2.2", 204)
}
