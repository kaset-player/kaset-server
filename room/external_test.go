package room

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestExternalTrackValidation(t *testing.T) {
	track, err := ExternalTrack("https://Example.COM/watch?v=1")
	if err != nil {
		t.Fatalf("ExternalTrack valid URL failed: %v", err)
	}
	if !strings.HasPrefix(track.Video, "web-") || track.Source != "https://Example.COM/watch?v=1" || track.Title != "Harici medya · example.com" {
		t.Fatalf("unexpected external track: %+v", track)
	}
	if !validTrack(track) {
		t.Fatal("validTrack rejected valid external track")
	}
	withThumb := track
	withThumb.Thumbnail = "https://example.com/thumb.jpg"
	if validTrack(withThumb) {
		t.Fatal("validTrack accepted thumbnail on external track")
	}
	badHash := track
	badHash.Video = "web-0000"
	if validTrack(badHash) {
		t.Fatal("validTrack accepted mismatched external hash")
	}

	invalid := []string{
		"",
		"file:///etc/passwd",
		"ftp://example.com/video.mp4",
		"https://user:pass@example.com/video",
		"https://127.0.0.1/video",
		"https://[::1]/video",
		"https://localhost/video",
		"https://media.local/video",
		"https://media.internal/video",
		"https://router.home.arpa/video",
		"https://example.com:8443/video",
		"http://example.com:443/video",
		"https://example.com/bad path",
		"https://example.com/bad\\path",
		"https://example.123/video",
	}
	for _, raw := range invalid {
		if _, err := ExternalTrack(raw); err == nil {
			t.Fatalf("ExternalTrack accepted invalid URL %q", raw)
		}
	}
}

func TestExternalMediaProtocolCompatibility(t *testing.T) {
	r, err := New("-JdkeI1xDJk")
	if err != nil {
		t.Fatal(err)
	}
	ext, err := ExternalTrack("https://vimeo.com/123456")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.apply(Command{Action: "append", Tracks: []Track{ext, {Video: "aaaaaaaaaaa", Title: "YT"}}}, r.updated); err != nil {
		t.Fatalf("append failed: %v", err)
	}

	// Legacy client (without X-Kaset-External-Media) does not see external tracks in queue.
	legacyReq := httptest.NewRequest(http.MethodGet, Endpoint, nil)
	legacyReq.Header.Set("Authorization", "Bearer "+r.guest)
	legacyRes := httptest.NewRecorder()
	r.ServeHTTP(legacyRes, legacyReq)
	if legacyRes.Code != http.StatusOK {
		t.Fatalf("legacy GET status: %d", legacyRes.Code)
	}
	var legacyState State
	if err := json.NewDecoder(legacyRes.Body).Decode(&legacyState); err != nil {
		t.Fatal(err)
	}
	if legacyState.ExternalMedia || len(legacyState.Queue) != 1 || legacyState.Queue[0].Video != "aaaaaaaaaaa" {
		t.Fatalf("legacy client saw unexpected state: %+v", legacyState)
	}

	// Advance to external track; legacy client gets empty current track instead of crashing.
	if _, err := r.apply(Command{Action: "next"}, r.updated); err != nil {
		t.Fatal(err)
	}
	legacyRes = httptest.NewRecorder()
	r.ServeHTTP(legacyRes, legacyReq)
	legacyState = State{}
	if err := json.NewDecoder(legacyRes.Body).Decode(&legacyState); err != nil {
		t.Fatal(err)
	}
	if legacyState.Video != "" || legacyState.Source != "" || legacyState.Title != "" {
		t.Fatalf("legacy client saw active external track: %+v", legacyState)
	}

	// New client sees ExternalMedia=true and full Source, and previous/next preserves Source.
	srv := httptest.NewServer(r)
	defer srv.Close()
	_, hostInvite := r.Links("http://" + strings.TrimPrefix(srv.URL, "http://"))
	hostInvite = strings.Replace(hostInvite, "http://127.0.0.1", "http://localhost", 1)
	client, err := Join(hostInvite)
	if err != nil {
		t.Fatal(err)
	}
	state, err := client.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !state.ExternalMedia || state.Source != ext.Source || state.Video != ext.Video {
		t.Fatalf("new client state mismatch: %+v", state)
	}
	if _, err := client.Control(context.Background(), Command{Action: "next"}); err != nil {
		t.Fatal(err)
	}
	prevState, err := client.Control(context.Background(), Command{Action: "previous"})
	if err != nil {
		t.Fatal(err)
	}
	if prevState.Source != ext.Source || prevState.Video != ext.Video {
		t.Fatalf("previous did not preserve external source: %+v", prevState)
	}
}

