package room

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestReadyGateLifecycleAndPauseResume(t *testing.T) {
	r, err := New("aaaaaaaaaaa")
	if err != nil {
		t.Fatal(err)
	}
	now := r.updated
	capable := []string{"m1", "m2"}

	// Initial play opens gate; position stays frozen.
	state, timedOut, err := r.applyWith(Command{Action: "play"}, now, "m1", capable)
	if err != nil || len(timedOut) != 0 {
		t.Fatalf("play failed: err=%v timedOut=%v", err, timedOut)
	}
	if state.Paused || state.Gate == nil || state.Gate.Ready != 0 || state.Gate.Total != 2 {
		t.Fatalf("expected active gate 0/2, got: %+v", state)
	}

	// Position does not advance while gate is open.
	snap, _ := r.advanceWith(now.Add(5*time.Second), capable)
	if snap.Position != 0 || snap.Gate == nil {
		t.Fatalf("position advanced during gate: %+v", snap)
	}

	// Stale sequence is silently ignored.
	state, _, err = r.applyWith(Command{Action: "ready", Sequence: 999}, now.Add(5*time.Second), "m1", capable)
	if err != nil || state.Gate == nil || state.Gate.Ready != 0 {
		t.Fatalf("stale ready should be ignored: %+v err=%v", state, err)
	}

	// First member ready -> 1/2.
	revBefore := state.Revision
	state, _, err = r.applyWith(Command{Action: "ready", Sequence: state.TrackSequence}, now.Add(6*time.Second), "m1", capable)
	if err != nil || state.Gate == nil || state.Gate.Ready != 1 || state.Gate.Total != 2 {
		t.Fatalf("expected gate 1/2, got: %+v err=%v", state, err)
	}

	// Second member ready -> gate releases, StartsIn > 0, Revision increments.
	state, _, err = r.applyWith(Command{Action: "ready", Sequence: state.TrackSequence}, now.Add(7*time.Second), "m2", capable)
	if err != nil || state.Gate != nil || state.StartsIn <= 0 || state.Revision <= revBefore {
		t.Fatalf("expected gate release with StartsIn and Revision bump, got: %+v err=%v", state, err)
	}

	// Pause then resume on the same TrackSequence skips gate because everyone is already ready.
	if _, _, err := r.applyWith(Command{Action: "pause"}, now.Add(10*time.Second), "m1", capable); err != nil {
		t.Fatal(err)
	}
	resumed, _, err := r.applyWith(Command{Action: "play"}, now.Add(11*time.Second), "m1", capable)
	if err != nil || resumed.Paused || resumed.Gate != nil {
		t.Fatalf("expected immediate resume without gate, got: %+v err=%v", resumed, err)
	}

	// Stop clears readiness so next play opens gate again.
	if _, _, err := r.applyWith(Command{Action: "stop"}, now.Add(12*time.Second), "m1", capable); err != nil {
		t.Fatal(err)
	}
	restarted, _, err := r.applyWith(Command{Action: "play"}, now.Add(13*time.Second), "m1", capable)
	if err != nil || restarted.Gate == nil || restarted.Gate.Ready != 0 {
		t.Fatalf("expected gate after stop+play, got: %+v err=%v", restarted, err)
	}

	// Timeout releases gate and reports unready members.
	afterTimeout, timedOut := r.advanceWith(now.Add(13*time.Second+readyGateTimeout), capable)
	if afterTimeout.Gate != nil || afterTimeout.StartsIn <= 0 || len(timedOut) != 2 {
		t.Fatalf("expected timeout release with 2 unready, got state=%+v timedOut=%v", afterTimeout, timedOut)
	}
}

