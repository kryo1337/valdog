package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kryo1337/valdog/internal/fixtures"
	"github.com/kryo1337/valdog/pkg/riotapi"
)

type chanSink struct {
	results chan string
}

func (c chanSink) sendResult(id uint64, status int, body json.RawMessage, failure string) error {
	c.results <- failure
	return nil
}

func (c chanSink) next(t *testing.T) string {
	t.Helper()
	select {
	case failure := <-c.results:
		return failure
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for a result")
		return ""
	}
}

func TestCheckArgsRejectsUnsafeIdentifiers(t *testing.T) {
	const valid = "11111111-1111-1111-1111-111111111111"
	cases := []fetchCmd{
		{Method: riotapi.MethodPregamePlayer, PUUID: valid + "?x=y"},
		{Method: riotapi.MethodPregamePlayer, PUUID: valid + "/../../core-game/v1/players/" + valid},
		{Method: riotapi.MethodPregamePlayer, PUUID: ""},
		{Method: riotapi.MethodCoreGamePlayer, PUUID: "../" + valid},
		{Method: riotapi.MethodCoreGamePlayer, PUUID: valid + "%2F"},
		{Method: riotapi.MethodPregameMatch, MatchID: "match-1"},
		{Method: riotapi.MethodPregameMatch, MatchID: valid + "?queue=competitive"},
		{Method: riotapi.MethodCoreGameMatch, MatchID: ""},
		{Method: "mmr", PUUID: valid},
		{Method: "competitiveUpdates", PUUID: valid},
		{Method: "matchDetails", MatchID: valid},
		{Method: "nope", PUUID: valid},
		{Method: riotapi.MethodRiotNames},
		{Method: riotapi.MethodRiotNames, PUUIDs: repeat(valid, maxBatchPUUIDs+1)},
		{Method: riotapi.MethodRiotNames, PUUIDs: []string{valid, valid + "/../mmr/v1/players/" + valid}},
		{Method: riotapi.MethodRiotMMR, PUUIDs: []string{}},
		{Method: riotapi.MethodRiotMMR, PUUIDs: repeat(valid, maxBatchPUUIDs+1)},
		{Method: riotapi.MethodRiotMMR, PUUIDs: []string{"not-a-puuid"}},
	}
	for _, cmd := range cases {
		if err := checkArgs(&cmd); err != errBadFetchArgs {
			t.Fatalf("checkArgs(%+v) = %v, want errBadFetchArgs", cmd, err)
		}
	}
}

func TestBudgetCapsCallsPerWindow(t *testing.T) {
	now := time.Now()
	b := &budget{limit: fetchBudget, now: func() time.Time { return now }}

	for i := range fetchBudget {
		if !b.take() {
			t.Fatalf("call %d denied inside the budget", i)
		}
	}
	if b.take() {
		t.Fatal("call over the budget was allowed")
	}

	now = now.Add(fetchWindow)
	if !b.take() {
		t.Fatal("call after the window elapsed was denied")
	}
}

func TestExecutorStopsFetchingOverBudget(t *testing.T) {
	rt, err := fixtures.Transport("ingame")
	if err != nil {
		t.Fatal(err)
	}
	e := newExecutor()
	e.setClient(riotapi.New(riotapi.Config{HTTPClient: &http.Client{Transport: rt}}))
	cmd := fetchCmd{Method: riotapi.MethodCoreGamePlayer, PUUID: "11111111-1111-1111-1111-111111111111"}

	for i := range fetchBudget {
		if _, _, err := e.run(context.Background(), cmd); err != nil {
			t.Fatalf("call %d = %v, want success", i, err)
		}
	}
	if _, _, err := e.run(context.Background(), cmd); err != errFetchBudget {
		t.Fatalf("call over the budget = %v, want errFetchBudget", err)
	}
}

