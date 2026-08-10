package riotapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"sync"
	"time"
)

const platformJSON = "{\r\n\t\"platformType\": \"PC\",\r\n\t\"platformOS\": \"Windows\",\r\n\t\"platformOSVersion\": \"10.0.19042.1.256.64bit\",\r\n\t\"platformChipset\": \"Unknown\"\r\n}"

const userAgent = "ShooterGame/13 Windows/10.0.19043.1.256.64bit"

var clientPlatform = base64.StdEncoding.EncodeToString([]byte(platformJSON))

var backoff = []time.Duration{time.Second, 2 * time.Second, 4 * time.Second}

const (
	maxAttempts = 3
	maxWait     = 10 * time.Second
)

var (
	ErrNotInMatch = errors.New("riotapi: player is not in a match")
	ErrRateLimit  = errors.New("riotapi: rate limited")
)

const (
	codeNotFound  = "RESOURCE_NOT_FOUND"
	codeBadClaims = "BAD_CLAIMS"
)

const (
	MethodPregamePlayer  = "pregamePlayer"
	MethodPregameMatch   = "pregameMatch"
	MethodCoreGamePlayer = "coreGamePlayer"
	MethodCoreGameMatch  = "coreGameMatch"
	MethodRiotNames      = "riotNames"
	MethodRiotMMR        = "riotMMR"
)

type Tokens struct {
	AccessToken string
	Entitlement string
}

type Config struct {
	Region        string
	Shard         string
	ClientVersion string
	Tokens        Tokens
	HTTPClient    *http.Client
	RefreshTokens func(context.Context) (Tokens, error)
	Sleep         func(time.Duration)
}

type Client struct {
	glz     string
	pd      string
	http    *http.Client
	refresh func(context.Context) (Tokens, error)
	sleep   func(time.Duration)

	mu      sync.Mutex
	tokens  Tokens
	version string
}

func New(cfg Config) *Client {
	hc := cfg.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: 20 * time.Second}
	}
	return &Client{
		glz:     fmt.Sprintf("https://glz-%s-1.%s.a.pvp.net", cfg.Region, cfg.Shard),
		pd:      fmt.Sprintf("https://pd.%s.a.pvp.net", cfg.Shard),
		http:    hc,
		refresh: cfg.RefreshTokens,
		sleep:   cfg.Sleep,
		tokens:  cfg.Tokens,
		version: cfg.ClientVersion,
	}
}

type apiError struct {
	HTTPStatus int    `json:"httpStatus"`
	ErrorCode  string `json:"errorCode"`
	Message    string `json:"message"`
}

func (c *Client) auth() (Tokens, string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.tokens, c.version
}

func (c *Client) setTokens(t Tokens) {
	c.mu.Lock()
	c.tokens = t
	c.mu.Unlock()
}

func (c *Client) SetClientVersion(v string) {
	if v == "" {
		return
	}
	c.mu.Lock()
	c.version = v
	c.mu.Unlock()
}

func (c *Client) wait(ctx context.Context, d time.Duration) error {
	if d > maxWait {
		d = maxWait
	}
	if c.sleep != nil {
		c.sleep(d)
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (c *Client) do(ctx context.Context, url string) (int, []byte, error) {
	return c.send(ctx, http.MethodGet, url, nil)
}

func (c *Client) send(ctx context.Context, method, url string, payload []byte) (int, []byte, error) {
	refreshed := false
	for attempt := 0; attempt < maxAttempts; attempt++ {
		var reader io.Reader
		if payload != nil {
			reader = bytes.NewReader(payload)
		}
		req, err := http.NewRequestWithContext(ctx, method, url, reader)
		if err != nil {
			return 0, nil, err
		}
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		tokens, version := c.auth()
		req.Header.Set("Authorization", "Bearer "+tokens.AccessToken)
		req.Header.Set("X-Riot-Entitlements-JWT", tokens.Entitlement)
		req.Header.Set("X-Riot-ClientVersion", version)
		req.Header.Set("X-Riot-ClientPlatform", clientPlatform)
		req.Header.Set("User-Agent", userAgent)

		resp, err := c.http.Do(req)
		if err != nil {
			if attempt == maxAttempts-1 {
				return 0, nil, err
			}
			if waitErr := c.wait(ctx, backoff[attempt]); waitErr != nil {
				return 0, nil, waitErr
			}
			continue
		}
		body, readErr := io.ReadAll(resp.Body)
		resp.Body.Close()
		if readErr != nil {
			return 0, nil, readErr
		}

		if resp.StatusCode == http.StatusTooManyRequests {
			if attempt == maxAttempts-1 {
				return resp.StatusCode, body, nil
			}
			if waitErr := c.wait(ctx, retryAfter(resp.Header.Get("Retry-After"), backoff[attempt])); waitErr != nil {
				return 0, nil, waitErr
			}
			continue
		}

		if errorCode(body) == codeBadClaims && !refreshed && c.refresh != nil {
			refreshed = true
			tokens, err := c.refresh(ctx)
			if err != nil {
				return 0, nil, fmt.Errorf("riotapi: token refresh: %w", err)
			}
			c.setTokens(tokens)
			continue
		}
		return resp.StatusCode, body, nil
	}
	return 0, nil, fmt.Errorf("riotapi: %s %s: retries exhausted", method, url)
}

func (c *Client) Raw(ctx context.Context, method, puuid, matchID string) (int, []byte, error) {
	url := c.url(method, puuid, matchID)
	if url == "" {
		return 0, nil, fmt.Errorf("riotapi: unknown method %q", method)
	}
	return c.do(ctx, url)
}

func (c *Client) get(ctx context.Context, url string, out any) error {
	return c.exchange(ctx, http.MethodGet, url, nil, out)
}

func (c *Client) exchange(ctx context.Context, method, url string, payload []byte, out any) error {
	status, body, err := c.send(ctx, method, url, payload)
	if err != nil {
		return err
	}
	if status == http.StatusTooManyRequests {
		return fmt.Errorf("%w: %s %s", ErrRateLimit, method, url)
	}
	switch code := errorCode(body); code {
	case codeNotFound:
		return ErrNotInMatch
	case codeBadClaims:
		return fmt.Errorf("riotapi: %s %s: %s", method, url, code)
	}
	if status != http.StatusOK {
		return fmt.Errorf("riotapi: %s %s: status %d", method, url, status)
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("riotapi: %s %s: %w", method, url, err)
	}
	return nil
}

func errorCode(body []byte) string {
	var apiErr apiError
	_ = json.Unmarshal(body, &apiErr)
	return apiErr.ErrorCode
}

func DecodeError(status int, body []byte) error {
	switch code := errorCode(body); code {
	case "":
	case codeNotFound:
		return ErrNotInMatch
	default:
		return fmt.Errorf("riotapi: %s", code)
	}
	if status == http.StatusTooManyRequests {
		return ErrRateLimit
	}
	if status != http.StatusOK {
		return fmt.Errorf("riotapi: status %d", status)
	}
	return nil
}

func retryAfter(header string, fallback time.Duration) time.Duration {
	if header == "" {
		return fallback
	}
	if secs, err := strconv.Atoi(header); err == nil && secs >= 0 {
		return time.Duration(secs) * time.Second
	}
	return fallback
}
