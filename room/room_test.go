package room

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRoomPermissions(t *testing.T) {
	r, err := New("-JdkeI1xDJk")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, method, token, command string
		status                       int
	}{
		{"unknown", "GET", "wrong", "", 401},
		{"guest reads", "GET", r.guest, "", 200},
		{"guest cannot control", "POST", r.guest, `{"action":"play"}`, 403},
		{"owner controls", "POST", r.host, `{"action":"play"}`, 200},
		{"invalid seek", "POST", r.host, `{"action":"seek","position":-1}`, 400},
		{"reject arbitrary media URLs", "POST", r.host, `{"action":"track","video":"file:///tmp/media"}`, 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, Endpoint, strings.NewReader(tc.command))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", "Bearer "+tc.token)
			res := httptest.NewRecorder()
			r.ServeHTTP(res, req)
			if res.Code != tc.status || res.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("response: %d %s", res.Code, res.Body)
			}
		})
	}
}

func TestRoomTimeline(t *testing.T) {
	r, err := New("-JdkeI1xDJk")
	if err != nil {
		t.Fatal(err)
	}
	now := r.updated
	if _, err := r.apply(Command{Action: "play"}, now); err != nil {
		t.Fatal(err)
	}
	paused, err := r.apply(Command{Action: "pause"}, now.Add(3*time.Second))
	if err != nil || !paused.Paused || paused.Position != 3 {
		t.Fatalf("paused state: %+v, %v", paused, err)
	}
	position := 29.5
	sought, err := r.apply(Command{Action: "seek", Position: &position}, now.Add(5*time.Second))
	if err != nil || !sought.Paused || sought.Position != position || sought.Revision != 4 {
		t.Fatalf("seek state: %+v, %v", sought, err)
	}
}

func TestJoinStripsInvitationFragment(t *testing.T) {
	r, err := New("-JdkeI1xDJk")
	if err != nil {
		t.Fatal(err)
	}
	guest, _ := r.Links("https://example.com")
	client, err := Join(guest)
	if err != nil || client.endpoint != "https://example.com"+Endpoint || client.token != r.guest {
		t.Fatalf("invite parsing failed: %v", err)
	}
	if _, err := Join(strings.Replace(guest, "https://", "http://", 1)); err == nil {
		t.Fatal("plaintext internet invitation was accepted")
	}
	if _, err := BaseURL("https://example.com/?"); err == nil {
		t.Fatal("unexpected query marker was accepted")
	}
}

func TestQueueAdvancesInOrder(t *testing.T) {
	r, err := New("aaaaaaaaaaa")
	if err != nil {
		t.Fatal(err)
	}
	now := r.updated
	duration := 5.0
	commands := []Command{
		{Action: "duration", Video: "aaaaaaaaaaa", Position: &duration},
		{Action: "append", Tracks: []Track{{Video: "bbbbbbbbbbb", Duration: 3}, {Video: "ccccccccccc", Duration: 2}}},
		{Action: "play"},
	}
	for _, cmd := range commands {
		if _, err := r.apply(cmd, now); err != nil {
			t.Fatal(err)
		}
	}
	state := r.advance(now.Add(5 * time.Second))
	if state.Video != "bbbbbbbbbbb" || state.Paused || len(state.Queue) != 1 || state.Position != 0 {
		t.Fatalf("first advance: %+v", state)
	}
	state = r.advance(now.Add(8*time.Second + trackStartDelay))
	if state.Video != "ccccccccccc" || state.Paused || len(state.Queue) != 0 {
		t.Fatalf("second advance: %+v", state)
	}
	state = r.advance(now.Add(10*time.Second + 2*trackStartDelay))
	if !state.Paused || state.Position != 2 {
		t.Fatalf("queue end: %+v", state)
	}
}

func TestInvalidPlaylistAppendDoesNotPartiallyQueue(t *testing.T) {
	r, err := New("aaaaaaaaaaa")
	if err != nil {
		t.Fatal(err)
	}
	_, err = r.apply(Command{Action: "append", Tracks: []Track{{Video: "bbbbbbbbbbb"}, {Video: "invalid"}}}, r.updated)
	if err == nil || len(r.state.Queue) != 0 {
		t.Fatalf("accepted invalid batch: %+v, %v", r.state, err)
	}
}

func TestShufflePreviousAndStop(t *testing.T) {
	r, err := New("aaaaaaaaaaa")
	if err != nil {
		t.Fatal(err)
	}
	now := r.updated
	apply := func(cmd Command) State {
		t.Helper()
		state, err := r.apply(cmd, now)
		if err != nil {
			t.Fatal(err)
		}
		return state
	}
	apply(Command{Action: "append", Tracks: []Track{{Video: "bbbbbbbbbbb"}, {Video: "ccccccccccc", Album: "Albüm"}}})
	shuffled := apply(Command{Action: "shuffle"})
	if shuffled.Video != "aaaaaaaaaaa" || shuffled.Queue[0].Video != "ccccccccccc" {
		t.Fatalf("invalid shuffle: %+v", shuffled)
	}
	next := apply(Command{Action: "next"})
	if !next.HasPrevious || next.Album != "Albüm" {
		t.Fatalf("next: %+v", next)
	}
	previous := apply(Command{Action: "previous"})
	if previous.HasPrevious || previous.Video != "aaaaaaaaaaa" || previous.Queue[0].Video != "ccccccccccc" {
		t.Fatalf("previous: %+v", previous)
	}
	now = now.Add(time.Second)
	apply(Command{Action: "play"})
	now = now.Add(2 * time.Second)
	stopped := apply(Command{Action: "stop"})
	if !stopped.Stopped || !stopped.Paused || stopped.Position != 0 {
		t.Fatalf("stop: %+v", stopped)
	}
}