func TestSpentFetchBudgetLeavesTheBatchesAlone(t *testing.T) {
	rt := &riotRT{}
	e := newBatchExecutor(rt)
	for range fetchBudget {
		if !e.budget.take() {
			t.Fatal("the fetch budget is smaller than its own limit")
		}
	}

	status, _, err := e.run(context.Background(), fetchCmd{
		Method: riotapi.MethodRiotNames,
		PUUIDs: []string{puuidN(1)},
	})
	if err != nil || status != http.StatusOK {
		t.Fatalf("riotNames = %d %v, a spent fetch budget must not reach the batches", status, err)
	}
}

func TestSpentBatchBudgetLeavesTheRosterFetchAlone(t *testing.T) {
	rt, err := fixtures.Transport("ingame")
	if err != nil {
		t.Fatal(err)
	}
	e := newExecutor()
	e.setClient(riotapi.New(riotapi.Config{HTTPClient: &http.Client{Transport: rt}}))
	for range batchBudget {
		if !e.batch.take() {
			t.Fatal("the batch budget is smaller than its own limit")
		}
	}

	if _, _, err := e.run(context.Background(), fetchCmd{
		Method: riotapi.MethodRiotNames,
		PUUIDs: []string{puuidN(1)},
	}); err != errBatchBudget {
		t.Fatalf("riotNames over the batch budget = %v, want errBatchBudget", err)
	}
	if _, _, err := e.run(context.Background(), fetchCmd{
		Method: riotapi.MethodCoreGamePlayer,
		PUUID:  "11111111-1111-1111-1111-111111111111",
	}); err != nil {
		t.Fatalf("coreGamePlayer = %v, a spent batch budget must not starve the roster", err)
	}
}

func TestExecutorRejectsFetchBacklog(t *testing.T) {
	e := newExecutor()
	sink := chanSink{results: make(chan string, fetchInFlight)}
	cmd := fetchCmd{ID: 1, Method: riotapi.MethodCoreGamePlayer, PUUID: "11111111-1111-1111-1111-111111111111"}

	for range fetchInFlight {
		e.inFlight <- struct{}{}
	}
	e.handle(context.Background(), sink, cmd)
	if failure := sink.next(t); failure != errFetchBacklog.Error() {
		t.Fatalf("full backlog = %q, want %q", failure, errFetchBacklog.Error())
	}

	<-e.inFlight
	e.handle(context.Background(), sink, cmd)
	if failure := sink.next(t); failure != errNoRiotSession.Error() {
		t.Fatalf("accepted fetch = %q, want %q", failure, errNoRiotSession.Error())
	}
}

func repeat(puuid string, n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = puuid
	}
	return out
}

func puuidN(i int) string {
	return fmt.Sprintf("%08d-1111-1111-1111-111111111111", i)
}

func jsonResponse(req *http.Request, status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    req,
	}
}

const mmrBody = `{"QueueSkills":{"competitive":{"SeasonalInfoBySeasonID":{
	"act-b":{"CompetitiveTier":21,"RankedRating":210,"NumberOfWins":11,"NumberOfGames":20,"LeaderboardRank":137},
	"act-a":{"CompetitiveTier":18,"RankedRating":42,"NumberOfWins":24,"NumberOfGames":51}
}}}}`

type riotRT struct {
	broken     string
	brokenName string

	mu    sync.Mutex
	calls int
	sent  [][]string
}

