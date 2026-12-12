package room

import (
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	protocol "github.com/kaset-player/kaset-protocol"
	"golang.org/x/crypto/argon2"
	"golang.org/x/text/unicode/norm"
)

const (
	memberTTL                  = 25 * time.Second
	maxRooms                   = 100
	maxMembers                 = 100
	maxBlocked                 = 1024
	maxClientRooms             = 3
	maxClientRequests          = 120
	clientRequestWindow        = 10 * time.Second
	maxLobbyConcurrentRequests = 128
)

type membership struct {
	token, source string
	id, username  string
	clientID      uuid.UUID
	seen          time.Time
	readyGate     bool
}

type blockedMember struct {
	clientID uuid.UUID
	nameKey  string
}

type lobbyRoom struct {
	creatorID       uuid.UUID
	creatorSource   string
	blocked         []blockedMember
	mu              sync.Mutex
	info            Listing
	hash            []byte
	timeline        *Room
	members         []membership
	chat            []ChatMessage
	chatSequence    uint64
	warnedOldClient bool
}

func (r *lobbyRoom) expire(now time.Time) {
	before := len(r.members)
	r.members = slices.DeleteFunc(r.members, func(m membership) bool { return now.Sub(m.seen) > memberTTL })
	if len(r.members) == 0 {
		r.chat = nil
		return
	}
	if len(r.members) != before && r.timeline != nil {
		if timedOut := r.timeline.syncMembers(now, r.capableMembers()); len(timedOut) > 0 {
			r.noteGateTimeout(timedOut, now)
		}
	}
}

func (r *lobbyRoom) capableMembers() []string {
	var ids []string
	for _, m := range r.members {
		if m.readyGate {
			ids = append(ids, m.id)
		}
	}
	return ids
}

func (r *lobbyRoom) noteGateTimeout(unreadyIDs []string, now time.Time) {
	if len(unreadyIDs) == 0 {
		return
	}
	var names []string
	for _, id := range unreadyIDs {
		for _, m := range r.members {
			if m.id == id {
				names = append(names, m.username)
				break
			}
		}
	}
	if len(names) == 0 {
		return
	}
	var label string
	if len(names) > 3 {
		label = fmt.Sprintf("%s ve %d kişi", strings.Join(names[:3], ", "), len(names)-3)
	} else {
		label = strings.Join(names, ", ")
	}
	r.appendSystemChat(label+" hazır değildi, yetişiyor.", now)
}

func (r *lobbyRoom) appendSystemChat(text string, now time.Time) {
	r.chatSequence++
	message := ChatMessage{ID: r.chatSequence, Username: reservedSystemUsername, SentAt: now.UTC(), Text: text, System: true}
	if len(r.chat) == chatHistoryLimit {
		copy(r.chat, r.chat[1:])
		r.chat[len(r.chat)-1] = message
	} else {
		r.chat = append(r.chat, message)
	}
}

type rateCounter struct {
	window time.Time
	count  int
}

// Lobby keeps rooms and membership order for the life of the server.
type Lobby struct {
	inFlight         chan struct{}
	mu               sync.Mutex
	rateMu           sync.Mutex
	rooms            []*lobbyRoom
	rates            map[string]rateCounter
	nextSweep        time.Time
	creationKey      string
	trustProxy       bool
	rejectOldClients bool
	warnBelowClient  string
	blockBelowClient string
	kdf              chan struct{}
}

// SetRejectOldClients enables rejecting clients below the critical block_below_peer threshold on join.
func (l *Lobby) SetRejectOldClients(enabled bool) {
	l.mu.Lock()
	l.rejectOldClients = enabled
	l.mu.Unlock()
}

// SetBlockBelowClient updates the critical minimum client version threshold from the signed manifest.
func (l *Lobby) SetBlockBelowClient(ver string) {
	l.mu.Lock()
	l.blockBelowClient = strings.TrimSpace(ver)
	l.mu.Unlock()
}