func TestClientRejectsTamperedExternalState(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"video":"","source":"https://example.com/a","revision":1}`))
	}))
	defer srv.Close()

	r, err := New("-JdkeI1xDJk")
	if err != nil {
		t.Fatal(err)
	}
	_, invite := r.Links(srv.URL)
	client, err := Join(invite)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.State(context.Background()); err == nil {
		t.Fatal("client accepted empty video with non-empty source")
	}
}

func TestThreeMemberLobbyExternalMediaMatrix(t *testing.T) {
	ctx := context.Background()
	lobby := NewLobby()
	srv := httptest.NewServer(lobby)
	defer srv.Close()
	origin := strings.Replace(srv.URL, "http://127.0.0.1", "http://localhost", 1)
	dir, err := OpenDirectory(origin)
	if err != nil {
		t.Fatal(err)
	}

	inviteA, err := dir.Create(ctx, CreateRoom{
		ClientID: "11111111-1111-4111-8111-111111111111", Username: "ayse", Name: "Oda",
		Everyone: true, EveryoneControls: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	rooms, err := dir.List(ctx)
	if err != nil || len(rooms) != 1 {
		t.Fatalf("unexpected room list: %+v err=%v", rooms, err)
	}
	inviteB, err := dir.Enter(ctx, rooms[0].ID, "mehmet", "22222222-2222-4222-8222-222222222222", "")
	if err != nil {
		t.Fatal(err)
	}
	inviteLegacy, err := dir.Enter(ctx, rooms[0].ID, "eski", "33333333-3333-4333-8333-333333333333", "")
	if err != nil {
		t.Fatal(err)
	}

	clientA, err := Join(inviteA)
	if err != nil {
		t.Fatal(err)
	}
	clientB, err := Join(inviteB)
	if err != nil {
		t.Fatal(err)
	}
	ext, err := ExternalTrack("https://vimeo.com/777777")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := clientA.Control(ctx, Command{
		Action: "append",
		Tracks: []Track{ext, {Video: "bbbbbbbbbbb", Title: "Next YT"}},
	}); err != nil {
		t.Fatal(err)
	}

	// Both new clients see the active external track; legacy client (no header) sees empty active track and only YouTube in queue.
	stateB, err := clientB.State(ctx)
	if err != nil || stateB.Source != ext.Source || len(stateB.Queue) != 1 || stateB.Queue[0].Video != "bbbbbbbbbbb" {
		t.Fatalf("member B did not see active external track: %+v err=%v", stateB, err)
	}

	legacyClient, err := Join(inviteLegacy)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, legacyClient.endpoint, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+legacyClient.token)
	res, err := legacyClient.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	var legacyState State
	if err := json.NewDecoder(res.Body).Decode(&legacyState); err != nil {
		t.Fatal(err)
	}
	if legacyState.ExternalMedia || legacyState.Video != "" || legacyState.Source != "" || len(legacyState.Queue) != 1 || legacyState.Queue[0].Video != "bbbbbbbbbbb" {
		t.Fatalf("legacy member saw external track: %+v", legacyState)
	}

	// Room advances to Next YT even if nobody approves; room is never blocked by unapproved clients.
	if _, err := clientA.Control(ctx, Command{Action: "next"}); err != nil {
		t.Fatal(err)
	}
	stateB, err = clientB.State(ctx)
	if err != nil || stateB.Video != "bbbbbbbbbbb" || stateB.Source != "" {
		t.Fatalf("expected room to advance to YouTube track, got: %+v err=%v", stateB, err)
	}
}
