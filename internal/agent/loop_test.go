package agent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/kryo1337/valdog/internal/fixtures"
	"github.com/kryo1337/valdog/pkg/localapi"
	"github.com/kryo1337/valdog/pkg/riotapi"
)

const testToken = "test-token"

type agentFrame struct {
	Type      string              `json:"type"`
	SelfPUUID string              `json:"selfPuuid"`
	State     string              `json:"state"`
	Presences []localapi.Presence `json:"presences"`
	ID        uint64              `json:"id"`
	Status    int                 `json:"-"`
	Body      json.RawMessage     `json:"body"`
	Error     string              `json:"error"`

	raw json.RawMessage
}

type wsHarness struct {
	url    string
	frames chan agentFrame
	out    chan any
}

func wsServer(t *testing.T, token string) *wsHarness {
	t.Helper()
	h := &wsHarness{frames: make(chan agentFrame, 64), out: make(chan any, 8)}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/service/ws" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{
			CompressionMode: websocket.CompressionContextTakeover,
		})
		if err != nil {
			return
		}
		defer c.CloseNow()
		c.SetReadLimit(1 << 20)

		go func() {
			for {
				select {
				case <-r.Context().Done():
					return
				case msg := <-h.out:
					body, err := json.Marshal(msg)
					if err != nil {
						return
					}
					if err := c.Write(r.Context(), websocket.MessageText, body); err != nil {
						return
					}
				}
			}
		}()

		for {
			_, data, err := c.Read(r.Context())
			if err != nil {
				return
			}
			var f agentFrame
			if err := json.Unmarshal(data, &f); err != nil {
				t.Errorf("agent frame %s: %v", data, err)
				continue
			}
			f.raw = data
			if f.Type == "result" {
				var res struct {
					Status int `json:"status"`
				}
				if err := json.Unmarshal(data, &res); err != nil {
					t.Errorf("result frame %s: %v", data, err)
					continue
				}
				f.Status = res.Status
			}
			select {
			case h.frames <- f:
			default:
			}
		}
	}))
	t.Cleanup(srv.Close)
	h.url = srv.URL
	return h
}