func (l *Lobby) isClientBlocked(clientVer string) (string, bool) {
	l.mu.Lock()
	enabled := l.rejectOldClients
	threshold := l.blockBelowClient
	l.mu.Unlock()
	if !enabled || threshold == "" {
		return "", false
	}
	if protocol.IsBelowVersion(clientVer, threshold) {
		return threshold, true
	}
	return "", false
}

// SetWarnBelowClient updates the minimum client version threshold from the server's signed manifest.
func (l *Lobby) SetWarnBelowClient(ver string) {
	l.mu.Lock()
	l.warnBelowClient = strings.TrimSpace(ver)
	l.mu.Unlock()
}

func (l *Lobby) warnBelowThreshold() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.warnBelowClient
}

// Notify posts a system message from "Sunucu" to one named room or all active rooms.
func (l *Lobby) Notify(roomName, text string, now time.Time) int {
	text = cleanChatText(text)
	if text == "" || utf8.RuneCountInString(text) > chatTextLimit {
		return 0
	}
	l.mu.Lock()
	l.prune(now)
	targets := slices.Clone(l.rooms)
	l.mu.Unlock()
	notified := 0
	for _, r := range targets {
		if roomName != "" && !strings.EqualFold(r.info.Name, roomName) {
			continue
		}
		r.mu.Lock()
		if len(r.members) > 0 {
			r.appendSystemChat(text, now)
			notified++
		}
		r.mu.Unlock()
	}
	return notified
}

func (l *Lobby) checkClientVersion(r *lobbyRoom, clientVer string, now time.Time) {
	threshold := l.warnBelowThreshold()
	if threshold == "" || !protocol.IsBelowVersion(clientVer, threshold) {
		return
	}
	slog.Warn("eski Kaset istemcisi bağlandı", "client_version", clientVer, "warn_below", threshold, "room", r.info.Name)
	if !r.warnedOldClient {
		r.warnedOldClient = true
		r.appendSystemChat("Bir üyenin Kaset sürümü eski. Güncellemek için: kaset update", now)
	}
}

// NewLobby creates an empty room directory.
func NewLobby() *Lobby {
	return &Lobby{
		rates: make(map[string]rateCounter), kdf: make(chan struct{}, 2),
		inFlight: make(chan struct{}, maxLobbyConcurrentRequests),
	}
}

func (l *Lobby) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	select {
	case l.inFlight <- struct{}{}:
		defer func() { <-l.inFlight }()
	default:
		w.Header().Set("Retry-After", "1")
		http.Error(w, "oda sunucusu meşgul", http.StatusServiceUnavailable)
		return
	}
	source := l.source(req)
	now := time.Now()
	if !l.allow("requests:"+source, 360, 10*time.Second, now) {
		rateLimited(w)
		return
	}
	if req.URL.Path == LobbyEndpoint {
		l.directory(w, req, source, now)
		return
	}
	path, ok := strings.CutPrefix(req.URL.Path, LobbyEndpoint+"/")
	id, verb, _ := strings.Cut(path, "/")
	if !ok || !validToken(id) {
		http.NotFound(w, req)
		return
	}
	l.mu.Lock()
	l.prune(now)
	var entry *lobbyRoom
	for _, candidate := range l.rooms {
		if candidate.info.ID == id {
			entry = candidate
			break
		}
	}
	l.mu.Unlock()
	if entry == nil {
		http.NotFound(w, req)
		return
	}
	if verb == "join" && req.Method == http.MethodPost {
		l.join(w, req, entry, source, now)
		return
	}
	if verb != "" {
		http.NotFound(w, req)
		return
	}
	l.member(w, req, entry, now)
}

func (l *Lobby) source(req *http.Request) string {
	host, _, _ := net.SplitHostPort(req.RemoteAddr)
	if l.trustProxy && LocalHost(host) {
		if ip := net.ParseIP(req.Header.Get("X-Kaset-Peer")); ip != nil {
			return ip.String()
		}
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.String()
	}
	return "unknown"
}

