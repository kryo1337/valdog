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
	Mode     string `json:"Mode"`
	QueueID  string `json:"QueueID"`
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
	ModeID  string                `json:"ModeID"`
	Players []CoreGameMatchPlayer `json:"Players"`
}

type nameEntry struct {
	Subject  string `json:"Subject"`
	GameName string `json:"GameName"`
	TagLine  string `json:"TagLine"`
}

type seasonalInfo struct {
	CompetitiveTier            int `json:"CompetitiveTier"`
	RankedRating               int `json:"RankedRating"`
	NumberOfWins               int `json:"NumberOfWins"`
	NumberOfWinsWithPlacements int `json:"NumberOfWinsWithPlacements"`
	NumberOfGames              int `json:"NumberOfGames"`
	LeaderboardRank            int `json:"LeaderboardRank"`
}

type mmrPlayer struct {
	QueueSkills struct {
		Competitive struct {
			SeasonalInfoBySeasonID map[string]seasonalInfo `json:"SeasonalInfoBySeasonID"`
		} `json:"competitive"`
	} `json:"QueueSkills"`
}

type RiotName struct {
	PUUID string `json:"puuid"`
	Name  string `json:"name"`
	Tag   string `json:"tag"`
	Error string `json:"error,omitempty"`
}

type RiotSeason struct {
	ActID       string `json:"actId"`
	Tier        int    `json:"tier"`
	RR          int    `json:"rr"`
	Wins        int    `json:"wins"`
	Games       int    `json:"games"`
	Leaderboard int    `json:"leaderboard,omitempty"`
}

type RiotMMR struct {
	PUUID   string       `json:"puuid"`
	Seasons []RiotSeason `json:"seasons,omitempty"`
	Error   string       `json:"error,omitempty"`
}
