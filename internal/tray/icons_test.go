package tray

import (
	"bytes"
	"testing"

	"github.com/kryo1337/valdog/internal/agent"
)

func TestStatusIcon(t *testing.T) {
	for _, icon := range [][]byte{iconGray, iconGreen, iconYellow, iconRed} {
		if len(icon) == 0 {
			t.Fatal("embedded icon is empty")
		}
	}
	cases := []struct {
		status string
		want   []byte
	}{
		{agent.StatusIdle, iconGray},
		{"stopped", iconGray},
		{agent.StatusInMatch, iconGreen},
		{agent.StatusEventsDown, iconYellow},
		{agent.StatusAuthFailed, iconYellow},
		{agent.StatusNotLoggedIn, iconYellow},
		{agent.StatusWaitingValorant, iconRed},
		{"unknown", iconGray},
	}
	for _, c := range cases {
		if got := statusIcon(c.status); !bytes.Equal(got, c.want) {
			t.Errorf("statusIcon(%q) returned wrong icon", c.status)
		}
	}
}