func TestReadyGateLobbyThreeMembersCompatAndLeave(t *testing.T) {
	lobby := NewLobby()

	doReq := func(method, path, token string, readyHeader bool, body any) *httptest.ResponseRecorder {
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
		req.RemoteAddr = "127.0.0.1:12345"
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if readyHeader {
			req.Header.Set(readyGateHeader, "1")
		}
		res := httptest.NewRecorder()
		lobby.ServeHTTP(res, req)
		return res
	}

	// Owner A (capable) creates room with owner-only controls.
	res := doReq(http.MethodPost, LobbyEndpoint, "", true, CreateRoom{
		ClientID: "11111111-1111-4111-8111-111111111111", Username: "ayse", Name: "Oda",
		Everyone: false, EveryoneControls: false,
	})
	if res.Code != http.StatusOK {
		t.Fatalf("create failed: %d %s", res.Code, res.Body)
	}
	var admA admission
	_ = json.NewDecoder(res.Body).Decode(&admA)
	memberPath := LobbyEndpoint + "/" + admA.ID

	// Member B (capable) joins.
	res = doReq(http.MethodPost, memberPath+"/join", "", true, map[string]string{
		"username": "mehmet", "client_id": "22222222-2222-4222-8222-222222222222",
	})
	if res.Code != http.StatusOK {
		t.Fatalf("join B failed: %d %s", res.Code, res.Body)
	}
	var admB admission
	_ = json.NewDecoder(res.Body).Decode(&admB)

	// Member C (legacy, no X-Kaset-Ready-Gate header) joins.
	res = doReq(http.MethodPost, memberPath+"/join", "", false, map[string]string{
		"username": "eski", "client_id": "33333333-3333-4333-8333-333333333333",
	})
	if res.Code != http.StatusOK {
		t.Fatalf("join C failed: %d %s", res.Code, res.Body)
	}
	var admC admission
	_ = json.NewDecoder(res.Body).Decode(&admC)

	// Owner appends a track and presses play -> gate waits only for 2 capable members (A and B), NOT C.
	res = doReq(http.MethodPost, memberPath, admA.Token, true, Command{
		Action: "append", Tracks: []Track{{Video: "aaaaaaaaaaa", Title: "Song 1"}, {Video: "bbbbbbbbbbb", Title: "Song 2"}},
	})
	if res.Code != http.StatusOK {
		t.Fatalf("append failed: %d %s", res.Code, res.Body)
	}
	res = doReq(http.MethodPost, memberPath, admA.Token, true, Command{Action: "play"})
	if res.Code != http.StatusOK {
		t.Fatalf("play failed: %d %s", res.Code, res.Body)
	}
	var stateA State
	_ = json.NewDecoder(res.Body).Decode(&stateA)
	if !stateA.ReadyGate || stateA.Gate == nil || stateA.Gate.Total != 2 || stateA.Gate.Ready != 0 {
		t.Fatalf("expected gate 0/2 for capable members, got: %+v", stateA)
	}

	// Legacy client C sees Paused=true and Gate=nil (never crashes, not waited on).
	res = doReq(http.MethodGet, memberPath, admC.Token, false, nil)
	var stateC State
	_ = json.NewDecoder(res.Body).Decode(&stateC)
	if stateC.ReadyGate || stateC.Gate != nil || !stateC.Paused {
		t.Fatalf("legacy client should see paused without gate, got: %+v", stateC)
	}

	// Non-owner guest B can send ready despite EveryoneControls=false.
	res = doReq(http.MethodPost, memberPath, admB.Token, true, Command{Action: "ready", Sequence: stateA.TrackSequence})
	if res.Code != http.StatusOK {
		t.Fatalf("guest B ready failed: %d %s", res.Code, res.Body)
	}
	var stateB State
	_ = json.NewDecoder(res.Body).Decode(&stateB)
	if stateB.Gate == nil || stateB.Gate.Ready != 1 || stateB.Gate.Total != 2 {
		t.Fatalf("expected gate 1/2 after B ready, got: %+v", stateB)
	}

	// Owner A sends ready -> gate releases immediately without waiting for legacy C.
	res = doReq(http.MethodPost, memberPath, admA.Token, true, Command{Action: "ready", Sequence: stateA.TrackSequence})
	var released State
	_ = json.NewDecoder(res.Body).Decode(&released)
	if released.Gate != nil || released.StartsIn <= 0 {
		t.Fatalf("expected gate release once A and B ready, got: %+v", released)
	}

	// Next track opens new gate; B leaves -> gate releases as soon as A is ready (total drops to 1).
	res = doReq(http.MethodPost, memberPath, admA.Token, true, Command{Action: "next"})
	var nextState State
	_ = json.NewDecoder(res.Body).Decode(&nextState)
	if nextState.Gate == nil || nextState.Gate.Total != 2 {
		t.Fatalf("expected new gate 0/2 on next, got: %+v", nextState)
	}
	res = doReq(http.MethodPost, memberPath, admA.Token, true, Command{Action: "ready", Sequence: nextState.TrackSequence})
	if res.Code != http.StatusOK {
		t.Fatalf("owner ready on next failed: %d", res.Code)
	}
	res = doReq(http.MethodDelete, memberPath, admB.Token, true, nil)
	if res.Code != http.StatusNoContent {
		t.Fatalf("leave B failed: %d", res.Code)
	}
	res = doReq(http.MethodGet, memberPath, admA.Token, true, nil)
	var afterLeave State
	_ = json.NewDecoder(res.Body).Decode(&afterLeave)
	if afterLeave.Gate != nil || afterLeave.StartsIn <= 0 {
		t.Fatalf("expected gate release when unready member B left, got: %+v", afterLeave)
	}

	// Verify timeout posts system chat notice naming unready member.
	lobby.rooms[0].mu.Lock()
	lobby.rooms[0].timeline.gateTimeout = 10 * time.Millisecond
	lobby.rooms[0].mu.Unlock()
	res = doReq(http.MethodPost, memberPath, admA.Token, true, Command{Action: "previous"})
	if res.Code != http.StatusOK {
		t.Fatalf("previous failed: %d %s", res.Code, res.Body)
	}
	time.Sleep(25 * time.Millisecond)
	res = doReq(http.MethodGet, memberPath, admA.Token, true, nil)
	var afterTimeout State
	_ = json.NewDecoder(res.Body).Decode(&afterTimeout)
	if afterTimeout.Gate != nil {
		t.Fatalf("expected gate to time out, got: %+v", afterTimeout.Gate)
	}
	foundNotice := false
	for _, msg := range afterTimeout.Chat {
		if msg.Username == reservedSystemUsername && msg.System && strings.Contains(msg.Text, "ayse") && strings.Contains(msg.Text, "hazır değildi") {
			foundNotice = true
			break
		}
	}
	if !foundNotice {
		t.Fatalf("expected timeout notice in chat, got: %+v", afterTimeout.Chat)
	}
}
