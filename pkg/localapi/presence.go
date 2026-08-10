package localapi

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
)

type Presence struct {
	PUUID    string `json:"puuid"`
	GameName string `json:"game_name"`
	GameTag  string `json:"game_tag"`
	Product  string `json:"product"`
	Private  string `json:"private"`
}

type PrivatePresence struct {
	SessionLoopState State
	PartyID          string
	PartySize        int
	AccountLevel     int
	QueueID          string
}

type presenceFields struct {
	SessionLoopState string `json:"sessionLoopState"`
	PartyID          string `json:"partyId"`
	PartySize        int    `json:"partySize"`
	AccountLevel     int    `json:"accountLevel"`
	QueueID          string `json:"queueId"`
}

type rawPresence struct {
	presenceFields
	Match  *presenceFields `json:"matchPresenceData"`
	Party  *presenceFields `json:"partyPresenceData"`
	Player *presenceFields `json:"playerPresenceData"`
}

func DecodePrivate(blob string) (PrivatePresence, error) {
	if blob == "" {
		return PrivatePresence{SessionLoopState: StateUnknown}, nil
	}
	b, err := base64.StdEncoding.DecodeString(blob)
	if err != nil {
		b, err = base64.RawStdEncoding.DecodeString(blob)
	}
	if err != nil {
		return PrivatePresence{}, fmt.Errorf("presence: decode base64: %w", err)
	}
	var raw rawPresence
	if err := json.Unmarshal(b, &raw); err != nil {
		return PrivatePresence{}, fmt.Errorf("presence: decode json: %w", err)
	}
	merged := raw.presenceFields
	for _, nested := range []*presenceFields{raw.Match, raw.Party, raw.Player} {
		if nested == nil {
			continue
		}
		if merged.SessionLoopState == "" {
			merged.SessionLoopState = nested.SessionLoopState
		}
		if merged.PartyID == "" {
			merged.PartyID = nested.PartyID
		}
		if merged.PartySize == 0 {
			merged.PartySize = nested.PartySize
		}
		if merged.AccountLevel == 0 {
			merged.AccountLevel = nested.AccountLevel
		}
		if merged.QueueID == "" {
			merged.QueueID = nested.QueueID
		}
	}
	return PrivatePresence{
		SessionLoopState: ParseState(merged.SessionLoopState),
		PartyID:          merged.PartyID,
		PartySize:        merged.PartySize,
		AccountLevel:     merged.AccountLevel,
		QueueID:          merged.QueueID,
	}, nil
}
