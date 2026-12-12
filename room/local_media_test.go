package room

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLocalMediaProtocolCompatibility(t *testing.T) {
	r, err := New("-JdkeI1xDJk")
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	localTrack, err := LocalTrack(LocalDescriptor{
		Kind:       "local",
		Title:      "Yerel Parça",
		Artist:     "Sanatçı",
		Album:      "Albüm",
		DurationMS: 185000,
		Size:       5123456,
		SHA256:     strings.Repeat("b", 64),
	})
	if err != nil {
		t.Fatalf("LocalTrack: %v", err)
	}
	ytTrack := Track{Video: "aaaaaaaaaaa", Title: "YouTube Parça", Duration: 120}

	post := func(cmd Command, localCapable bool) (int, State) {
		body, _ := json.Marshal(cmd)
		req := httptest.NewRequest(http.MethodPost, Endpoint, bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+r.host)
		if localCapable {
			req.Header.Set(localMediaHeader, "1")
		}
		res := httptest.NewRecorder()
		r.ServeHTTP(res, req)
		var st State
		_ = json.NewDecoder(res.Body).Decode(&st)
		return res.Code, st
	}

	get := func(localCapable bool) State {
		req := httptest.NewRequest(http.MethodGet, Endpoint, nil)
		req.Header.Set("Authorization", "Bearer "+r.guest)
		if localCapable {
			req.Header.Set(localMediaHeader, "1")
		}
		res := httptest.NewRecorder()
		r.ServeHTTP(res, req)
		if res.Code != http.StatusOK {
			t.Fatalf("GET status=%d", res.Code)
		}
		var st State
		if err := json.NewDecoder(res.Body).Decode(&st); err != nil {
			t.Fatalf("decode: %v", err)
		}
		return st
	}

	// Queue local track first, then YouTube track, and advance to the local track.
	code, _ := post(Command{Action: "append", Tracks: []Track{localTrack, ytTrack}}, true)
	if code != http.StatusOK {
		t.Fatalf("append status=%d", code)
	}
	code, state := post(Command{Action: "next"}, true)
	if code != http.StatusOK {
		t.Fatalf("next status=%d", code)
	}
	if !state.LocalMedia || state.Local == nil || state.Video != localTrack.Video {
		t.Fatalf("new client expected LocalMedia state, got %+v", state)
	}

	// Legacy client without X-Kaset-Local-Media must hide active local track and filter queue.
	legacy := get(false)
	if legacy.LocalMedia || legacy.Local != nil || legacy.Video != "" {
		t.Fatalf("legacy client must hide active local track: %+v", legacy)
	}
	if len(legacy.Queue) != 1 || legacy.Queue[0].Video != ytTrack.Video {
		t.Fatalf("legacy client queue must filter local tracks, got %+v", legacy.Queue)
	}

	// New client sees both active local track and YouTube track in queue.
	modern := get(true)
	if !modern.LocalMedia || modern.Local == nil || modern.Local.Title != "Yerel Parça" || len(modern.Queue) != 1 {
		t.Fatalf("modern client unexpected state: %+v", modern)
	}

	// Next -> Previous preserves LocalDescriptor.
	_, nextState := post(Command{Action: "next"}, true)
	if nextState.Video != ytTrack.Video || nextState.Local != nil {
		t.Fatalf("expected YouTube track after next, got %+v", nextState)
	}
	_, prevState := post(Command{Action: "previous"}, true)
	if prevState.Video != localTrack.Video || prevState.Local == nil || prevState.Local.SHA256 != localTrack.Local.SHA256 {
		t.Fatalf("expected LocalDescriptor preserved after previous, got %+v", prevState)
	}

	// Invalid local descriptor rejected with 400.
	bad := Track{
		Video: "local-0000000000000000",
		Local: &LocalDescriptor{Kind: "local", Title: "Bad", SHA256: "not-hex"},
	}
	badCode, _ := post(Command{Action: "append", Tracks: []Track{bad}}, true)
	if badCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid local descriptor, got %d", badCode)
	}
}
