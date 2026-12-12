// Package room shares a playback timeline without serving media.
package room

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	randv2 "math/rand/v2"
	"net/http"
	"slices"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/kaset-player/kaset-server/internal/version"
)

// ErrUnauthorized indicates an expired or incorrect invitation.
var ErrUnauthorized = errors.New("oda üyeliği sona erdi veya davet geçersiz")

// ErrCreationKeyRequired indicates that the server explicitly restricts room creation.
var ErrCreationKeyRequired = errors.New("sunucu oda oluşturma anahtarı gerekli veya yanlış")

const (
	trackStartDelay  = 2 * time.Second
	readyGateTimeout = 12 * time.Second
)

type timelineState struct {
	State
	history []Track
}

// Room owns a single private timeline.
type Room struct {
	mu           sync.Mutex
	state        timelineState
	updated      time.Time
	startAt      time.Time
	gateActive   bool
	gateSeq      uint64
	gateDeadline time.Time
	gateTimeout  time.Duration
	readySeq     uint64
	gateReady    map[string]struct{}
	guest, host  string
}

// New creates a paused room with separate guest and owner credentials.
func New(id string) (*Room, error) {
	if !validVideoID(id) {
		return nil, fmt.Errorf("geçersiz video kimliği")
	}
	return &Room{
		state: timelineState{State: State{Video: id, Paused: true, Revision: 1, TrackSequence: 1}}, updated: time.Now(),
		guest: secret(), host: secret(),
	}, nil
}

func secret() string {
	var data [32]byte
	_, _ = rand.Read(data[:])
	return base64.RawURLEncoding.EncodeToString(data[:])
}

// Links returns separate guest and owner links for the same public address.
func (r *Room) Links(base string) (guest, host string) {
	return base + Endpoint + "#" + r.guest, base + Endpoint + "#" + r.host
}

func (r *Room) snapshot(now time.Time) timelineState {
	return r.snapshotWith(now, nil)
}

func (r *Room) snapshotWith(now time.Time, capable []string) timelineState {
	current := r.state
	current.StartsIn = 0
	current.Gate = nil
	if r.gateActive && !current.Paused && current.Video != "" && r.gateSeq == current.TrackSequence {
		ready := r.readyCount(capable, current.TrackSequence)
		current.Gate = &Gate{
			Ready:     ready,
			Total:     len(capable),
			ExpiresIn: max(0.0, r.gateDeadline.Sub(now).Seconds()),
		}
		return current
	}
	if !current.Paused {
		if r.startAt.After(now) {
			current.StartsIn = r.startAt.Sub(now).Seconds()
		} else {
			updated := r.updated
			if r.startAt.After(updated) {
				updated = r.startAt
			}
			current.Position += now.Sub(updated).Seconds()
		}
	}
	return current
}

func (r *Room) advance(now time.Time) timelineState {
	state, _ := r.advanceWith(now, nil)
	return state
}

func (r *Room) advanceWith(now time.Time, capable []string) (timelineState, []string) {
	timedOut := r.evaluateGate(now, capable)
	current := r.snapshotWith(now, capable)
	if r.gateActive || current.Paused || current.Duration == 0 || current.Position < current.Duration {
		return current, timedOut
	}
	if len(current.Queue) == 0 {
		current.Position, current.Paused = current.Duration, true
		r.gateActive = false
		r.startAt = time.Time{}
	} else {
		current = next(current)
		r.resetReady(current.TrackSequence)
		if len(capable) > 0 {
			r.openGate(current, now, capable)
		} else {
			r.scheduleStart(current, now)
		}
	}
	current.Revision++
	r.state, r.updated = current, now
	return r.snapshotWith(now, capable), timedOut
}

func (r *Room) resetReady(seq uint64) {
	r.readySeq = seq
	r.gateReady = nil
}

func (r *Room) readyCount(capable []string, seq uint64) int {
	if r.readySeq != seq || len(r.gateReady) == 0 {
		return 0
	}
	count := 0
	for _, id := range capable {
		if _, ok := r.gateReady[id]; ok {
			count++
		}
	}
	return count
}

func (r *Room) openGate(state timelineState, now time.Time, capable []string) bool {
	r.startAt = time.Time{}
	if state.Paused || state.Video == "" || len(capable) == 0 {
		r.gateActive = false
		return false
	}
	if r.readyCount(capable, state.TrackSequence) >= len(capable) {
		r.gateActive = false
		return false
	}
	timeout := r.gateTimeout
	if timeout <= 0 {
		timeout = readyGateTimeout
	}
	r.gateActive = true
	r.gateSeq = state.TrackSequence
	r.gateDeadline = now.Add(timeout)
	return true
}

