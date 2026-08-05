package localapi

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const localHost = "127.0.0.1"

type Client struct {
	baseURL    string
	password   string
	http       *http.Client
	retries    int
	retryDelay time.Duration
}

type hostGuard struct {
	next http.RoundTripper
}

func (g hostGuard) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Hostname() != localHost {
		return nil, fmt.Errorf("localapi: refusing request to %q", req.URL.Hostname())
	}
	return g.next.RoundTrip(req)
}

func Transport() http.RoundTripper {
	return hostGuard{next: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
}

func NewWithTransport(port int, password string, rt http.RoundTripper) *Client {
	return newClient(port, password, rt)
}

func newClient(port int, password string, rt http.RoundTripper) *Client {
	return &Client{
		baseURL:    fmt.Sprintf("https://%s:%d", localHost, port),
		password:   password,
		http:       &http.Client{Transport: hostGuard{next: rt}, Timeout: 10 * time.Second},
		retries:    3,
		retryDelay: time.Second,
	}
}

func (c *Client) get(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path, nil)
	if err != nil {
		return err
	}
	req.SetBasicAuth("riot", c.password)
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("localapi: GET %s: status %d", path, resp.StatusCode)
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("localapi: GET %s: %w", path, err)
	}
	return nil
}

type Entitlements struct {
	AccessToken string `json:"accessToken"`
	Token       string `json:"token"`
	Subject     string `json:"subject"`
}

var errTokenNotReady = errors.New("localapi: entitlements token is not ready yet")

func (c *Client) Entitlements(ctx context.Context) (Entitlements, error) {
	var lastErr error
	for attempt := 0; attempt < c.retries; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return Entitlements{}, ctx.Err()
			case <-time.After(c.retryDelay):
			}
		}
		var raw struct {
			Entitlements
			Message string `json:"message"`
		}
		if err := c.get(ctx, "/entitlements/v1/token", &raw); err != nil {
			return Entitlements{}, err
		}
		if strings.Contains(strings.ToLower(raw.Message), "not ready") || raw.AccessToken == "" {
			lastErr = errTokenNotReady
			continue
		}
		return raw.Entitlements, nil
	}
	return Entitlements{}, lastErr
}

func (c *Client) Presences(ctx context.Context) ([]Presence, error) {
	var raw struct {
		Presences []Presence `json:"presences"`
	}
	if err := c.get(ctx, "/chat/v4/presences", &raw); err != nil {
		return nil, err
	}
	return raw.Presences, nil
}
