package fixtures

import (
	"net/http"
	"sync"
)

type SwitchableTransport struct {
	mu   sync.Mutex
	mode string
}

func NewSwitchable(mode string) (*SwitchableTransport, error) {
	t := &SwitchableTransport{}
	if err := t.SetMode(mode); err != nil {
		return nil, err
	}
	return t, nil
}

func (t *SwitchableTransport) SetMode(mode string) error {
	if _, err := Transport(mode); err != nil {
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.mode = mode
	return nil
}

func (t *SwitchableTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	t.mu.Lock()
	mode := t.mode
	t.mu.Unlock()
	return transport{mode: mode}.RoundTrip(req)
}