func (r *Room) evaluateGate(now time.Time, capable []string) []string {
	if !r.gateActive {
		return nil
	}
	if r.state.Paused || r.state.Video == "" || r.gateSeq != r.state.TrackSequence {
		r.gateActive = false
		return nil
	}
	var unready []string
	for _, id := range capable {
		if r.readySeq != r.state.TrackSequence {
			unready = append(unready, id)
			continue
		}
		if _, ok := r.gateReady[id]; !ok {
			unready = append(unready, id)
		}
	}
	if len(unready) == 0 {
		r.gateActive = false
		r.updated = now
		r.startAt = now.Add(trackStartDelay)
		r.state.Revision++
		return nil
	}
	if !now.Before(r.gateDeadline) {
		r.gateActive = false
		r.updated = now
		r.startAt = now.Add(trackStartDelay)
		r.state.Revision++
		return unready
	}
	return nil
}

func (r *Room) syncMembers(now time.Time, capable []string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.evaluateGate(now, capable)
}

func (r *Room) scheduleStart(state timelineState, now time.Time) {
	r.gateActive = false
	r.startAt = time.Time{}
	if !state.Paused {
		r.startAt = now.Add(trackStartDelay)
	}
}

func next(current timelineState) timelineState {
	track := current.Queue[0]
	if current.Video != "" {
		history := current.history
		if len(history) >= QueueLimit {
			history = history[1:]
		}
		current.history = append(slices.Clone(history), playingTrack(current))
	}
	current.Queue = current.Queue[1:]
	return setTrack(current, track)
}

func playingTrack(state timelineState) Track {
	return Track{EntryID: secret(), Video: state.Video, Source: state.Source, Local: state.Local, Title: state.Title, Artist: state.Artist, Album: state.Album, Duration: state.Duration}
}

func setTrack(state timelineState, track Track) timelineState {
	state.Video, state.Source, state.Local, state.Title, state.Artist, state.Album = track.Video, track.Source, track.Local, track.Title, track.Artist, track.Album
	state.Duration, state.Position = track.Duration, 0
	state.Stopped = false
	state.TrackSequence++
	state.HasPrevious = len(state.history) > 0
	state.PreviousVideo = ""
	if state.HasPrevious {
		state.PreviousVideo = state.history[len(state.history)-1].Video
	}
	return state
}

func validDuration(value float64) bool {
	return value >= 0 && value <= 7*24*3600
}

func validTrack(track Track) bool {
	return validTrackMedia(track) && validDuration(track.Duration) &&
		len(track.Title) <= 256 && utf8.ValidString(track.Title) &&
		len(track.Artist) <= 256 && utf8.ValidString(track.Artist) &&
		len(track.Album) <= 256 && utf8.ValidString(track.Album) &&
		(track.Thumbnail == "" || track.Thumbnail == ThumbnailURL(track.Video))
}

func (r *Room) apply(cmd Command, now time.Time) (State, error) {
	state, _, err := r.applyWith(cmd, now, "", nil)
	return state, err
}

