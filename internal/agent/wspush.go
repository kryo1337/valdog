package agent

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/kryo1337/valdog/internal/lockfile"
	"github.com/kryo1337/valdog/pkg/localapi"
)

const (
	serverPingInterval = 30 * time.Second
	serverPingTimeout  = 10 * time.Second
	serverWriteTimeout = 15 * time.Second
	serverDialTimeout  = 15 * time.Second
	serverReadLimit    = 16 << 10
)

var ErrUnauthorized = errors.New("service: unauthorized")

var appVersionRe = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z._-]{0,31}$`)

type connHandlers struct {
	config func(clientVersion, appVersion string)
	fetch  func(c *serverConn, cmd fetchCmd)
}

type serverConn struct {
	c    *websocket.Conn
	ctx  context.Context
	stop context.CancelFunc
	h    connHandlers
	wmu  sync.Mutex
}

func dialServer(ctx context.Context, server, token string, h connHandlers) (*serverConn, error) {
	header := http.Header{}
	header.Set("Authorization", "Bearer "+token)
	dialCtx, cancel := context.WithTimeout(ctx, serverDialTimeout)
	defer cancel()
	c, resp, err := websocket.Dial(dialCtx, wsURL(server)+"/api/service/ws", &websocket.DialOptions{
		HTTPHeader:      header,
		CompressionMode: websocket.CompressionContextTakeover,
	})
	if err != nil {
		if resp != nil && resp.StatusCode == http.StatusUnauthorized {
			return nil, ErrUnauthorized
		}
		return nil, err
	}
	c.SetReadLimit(serverReadLimit)

	live, stop := context.WithCancel(ctx)
	sc := &serverConn{c: c, ctx: live, stop: stop, h: h}
	go sc.read()
	go sc.keepalive()
	return sc, nil
}

func (s *serverConn) done() <-chan struct{} { return s.ctx.Done() }

func (s *serverConn) read() {
	defer s.close()
	for {
		typ, data, err := s.c.Read(s.ctx)
		if err != nil {
			return
		}
		if typ != websocket.MessageText {
			continue
		}
		var msg struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(data, &msg); err != nil {
			continue
		}
		switch msg.Type {
		case "config":
			var frame struct {
				ClientVersion string `json:"clientVersion"`
				AppVersion    string `json:"appVersion"`
			}
			if err := json.Unmarshal(data, &frame); err == nil && s.h.config != nil {
				if !lockfile.ValidVersion(frame.ClientVersion) {
					frame.ClientVersion = ""
				}
				if !appVersionRe.MatchString(frame.AppVersion) {
					frame.AppVersion = ""
				}
				if frame.ClientVersion != "" || frame.AppVersion != "" {
					s.h.config(frame.ClientVersion, frame.AppVersion)
				}
			}
		case "fetch":
			var cmd fetchCmd
			if err := json.Unmarshal(data, &cmd); err == nil && s.h.fetch != nil {
				s.h.fetch(s, cmd)
			}
		}
	}
}

func (s *serverConn) keepalive() {
	t := time.NewTicker(serverPingInterval)
	defer t.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-t.C:
			ctx, cancel := context.WithTimeout(s.ctx, serverPingTimeout)
			err := s.c.Ping(ctx)
			cancel()
			if err != nil {
				s.close()
				return
			}
		}
	}
}

func (s *serverConn) sendPresence(selfPUUID, state, region, shard string, presences []localapi.Presence) error {
	return s.send(struct {
		Type      string              `json:"type"`
		SelfPUUID string              `json:"selfPuuid"`
		State     string              `json:"state"`
		Region    string              `json:"region"`
		Shard     string              `json:"shard"`
		Presences []localapi.Presence `json:"presences"`
	}{Type: "presence", SelfPUUID: selfPUUID, State: state, Region: region, Shard: shard, Presences: presences})
}

func (s *serverConn) sendResult(id uint64, status int, body json.RawMessage, failure string) error {
	return s.send(struct {
		Type   string          `json:"type"`
		ID     uint64          `json:"id"`
		Status int             `json:"status,omitempty"`
		Body   json.RawMessage `json:"body,omitempty"`
		Error  string          `json:"error,omitempty"`
	}{Type: "result", ID: id, Status: status, Body: body, Error: failure})
}

func (s *serverConn) sendStatus(status string) error {
	return s.send(struct {
		Type   string `json:"type"`
		Status string `json:"status"`
	}{Type: "status", Status: status})
}

func (s *serverConn) send(msg any) error {
	body, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(s.ctx, serverWriteTimeout)
	defer cancel()
	s.wmu.Lock()
	defer s.wmu.Unlock()
	if err := s.c.Write(ctx, websocket.MessageText, body); err != nil {
		s.close()
		return err
	}
	return nil
}

func (s *serverConn) close() {
	s.stop()
	s.c.CloseNow()
}

func baseURL(server string) string {
	return strings.TrimSuffix(server, "/")
}

func wsURL(server string) string {
	base := baseURL(server)
	if rest, ok := strings.CutPrefix(base, "https://"); ok {
		return "wss://" + rest
	}
	if rest, ok := strings.CutPrefix(base, "http://"); ok {
		return "ws://" + rest
	}
	return base
}
