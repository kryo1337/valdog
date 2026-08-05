package agent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
)

func deviceServer(t *testing.T, expiresIn int, poll func(w http.ResponseWriter, calls int)) *httptest.Server {
	t.Helper()
	calls := 0
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/service/device", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"device_code": "dev-1",
			"user_code":   "ABCD2345",
			"verify_url":  "http://" + r.Host + "/link?code=ABCD2345",
			"interval":    1,
			"expires_in":  expiresIn,
		})
	})
	mux.HandleFunc("GET /api/service/device/{device_code}", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("device_code") != "dev-1" {
			w.WriteHeader(http.StatusGone)
			return
		}
		calls++
		poll(w, calls)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestLogin(t *testing.T) {
	srv := deviceServer(t, 600, func(w http.ResponseWriter, calls int) {
		if calls == 1 {
			w.WriteHeader(http.StatusAccepted)
			w.Write([]byte(`{"status":"pending"}`))
			return
		}
		json.NewEncoder(w).Encode(map[string]string{"token": "granted"})
	})

	opened := ""
	token, err := Login(context.Background(), LoginOptions{
		Server: srv.URL,
		Out:    io.Discard,
		Open:   func(url string) error { opened = url; return nil },
	})
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	if token != "granted" {
		t.Fatalf("token = %q", token)
	}
	if opened != srv.URL+"/link?code=ABCD2345" {
		t.Fatalf("opened = %q", opened)
	}
}

func TestCheckVerifyURL(t *testing.T) {
	const server = "https://valdog.example"
	const good = "https://valdog.example/link?code=ABCD2345"

	got, err := checkVerifyURL(good, server)
	if err != nil || got != good {
		t.Fatalf("checkVerifyURL(%q) = %q, %v", good, got, err)
	}
	if _, err := checkVerifyURL("http://valdog.example/link", "http://valdog.example"); err != nil {
		t.Fatalf("http backend with http verify url: %v", err)
	}

	bad := []string{
		"",
		"file://valdog.example/link",
		`\\valdog.example\share\link`,
		"//valdog.example/link",
		"ms-search:query=x",
		"search-ms:query=x",
		"https:link",
		"https://attacker.example/link",
		"https://valdog.example.attacker.example/link",
		"https://valdog.example@attacker.example/link",
		"http://valdog.example/link",
	}
	for _, raw := range bad {
		if _, err := checkVerifyURL(raw, server); err != errBadVerifyURL {
			t.Fatalf("checkVerifyURL(%q) = %v, want errBadVerifyURL", raw, err)
		}
	}
}

func TestLoginRejectsForeignVerifyURL(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/service/device", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"device_code": "dev-1",
			"user_code":   "ABCD2345",
			"verify_url":  `file://attacker.example/share/x`,
			"interval":    1,
			"expires_in":  600,
		})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	opened := ""
	_, err := Login(context.Background(), LoginOptions{
		Server: srv.URL,
		Open:   func(url string) error { opened = url; return nil },
	})
	if err != errBadVerifyURL {
		t.Fatalf("login = %v, want errBadVerifyURL", err)
	}
	if opened != "" {
		t.Fatalf("opened %q, want nothing opened", opened)
	}
}

func TestLoginExpired(t *testing.T) {
	srv := deviceServer(t, 600, func(w http.ResponseWriter, calls int) {
		w.WriteHeader(http.StatusGone)
	})
	if _, err := Login(context.Background(), LoginOptions{Server: srv.URL}); err == nil {
		t.Fatal("expected an error for an expired code")
	}
}

func TestLoginTimeout(t *testing.T) {
	srv := deviceServer(t, 0, func(w http.ResponseWriter, calls int) {
		w.WriteHeader(http.StatusAccepted)
		w.Write([]byte(`{"status":"pending"}`))
	})
	if _, err := Login(context.Background(), LoginOptions{Server: srv.URL}); err == nil {
		t.Fatal("expected a timeout error")
	}
}

func TestConfigRoundTrip(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())

	cfg, err := LoadConfig()
	if err != nil || cfg != (Config{}) {
		t.Fatalf("missing config = %+v, %v", cfg, err)
	}

	path, err := SaveConfig(Config{Token: "secret"})
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("perm = %v", perm)
	}

	got, err := LoadConfig()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if got.Token != "secret" {
		t.Fatalf("config = %+v", got)
	}
}
