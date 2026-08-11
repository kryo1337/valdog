package riotapi

import (
	"context"
	"net/http"
	"testing"

	"github.com/kryo1337/valdog/internal/fixtures"
)

const pregameMatchJSON = `{
	"ID":"m1","MapID":"/Game/Maps/Ascent/Ascent",
	"AllyTeam":{"TeamID":"Blue","Players":[
		{"Subject":"p1","CharacterID":"agent-1","CharacterSelectionState":"locked",
		 "PlayerIdentity":{"Subject":"p1","AccountLevel":204,"Incognito":false,"HideAccountLevel":false}},
		{"Subject":"p2","CharacterID":"","CharacterSelectionState":"",
		 "PlayerIdentity":{"Subject":"p2","AccountLevel":30,"Incognito":true,"HideAccountLevel":true}}
	]}}`

const coreGameMatchJSON = `{
	"MatchID":"m2","MapID":"/Game/Maps/Bonsai/Bonsai",
	"Players":[
		{"Subject":"p1","TeamID":"Blue","CharacterID":"agent-1",
		 "PlayerIdentity":{"Subject":"p1","AccountLevel":204}},
		{"Subject":"p3","TeamID":"Red","CharacterID":"agent-2",
		 "PlayerIdentity":{"Subject":"p3","AccountLevel":11,"Incognito":true}}
	]}`

func clientWith(t *testing.T, json string) (*Client, *recordingRT) {
	t.Helper()
	rt := &recordingRT{responses: []*http.Response{body(200, json, nil)}}
	return newTestClient(rt, nil, nil), rt
}

func TestPregameMatch(t *testing.T) {
	c, rt := clientWith(t, pregameMatchJSON)
	m, err := c.PregameMatch(context.Background(), "m1")
	if err != nil {
		t.Fatalf("PregameMatch: %v", err)
	}
	if rt.requests[0].URL.String() != "https://glz-eu-1.eu.a.pvp.net/pregame/v1/matches/m1" {
		t.Errorf("url = %s", rt.requests[0].URL)
	}
	if len(m.AllyTeam.Players) != 2 || m.AllyTeam.TeamID != "Blue" {
		t.Fatalf("got %+v", m.AllyTeam)
	}
	p := m.AllyTeam.Players[0]
	if p.CharacterID != "agent-1" || p.CharacterSelectionState != "locked" || p.PlayerIdentity.AccountLevel != 204 {
		t.Errorf("player 0 = %+v", p)
	}
	if !m.AllyTeam.Players[1].PlayerIdentity.Incognito || !m.AllyTeam.Players[1].PlayerIdentity.HideAccountLevel {
		t.Errorf("player 1 = %+v", m.AllyTeam.Players[1].PlayerIdentity)
	}
}

func TestCoreGameMatch(t *testing.T) {
	c, rt := clientWith(t, coreGameMatchJSON)
	m, err := c.CoreGameMatch(context.Background(), "m2")
	if err != nil {
		t.Fatalf("CoreGameMatch: %v", err)
	}
	if rt.requests[0].URL.String() != "https://glz-eu-1.eu.a.pvp.net/core-game/v1/matches/m2" {
		t.Errorf("url = %s", rt.requests[0].URL)
	}
	if len(m.Players) != 2 || m.Players[1].TeamID != "Red" || m.Players[1].CharacterID != "agent-2" {
		t.Fatalf("got %+v", m.Players)
	}
}

func TestMMRCountsPlacementWins(t *testing.T) {
	rt, err := fixtures.Transport("menus")
	if err != nil {
		t.Fatalf("fixtures.Transport: %v", err)
	}
	c := New(Config{Region: "eu", Shard: "eu", HTTPClient: &http.Client{Transport: rt}})
	seasons, err := c.MMR(context.Background(), "p1")
	if err != nil {
		t.Fatalf("MMR: %v", err)
	}
	if len(seasons) != 2 {
		t.Fatalf("seasons = %d, want 2", len(seasons))
	}
	if seasons[0].Wins != 27 || seasons[0].Games != 51 {
		t.Errorf("season 0 = %+v, want 27 wins of 51 games", seasons[0])
	}
}

func TestMMRFallsBackToWinsWithoutPlacements(t *testing.T) {
	c, _ := clientWith(t, `{"QueueSkills":{"competitive":{"SeasonalInfoBySeasonID":{
		"act-a":{"CompetitiveTier":18,"RankedRating":42,"NumberOfWins":24,"NumberOfGames":51}
	}}}}`)
	seasons, err := c.MMR(context.Background(), "p1")
	if err != nil {
		t.Fatalf("MMR: %v", err)
	}
	if len(seasons) != 1 || seasons[0].Wins != 24 {
		t.Fatalf("seasons = %+v, want 24 wins", seasons)
	}
}

func TestPregamePlayerAndCoreGamePlayer(t *testing.T) {
	c, rt := clientWith(t, `{"Subject":"p1","MatchID":"m1","Version":12}`)
	p, err := c.PregamePlayer(context.Background(), "p1")
	if err != nil || p.MatchID != "m1" {
		t.Fatalf("PregamePlayer: %+v %v", p, err)
	}
	rt.responses = []*http.Response{body(200, `{"Subject":"p1","MatchID":"m2"}`, nil)}
	rt.requests = nil
	cg, err := c.CoreGamePlayer(context.Background(), "p1")
	if err != nil || cg.MatchID != "m2" {
		t.Fatalf("CoreGamePlayer: %+v %v", cg, err)
	}
	if rt.requests[0].URL.String() != "https://glz-eu-1.eu.a.pvp.net/core-game/v1/players/p1" {
		t.Errorf("url = %s", rt.requests[0].URL)
	}
}
