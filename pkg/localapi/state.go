package localapi

type State string

const (
	StateUnknown State = "UNKNOWN"
	StateMenus   State = "MENUS"
	StatePregame State = "PREGAME"
	StateIngame  State = "INGAME"
)

func ParseState(s string) State {
	switch State(s) {
	case StateMenus:
		return StateMenus
	case StatePregame:
		return StatePregame
	case StateIngame:
		return StateIngame
	default:
		return StateUnknown
	}
}