func (l *Lobby) allow(key string, limit int, window time.Duration, now time.Time) bool {
	l.rateMu.Lock()
	defer l.rateMu.Unlock()
	if !now.Before(l.nextSweep) {
		for key, entry := range l.rates {
			if now.Sub(entry.window) >= time.Minute {
				delete(l.rates, key)
			}
		}
		l.nextSweep = now.Add(time.Minute)
	}
	entry, known := l.rates[key]
	if !known && len(l.rates) >= 16384 {
		return false
	}
	if !known || now.Sub(entry.window) >= window {
		entry = rateCounter{window: now}
	}
	if entry.count >= limit {
		return false
	}
	entry.count++
	l.rates[key] = entry
	return true
}

func rateLimited(w http.ResponseWriter) {
	w.Header().Set("Retry-After", "60")
	http.Error(w, "çok fazla oda isteği, daha sonra tekrar dene", http.StatusTooManyRequests)
}

// prune is called with the directory lock held.
func (l *Lobby) prune(now time.Time) {
	l.rooms = slices.DeleteFunc(l.rooms, func(entry *lobbyRoom) bool {
		entry.mu.Lock()
		defer entry.mu.Unlock()
		entry.expire(now)
		return len(entry.members) == 0
	})
}

func (l *Lobby) directory(w http.ResponseWriter, req *http.Request, source string, now time.Time) {
	switch req.Method {
	case http.MethodGet:
		l.mu.Lock()
		l.prune(now)
		list := make([]Listing, 0, len(l.rooms))
		for _, entry := range l.rooms {
			entry.mu.Lock()
			info := entry.info
			info.Members = len(entry.members)
			entry.mu.Unlock()
			if info.Members > 0 {
				list = append(list, info)
			}
		}
		l.mu.Unlock()
		writeJSON(w, list)
	case http.MethodPost:
		l.create(w, req, source, now)
	default:
		http.Error(w, "yöntem desteklenmiyor", http.StatusMethodNotAllowed)
	}
}

func (l *Lobby) create(w http.ResponseWriter, req *http.Request, source string, now time.Time) {
	if !l.allow("create:"+source, 8, time.Minute, now) {
		rateLimited(w)
		return
	}
	var input CreateRoom
	if !readRoomJSON(w, req, &input, 4096) {
		return
	}
	if l.creationKey != "" && subtle.ConstantTimeCompare([]byte(input.CreationKey), []byte(l.creationKey)) != 1 {
		w.Header().Set("X-Kaset-Creation-Key", "required")
		http.Error(w, ErrCreationKeyRequired.Error(), http.StatusForbidden)
		return
	}
	clientID, ok := validClientID(input.ClientID)
	if !ok {
		http.Error(w, "istemci kimliği geçersiz, Kaset istemcisini güncelle", http.StatusBadRequest)
		return
	}
	username, ok := validUsername(input.Username)
	if !ok {
		http.Error(w, "geçerli bir kullanıcı adı gerekli", http.StatusBadRequest)
		return
	}
	name := strings.TrimSpace(input.Name)
	if name == "" || len(name) > 80 || strings.ContainsFunc(name, unicode.IsControl) || len(input.Password) > 128 {
		http.Error(w, "oda adı veya şifre geçersiz", http.StatusBadRequest)
		return
	}
	id := secret()
	var hash []byte
	if input.Password != "" {
		hash = l.passwordHash(id, input.Password)
		if hash == nil {
			rateLimited(w)
			return
		}
	}
	entry := &lobbyRoom{
		info:     Listing{ID: id, Name: name, Locked: input.Password != "", Everyone: input.Everyone, EveryoneControls: input.EveryoneControls},
		hash:     hash,
		timeline: &Room{state: timelineState{State: State{Paused: true, Revision: 1}}, updated: now},
	}
	if threshold, blocked := l.isClientBlocked(req.Header.Get(clientVersionHeader)); blocked {
		http.Error(w, fmt.Sprintf("Kaset istemci sürümün kritik eşiğin (%s) altında. Güncellemek için: kaset update", threshold), http.StatusUpgradeRequired)
		return
	}
	credential, code := l.addRoom(entry, source, username, clientID, req.Header.Get(readyGateHeader) == "1", req.Header.Get(clientVersionHeader), now)
	if code != http.StatusOK {
		http.Error(w, "oda adı kullanılıyor veya oda sınırına ulaşıldı", code)
		return
	}
	writeJSON(w, credential)
}

