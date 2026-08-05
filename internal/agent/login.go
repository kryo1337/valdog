package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

const defaultPollInterval = 3 * time.Second

var errBadVerifyURL = errors.New("service: server returned a verify_url outside the backend")

var loginClient = &http.Client{Timeout: 10 * time.Second}

type LoginOptions struct {
	Server string
	Out    io.Writer
	Open   func(url string) error
}

type deviceCode struct {
	DeviceCode string `json:"device_code"`
	UserCode   string `json:"user_code"`
	VerifyURL  string `json:"verify_url"`
	Interval   int    `json:"interval"`
	ExpiresIn  int    `json:"expires_in"`
}

func Login(ctx context.Context, o LoginOptions) (string, error) {
	if o.Out == nil {
		o.Out = io.Discard
	}
	server := baseURL(o.Server)

	d, err := requestDevice(ctx, server)
	if err != nil {
		return "", err
	}
	verify, err := checkVerifyURL(d.VerifyURL, server)
	if err != nil {
		return "", err
	}
	fmt.Fprintf(o.Out, "open %s and confirm the code %s\n", verify, d.UserCode)
	if o.Open != nil {
		if err := o.Open(verify); err != nil {
			fmt.Fprintln(o.Out, "could not open a browser, use the link above")
		}
	}

	interval := time.Duration(d.Interval) * time.Second
	if interval <= 0 {
		interval = defaultPollInterval
	}
	expires := time.Duration(d.ExpiresIn) * time.Second
	deadline := time.Now().Add(expires)

	for {
		token, pending, err := pollDevice(ctx, server, d.DeviceCode)
		if err != nil {
			return "", err
		}
		if !pending {
			return token, nil
		}
		if !time.Now().Before(deadline) {
			return "", errors.New("service: login timed out, log in from the tray menu again")
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(interval):
		}
	}
}

func checkVerifyURL(raw, server string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", errBadVerifyURL
	}
	s, err := url.Parse(server)
	if err != nil {
		return "", errBadVerifyURL
	}
	if u.Scheme != "https" && (u.Scheme != "http" || s.Scheme != "http") {
		return "", errBadVerifyURL
	}
	if u.Host == "" || !strings.EqualFold(u.Host, s.Host) {
		return "", errBadVerifyURL
	}
	return u.String(), nil
}

func requestDevice(ctx context.Context, server string) (deviceCode, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, server+"/api/service/device", nil)
	if err != nil {
		return deviceCode{}, err
	}
	resp, err := loginClient.Do(req)
	if err != nil {
		return deviceCode{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return deviceCode{}, fmt.Errorf("service: device request: status %d", resp.StatusCode)
	}
	var d deviceCode
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<10)).Decode(&d); err != nil {
		return deviceCode{}, fmt.Errorf("service: device request: %w", err)
	}
	if d.DeviceCode == "" {
		return deviceCode{}, errors.New("service: device request: empty device code")
	}
	return d, nil
}

func pollDevice(ctx context.Context, server, deviceCode string) (string, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server+"/api/service/device/"+deviceCode, nil)
	if err != nil {
		return "", false, err
	}
	resp, err := loginClient.Do(req)
	if err != nil {
		return "", false, err
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusAccepted:
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
		return "", true, nil
	case http.StatusGone:
		return "", false, errors.New("service: login code expired, log in from the tray menu again")
	case http.StatusOK:
		var body struct {
			Token string `json:"token"`
		}
		if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<10)).Decode(&body); err != nil {
			return "", false, fmt.Errorf("service: device poll: %w", err)
		}
		if body.Token == "" {
			return "", false, errors.New("service: device poll: empty token")
		}
		return body.Token, false, nil
	}
	return "", false, fmt.Errorf("service: device poll: status %d", resp.StatusCode)
}

func OpenBrowser(url string) error {
	switch runtime.GOOS {
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
	case "darwin":
		return exec.Command("open", url).Start()
	default:
		return exec.Command("xdg-open", url).Start()
	}
}
