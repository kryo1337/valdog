package fixtures

import (
	"bytes"
	"embed"
	"fmt"
	"io"
	"net/http"
	"strings"
)

//go:embed data
var data embed.FS

const (
	Region   = "eu"
	Shard    = "eu"
	Port     = 49152
	Password = "mock"
)

var Modes = []string{"menus", "pregame", "ingame"}

const notFoundBody = `{"httpStatus":404,"errorCode":"RESOURCE_NOT_FOUND","message":"Resource not found"}`

const nameServicePath = "/name-service/v2/players"

type transport struct {
	mode string
}

func Transport(mode string) (http.RoundTripper, error) {
	for _, m := range Modes {
		if m == mode {
			return transport{mode: mode}, nil
		}
	}
	return nil, fmt.Errorf("fixtures: unknown mock mode %q (want %s)", mode, strings.Join(Modes, ", "))
}

func (t transport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method != http.MethodGet && !(req.Method == http.MethodPut && req.URL.Path == nameServicePath) {
		return nil, fmt.Errorf("fixtures: refusing %s %s", req.Method, req.URL)
	}
	name := t.resolve(req.URL.Path)
	if name == "" {
		return response(req, http.StatusNotFound, []byte(notFoundBody)), nil
	}
	body, err := data.ReadFile("data/" + name)
	if err != nil {
		return response(req, http.StatusNotFound, []byte(notFoundBody)), nil
	}
	return response(req, http.StatusOK, body), nil
}

func (t transport) resolve(p string) string {
	switch p {
	case "/entitlements/v1/token":
		return "entitlements.json"
	case "/chat/v4/presences":
		return "presences_" + t.mode + ".json"
	case nameServicePath:
		return "name_service.json"
	}
	switch {
	case strings.HasPrefix(p, "/pregame/v1/players/"):
		return "pregame_player.json"
	case strings.HasPrefix(p, "/pregame/v1/matches/"):
		return "pregame_match.json"
	case strings.HasPrefix(p, "/core-game/v1/players/"):
		return "coregame_player.json"
	case strings.HasPrefix(p, "/core-game/v1/matches/"):
		return "coregame_match.json"
	case strings.HasPrefix(p, "/mmr/v1/players/"):
		return "mmr.json"
	}
	return ""
}

func response(req *http.Request, status int, body []byte) *http.Response {
	return &http.Response{
		Status:        http.StatusText(status),
		StatusCode:    status,
		Proto:         "HTTP/1.1",
		ProtoMajor:    1,
		ProtoMinor:    1,
		Header:        http.Header{"Content-Type": []string{"application/json"}},
		Body:          io.NopCloser(bytes.NewReader(body)),
		ContentLength: int64(len(body)),
		Request:       req,
	}
}