func (l *Lobby) addRoom(entry *lobbyRoom, source, username string, clientID uuid.UUID, readyGate bool, clientVer string, now time.Time) (admission, int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.prune(now)
	if len(l.rooms) >= maxRooms {
		return admission{}, http.StatusServiceUnavailable
	}
	sourceRooms, clientRooms := 0, 0
	for _, existing := range l.rooms {
		if strings.EqualFold(existing.info.Name, entry.info.Name) {
			return admission{}, http.StatusConflict
		}
		if existing.creatorSource == source {
			sourceRooms++
		}
		if existing.creatorID == clientID {
			clientRooms++
		}
	}
	if sourceRooms >= 5 || clientRooms >= maxClientRooms {
		return admission{}, http.StatusTooManyRequests
	}
	entry.creatorSource, entry.creatorID = source, clientID
	credential := entry.addMember(source, username, clientID, readyGate, now)
	if threshold := l.warnBelowClient; threshold != "" && protocol.IsBelowVersion(clientVer, threshold) {
		slog.Warn("eski Kaset istemcisi oda oluşturdu", "client_version", clientVer, "warn_below", threshold, "room", entry.info.Name)
		entry.warnedOldClient = true
		entry.appendSystemChat("Bir üyenin Kaset sürümü eski. Güncellemek için: kaset update", now)
	}
	l.rooms = append(l.rooms, entry)
	return credential, http.StatusOK
}

type admission struct {
	ID    string `json:"id"`
	Token string `json:"token"`
}

func (r *lobbyRoom) addMember(source, username string, clientID uuid.UUID, readyGate bool, now time.Time) admission {
	token := secret()
	r.members = append(r.members, membership{token: token, source: source, id: secret(), username: username, clientID: clientID, seen: now, readyGate: readyGate})
	return admission{ID: r.info.ID, Token: token}
}

func (l *Lobby) passwordHash(salt, password string) []byte {
	select {
	case l.kdf <- struct{}{}:
		defer func() { <-l.kdf }()
		return argon2.IDKey([]byte(password), []byte(salt), 2, 19*1024, 1, 32)
	default:
		return nil
	}
}