func TestQueueRemoveAndClearPreservePlayback(t *testing.T) {
	r, err := New("aaaaaaaaaaa")
	if err != nil {
		t.Fatal(err)
	}
	now := r.updated
	apply := func(cmd Command) State {
		t.Helper()
		state, err := r.apply(cmd, now)
		if err != nil {
			t.Fatal(err)
		}
		return state
	}
	queued := apply(Command{Action: "append", Tracks: []Track{
		{Video: "bbbbbbbbbbb"}, {Video: "bbbbbbbbbbb"},
	}})
	first, second := queued.Queue[0].EntryID, queued.Queue[1].EntryID
	if first == "" || second == "" || first == second {
		t.Fatalf("queue entries did not get unique IDs: %+v", queued.Queue)
	}
	apply(Command{Action: "play"})
	now = now.Add(15 * time.Second)
	removed := apply(Command{Action: "remove", EntryID: second})
	if len(removed.Queue) != 1 || removed.Queue[0].EntryID != first ||
		removed.Video != "aaaaaaaaaaa" || removed.Paused || removed.Position != 15 {
		t.Fatalf("remove interrupted playback or deleted the wrong entry: %+v", removed)
	}
	if _, err := r.apply(Command{Action: "remove", EntryID: second}, now); err == nil {
		t.Fatal("stale queue entry was accepted")
	}
	cleared := apply(Command{Action: "clear"})
	if len(cleared.Queue) != 0 || cleared.Video != removed.Video || cleared.Paused || cleared.Position != 15 {
		t.Fatalf("clear interrupted playback: %+v", cleared)
	}
	if allowedRoomAction("remove", true, false) || allowedRoomAction("clear", true, false) ||
		!allowedRoomAction("remove", false, true) || !allowedRoomAction("clear", false, true) {
		t.Fatal("queue editing has incorrect permissions")
	}
}

func TestInsertTracksAtSelectedQueueEntry(t *testing.T) {
	r, err := New("aaaaaaaaaaa")
	if err != nil {
		t.Fatal(err)
	}
	now := r.updated
	added, err := r.apply(Command{Action: "append", Tracks: []Track{{Video: "bbbbbbbbbbb"}, {Video: "ccccccccccc"}}}, now)
	if err != nil {
		t.Fatal(err)
	}
	anchor := added.Queue[0].EntryID
	inserted, err := r.apply(Command{Action: "insert", EntryID: anchor, Tracks: []Track{{Video: "ddddddddddd"}, {Video: "eeeeeeeeeee"}}}, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(inserted.Queue) != 4 || inserted.Queue[0].EntryID != anchor || inserted.Queue[1].Video != "ddddddddddd" ||
		inserted.Queue[2].Video != "eeeeeeeeeee" || inserted.Queue[3].Video != "ccccccccccc" || inserted.Video != "aaaaaaaaaaa" {
		t.Fatalf("incorrect insertion: %+v", inserted)
	}
	front, err := r.apply(Command{Action: "insert", Tracks: []Track{{Video: "fffffffffff"}}}, now)
	if err != nil || front.Queue[0].Video != "fffffffffff" {
		t.Fatalf("incorrect front insertion: %+v, %v", front, err)
	}
	if _, err := r.apply(Command{Action: "insert", EntryID: "gone", Tracks: []Track{{Video: "ggggggggggg"}}}, now); err == nil {
		t.Fatal("a stale insertion anchor was accepted")
	}
	if !allowedRoomAction("insert", true, false) || allowedRoomAction("insert", false, true) {
		t.Fatal("insertion did not follow the room's add policy")
	}
}

func TestRoomTransitionHoldsStartWhileQueueChanges(t *testing.T) {
	r, err := New("aaaaaaaaaaa")
	if err != nil {
		t.Fatal(err)
	}
	now := r.updated
	if _, err := r.apply(Command{Action: "append", Tracks: []Track{{Video: "aaaaaaaaaaa", Duration: 30}}}, now); err != nil {
		t.Fatal(err)
	}
	if _, err := r.apply(Command{Action: "play"}, now); err != nil {
		t.Fatal(err)
	}
	next, err := r.apply(Command{Action: "next"}, now)
	if err != nil || next.TrackSequence != 2 || next.StartsIn != trackStartDelay.Seconds() || next.PreviousVideo != "aaaaaaaaaaa" {
		t.Fatalf("next: %+v, %v", next, err)
	}
	if _, err := r.apply(Command{Action: "append", Tracks: []Track{{Video: "bbbbbbbbbbb"}}}, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	waiting := r.snapshot(now.Add(time.Second))
	if waiting.Position != 0 || waiting.StartsIn != 1 {
		t.Fatalf("waiting: %+v", waiting)
	}
	started := r.snapshot(now.Add(trackStartDelay + time.Second))
	if started.Position != 1 || started.StartsIn != 0 {
		t.Fatalf("started: %+v", started)
	}
}
