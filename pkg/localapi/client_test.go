package localapi

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type stubRT struct {
	requests  []*http.Request
	responses []string
	status    []int
}

func (s *stubRT) RoundTrip(req *http.Request) (*http.Response, error) {
	s.requests = append(s.requests, req)
	i := len(s.requests) - 1
	if i >= len(s.responses) {
		i = len(s.responses) - 1
	}
	code := http.StatusOK
	if i < len(s.status) {
		code = s.status[i]
	}
	return &http.Response{
		StatusCode: code,
		Body:       io.NopCloser(strings.NewReader(s.responses[i])),
		Header:     make(http.Header),
	}, nil
}

func testClient(rt http.RoundTripper) *Client {
	c := NewWithTransport(1234, "pw", rt)
	c.retryDelay = time.Millisecond
	return c
}

func TestEntitlements(t *testing.T) {
	rt := &stubRT{responses: []string{`{"accessToken":"acc","token":"ent","subject":"puuid-1"}`}}
	c := testClient(rt)
	got, err := c.Entitlements(context.Background())
	if err != nil {
		t.Fatalf("Entitlements: %v", err)
	}
	if got.AccessToken != "acc" || got.Token != "ent" || got.Subject != "puuid-1" {
		t.Fatalf("got %+v", got)
	}
	req := rt.requests[0]
	if req.Method != http.MethodGet {
		t.Errorf("method = %s", req.Method)
	}
	if req.URL.String() != "https://127.0.0.1:1234/entitlements/v1/token" {
		t.Errorf("url = %s", req.URL)
	}
	user, pass, ok := req.BasicAuth()
	if !ok || user != "riot" || pass != "pw" {
		t.Errorf("basic auth = %q/%q ok=%v", user, pass, ok)
	}
}

func TestEntitlementsRetriesUntilReady(t *testing.T) {
	rt := &stubRT{responses: []string{
		`{"message":"Entitlements token is not ready yet"}`,
		`{"message":"Entitlements token is not ready yet"}`,
		`{"accessToken":"acc","token":"ent","subject":"puuid-1"}`,
	}}
	c := testClient(rt)
	got, err := c.Entitlements(context.Background())
	if err != nil {
		t.Fatalf("Entitlements: %v", err)
	}
	if got.Subject != "puuid-1" {
		t.Fatalf("got %+v", got)
	}
	if len(rt.requests) != 3 {
		t.Fatalf("requests = %d, want 3", len(rt.requests))
	}
}

func TestEntitlementsGivesUp(t *testing.T) {
	rt := &stubRT{responses: []string{`{"message":"Entitlements token is not ready yet"}`}}
	c := testClient(rt)
	if _, err := c.Entitlements(context.Background()); err == nil {
		t.Fatal("expected error")
	}
	if len(rt.requests) != 3 {
		t.Fatalf("requests = %d, want 3", len(rt.requests))
	}
}

func TestPresences(t *testing.T) {
	blob := base64.StdEncoding.EncodeToString([]byte(`{"sessionLoopState":"MENUS","partyId":"p1"}`))
	rt := &stubRT{responses: []string{
		`{"presences":[{"puuid":"puuid-1","game_name":"MockSelf","game_tag":"EUW","product":"valorant","private":"` + blob + `"}]}`,
	}}
	c := testClient(rt)
	got, err := c.Presences(context.Background())
	if err != nil {
		t.Fatalf("Presences: %v", err)
	}
	if len(got) != 1 || got[0].GameName != "MockSelf" || got[0].Product != "valorant" {
		t.Fatalf("got %+v", got)
	}
	priv, err := DecodePrivate(got[0].Private)
	if err != nil {
		t.Fatalf("DecodePrivate: %v", err)
	}
	if priv.SessionLoopState != StateMenus || priv.PartyID != "p1" {
		t.Fatalf("got %+v", priv)
	}
}

func TestPresencesStatusError(t *testing.T) {
	rt := &stubRT{responses: []string{`nope`}, status: []int{500}}
	if _, err := testClient(rt).Presences(context.Background()); err == nil {
		t.Fatal("expected error")
	}
}

func TestHostGuardRefusesNonLoopback(t *testing.T) {
	rt := &stubRT{responses: []string{`{}`}}
	c := testClient(rt)
	c.baseURL = "https://evil.example.com"
	if _, err := c.Presences(context.Background()); err == nil {
		t.Fatal("expected error for non-loopback host")
	}
	if len(rt.requests) != 0 {
		t.Fatalf("transport was reached: %d requests", len(rt.requests))
	}
}