func (l *Lobby) join(w http.ResponseWriter, req *http.Request, r *lobbyRoom, source string, now time.Time) {
	if !l.allow("join:"+source, 30, time.Minute, now) {
		rateLimited(w)
		return
	}
	if threshold, blocked := l.isClientBlocked(req.Header.Get(clientVersionHeader)); blocked {
		http.Error(w, fmt.Sprintf("Kaset istemci sürümün kritik eşiğin (%s) altında. Güncellemek için: kaset update", threshold), http.StatusUpgradeRequired)
		return
	}
	var credential struct {
		Username string `json:"username"`
		ClientID string `json:"client_id"`
		Password string `json:"password"`
	}
	if !readRoomJSON(w, req, &credential, 2048) {
		return
	}
	clientID, ok := validClientID(credential.ClientID)
	if !ok {
		http.Error(w, "istemci kimliği geçersiz, Kaset istemcisini güncelle", http.StatusBadRequest)
		return
	}
	username, ok := validUsername(credential.Username)
	if !ok {
		http.Error(w, "geçerli bir kullanıcı adı gerekli", http.StatusBadRequest)
		return
	}
	if r.info.Locked {
		if !l.allow("password:"+source+":"+r.info.ID, 6, time.Minute, now) ||
			!l.allow("password-room:"+r.info.ID, 60, time.Minute, now) {
			rateLimited(w)
			return
		}
		if len(credential.Password) > 128 {
			http.Error(w, "oda şifresi yanlış", http.StatusForbidden)
			return
		}
		hash := l.passwordHash(r.info.ID, credential.Password)
		if hash == nil {
			rateLimited(w)
			return
		}
		if subtle.ConstantTimeCompare(hash, r.hash) != 1 {
			http.Error(w, "oda şifresi yanlış", http.StatusForbidden)
			return
		}
	}
	r.mu.Lock()
	r.expire(time.Now())
	var entry admission
	code := http.StatusOK
	message := "oda bulunamadı veya üye sınırına ulaşıldı"
	nameKey := usernameKey(username)
	switch {
	case len(r.members) == 0:
		code = http.StatusNotFound
	case slices.ContainsFunc(r.blocked, func(entry blockedMember) bool {
		return entry.clientID == clientID || entry.nameKey == nameKey
	}):
		code, message = http.StatusForbidden, "bu odadan çıkarıldın, oda açıkken yeniden katılamazsın"
	case slices.ContainsFunc(r.members, func(member membership) bool {
		return member.clientID == clientID
	}):
		code, message = http.StatusConflict, "bu istemci zaten bu odada"
	case slices.ContainsFunc(r.members, func(member membership) bool {
		return usernameKey(member.username) == nameKey
	}):
		code, message = http.StatusConflict, "bu kullanıcı adı odada zaten kullanılıyor"
	case len(r.members) >= maxMembers:
		code = http.StatusBadRequest
	default:
		sourceMembers := 0
		for _, member := range r.members {
			if member.source == source {
				sourceMembers++
			}
		}
		if sourceMembers >= 12 {
			code = http.StatusTooManyRequests
		} else {
			entry = r.addMember(source, username, clientID, req.Header.Get(readyGateHeader) == "1", time.Now())
			l.checkClientVersion(r, req.Header.Get(clientVersionHeader), time.Now())
		}
	}
	r.mu.Unlock()
	if code != http.StatusOK {
		http.Error(w, message, code)
		return
	}
	writeJSON(w, entry)
}

func (l *Lobby) member(w http.ResponseWriter, req *http.Request, r *lobbyRoom, now time.Time) {
	auth := req.Header.Get("Authorization")
	r.mu.Lock()
	member := r.memberIndex(auth)
	var clientID uuid.UUID
	if member >= 0 {
		clientID = r.members[member].clientID
	}
	r.mu.Unlock()
	if member < 0 {
		http.Error(w, "oda üyeliği sona erdi", http.StatusUnauthorized)
		return
	}
	if req.Method != http.MethodDelete &&
		!l.allow("member:"+clientID.String(), maxClientRequests, clientRequestWindow, now) {
		rateLimited(w)
		return
	}
	var cmd Command
	if req.Method == http.MethodPost && !readRoomJSON(w, req, &cmd, 1024<<10) {
		return
	}

	r.mu.Lock()
	r.expire(time.Now())
	member = r.memberIndex(auth)
	if member < 0 {
		r.mu.Unlock()
		http.Error(w, "oda üyeliği sona erdi", http.StatusUnauthorized)
		return
	}
	if req.Method == http.MethodDelete {
		r.members = slices.Delete(r.members, member, member+1)
		if len(r.members) == 0 {
			r.chat = nil
		} else if timedOut := r.timeline.syncMembers(now, r.capableMembers()); len(timedOut) > 0 {
			r.noteGateTimeout(timedOut, now)
		}
		r.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
		return
	}
	r.members[member].seen = now
	if req.Header.Get(readyGateHeader) == "1" {
		r.members[member].readyGate = true
	}
	owner := member == 0
	memberID := r.members[member].id
	capable := r.capableMembers()
	var state State
	var timedOut []string
	var code int
	var message string
	switch {
	case req.Method == http.MethodPost && cmd.Action == "chat":
		code, message = l.postChat(r, r.members[member], cmd.Text, time.Now())
		if code == http.StatusTooManyRequests {
			w.Header().Set("Retry-After", "10")
		}
		if code == http.StatusOK {
			state, timedOut, code, message = r.timeline.memberStateWith(http.MethodGet, Command{}, owner, owner || r.info.Everyone, owner || r.info.EveryoneControls, memberID, capable)
		}
	case req.Method == http.MethodPost && cmd.Action == "kick":
		code, message = r.kick(owner, cmd.MemberID)
		if code == http.StatusOK {
			capable = r.capableMembers()
			if extra := r.timeline.syncMembers(now, capable); len(extra) > 0 {
				timedOut = append(timedOut, extra...)
			}
			var extra []string
			state, extra, code, message = r.timeline.memberStateWith(http.MethodGet, Command{}, owner, owner || r.info.Everyone, owner || r.info.EveryoneControls, memberID, capable)
			timedOut = append(timedOut, extra...)
		}
	default:
		state, timedOut, code, message = r.timeline.memberStateWith(req.Method, cmd, owner, owner || r.info.Everyone, owner || r.info.EveryoneControls, memberID, capable)
	}
	if len(timedOut) > 0 {
		r.noteGateTimeout(timedOut, now)
	}
	if code == http.StatusOK {
		state.ChatVersion = chatVersion
		state.Chat = slices.Clone(r.chat)
		state.Members = make([]Member, 0, len(r.members))
		for i, entry := range r.members {
			state.Members = append(state.Members, Member{ID: entry.id, Username: entry.username, Owner: i == 0})
		}
	}
	r.mu.Unlock()
	if code != http.StatusOK {
		http.Error(w, message, code)
		return
	}
	writeState(w, req, state)
}

