package tray

import (
	_ "embed"

	"github.com/kryo1337/valdog/internal/agent"
)

//go:embed icon_gray.ico
var iconGray []byte

//go:embed icon_green.ico
var iconGreen []byte

//go:embed icon_yellow.ico
var iconYellow []byte

//go:embed icon_red.ico
var iconRed []byte

func statusIcon(status string) []byte {
	switch status {
	case agent.StatusInMatch:
		return iconGreen
	case agent.StatusEventsDown, agent.StatusAuthFailed, agent.StatusNotLoggedIn:
		return iconYellow
	case agent.StatusWaitingValorant:
		return iconRed
	default:
		return iconGray
	}
}
