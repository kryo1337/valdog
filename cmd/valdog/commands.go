package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"

	"github.com/kryo1337/valdog/internal/agent"
)

func serviceCmd() error {
	cfg, err := agent.LoadConfig()
	if err != nil {
		return err
	}
	if cfg.Token == "" {
		return errors.New("not logged in - log in from the tray menu")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	fmt.Fprintln(os.Stderr, "valdog service sending to "+defaultServer)
	return agent.Loop(ctx, agent.LoopOptions{
		Server:      defaultServer,
		Token:       cfg.Token,
		Interval:    agent.DefaultInterval,
		Log:         os.Stderr,
		ReloadToken: agent.ConfigToken,
	})
}
