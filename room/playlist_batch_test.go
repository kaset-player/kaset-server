package room

import (
	"net/http"
	"testing"
)

func TestPlaylistBatchPermissionsCapacityAndOrder(t *testing.T) {
	for _, action := range []string{"append", "insert"} {
		t.Run(action, func(t *testing.T) {
			room, err := New("aaaaaaaaaaa")
			if err != nil {
				t.Fatal(err)
			}
			first := Track{Video: "bbbbbbbbbbb", Thumbnail: ThumbnailURL("bbbbbbbbbbb")}
			second := Track{Video: "ccccccccccc"}
			_, code, _ := room.memberState(http.MethodPost, Command{Action: action, Tracks: []Track{first, second}}, false, false, true)
			if code != http.StatusForbidden {
				t.Fatalf("playback permission let user add playlist: %d", code)
			}
			tracks := make([]Track, QueueLimit+1)
			for i := range tracks {
				tracks[i] = first
			}
			_, code, _ = room.memberState(http.MethodPost, Command{Action: action, Tracks: tracks}, false, true, false)
			if code != http.StatusBadRequest {
				t.Fatalf("oversized batch: %d", code)
			}
			forged := Track{Video: second.Video, Thumbnail: "https://example.org/image"}
			_, code, _ = room.memberState(http.MethodPost, Command{Action: action, Tracks: []Track{first, forged}}, false, true, false)
			if code != http.StatusBadRequest {
				t.Fatalf("arbitrary thumbnail: %d", code)
			}
			state, _, _ := room.memberState(http.MethodGet, Command{}, false, true, false)
			if len(state.Queue) != 0 {
				t.Fatal("rejected batch changed the queue")
			}
			tracks[1] = second
			state, code, _ = room.memberState(http.MethodPost, Command{Action: action, Tracks: tracks[:QueueLimit]}, false, true, false)
			if code != http.StatusOK || len(state.Queue) != QueueLimit || state.Queue[0].Video != first.Video || state.Queue[1].Video != second.Video {
				t.Fatalf("batch at limit: HTTP %d, queued %d", code, len(state.Queue))
			}
			_, code, _ = room.memberState(http.MethodPost, Command{Action: action, Tracks: []Track{first}}, true, true, true)
			if code != http.StatusBadRequest {
				t.Fatalf("overfilled queue: %d", code)
			}
		})
	}
}
