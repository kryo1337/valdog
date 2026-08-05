package riotapi

type PlayerIdentity struct {
	Subject          string `json:"Subject"`
	AccountLevel     int    `json:"AccountLevel"`
	Incognito        bool   `json:"Incognito"`
	HideAccountLevel bool   `json:"HideAccountLevel"`
}

type PregamePlayer struct {
	Subject string `json:"Subject"`
	MatchID string `json:"MatchID"`
	Version int64  `json:"Version"`
}

type PregameMatchPlayer struct {
	Subject                 string         `json:"Subject"`
	CharacterID             string         `json:"CharacterID"`
	CharacterSelectionState string         `json:"CharacterSelectionState"`
	PlayerIdentity          PlayerIdentity `json:"PlayerIdentity"`
}

type PregameMatch struct {
	ID       string `json:"ID"`
	MapID    string `json:"MapID"`
	AllyTeam struct {
		TeamID  string               `json:"TeamID"`
		Players []PregameMatchPlayer `json:"Players"`
	} `json:"AllyTeam"`
}

type CoreGamePlayer struct {
	Subject string `json:"Subject"`
	MatchID string `json:"MatchID"`
	Version int64  `json:"Version"`
}

type CoreGameMatchPlayer struct {
	Subject        string         `json:"Subject"`
	TeamID         string         `json:"TeamID"`
	CharacterID    string         `json:"CharacterID"`
	PlayerIdentity PlayerIdentity `json:"PlayerIdentity"`
}

type CoreGameMatch struct {
	MatchID string                `json:"MatchID"`
	MapID   string                `json:"MapID"`
	Players []CoreGameMatchPlayer `json:"Players"`
}
