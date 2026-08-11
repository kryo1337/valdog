package riotapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
)

func (c *Client) url(method, puuid, matchID string) string {
	switch method {
	case MethodPregamePlayer:
		return fmt.Sprintf("%s/pregame/v1/players/%s", c.glz, puuid)
	case MethodPregameMatch:
		return fmt.Sprintf("%s/pregame/v1/matches/%s", c.glz, matchID)
	case MethodCoreGamePlayer:
		return fmt.Sprintf("%s/core-game/v1/players/%s", c.glz, puuid)
	case MethodCoreGameMatch:
		return fmt.Sprintf("%s/core-game/v1/matches/%s", c.glz, matchID)
	}
	return ""
}

func (c *Client) PregamePlayer(ctx context.Context, puuid string) (PregamePlayer, error) {
	var out PregamePlayer
	err := c.get(ctx, c.url(MethodPregamePlayer, puuid, ""), &out)
	return out, err
}

func (c *Client) PregameMatch(ctx context.Context, matchID string) (PregameMatch, error) {
	var out PregameMatch
	err := c.get(ctx, c.url(MethodPregameMatch, "", matchID), &out)
	return out, err
}

func (c *Client) CoreGamePlayer(ctx context.Context, puuid string) (CoreGamePlayer, error) {
	var out CoreGamePlayer
	err := c.get(ctx, c.url(MethodCoreGamePlayer, puuid, ""), &out)
	return out, err
}

func (c *Client) CoreGameMatch(ctx context.Context, matchID string) (CoreGameMatch, error) {
	var out CoreGameMatch
	err := c.get(ctx, c.url(MethodCoreGameMatch, "", matchID), &out)
	return out, err
}

func (c *Client) Names(ctx context.Context, puuids []string) ([]RiotName, error) {
	payload, err := json.Marshal(puuids)
	if err != nil {
		return nil, err
	}
	var entries []nameEntry
	if err := c.exchange(ctx, http.MethodPut, c.pd+"/name-service/v2/players", payload, &entries); err != nil {
		return nil, err
	}
	out := make([]RiotName, 0, len(entries))
	for _, e := range entries {
		out = append(out, RiotName{PUUID: e.Subject, Name: e.GameName, Tag: e.TagLine})
	}
	return out, nil
}

func (c *Client) MMR(ctx context.Context, puuid string) ([]RiotSeason, error) {
	var player mmrPlayer
	if err := c.get(ctx, fmt.Sprintf("%s/mmr/v1/players/%s", c.pd, puuid), &player); err != nil {
		return nil, err
	}
	seasons := player.QueueSkills.Competitive.SeasonalInfoBySeasonID
	out := make([]RiotSeason, 0, len(seasons))
	for actID, s := range seasons {
		out = append(out, RiotSeason{
			ActID:       actID,
			Tier:        s.CompetitiveTier,
			RR:          s.RankedRating,
			Wins:        max(s.NumberOfWinsWithPlacements, s.NumberOfWins),
			Games:       s.NumberOfGames,
			Leaderboard: s.LeaderboardRank,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ActID < out[j].ActID })
	return out, nil
}
