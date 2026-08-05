package agent

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"time"

	"github.com/kryo1337/valdog/internal/fixtures"
	"github.com/kryo1337/valdog/internal/lockfile"
	"github.com/kryo1337/valdog/pkg/localapi"
	"github.com/kryo1337/valdog/pkg/riotapi"
)

const requestTimeout = 20 * time.Second

type Options struct {
	Mock   string
	Wrap   func(http.RoundTripper) http.RoundTripper
	Notify func(string)
}

type Session struct {
	SelfPUUID string
	Region    string
	Shard     string
	Lockfile  lockfile.Lockfile

	local  *localapi.Client
	client *riotapi.Client
}

type conn struct {
	local *localapi.Client
	http  *http.Client
	info  lockfile.GameInfo
	lf    lockfile.Lockfile
}

func New(ctx context.Context, o Options) (*Session, error) {
	c, err := connect(o)
	if err != nil {
		return nil, err
	}
	local, hc, info := c.local, c.http, c.info

	ent, err := local.Entitlements(ctx)
	if err != nil {
		return nil, err
	}

	if o.Mock == "" {
		if p, err := lockfile.LogPath(); err == nil {
			info, _ = lockfile.ReadLog(p)
		}
	}
	if info.Region == "" || info.Shard == "" {
		return nil, errors.New("Could not determine region/shard from the VALORANT logs.")
	}

	client := riotapi.New(riotapi.Config{
		Region:        info.Region,
		Shard:         info.Shard,
		ClientVersion: info.ClientVersion,
		HTTPClient:    hc,
		Tokens:        riotapi.Tokens{AccessToken: ent.AccessToken, Entitlement: ent.Token},
		RefreshTokens: func(ctx context.Context) (riotapi.Tokens, error) {
			e, err := local.Entitlements(ctx)
			if err != nil {
				return riotapi.Tokens{}, err
			}
			return riotapi.Tokens{AccessToken: e.AccessToken, Entitlement: e.Token}, nil
		},
	})

	return &Session{
		SelfPUUID: ent.Subject,
		Region:    info.Region,
		Shard:     info.Shard,
		Lockfile:  c.lf,
		local:     local,
		client:    client,
	}, nil
}

func (s *Session) SetClientVersion(v string) {
	s.client.SetClientVersion(v)
}

func (s *Session) Presences(ctx context.Context) ([]localapi.Presence, error) {
	return s.local.Presences(ctx)
}

func connect(o Options) (conn, error) {
	if o.Mock != "" {
		rt, err := fixtures.Transport(o.Mock)
		if err != nil {
			return conn{}, err
		}
		rt = o.wrap(rt)
		return conn{
			local: localapi.NewWithTransport(fixtures.Port, fixtures.Password, rt),
			http:  &http.Client{Transport: rt},
			info:  lockfile.GameInfo{Region: fixtures.Region, Shard: fixtures.Shard},
		}, nil
	}

	path, err := lockfile.DefaultPath()
	if err != nil {
		return conn{}, err
	}
	lf, err := lockfile.Read(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return conn{}, errors.New("Riot Client is not running.")
		}
		return conn{}, err
	}
	return conn{
		local: localapi.NewWithTransport(lf.Port, lf.Password, o.wrap(localapi.Transport())),
		http:  &http.Client{Transport: o.wrap(http.DefaultTransport), Timeout: requestTimeout},
		lf:    lf,
	}, nil
}

func (o Options) wrap(rt http.RoundTripper) http.RoundTripper {
	if o.Wrap == nil {
		return rt
	}
	return o.Wrap(rt)
}

func (o Options) notify(msg string) {
	if o.Notify != nil {
		o.Notify(msg)
		return
	}
	fmt.Fprintln(os.Stderr, msg)
}

var errSelfAbsent = errors.New("VALORANT is not running (or still loading).")

func selfPresence(presences []localapi.Presence, puuid string) (localapi.PrivatePresence, error) {
	for _, p := range presences {
		if p.PUUID != puuid || p.Product != "valorant" {
			continue
		}
		return localapi.DecodePrivate(p.Private)
	}
	return localapi.PrivatePresence{}, errSelfAbsent
}
