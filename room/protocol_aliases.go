package room

import "github.com/kaset-player/kaset-protocol"

const (
	Endpoint               = protocol.Endpoint
	LobbyEndpoint          = protocol.LobbyEndpoint
	QueueLimit             = protocol.QueueLimit
	chatVersion            = protocol.ChatVersion
	externalMediaHeader    = protocol.ExternalMediaHeader
	localMediaHeader       = protocol.LocalMediaHeader
	readyGateHeader        = protocol.ReadyGateHeader
	clientVersionHeader    = protocol.ClientVersionHeader
	reservedSystemUsername = protocol.ReservedSystemUsername
)

type (
	LocalDescriptor = protocol.LocalDescriptor
	Track           = protocol.Track
	Gate            = protocol.Gate
	State           = protocol.State
	Command         = protocol.Command
	Listing         = protocol.Listing
	CreateRoom      = protocol.CreateRoom
	Member          = protocol.Member
	ChatMessage     = protocol.ChatMessage
)

const (
	chatHistoryLimit = protocol.ChatHistoryLimit
	chatTextLimit    = protocol.ChatTextLimit
)

// BaseURL validates a room server origin.
func BaseURL(input string) (string, error) { return protocol.BaseURL(input) }

// ThumbnailURL returns the canonical thumbnail address for a video.
func ThumbnailURL(id string) string { return protocol.ThumbnailURL(id) }

// ExternalTrack constructs an entry from a public web URL.
func ExternalTrack(input string) (Track, error) { return protocol.ExternalTrack(input) }

// LocalTrack constructs an entry from a path-free local media descriptor.
func LocalTrack(desc LocalDescriptor) (Track, error) { return protocol.LocalTrack(desc) }

func cleanChatText(text string) string     { return protocol.CleanChatText(text) }
func validMedia(video, source string) bool { return protocol.ValidMedia(video, source) }
func validTrackMedia(track Track) bool     { return protocol.ValidTrackMedia(track) }
func validToken(token string) bool         { return protocol.ValidToken(token) }

func validVideoID(id string) bool { return protocol.ValidVideoID(id) }
func LocalHost(host string) bool  { return protocol.LocalHost(host) }
