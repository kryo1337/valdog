package riotapi

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type recordingRT struct {
	requests  []*http.Request
	responses []*http.Response
	err       error
}

func body(status int, s string, header http.Header) *http.Response {
	if header == nil {
		header = make(http.Header)
	}
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(s)), Header: header}
}

func (r *recordingRT) RoundTrip(req *http.Request) (*http.Response, error) {
	r.requests = append(r.requests, req)
	if r.err != nil {
		return nil, r.err
	}
	i := len(r.requests) - 1
	if i >= len(r.responses) {
		i = len(r.responses) - 1
	}
	return r.responses[i], nil
}

func newTestClient(rt *recordingRT, slept *[]time.Duration, refresh func(context.Context) (Tokens, error)) *Client {
	return New(Config{
		Region:        "eu",
		Shard:         "eu",
		ClientVersion: "release-08.01-shipping-13-2317983",
		Tokens:        Tokens{AccessToken: "acc", Entitlement: "ent"},
		HTTPClient:    &http.Client{Transport: rt},
		RefreshTokens: refresh,
		Sleep: func(d time.Duration) {
			if slept != nil {
				*slept = append(*slept, d)
			}
		},
	})
}

func TestClientPlatformHeader(t *testing.T) {
	const vryConstant = "ew0KCSJwbGF0Zm9ybVR5cGUiOiAiUEMiLA0KCSJwbGF0Zm9ybU9TIjogIldpbmRvd3MiLA0KCSJwbGF0Zm9ybU9TVmVyc2lvbiI6ICIxMC4wLjE5MDQyLjEuMjU2LjY0Yml0IiwNCgkicGxhdGZvcm1DaGlwc2V0IjogIlVua25vd24iDQp9"
	if clientPlatform != vryConstant {
		t.Fatalf("clientPlatform = %q", clientPlatform)
	}
	decoded, err := base64.StdEncoding.DecodeString(clientPlatform)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !strings.Contains(string(decoded), `"platformOS": "Windows"`) {
		t.Fatalf("decoded = %q", decoded)
	}
}

func TestHeadersAndURL(t *testing.T) {
	rt := &recordingRT{responses: []*http.Response{body(200, `{"Subject":"p1","MatchID":"m1"}`, nil)}}
	c := newTestClient(rt, nil, nil)
	got, err := c.PregamePlayer(context.Background(), "p1")
	if err != nil {
		t.Fatalf("PregamePlayer: %v", err)
	}
	if got.MatchID != "m1" {
		t.Fatalf("got %+v", got)
	}
	req := rt.requests[0]
	if req.URL.String() != "https://glz-eu-1.eu.a.pvp.net/pregame/v1/players/p1" {
		t.Errorf("url = %s", req.URL)
	}
	want := map[string]string{
		"Authorization":           "Bearer acc",
		"X-Riot-Entitlements-Jwt": "ent",
		"X-Riot-Clientversion":    "release-08.01-shipping-13-2317983",
		"X-Riot-Clientplatform":   clientPlatform,
		"User-Agent":              userAgent,
	}
	for k, v := range want {
		if got := req.Header.Get(k); got != v {
			t.Errorf("header %s = %q, want %q", k, got, v)
		}
	}
}

func TestOnlyGETRequests(t *testing.T) {
	rt := &recordingRT{responses: []*http.Response{}}
	c := newTestClient(rt, nil, nil)
	ctx := context.Background()
	calls := []func() error{
		func() error { _, err := c.PregamePlayer(ctx, "p1"); return err },
		func() error { _, err := c.PregameMatch(ctx, "m1"); return err },
		func() error { _, err := c.CoreGamePlayer(ctx, "p1"); return err },
		func() error { _, err := c.CoreGameMatch(ctx, "m1"); return err },
	}
	for _, call := range calls {
		rt.responses = []*http.Response{body(200, `{}`, nil)}
		if err := call(); err != nil {
			t.Fatalf("call: %v", err)
		}
	}
	if len(rt.requests) != len(calls) {
		t.Fatalf("requests = %d, want %d", len(rt.requests), len(calls))
	}
	for _, req := range rt.requests {
		if req.Method != http.MethodGet {
			t.Fatalf("%s used method %s", req.URL, req.Method)
		}
		if req.Body != nil {
			t.Fatalf("%s has a body", req.URL)
		}
	}
}

func TestPregameNotInMatch(t *testing.T) {
	rt := &recordingRT{responses: []*http.Response{
		body(404, `{"httpStatus":404,"errorCode":"RESOURCE_NOT_FOUND","message":"Player does not exist"}`, nil),
	}}
	c := newTestClient(rt, nil, nil)
	if _, err := c.PregamePlayer(context.Background(), "p1"); !errors.Is(err, ErrNotInMatch) {
		t.Fatalf("err = %v, want ErrNotInMatch", err)
	}
	if len(rt.requests) != 1 {
		t.Fatalf("requests = %d", len(rt.requests))
	}
}

