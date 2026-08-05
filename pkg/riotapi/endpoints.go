package riotapi

import (
	"context"
	"fmt"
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