func (r *Room) applyWith(cmd Command, now time.Time, memberID string, capable []string) (State, []string, error) {
	current, timedOut := r.advanceWith(now, capable)
	switch cmd.Action {
	case "ready":
		if cmd.Sequence == 0 || cmd.Sequence != current.TrackSequence || memberID == "" {
			return r.snapshotWith(now, capable).State, timedOut, nil
		}
		if r.readySeq != current.TrackSequence || r.gateReady == nil {
			r.readySeq = current.TrackSequence
			r.gateReady = make(map[string]struct{})
		}
		r.gateReady[memberID] = struct{}{}
		if extra := r.evaluateGate(now, capable); len(extra) > 0 {
			timedOut = append(timedOut, extra...)
		}
		return r.snapshotWith(now, capable).State, timedOut, nil
	case "play":
		if current.Duration > 0 && current.Position >= current.Duration {
			current.Position = 0
		}
		wasPaused := current.Paused
		current.Paused, current.Stopped = false, false
		if wasPaused {
			r.openGate(current, now, capable)
		}
	case "pause":
		current.Paused = true
		r.gateActive = false
		r.startAt = time.Time{}
	case "stop":
		current.Paused, current.Stopped, current.Position = true, true, 0
		r.gateActive = false
		r.gateReady = nil
		r.startAt = time.Time{}
	case "seek":
		if cmd.Position == nil || math.IsNaN(*cmd.Position) || math.IsInf(*cmd.Position, 0) || *cmd.Position < 0 || *cmd.Position > 7*24*3600 {
			return State{}, timedOut, fmt.Errorf("oynatma konumu geçersiz")
		}
		current.Position = *cmd.Position
		if current.Duration > 0 {
			current.Position = min(current.Position, current.Duration)
		}
	case "track":
		if !validVideoID(cmd.Video) {
			return State{}, timedOut, fmt.Errorf("video kimliği geçersiz")
		}
		if current.Video != "" && current.Video != cmd.Video {
			history := current.history
			if len(history) >= QueueLimit {
				history = history[1:]
			}
			current.history = append(slices.Clone(history), playingTrack(current))
		}
		current = setTrack(current, Track{Video: cmd.Video})
		r.resetReady(current.TrackSequence)
		if len(capable) > 0 && !current.Paused {
			r.openGate(current, now, capable)
		} else {
			r.scheduleStart(current, now)
		}
	case "duration":
		if current.Video != cmd.Video || cmd.Position == nil || !validDuration(*cmd.Position) || *cmd.Position == 0 {
			return State{}, timedOut, fmt.Errorf("parça süresi geçersiz")
		}
		current.Duration = *cmd.Position
	case "append", "insert":
		if len(cmd.Tracks) == 0 || len(cmd.Tracks) > QueueLimit-len(current.Queue) {
			return State{}, timedOut, fmt.Errorf("oda kuyruğu en fazla %d parça alır", QueueLimit)
		}
		for _, track := range cmd.Tracks {
			if !validTrack(track) {
				return State{}, timedOut, fmt.Errorf("kuyruk parçası geçersiz")
			}
		}
		incoming := slices.Clone(cmd.Tracks)
		for i := range incoming {
			incoming[i].EntryID = secret()
		}
		index := len(current.Queue)
		if cmd.Action == "insert" {
			index = 0
			if cmd.EntryID != "" {
				anchor := slices.IndexFunc(current.Queue, func(track Track) bool {
					return track.EntryID == cmd.EntryID
				})
				if anchor < 0 {
					return State{}, timedOut, fmt.Errorf("ekleme noktası artık kuyrukta değil")
				}
				index = anchor + 1
			}
		}
		current.Queue = slices.Insert(slices.Clone(current.Queue), index, incoming...)
		if current.Video == "" {
			current = next(current)
			r.resetReady(current.TrackSequence)
			if len(capable) > 0 && !current.Paused {
				r.openGate(current, now, capable)
			} else {
				r.scheduleStart(current, now)
			}
			break
		}
		r.state, r.updated = current, now
		return r.snapshotWith(now, capable).State, timedOut, nil
	case "remove":
		index := slices.IndexFunc(current.Queue, func(track Track) bool {
			return cmd.EntryID != "" && track.EntryID == cmd.EntryID
		})
		if index < 0 {
			return State{}, timedOut, fmt.Errorf("parça artık kuyrukta değil")
		}
		current.Queue = slices.Delete(slices.Clone(current.Queue), index, index+1)
		r.state, r.updated = current, now
		return r.snapshotWith(now, capable).State, timedOut, nil
	case "clear":
		current.Queue = nil
		r.state, r.updated = current, now
		return r.snapshotWith(now, capable).State, timedOut, nil
	case "shuffle":
		if len(current.Queue) < 2 {
			return State{}, timedOut, fmt.Errorf("karıştırmak için sırada en az iki parça olmalı")
		}
		current.Queue = slices.Clone(current.Queue)
		changed := false
		randv2.Shuffle(len(current.Queue), func(i, j int) {
			changed = changed || i != j
			current.Queue[i], current.Queue[j] = current.Queue[j], current.Queue[i]
		})
		if !changed {
			current.Queue[0], current.Queue[1] = current.Queue[1], current.Queue[0]
		}
		r.state, r.updated = current, now
		return r.snapshotWith(now, capable).State, timedOut, nil
	case "previous":
		if len(current.history) == 0 || len(current.Queue) >= QueueLimit {
			return State{}, timedOut, fmt.Errorf("önceki parçaya geçilemiyor")
		}
		previous := current.history[len(current.history)-1]
		current.history = current.history[:len(current.history)-1]
		current.Queue = append([]Track{playingTrack(current)}, current.Queue...)
		current = setTrack(current, previous)
		r.resetReady(current.TrackSequence)
		if len(capable) > 0 && !current.Paused {
			r.openGate(current, now, capable)
		} else {
			r.scheduleStart(current, now)
		}
	case "next":
		if len(current.Queue) == 0 {
			return State{}, timedOut, fmt.Errorf("oda kuyruğu boş")
		}
		current = next(current)
		r.resetReady(current.TrackSequence)
		if len(capable) > 0 && !current.Paused {
			r.openGate(current, now, capable)
		} else {
			r.scheduleStart(current, now)
		}
	default:
		return State{}, timedOut, fmt.Errorf("oda komutu geçersiz")
	}
	current.Revision++
	r.state, r.updated = current, now
	return r.snapshotWith(now, capable).State, timedOut, nil
}

