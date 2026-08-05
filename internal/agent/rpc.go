package agent

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"sync"
	"time"

	"github.com/kryo1337/valdog/pkg/riotapi"
)

const (
	fetchConcurrency = 4
	fetchInFlight    = 4 * fetchConcurrency
	fetchTimeout     = 30 * time.Second
	maxResultBytes   = 1<<20 - 4<<10
	fetchBudget      = 10
	fetchWindow      = time.Minute
)

var (
	errNoRiotSession = errors.New("no riot session")
	errBadFetchArgs  = errors.New("invalid fetch arguments")
	errFetchBudget   = errors.New("local rate limit: at most 10 fetches per minute")
	errFetchBacklog  = errors.New("too many fetches in flight")
)

var uuidRe = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

type fetchCmd struct {
	ID      uint64 `json:"id"`
	Method  string `json:"method"`
	PUUID   string `json:"puuid"`
	MatchID string `json:"matchId"`
}

type budget struct {
	now func() time.Time

	mu    sync.Mutex
	calls []time.Time
}

func (b *budget) take() bool {
	now := b.now()
	b.mu.Lock()
	defer b.mu.Unlock()
	kept := b.calls[:0]
	for _, t := range b.calls {
		if now.Sub(t) < fetchWindow {
			kept = append(kept, t)
		}
	}
	b.calls = kept
	if len(b.calls) >= fetchBudget {
		return false
	}
	b.calls = append(b.calls, now)
	return true
}

type resultSink interface {
	sendResult(id uint64, status int, body json.RawMessage, failure string) error
}

type executor struct {
	sem      chan struct{}
	inFlight chan struct{}
	budget   *budget

	mu     sync.Mutex
	client *riotapi.Client
}

func newExecutor() *executor {
	return &executor{
		sem:      make(chan struct{}, fetchConcurrency),
		inFlight: make(chan struct{}, fetchInFlight),
		budget:   &budget{now: time.Now},
	}
}

func (e *executor) setClient(c *riotapi.Client) {
	e.mu.Lock()
	e.client = c
	e.mu.Unlock()
}

func (e *executor) handle(ctx context.Context, conn resultSink, cmd fetchCmd) {
	if cmd.ID == 0 {
		return
	}
	select {
	case e.inFlight <- struct{}{}:
	default:
		conn.sendResult(cmd.ID, 0, nil, errFetchBacklog.Error())
		return
	}
	go func() {
		defer func() { <-e.inFlight }()
		select {
		case e.sem <- struct{}{}:
		case <-ctx.Done():
			return
		}
		defer func() { <-e.sem }()

		status, body, err := e.run(ctx, cmd)
		switch {
		case err != nil:
			conn.sendResult(cmd.ID, 0, nil, err.Error())
		case len(body) > maxResultBytes:
			conn.sendResult(cmd.ID, 0, nil, "response too large")
		case !json.Valid(body):
			conn.sendResult(cmd.ID, 0, nil, "response is not json")
		default:
			conn.sendResult(cmd.ID, status, body, "")
		}
	}()
}

func checkArgs(cmd *fetchCmd) error {
	switch cmd.Method {
	case riotapi.MethodPregamePlayer, riotapi.MethodCoreGamePlayer:
		if !uuidRe.MatchString(cmd.PUUID) {
			return errBadFetchArgs
		}
	case riotapi.MethodPregameMatch, riotapi.MethodCoreGameMatch:
		if !uuidRe.MatchString(cmd.MatchID) {
			return errBadFetchArgs
		}
	default:
		return errBadFetchArgs
	}
	return nil
}

func (e *executor) run(ctx context.Context, cmd fetchCmd) (int, []byte, error) {
	if err := checkArgs(&cmd); err != nil {
		return 0, nil, err
	}
	e.mu.Lock()
	c := e.client
	e.mu.Unlock()
	if c == nil {
		return 0, nil, errNoRiotSession
	}
	if !e.budget.take() {
		return 0, nil, errFetchBudget
	}
	fctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	return c.Raw(fctx, cmd.Method, cmd.PUUID, cmd.MatchID)
}