func (r *riotRT) RoundTrip(req *http.Request) (*http.Response, error) {
	r.mu.Lock()
	r.calls++
	r.mu.Unlock()

	if req.Method == http.MethodPut {
		var puuids []string
		body, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(body, &puuids); err != nil {
			return nil, err
		}
		r.mu.Lock()
		r.sent = append(r.sent, puuids)
		r.mu.Unlock()
		if r.brokenName != "" && slices.Contains(puuids, r.brokenName) {
			return jsonResponse(req, http.StatusInternalServerError, `{}`), nil
		}
		entries := make([]map[string]string, 0, len(puuids))
		for _, puuid := range puuids {
			entries = append(entries, map[string]string{"Subject": puuid, "GameName": "name-" + puuid[:8], "TagLine": "EUW"})
		}
		blob, err := json.Marshal(entries)
		if err != nil {
			return nil, err
		}
		return jsonResponse(req, http.StatusOK, string(blob)), nil
	}
	if r.broken != "" && strings.HasSuffix(req.URL.Path, r.broken) {
		return jsonResponse(req, http.StatusInternalServerError, `{}`), nil
	}
	return jsonResponse(req, http.StatusOK, mmrBody), nil
}

func newBatchExecutor(rt http.RoundTripper) *executor {
	e := newExecutor()
	e.setClient(riotapi.New(riotapi.Config{Region: "eu", Shard: "eu", HTTPClient: &http.Client{Transport: rt}}))
	return e
}

func TestBatchNamesChunksAndResolves(t *testing.T) {
	rt := &riotRT{}
	e := newBatchExecutor(rt)
	puuids := make([]string, 10)
	for i := range puuids {
		puuids[i] = puuidN(i)
	}

	status, body, err := e.run(context.Background(), fetchCmd{Method: riotapi.MethodRiotNames, PUUIDs: puuids})
	if err != nil || status != http.StatusOK {
		t.Fatalf("riotNames = %d %v, want 200 and no error", status, err)
	}
	var out []riotapi.RiotName
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(out) != len(puuids) {
		t.Fatalf("names = %d, want %d", len(out), len(puuids))
	}
	if len(rt.sent) != 2 {
		t.Fatalf("name-service calls = %d, want %d puuids in groups of %d", len(rt.sent), len(puuids), nameChunk)
	}
	for _, group := range rt.sent {
		if len(group) == 0 || len(group) > nameChunk {
			t.Fatalf("name-service group of %d, want between 1 and %d", len(group), nameChunk)
		}
	}
	for _, name := range out {
		if name.Name != "name-"+name.PUUID[:8] || name.Tag != "EUW" {
			t.Fatalf("name %+v was not resolved from the name service", name)
		}
	}
	if strings.Contains(string(body), `"error"`) {
		t.Fatalf("a fully resolved batch must not carry error fields: %s", body)
	}
}

func TestBatchNamesReportsADroppedChunk(t *testing.T) {
	broken := puuidN(9)
	rt := &riotRT{brokenName: broken}
	e := newBatchExecutor(rt)
	puuids := make([]string, 10)
	for i := range puuids {
		puuids[i] = puuidN(i)
	}

	status, body, err := e.run(context.Background(), fetchCmd{Method: riotapi.MethodRiotNames, PUUIDs: puuids})
	if err != nil || status != http.StatusOK {
		t.Fatalf("riotNames = %d %v, a batch never fails as a whole", status, err)
	}
	var out []riotapi.RiotName
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(out) != len(puuids) {
		t.Fatalf("entries = %d, want one per puuid even when a chunk fails", len(out))
	}
	byPUUID := make(map[string]riotapi.RiotName, len(out))
	for _, name := range out {
		byPUUID[name.PUUID] = name
	}
	if got := byPUUID[puuidN(0)]; got.Error != "" || got.Name == "" {
		t.Fatalf("the healthy chunk must still resolve: %+v", got)
	}
	for _, puuid := range []string{puuidN(8), broken} {
		if got := byPUUID[puuid]; got.Error == "" || got.Name != "" {
			t.Fatalf("the dropped chunk must report per-entry errors: %+v", got)
		}
	}
}