func TestRateLimitBackoff(t *testing.T) {
	rt := &recordingRT{responses: []*http.Response{
		body(429, ``, nil),
		body(429, ``, nil),
		body(200, `{"Subject":"p1"}`, nil),
	}}
	var slept []time.Duration
	c := newTestClient(rt, &slept, nil)
	if _, err := c.PregamePlayer(context.Background(), "p1"); err != nil {
		t.Fatalf("PregamePlayer: %v", err)
	}
	if len(slept) != 2 || slept[0] != time.Second || slept[1] != 2*time.Second {
		t.Fatalf("slept = %v", slept)
	}
}

func TestRateLimitRetryAfter(t *testing.T) {
	h := make(http.Header)
	h.Set("Retry-After", "7")
	rt := &recordingRT{responses: []*http.Response{
		body(429, ``, h),
		body(200, `{"Subject":"p1"}`, nil),
	}}
	var slept []time.Duration
	c := newTestClient(rt, &slept, nil)
	if _, err := c.PregamePlayer(context.Background(), "p1"); err != nil {
		t.Fatalf("PregamePlayer: %v", err)
	}
	if len(slept) != 1 || slept[0] != 7*time.Second {
		t.Fatalf("slept = %v", slept)
	}
}

func TestRateLimitRetryAfterIsCapped(t *testing.T) {
	h := make(http.Header)
	h.Set("Retry-After", "600")
	rt := &recordingRT{responses: []*http.Response{
		body(429, ``, h),
		body(200, `{"Subject":"p1"}`, nil),
	}}
	var slept []time.Duration
	c := newTestClient(rt, &slept, nil)
	if _, err := c.PregamePlayer(context.Background(), "p1"); err != nil {
		t.Fatalf("PregamePlayer: %v", err)
	}
	if len(slept) != 1 || slept[0] != maxWait {
		t.Fatalf("slept = %v, want %v", slept, maxWait)
	}
}

func TestRateLimitStopsOnCancelledContext(t *testing.T) {
	rt := &recordingRT{responses: []*http.Response{body(429, ``, nil)}}
	c := New(Config{
		Region: "eu", Shard: "eu",
		HTTPClient: &http.Client{Transport: rt},
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.PregamePlayer(ctx, "p1"); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if len(rt.requests) != 1 {
		t.Fatalf("requests = %d, want 1", len(rt.requests))
	}
}

func TestRateLimitExhausted(t *testing.T) {
	rt := &recordingRT{responses: []*http.Response{body(429, ``, nil)}}
	var slept []time.Duration
	c := newTestClient(rt, &slept, nil)
	_, err := c.PregamePlayer(context.Background(), "p1")
	if !errors.Is(err, ErrRateLimit) {
		t.Fatalf("err = %v, want ErrRateLimit", err)
	}
	if len(rt.requests) != 3 {
		t.Fatalf("requests = %d, want 3", len(rt.requests))
	}
}

func TestBadClaimsRefreshesOnce(t *testing.T) {
	rt := &recordingRT{responses: []*http.Response{
		body(400, `{"httpStatus":400,"errorCode":"BAD_CLAIMS","message":"Bad claims"}`, nil),
		body(200, `{"Subject":"p1"}`, nil),
	}}
	refreshes := 0
	c := newTestClient(rt, nil, func(context.Context) (Tokens, error) {
		refreshes++
		return Tokens{AccessToken: "acc2", Entitlement: "ent2"}, nil
	})
	if _, err := c.PregamePlayer(context.Background(), "p1"); err != nil {
		t.Fatalf("PregamePlayer: %v", err)
	}
	if refreshes != 1 {
		t.Fatalf("refreshes = %d", refreshes)
	}
	if got := rt.requests[1].Header.Get("Authorization"); got != "Bearer acc2" {
		t.Fatalf("second request auth = %q", got)
	}
}

func TestBadClaimsGivesUpAfterOneRefresh(t *testing.T) {
	rt := &recordingRT{responses: []*http.Response{
		body(400, `{"httpStatus":400,"errorCode":"BAD_CLAIMS"}`, nil),
	}}
	refreshes := 0
	c := newTestClient(rt, nil, func(context.Context) (Tokens, error) {
		refreshes++
		return Tokens{AccessToken: "acc2"}, nil
	})
	if _, err := c.PregamePlayer(context.Background(), "p1"); err == nil {
		t.Fatal("expected error")
	}
	if refreshes != 1 {
		t.Fatalf("refreshes = %d", refreshes)
	}
	if len(rt.requests) != 2 {
		t.Fatalf("requests = %d", len(rt.requests))
	}
}