func (h *wsHarness) next(t *testing.T, match func(agentFrame) bool, what string) agentFrame {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for {
		select {
		case f := <-h.frames:
			if match(f) {
				return f
			}
		case <-deadline:
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

func (h *wsHarness) nextType(t *testing.T, typ string) agentFrame {
	t.Helper()
	return h.next(t, func(f agentFrame) bool { return f.Type == typ }, typ+" frame")
}

func runLoop(t *testing.T, o LoopOptions) {
	t.Helper()
	if o.Interval == 0 {
		o.Interval = 20 * time.Millisecond
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Loop(ctx, o) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("loop: %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Error("loop did not stop")
		}
	})
}

func TestLoopSendsThePresenceArrayOnStateChange(t *testing.T) {
	rt, err := fixtures.NewSwitchable("menus")
	if err != nil {
		t.Fatalf("switchable: %v", err)
	}
	h := wsServer(t, testToken)

	runLoop(t, LoopOptions{
		Server: h.url,
		Token:  testToken,
		Session: Options{
			Mock: "menus",
			Wrap: func(http.RoundTripper) http.RoundTripper { return rt },
		},
	})

	want := func(state string) {
		t.Helper()
		f := h.next(t, func(f agentFrame) bool {
			return f.Type == "presence" && f.State == state
		}, "presence "+state)
		if f.SelfPUUID == "" {
			t.Fatalf("presence %s has no selfPuuid", state)
		}
		if len(f.Presences) < 2 {
			t.Fatalf("presence %s carries %d entries, want the whole array", state, len(f.Presences))
		}
		self := false
		for _, p := range f.Presences {
			if p.PUUID == f.SelfPUUID {
				self = true
			}
			if p.Private == "" {
				t.Fatalf("presence %s dropped the private blob of %s", state, p.PUUID)
			}
		}
		if !self {
			t.Fatalf("presence %s does not carry the self entry", state)
		}
	}

	want("MENUS")
	var st struct {
		Status string `json:"status"`
	}
	if err := json.Unmarshal(h.nextType(t, "status").raw, &st); err != nil {
		t.Fatalf("status frame: %v", err)
	}
	if st.Status != wireMenus {
		t.Fatalf("status = %q, want %q", st.Status, wireMenus)
	}

	if err := rt.SetMode("pregame"); err != nil {
		t.Fatalf("set mode: %v", err)
	}
	want("PREGAME")

	if err := rt.SetMode("ingame"); err != nil {
		t.Fatalf("set mode: %v", err)
	}
	want("INGAME")
}

func TestLoopReportsAnAppUpdate(t *testing.T) {
	const latest = "v9.9.9"
	h := wsServer(t, testToken)
	updates := make(chan string, 4)
	runLoop(t, LoopOptions{
		Server:   h.url,
		Token:    testToken,
		Session:  Options{Mock: "menus"},
		OnUpdate: func(v string) { updates <- v },
	})

	h.nextType(t, "presence")
	h.out <- map[string]any{"type": "config", "appVersion": "<script>alert(1)</script>"}
	select {
	case got := <-updates:
		t.Fatalf("update = %q, want a shape-checked tag to be dropped", got)
	case <-time.After(500 * time.Millisecond):
	}

	h.out <- map[string]any{"type": "config", "clientVersion": "; rm -rf /", "appVersion": latest}

	select {
	case got := <-updates:
		if got != latest {
			t.Fatalf("update = %q, want %q", got, latest)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for the update callback")
	}

	h.out <- map[string]any{"type": "config", "appVersion": latest}
	select {
	case got := <-updates:
		t.Fatalf("update = %q, want no repeat for the same version", got)
	case <-time.After(500 * time.Millisecond):
	}
}

func TestConfigFrameWithNothingUsableIsDropped(t *testing.T) {
	const wantVersion = "release-13.37-shipping-99-1234567"
	h := wsServer(t, testToken)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	configs := make(chan [2]string, 8)
	conn, err := dialServer(ctx, h.url, testToken, connHandlers{
		config: func(clientVersion, appVersion string) { configs <- [2]string{clientVersion, appVersion} },
	})
	if err != nil {
		t.Fatalf("dial server: %v", err)
	}
	defer conn.close()

	h.out <- map[string]any{"type": "config", "clientVersion": "; rm -rf /", "appVersion": "<script>"}
	h.out <- map[string]any{"type": "config", "clientVersion": wantVersion, "appVersion": "v1.2.3"}

	select {
	case got := <-configs:
		if got != [2]string{wantVersion, "v1.2.3"} {
			t.Fatalf("config = %v, want the valid frame to survive the blank one", got)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for the config handler")
	}
	select {
	case got := <-configs:
		t.Fatalf("config = %v, want no call for a frame with nothing usable", got)
	case <-time.After(500 * time.Millisecond):
	}
}

type versionRT struct {
	next http.RoundTripper
	mu   sync.Mutex
	seen string
}

func (v *versionRT) RoundTrip(req *http.Request) (*http.Response, error) {
	if got := req.Header.Get("X-Riot-ClientVersion"); got != "" {
		v.mu.Lock()
		v.seen = got
		v.mu.Unlock()
	}
	return v.next.RoundTrip(req)
}

func (v *versionRT) version() string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.seen
}

func TestLoopAnswersFetchWithConfiguredVersion(t *testing.T) {
	const wantVersion = "release-13.37-shipping-99-1234567"
	base, err := fixtures.Transport("ingame")
	if err != nil {
		t.Fatalf("fixtures: %v", err)
	}
	rt := &versionRT{next: base}
	h := wsServer(t, testToken)
	runLoop(t, LoopOptions{
		Server: h.url,
		Token:  testToken,
		Session: Options{
			Mock: "ingame",
			Wrap: func(http.RoundTripper) http.RoundTripper { return rt },
		},
	})

	presence := h.nextType(t, "presence")
	h.out <- map[string]any{"type": "config", "clientVersion": wantVersion}
	h.out <- map[string]any{"type": "config", "clientVersion": "; rm -rf /"}
	h.out <- map[string]any{"type": "ignore-me"}

	var f agentFrame
	for i := 0; rt.version() != wantVersion; i++ {
		if i == 50 {
			t.Fatalf("client version = %q, want %q", rt.version(), wantVersion)
		}
		h.out <- map[string]any{
			"type":   "fetch",
			"id":     7,
			"method": riotapi.MethodCoreGamePlayer,
			"puuid":  presence.SelfPUUID,
		}
		f = h.nextType(t, "result")
	}
	if f.ID != 7 || f.Status != http.StatusOK {
		t.Fatalf("result id = %d status = %d, want 7/200", f.ID, f.Status)
	}
	if f.Error != "" {
		t.Fatalf("result error = %q", f.Error)
	}
	var out riotapi.CoreGamePlayer
	if err := json.Unmarshal(f.Body, &out); err != nil {
		t.Fatalf("result body: %v", err)
	}
	if out.MatchID == "" {
		t.Fatalf("result body = %s", f.Body)
	}
}

func TestLoopReportsFetchFailure(t *testing.T) {
	h := wsServer(t, testToken)
	runLoop(t, LoopOptions{
		Server:  h.url,
		Token:   testToken,
		Session: Options{Mock: "menus"},
	})

	h.nextType(t, "presence")
	h.out <- map[string]any{"type": "fetch", "id": 3, "method": "nope"}

	f := h.nextType(t, "result")
	if f.ID != 3 || f.Error == "" {
		t.Fatalf("result = %+v, want an error for id 3", f)
	}
}

type bigBodyRT struct{ next http.RoundTripper }

func (b bigBodyRT) RoundTrip(req *http.Request) (*http.Response, error) {
	if !strings.HasPrefix(req.URL.Path, "/pregame/v1/players/") {
		return b.next.RoundTrip(req)
	}
	body := `{"blob":"` + strings.Repeat("x", maxResultBytes) + `"}`
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    req,
	}, nil
}

func TestLoopRefusesOversizedBody(t *testing.T) {
	base, err := fixtures.Transport("menus")
	if err != nil {
		t.Fatalf("fixtures: %v", err)
	}
	h := wsServer(t, testToken)
	runLoop(t, LoopOptions{
		Server: h.url,
		Token:  testToken,
		Session: Options{
			Mock: "menus",
			Wrap: func(http.RoundTripper) http.RoundTripper { return bigBodyRT{next: base} },
		},
	})

	presence := h.nextType(t, "presence")
	h.out <- map[string]any{
		"type":   "fetch",
		"id":     11,
		"method": riotapi.MethodPregamePlayer,
		"puuid":  presence.SelfPUUID,
	}

	f := h.nextType(t, "result")
	if f.ID != 11 || f.Error != "response too large" {
		t.Fatalf("result = %+v, want id 11 with an oversize error", f)
	}
}

func TestLoopAdoptsRotatedToken(t *testing.T) {
	const rotated = "rotated-token"
	h := wsServer(t, rotated)
	runLoop(t, LoopOptions{
		Server:      h.url,
		Token:       "stale-token",
		Session:     Options{Mock: "menus"},
		ReloadToken: func() (string, error) { return rotated, nil },
	})
	h.nextType(t, "presence")
}

func TestWSURL(t *testing.T) {
	for in, want := range map[string]string{
		"https://valdog.example.com": "wss://valdog.example.com",
		"http://127.0.0.1:8080/":     "ws://127.0.0.1:8080",
		"wss://valdog.example.com/":  "wss://valdog.example.com",
	} {
		if got := wsURL(in); got != want {
			t.Errorf("wsURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLoopRequiresLogin(t *testing.T) {
	if err := Loop(context.Background(), LoopOptions{Server: "http://127.0.0.1:1"}); err == nil {
		t.Fatal("expected an error without a token")
	}
}
