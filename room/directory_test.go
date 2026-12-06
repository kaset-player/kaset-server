package room

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
)

// Directory connects to a server's public lobby.
type Directory struct {
	base string
	http *http.Client
}

// OpenDirectory validates a server URL.
func OpenDirectory(input string) (*Directory, error) {
	base, err := BaseURL(input)
	if err != nil {
		return nil, err
	}
	return &Directory{base: base, http: newHTTPClient()}, nil
}

// Origin returns the canonical base URL of the lobby.
func (d *Directory) Origin() string { return d.base }

// List queries the available rooms.
func (d *Directory) List(ctx context.Context) ([]Listing, error) {
	var rooms []Listing
	err := d.call(ctx, http.MethodGet, LobbyEndpoint, nil, &rooms)
	return rooms, err
}

// Create makes a room and returns a private internal membership reference.
func (d *Directory) Create(ctx context.Context, input CreateRoom) (string, error) {
	return d.enter(ctx, LobbyEndpoint, input)
}

// Enter joins an existing room with the supplied password.
func (d *Directory) Enter(ctx context.Context, id, username, clientID, password string) (string, error) {
	if !validToken(id) {
		return "", fmt.Errorf("geçersiz oda kimliği")
	}
	return d.enter(ctx, memberPath(id)+"/join", struct {
		Username string `json:"username"`
		ClientID string `json:"client_id"`
		Password string `json:"password,omitempty"`
	}{username, clientID, password})
}

func (d *Directory) enter(ctx context.Context, path string, input any) (string, error) {
	var member admission
	if err := d.call(ctx, http.MethodPost, path, input, &member); err != nil {
		return "", err
	}
	if !validToken(member.ID) || !validToken(member.Token) {
		return "", fmt.Errorf("oda üyeliği okunamadı")
	}
	return d.base + memberPath(member.ID) + "#" + member.Token, nil
}

func (d *Directory) call(ctx context.Context, method, path string, input, output any) error {
	var body io.Reader
	if input != nil {
		data, err := json.Marshal(input)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, d.base+path, body)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := d.http.Do(req)
	if err != nil {
		return fmt.Errorf("oda sunucusu: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		err := roomResponseError(res, fmt.Sprintf("lobi sunucusu HTTP %d döndürdü", res.StatusCode))
		if method == http.MethodPost && path == LobbyEndpoint && res.StatusCode == http.StatusForbidden &&
			(res.Header.Get("X-Kaset-Creation-Key") == "required" || err.Error() == ErrCreationKeyRequired.Error()) {
			return ErrCreationKeyRequired
		}
		return err
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 128<<10)).Decode(output); err != nil {
		return fmt.Errorf("lobi yanıtı okunamadı: %w", err)
	}
	return nil
}