func TestBatchNamesReportsTheSpentBudget(t *testing.T) {
	rt := &riotRT{}
	e := newBatchExecutor(rt)
	for range riotHTTPBudget {
		if !e.riot.take() {
			t.Fatal("the riot http budget is smaller than its own limit")
		}
	}

	status, body, err := e.run(context.Background(), fetchCmd{
		Method: riotapi.MethodRiotNames,
		PUUIDs: []string{puuidN(1), puuidN(2)},
	})
	if err != nil || status != http.StatusOK {
		t.Fatalf("riotNames = %d %v, want 200 and no error", status, err)
	}
	if rt.calls != 0 {
		t.Fatalf("http calls = %d, an exhausted budget must not reach riot", rt.calls)
	}
	var out []riotapi.RiotName
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(out) != 2 {
		t.Fatalf("entries = %d, want 2", len(out))
	}
	for _, entry := range out {
		if entry.Error != errRiotBudget.Error() {
			t.Fatalf("entry %+v, want the budget error", entry)
		}
	}
}

func TestBatchMMRReportsPerEntryFailures(t *testing.T) {
	broken := puuidN(2)
	rt := &riotRT{broken: broken}
	e := newBatchExecutor(rt)

	status, body, err := e.run(context.Background(), fetchCmd{
		Method: riotapi.MethodRiotMMR,
		PUUIDs: []string{puuidN(1), broken},
	})
	if err != nil || status != http.StatusOK {
		t.Fatalf("riotMMR = %d %v, a batch never fails as a whole", status, err)
	}
	var out []riotapi.RiotMMR
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(out) != 2 {
		t.Fatalf("entries = %d, want 2", len(out))
	}
	if out[0].Error != "" || len(out[0].Seasons) != 2 {
		t.Fatalf("healthy entry = %+v", out[0])
	}
	if out[0].Seasons[0].ActID != "act-a" || out[0].Seasons[1].ActID != "act-b" {
		t.Fatalf("seasons must be sorted by act id: %+v", out[0].Seasons)
	}
	if out[0].Seasons[0].Tier != 18 || out[0].Seasons[0].RR != 42 || out[0].Seasons[0].Wins != 24 || out[0].Seasons[0].Games != 51 {
		t.Fatalf("season projection = %+v", out[0].Seasons[0])
	}
	if out[1].PUUID != broken || out[1].Error == "" || len(out[1].Seasons) != 0 {
		t.Fatalf("failed entry = %+v, want a per-entry error", out[1])
	}
}

func TestBatchStopsAtTheRiotHTTPBudget(t *testing.T) {
	rt := &riotRT{}
	e := newBatchExecutor(rt)
	for range riotHTTPBudget {
		if !e.riot.take() {
			t.Fatal("the riot http budget is smaller than its own limit")
		}
	}

	status, body, err := e.run(context.Background(), fetchCmd{
		Method: riotapi.MethodRiotMMR,
		PUUIDs: []string{puuidN(1), puuidN(2)},
	})
	if err != nil || status != http.StatusOK {
		t.Fatalf("riotMMR = %d %v, want 200 and no error", status, err)
	}
	if rt.calls != 0 {
		t.Fatalf("http calls = %d, an exhausted budget must not reach riot", rt.calls)
	}
	var out []riotapi.RiotMMR
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	for _, entry := range out {
		if entry.Error != errRiotBudget.Error() {
			t.Fatalf("entry %+v, want the budget error", entry)
		}
	}
}

func TestLoopRejectsUnsafeFetch(t *testing.T) {
	h := wsServer(t, testToken)
	runLoop(t, LoopOptions{
		Server:  h.url,
		Token:   testToken,
		Session: Options{Mock: "menus"},
	})

	h.nextType(t, "presence")
	h.out <- map[string]any{
		"type":   "fetch",
		"id":     9,
		"method": riotapi.MethodPregamePlayer,
		"puuid":  "11111111-1111-1111-1111-111111111111/../../core-game/v1/players/x",
	}

	f := h.nextType(t, "result")
	if f.ID != 9 || f.Error != errBadFetchArgs.Error() {
		t.Fatalf("result = %+v, want id 9 rejected as unsafe", f)
	}
}
