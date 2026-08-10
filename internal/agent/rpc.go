package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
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

	maxBatchPUUIDs   = 12
	nameChunk        = 8
	batchConcurrency = 3
	batchSlots       = 2
	batchBudget      = 8
	batchTimeout     = 12 * time.Second
	riotHTTPBudget   = 60
)

var (
	errNoRiotSession = errors.New("no riot session")
	errBadFetchArgs  = errors.New("invalid fetch arguments")
	errFetchBudget   = fmt.Errorf("local rate limit: at most %d fetches per minute", fetchBudget)
	errBatchBudget   = fmt.Errorf("local rate limit: at most %d batches per minute", batchBudget)
	errRiotBudget    = fmt.Errorf("local rate limit: at most %d riot requests per minute", riotHTTPBudget)
	errFetchBacklog  = errors.New("too many fetches in flight")
)

var uuidRe = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

type fetchCmd struct {
	ID      uint64   `json:"id"`
	Method  string   `json:"method"`
	PUUID   string   `json:"puuid"`
	MatchID string   `json:"matchId"`
	PUUIDs  []string `json:"puuids"`
}

type budget struct {
	limit int
	now   func() time.Time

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
	if len(b.calls) >= b.limit {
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
	batchSem chan struct{}
	inFlight chan struct{}
	budget   *budget
	batch    *budget
	riot     *budget

	mu     sync.Mutex
	client *riotapi.Client
}

func newExecutor() *executor {
	return &executor{
		sem:      make(chan struct{}, fetchConcurrency),
		batchSem: make(chan struct{}, batchSlots),
		inFlight: make(chan struct{}, fetchInFlight),
		budget:   &budget{limit: fetchBudget, now: time.Now},
		batch:    &budget{limit: batchBudget, now: time.Now},
		riot:     &budget{limit: riotHTTPBudget, now: time.Now},
	}
}

func isBatchMethod(method string) bool {
	return method == riotapi.MethodRiotNames || method == riotapi.MethodRiotMMR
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
	sem := e.sem
	if isBatchMethod(cmd.Method) {
		sem = e.batchSem
	}
	go func() {
		defer func() { <-e.inFlight }()
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			return
		}
		defer func() { <-sem }()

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
	case riotapi.MethodRiotNames, riotapi.MethodRiotMMR:
		if len(cmd.PUUIDs) == 0 || len(cmd.PUUIDs) > maxBatchPUUIDs {
			return errBadFetchArgs
		}
		for _, puuid := range cmd.PUUIDs {
			if !uuidRe.MatchString(puuid) {
				return errBadFetchArgs
			}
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
	if isBatchMethod(cmd.Method) {
		if !e.batch.take() {
			return 0, nil, errBatchBudget
		}
		if cmd.Method == riotapi.MethodRiotNames {
			return e.riotNames(ctx, c, cmd.PUUIDs)
		}
		return e.riotMMR(ctx, c, cmd.PUUIDs)
	}
	if !e.budget.take() {
		return 0, nil, errFetchBudget
	}
	fctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	return c.Raw(fctx, cmd.Method, cmd.PUUID, cmd.MatchID)
}

func (e *executor) riotNames(ctx context.Context, c *riotapi.Client, puuids []string) (int, []byte, error) {
	bctx, cancel := context.WithTimeout(ctx, batchTimeout)
	defer cancel()

	groups := chunk(puuids, nameChunk)
	found := make([][]riotapi.RiotName, len(groups))
	fanOut(len(groups), func(i int) {
		if !e.riot.take() {
			found[i] = failedNames(groups[i], errRiotBudget)
			return
		}
		names, err := c.Names(bctx, groups[i])
		if err != nil {
			found[i] = failedNames(groups[i], err)
			return
		}
		found[i] = names
	})

	out := make([]riotapi.RiotName, 0, len(puuids))
	for _, names := range found {
		out = append(out, names...)
	}
	return marshalBatch(out)
}

func (e *executor) riotMMR(ctx context.Context, c *riotapi.Client, puuids []string) (int, []byte, error) {
	bctx, cancel := context.WithTimeout(ctx, batchTimeout)
	defer cancel()

	out := make([]riotapi.RiotMMR, len(puuids))
	fanOut(len(puuids), func(i int) {
		out[i] = riotapi.RiotMMR{PUUID: puuids[i]}
		if !e.riot.take() {
			out[i].Error = errRiotBudget.Error()
			return
		}
		seasons, err := c.MMR(bctx, puuids[i])
		if err != nil {
			out[i].Error = err.Error()
			return
		}
		out[i].Seasons = seasons
	})
	return marshalBatch(out)
}

func failedNames(puuids []string, err error) []riotapi.RiotName {
	out := make([]riotapi.RiotName, len(puuids))
	for i, puuid := range puuids {
		out[i] = riotapi.RiotName{PUUID: puuid, Error: err.Error()}
	}
	return out
}

func marshalBatch(v any) (int, []byte, error) {
	body, err := json.Marshal(v)
	if err != nil {
		return 0, nil, err
	}
	return http.StatusOK, body, nil
}

func chunk(puuids []string, size int) [][]string {
	out := make([][]string, 0, (len(puuids)+size-1)/size)
	for i := 0; i < len(puuids); i += size {
		out = append(out, puuids[i:min(i+size, len(puuids))])
	}
	return out
}

func fanOut(n int, work func(i int)) {
	sem := make(chan struct{}, batchConcurrency)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			work(i)
		}()
	}
	wg.Wait()
}