func (r *lobbyRoom) kick(owner bool, target string) (int, string) {
	if !owner {
		return http.StatusForbidden, "yalnızca oda yöneticisi kullanıcı çıkarabilir"
	}
	for i, entry := range r.members {
		if entry.id == target {
			if i == 0 {
				return http.StatusBadRequest, "yönetici kendisini çıkaramaz"
			}
			if len(r.blocked) >= maxBlocked {
				return http.StatusBadRequest, "oda çıkarma sınırına ulaştı"
			}
			r.blocked = append(r.blocked, blockedMember{clientID: entry.clientID, nameKey: usernameKey(entry.username)})
			r.members = slices.Delete(r.members, i, i+1)
			return http.StatusOK, ""
		}
	}
	return http.StatusBadRequest, "kullanıcı artık odada değil"
}

func validClientID(raw string) (uuid.UUID, bool) {
	id, err := uuid.Parse(raw)
	return id, err == nil && raw == id.String() && id != uuid.Nil && id.Variant() == uuid.RFC4122
}

func usernameKey(username string) string {
	return strings.ToLowerSpecial(unicode.TurkishCase, username)
}

func validUsername(raw string) (string, bool) {
	name := norm.NFC.String(strings.TrimSpace(raw))
	if usernameKey(name) == usernameKey(reservedSystemUsername) {
		return "", false
	}
	return name, name != "" && len(name) <= 64 &&
		!strings.ContainsFunc(name, func(r rune) bool {
			return unicode.IsControl(r) || unicode.Is(unicode.Cf, r)
		})
}

func (r *lobbyRoom) memberIndex(auth string) int {
	for i, m := range r.members {
		if matches(auth, m.token) {
			return i
		}
	}
	return -1
}

func readRoomJSON(w http.ResponseWriter, req *http.Request, dst any, limit int64) bool {
	media, _, _ := mime.ParseMediaType(req.Header.Get("Content-Type"))
	if media != "application/json" {
		http.Error(w, "application/json gerekli", http.StatusUnsupportedMediaType)
		return false
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, req.Body, limit))
	if err := decoder.Decode(dst); err != nil || decoder.Decode(new(any)) != io.EOF {
		http.Error(w, "istek okunamadı", http.StatusBadRequest)
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, data any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(data)
}

func memberPath(id string) string { return fmt.Sprintf("%s/%s", LobbyEndpoint, id) }