func matches(header, token string) bool {
	return subtle.ConstantTimeCompare([]byte(header), []byte("Bearer "+token)) == 1
}

// ServeHTTP authenticates room members and authorizes controls only for the owner.
func (r *Room) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if req.URL.Path != Endpoint || req.URL.RawQuery != "" {
		http.NotFound(w, req)
		return
	}
	auth := req.Header.Get("Authorization")
	owner := matches(auth, r.host)
	if !owner && !matches(auth, r.guest) {
		http.Error(w, "oda daveti geçersiz", http.StatusUnauthorized)
		return
	}
	r.serveMember(w, req, owner, owner, owner)
}

func (r *Room) serveMember(w http.ResponseWriter, req *http.Request, owner, canAppend, canControl bool) {
	var cmd Command
	if req.Method == http.MethodPost {
		if !owner {
			http.Error(w, "bu işlem için oda yetkisi gerekiyor", http.StatusForbidden)
			return
		}
		if !readRoomJSON(w, req, &cmd, 1024<<10) {
			return
		}
	}
	state, code, message := r.memberState(req.Method, cmd, owner, canAppend, canControl)
	if code != http.StatusOK {
		http.Error(w, message, code)
		return
	}
	writeState(w, req, state)
}

func (r *Room) memberState(method string, cmd Command, owner, canAppend, canControl bool) (State, int, string) {
	state, _, code, message := r.memberStateWith(method, cmd, owner, canAppend, canControl, "", nil)
	return state, code, message
}

func (r *Room) memberStateWith(method string, cmd Command, owner, canAppend, canControl bool, memberID string, capable []string) (State, []string, int, string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var state State
	var timedOut []string
	now := time.Now()
	switch method {
	case http.MethodGet:
		var snap timelineState
		snap, timedOut = r.advanceWith(now, capable)
		state = snap.State
	case http.MethodPost:
		if !owner && !allowedRoomAction(cmd.Action, canAppend, canControl) {
			return State{}, nil, http.StatusForbidden, "bu işlem için oda yetkisi gerekiyor"
		}
		var err error
		state, timedOut, err = r.applyWith(cmd, now, memberID, capable)
		if err != nil {
			return State{}, timedOut, http.StatusBadRequest, err.Error()
		}
	default:
		return State{}, nil, http.StatusMethodNotAllowed, "yöntem desteklenmiyor"
	}
	state.Owner, state.CanAppend, state.CanControl, state.QueueSupported = owner, canAppend, canControl, true
	state.InsertSupported = true
	return state, timedOut, http.StatusOK, ""
}

func writeState(w http.ResponseWriter, req *http.Request, state State) {
	if req.Header.Get(externalMediaHeader) == "1" {
		state.ExternalMedia = true
	} else {
		if state.Source != "" {
			state.Video, state.Source, state.Title, state.Artist, state.Album, state.Duration = "", "", "", "", "", 0
		}
		if !validVideoID(state.PreviousVideo) {
			state.PreviousVideo = ""
		}
		state.Queue = slices.DeleteFunc(slices.Clone(state.Queue), func(track Track) bool { return track.Source != "" })
	}
	if req.Header.Get(localMediaHeader) == "1" {
		state.LocalMedia = true
	} else {
		if state.Local != nil {
			state.Video, state.Source, state.Local, state.Title, state.Artist, state.Album, state.Duration = "", "", nil, "", "", "", 0
		}
		if !validVideoID(state.PreviousVideo) {
			state.PreviousVideo = ""
		}
		state.Queue = slices.DeleteFunc(slices.Clone(state.Queue), func(track Track) bool { return track.Local != nil })
	}
	if req.Header.Get(readyGateHeader) == "1" {
		state.ReadyGate = true
	} else {
		if state.Gate != nil {
			state.Paused = true
			state.Gate = nil
		}
		state.ReadyGate = false
	}
	state.ServerVersion = version.Number
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(state)
}

func allowedRoomAction(action string, canAppend, canControl bool) bool {
	switch action {
	case "ready":
		return true
	case "append", "insert":
		return canAppend
	case "play", "pause", "stop", "seek", "next", "previous", "shuffle", "track", "remove", "clear":
		return canControl
	default:
		return false
	}
}
