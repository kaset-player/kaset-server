package room

import (
	"net/http"
	"time"
	"unicode/utf8"
)

const (
	chatRateLimit  = 5
	chatRateWindow = 10 * time.Second
)

func (l *Lobby) postChat(r *lobbyRoom, member membership, text string, now time.Time) (int, string) {
	if len(text) > 8<<10 {
		return http.StatusBadRequest, "sohbet mesajı çok uzun"
	}
	text = cleanChatText(text)
	if text == "" || utf8.RuneCountInString(text) > chatTextLimit {
		return http.StatusBadRequest, "sohbet mesajı 1 ile 500 karakter arasında olmalı"
	}
	if !l.allow("chat:"+member.clientID.String(), chatRateLimit, chatRateWindow, now) {
		return http.StatusTooManyRequests, "çok hızlı mesaj gönderiyorsun, birkaç saniye bekle"
	}
	r.chatSequence++
	message := ChatMessage{ID: r.chatSequence, Username: member.username, SentAt: now.UTC(), Text: text}
	if len(r.chat) == chatHistoryLimit {
		copy(r.chat, r.chat[1:])
		r.chat[len(r.chat)-1] = message
	} else {
		r.chat = append(r.chat, message)
	}
	return http.StatusOK, ""
}
