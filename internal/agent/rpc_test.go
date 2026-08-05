package agent

import (
	"context"
	"encoding/json"
	"net/http"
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
	}
	for _, cmd := range cases {
		if err := checkArgs(&cmd); err != errBadFetchArgs {
			t.Fatalf("checkArgs(%+v) = %v, want errBadFetchArgs", cmd, err)
		}
	}
}

func TestBudgetCapsCallsPerWindow(t *testing.T) {
	now := time.Now()
	b := &budget{now: func() time.Time { return now }}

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
