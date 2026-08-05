package agent

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/kryo1337/valdog/internal/lockfile"
)

const (
	presenceEvent  = "OnJsonApiEvent_chat_v4_presences"
	subscribeOp    = 5
	eventOp        = 8
	riotReadLimit  = 4 << 20
	riotDialScheme = "wss://127.0.0.1:"
	watchGrace     = 3 * time.Second
)

func signal(c chan<- struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

func watchPresences(ctx context.Context, lf lockfile.Lockfile, selfPUUID string, events, alive chan<- struct{}) error {
	header := http.Header{}
	header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte("riot:"+lf.Password)))
	hc := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}

	c, _, err := websocket.Dial(ctx, fmt.Sprintf("%s%d", riotDialScheme, lf.Port), &websocket.DialOptions{
		HTTPClient: hc,
		HTTPHeader: header,
	})
	if err != nil {
		return err
	}
	defer c.CloseNow()
	c.SetReadLimit(riotReadLimit)

	sub, err := json.Marshal([]any{subscribeOp, presenceEvent})
	if err != nil {
		return err
	}
	if err := c.Write(ctx, websocket.MessageText, sub); err != nil {
		return err
	}
	signal(events)

	grace := time.AfterFunc(watchGrace, func() { signal(alive) })
	defer grace.Stop()

	for {
		typ, data, err := c.Read(ctx)
		if err != nil {
			return err
		}
		if typ != websocket.MessageText || !isSelfPresenceEvent(data, selfPUUID) {
			continue
		}
		signal(alive)
		signal(events)
	}
}

func isSelfPresenceEvent(data []byte, selfPUUID string) bool {
	var frame []json.RawMessage
	if err := json.Unmarshal(data, &frame); err != nil || len(frame) < 3 {
		return false
	}
	var op int
	if err := json.Unmarshal(frame[0], &op); err != nil || op != eventOp {
		return false
	}
	var name string
	if err := json.Unmarshal(frame[1], &name); err != nil || name != presenceEvent {
		return false
	}
	if selfPUUID == "" {
		return false
	}

	var payload struct {
		URI  string `json:"uri"`
		Data struct {
			PUUID     string `json:"puuid"`
			Presences []struct {
				PUUID string `json:"puuid"`
			} `json:"presences"`
		} `json:"data"`
	}
	if err := json.Unmarshal(frame[2], &payload); err != nil {
		return false
	}
	if strings.Contains(payload.URI, selfPUUID) || payload.Data.PUUID == selfPUUID {
		return true
	}
	for _, p := range payload.Data.Presences {
		if p.PUUID == selfPUUID {
			return true
		}
	}
	return false
}
