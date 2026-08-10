package agent

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/kryo1337/valdog/internal/fixtures"
	"github.com/kryo1337/valdog/internal/lockfile"
	"github.com/kryo1337/valdog/pkg/localapi"
)

type countingRT struct {
	next http.RoundTripper
	mu   sync.Mutex
	n    map[string]int
}

func (c *countingRT) RoundTrip(req *http.Request) (*http.Response, error) {
	c.mu.Lock()
	if c.n == nil {
		c.n = map[string]int{}
	}
	switch {
	case strings.Contains(req.URL.Path, "/chat/v4/presences"):
		c.n["presences"]++
	case strings.Contains(req.URL.Path, "/pregame/"), strings.Contains(req.URL.Path, "/core-game/"):
		c.n["match"]++
	}
	c.mu.Unlock()
	return c.next.RoundTrip(req)
}

func (c *countingRT) count(key string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.n[key]
}

func watchedLoop(t *testing.T, mode string) (*loop, *countingRT) {
	t.Helper()
	rt, err := fixtures.Transport(mode)
	if err != nil {
		t.Fatalf("fixtures: %v", err)
	}
	counter := &countingRT{next: rt}
	return loopWith(t, mode, counter), counter
}

func loopWith(t *testing.T, mode string, rt http.RoundTripper) *loop {
	t.Helper()
	t.Setenv("LOCALAPPDATA", t.TempDir())
	sess, err := New(context.Background(), Options{
		Mock: mode,
		Wrap: func(http.RoundTripper) http.RoundTripper { return rt },
	})
	if err != nil {
		t.Fatalf("session: %v", err)
	}
	sess.Lockfile = lockfile.Lockfile{Port: 1, Password: "x"}
	l := &loop{
		o:       LoopOptions{Interval: DefaultInterval, Server: "http://127.0.0.1:1", Token: testToken},
		sess:    sess,
		exec:    newExecutor(),
		events:  make(chan struct{}, 1),
		alive:   make(chan struct{}, 1),
		configs: make(chan serverConfig, 1),
		dead:    make(chan error, 1),
	}
	l.o.Log = discard{}
	l.nextDial = time.Now().Add(time.Hour)
	l.nextWatch = time.Now().Add(time.Hour)
	return l
}

func writeLockfile(t *testing.T, port int, password string) {
	t.Helper()
	path, err := lockfile.DefaultPath()
	if err != nil {
		t.Fatalf("lockfile path: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("lockfile dir: %v", err)
	}
	body := "Riot Client:4242:" + strconv.Itoa(port) + ":" + password + ":https"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write lockfile: %v", err)
	}
}

type riotWS struct {
	port int
	push chan string
}

func riotWSServer(t *testing.T) *riotWS {
	t.Helper()
	return newRiotWS(t, true)
}

func riotWSDeadServer(t *testing.T) *riotWS {
	t.Helper()
	return newRiotWS(t, false)
}

func newRiotWS(t *testing.T, hold bool) *riotWS {
	t.Helper()
	r := &riotWS{push: make(chan string, 4)}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		c, err := websocket.Accept(w, req, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		if _, _, err := c.Read(req.Context()); err != nil {
			return
		}
		if !hold {
			return
		}
		for {
			select {
			case <-req.Context().Done():
				return
			case msg := <-r.push:
				if err := c.Write(req.Context(), websocket.MessageText, []byte(msg)); err != nil {
					return
				}
			}
		}
	}))
	t.Cleanup(srv.Close)
	_, port, err := net.SplitHostPort(srv.Listener.Addr().String())
	if err != nil {
		t.Fatalf("riot ws address: %v", err)
	}
	p, err := strconv.Atoi(port)
	if err != nil {
		t.Fatalf("riot ws port: %v", err)
	}
	r.port = p
	return r
}

func (r *riotWS) presenceEvent(puuid string) string {
	return `[8,"OnJsonApiEvent_chat_v4_presences",{"data":{"puuid":"` + puuid + `"},"uri":"/chat/v4/presences"}]`
}

type discard struct{}

func (discard) Write(p []byte) (int, error) { return len(p), nil }

func TestTickNeverCallsTheRiotAPI(t *testing.T) {
	l, counter := watchedLoop(t, "ingame")
	ctx := context.Background()

	l.probe = true
	for i := 0; i < 3; i++ {
		l.tick(ctx)
	}
	if got := counter.count("match"); got != 0 {
		t.Fatalf("the loop hit the riot api %d times, want 0", got)
	}
	if got := counter.count("presences"); got != 1 {
		t.Fatalf("presence reads = %d, want one for the single probe", got)
	}
}

func TestTickServesTheCacheWhileTheServerIsDown(t *testing.T) {
	l, counter := watchedLoop(t, "ingame")
	ctx := context.Background()

	l.probe = true
	l.tick(ctx)
	reads := counter.count("presences")

	for i := 0; i < 3; i++ {
		if !l.resend {
			t.Fatalf("wakeup %d should still owe the server a send", i)
		}
		l.tick(ctx)
	}
	if got := counter.count("presences"); got != reads {
		t.Fatalf("presence reads = %d, want %d - a server outage must not poll riot", got, reads)
	}
}

func TestTickWithoutProbeNeverReadsPresences(t *testing.T) {
	l, counter := watchedLoop(t, "ingame")
	ctx := context.Background()

	l.probe = false
	l.lastSent = time.Now()
	for i := 0; i < 3; i++ {
		l.tick(ctx)
	}
	if got := counter.count("presences"); got != 0 {
		t.Fatalf("presence reads = %d, want none without a probe", got)
	}
}

func TestTickHeartbeatResendsTheCachedPresence(t *testing.T) {
	l, counter := watchedLoop(t, "menus")

	l.probe = false
	l.lastPresences = []localapi.Presence{{PUUID: l.sess.SelfPUUID, Product: "valorant"}, {PUUID: otherPUUID}}
	l.lastSent = time.Now().Add(-heartbeatEvery - time.Second)
	l.tick(context.Background())

	if got := counter.count("presences"); got != 0 {
		t.Fatalf("the heartbeat read the presences %d times, want none", got)
	}
	if !l.resend {
		t.Fatal("a heartbeat that could not be sent should retry")
	}
}

func TestProbeCachesTheFullPresenceArray(t *testing.T) {
	rt, err := fixtures.NewSwitchable("menus")
	if err != nil {
		t.Fatalf("switchable: %v", err)
	}
	sess, err := New(context.Background(), Options{
		Mock: "menus",
		Wrap: func(http.RoundTripper) http.RoundTripper { return rt },
	})
	if err != nil {
		t.Fatalf("session: %v", err)
	}
	l := &loop{
		o:       LoopOptions{Interval: DefaultInterval, Server: "http://127.0.0.1:1", Token: testToken},
		sess:    sess,
		exec:    newExecutor(),
		events:  make(chan struct{}, 1),
		configs: make(chan serverConfig, 1),
	}
	l.o.Log = discard{}
	l.nextDial = time.Now().Add(time.Hour)

	l.probe = true
	l.tick(context.Background())
	if l.localState.SessionLoopState != localapi.StateMenus {
		t.Fatalf("state = %q, want %q", l.localState.SessionLoopState, localapi.StateMenus)
	}
	want, err := sess.Presences(context.Background())
	if err != nil {
		t.Fatalf("presences: %v", err)
	}
	if len(l.lastPresences) != len(want) || len(want) < 2 {
		t.Fatalf("cached %d presences, want the whole array of %d", len(l.lastPresences), len(want))
	}
	for i, p := range want {
		if l.lastPresences[i] != p {
			t.Fatalf("cached presence %d = %+v, want %+v forwarded unchanged", i, l.lastPresences[i], p)
		}
	}

	if err := rt.SetMode("ingame"); err != nil {
		t.Fatalf("set mode: %v", err)
	}
	l.probe = true
	l.tick(context.Background())
	if l.localState.SessionLoopState != localapi.StateIngame {
		t.Fatalf("state = %q, want %q", l.localState.SessionLoopState, localapi.StateIngame)
	}
}

func TestTickWithoutServerConnectionWaitsForTheNextDial(t *testing.T) {
	l, _ := watchedLoop(t, "ingame")

	l.probe = true
	wait := l.tick(context.Background())
	if wait < time.Minute {
		t.Fatalf("tick = %v, want a wait until the scheduled redial", wait)
	}
	if !l.resend {
		t.Fatal("a failed send should force the next tick to retry")
	}
}

func TestTickClampsTheWaitToTheNextDial(t *testing.T) {
	l, _ := watchedLoop(t, "menus")
	l.nextDial = time.Now().Add(5 * time.Second)
	l.lastSent = time.Now()

	if got := l.tick(context.Background()); got > 5*time.Second {
		t.Fatalf("tick = %v, want a wakeup no later than the redial in 5s", got)
	}
}

func TestWatcherDeathKeepsSession(t *testing.T) {
	l, _ := watchedLoop(t, "menus")
	sess := l.sess

	l.watcherDied(context.Canceled)
	if l.sess != sess {
		t.Fatal("a watcher failure must not drop the riot session")
	}
	if l.dead != nil {
		t.Fatal("the dead channel should be cleared")
	}
	if l.watchFails != 1 {
		t.Fatalf("watchFails = %d, want 1", l.watchFails)
	}
	if !l.nextWatch.After(time.Now()) {
		t.Fatal("a redial should be scheduled")
	}
}

func TestWatcherNoticeAfterRepeatedFailures(t *testing.T) {
	l, _ := watchedLoop(t, "menus")
	var notes []string
	l.o.Session.Notify = func(s string) { notes = append(notes, s) }

	for i := 0; i < watchFailsBeforeNotice; i++ {
		l.dead = make(chan error, 1)
		l.watcherDied(context.Canceled)
		if !l.nextWatch.After(time.Now()) {
			t.Fatalf("failure %d should schedule a redial", i)
		}
	}

	if l.status != StatusEventsDown {
		t.Fatalf("status = %q, want %q", l.status, StatusEventsDown)
	}
	if len(notes) != 1 || notes[0] != eventsDownNotice {
		t.Fatalf("notifications = %v, want one %q", notes, eventsDownNotice)
	}
	if l.sess != nil {
		t.Fatal("a watcher that keeps dying should drop the session so the lockfile is read again")
	}

	l.lastState = ""
	l.watchRecovered()
	if l.eventsDown {
		t.Fatal("recovery should clear the events-down state")
	}
	if len(notes) != 2 {
		t.Fatalf("recovery should notify the user: %v", notes)
	}
}

func TestWatcherNoticeFiresOncePerOutage(t *testing.T) {
	l, _ := watchedLoop(t, "menus")
	var notes []string
	l.o.Session.Notify = func(s string) { notes = append(notes, s) }

	die := func(times int) {
		t.Helper()
		for i := 0; i < times; i++ {
			l.dead = make(chan error, 1)
			l.watcherDied(context.Canceled)
		}
	}

	die(4 * watchFailsBeforeNotice)
	if len(notes) != 1 {
		t.Fatalf("notifications = %v, want one for the whole outage", notes)
	}

	l.watchRecovered()
	die(watchFailsBeforeNotice)
	if len(notes) != 3 || notes[2] != eventsDownNotice {
		t.Fatalf("notifications = %v, want the notice to re-arm after a recovery", notes)
	}
}

func TestWatchBackoffGrowsAcrossSessionDrops(t *testing.T) {
	l, _ := watchedLoop(t, "menus")

	for i := 1; i <= 5; i++ {
		l.dead = make(chan error, 1)
		l.watcherDied(context.Canceled)
		if l.watchFails != i {
			t.Fatalf("watchFails = %d after %d failures, want %d", l.watchFails, i, i)
		}
		want := watchBackoff(i)
		if got := time.Until(l.nextWatch); got > want || got < want-time.Second {
			t.Fatalf("backoff %d = %v, want about %v", i, got, want)
		}
		if i >= watchFailsBeforeNotice && l.sess != nil {
			t.Fatalf("failure %d should have dropped the session", i)
		}
	}
	if got := time.Until(l.nextWatch); got < maxBackoff-time.Second {
		t.Fatalf("backoff = %v, want it to reach the %v cap", got, maxBackoff)
	}

	l.watchRecovered()
	if l.watchFails != 0 || !l.nextWatch.IsZero() {
		t.Fatalf("recovery should reset the backoff: fails = %d, nextWatch = %v", l.watchFails, l.nextWatch)
	}
}

func TestRiotClientRestartDropsTheSessionAtOnce(t *testing.T) {
	l, _ := watchedLoop(t, "menus")
	var notes []string
	l.o.Session.Notify = func(s string) { notes = append(notes, s) }
	writeLockfile(t, l.sess.Lockfile.Port+1, "y")

	l.dead = make(chan error, 1)
	l.watcherDied(context.Canceled)
	l.tick(context.Background())

	if l.sess != nil {
		t.Fatal("a moved lockfile should drop the session on the next tick")
	}
	if l.watchFails != 0 {
		t.Fatalf("watchFails = %d, want the restart to reset the escalation", l.watchFails)
	}
	if !l.nextWatch.IsZero() {
		t.Fatalf("nextWatch = %v, want the backoff cleared", l.nextWatch)
	}
	if len(notes) != 0 {
		t.Fatalf("notifications = %v, want none for a routine restart", notes)
	}
}

func TestWatcherFailureWithoutALockfileKeepsTheSession(t *testing.T) {
	l, _ := watchedLoop(t, "menus")
	sess := l.sess

	l.dead = make(chan error, 1)
	l.watcherDied(context.Canceled)
	l.tick(context.Background())

	if l.sess != sess {
		t.Fatal("an unreadable lockfile must not drop the session")
	}
	if l.watchFails != 1 {
		t.Fatalf("watchFails = %d, want the escalation left alone", l.watchFails)
	}
}

func TestRiotClientRestartKeepsTheOutageReported(t *testing.T) {
	l, _ := watchedLoop(t, "menus")
	var notes []string
	l.o.Session.Notify = func(s string) { notes = append(notes, s) }
	sess := l.sess

	for i := 0; i < watchFailsBeforeNotice; i++ {
		l.dead = make(chan error, 1)
		l.watcherDied(context.Canceled)
	}
	if !l.eventsDown || len(notes) != 1 {
		t.Fatalf("the outage should notify once: eventsDown = %v, notifications = %v", l.eventsDown, notes)
	}

	l.sess = sess
	writeLockfile(t, sess.Lockfile.Port+1, "y")
	l.tick(context.Background())

	if !l.eventsDown {
		t.Fatal("a restart must not swallow a reported outage")
	}
	if l.watchFails != 0 {
		t.Fatalf("watchFails = %d, want the restart to reset the escalation", l.watchFails)
	}

	l.watchRecovered()
	if len(notes) != 2 || notes[1] != "Riot Client events restored." {
		t.Fatalf("notifications = %v, want the restore notice", notes)
	}
}

func TestResubscribeRecoversAfterAnOutage(t *testing.T) {
	rs := riotWSServer(t)
	l, _ := watchedLoop(t, "menus")
	var notes []string
	l.o.Session.Notify = func(s string) { notes = append(notes, s) }
	sess := l.sess

	for i := 0; i < watchFailsBeforeNotice; i++ {
		l.dead = make(chan error, 1)
		l.watcherDied(context.Canceled)
	}
	if !l.eventsDown || l.sess != nil {
		t.Fatalf("the outage should notify once and drop the session: eventsDown = %v", l.eventsDown)
	}

	sess.Lockfile = lockfile.Lockfile{Port: rs.port, Password: "x"}
	l.sess = sess
	l.nextWatch = time.Time{}
	fails := l.watchFails
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	l.ensureWatch(ctx)
	defer l.stopWatcher()

	select {
	case <-l.events:
	case <-time.After(10 * time.Second):
		t.Fatal("a successful resubscribe should signal the loop")
	}
	if l.watchFails != fails || len(notes) != 1 {
		t.Fatalf("subscribing alone must not recover: fails = %d, notifications = %v", l.watchFails, notes)
	}

	rs.push <- rs.presenceEvent(sess.SelfPUUID)
	select {
	case <-l.alive:
		l.watchRecovered()
	case <-time.After(10 * time.Second):
		t.Fatal("a live subscription should report itself alive")
	}

	if l.eventsDown {
		t.Fatal("a live subscription should clear the events-down state")
	}
	if l.watchFails != 0 || !l.nextWatch.IsZero() {
		t.Fatalf("recovery should reset the backoff: fails = %d, nextWatch = %v", l.watchFails, l.nextWatch)
	}
	if len(notes) != 2 || notes[1] != "Riot Client events restored." {
		t.Fatalf("notifications = %v, want the restore notice", notes)
	}
}

func TestFlappingSubscriptionKeepsEscalating(t *testing.T) {
	rs := riotWSDeadServer(t)
	l, _ := watchedLoop(t, "menus")
	var notes []string
	l.o.Session.Notify = func(s string) { notes = append(notes, s) }
	l.sess.Lockfile = lockfile.Lockfile{Port: rs.port, Password: "x"}
	l.dead = nil
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	for i := 1; i <= watchFailsBeforeNotice; i++ {
		l.nextWatch = time.Time{}
		l.ensureWatch(ctx)
		select {
		case err := <-l.dead:
			l.watcherDied(err)
		case <-time.After(10 * time.Second):
			t.Fatalf("watcher %d should have died", i)
		}
		if l.watchFails != i {
			t.Fatalf("watchFails = %d after %d dead subscriptions, want %d", l.watchFails, i, i)
		}
	}

	select {
	case <-l.alive:
		t.Fatal("a subscription that dies on the first read must not report alive")
	default:
	}
	if len(notes) != 1 || notes[0] != eventsDownNotice {
		t.Fatalf("notifications = %v, want a single events-down notice", notes)
	}
}

func TestStatusStaysEventsDownUntilRecovery(t *testing.T) {
	h := wsServer(t, testToken)
	l, _ := watchedLoop(t, "ingame")
	sess := l.sess
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	conn, err := dialServer(ctx, h.url, testToken, connHandlers{})
	if err != nil {
		t.Fatalf("dial server: %v", err)
	}
	defer conn.close()
	l.conn = conn

	for i := 0; i < watchFailsBeforeNotice; i++ {
		l.dead = make(chan error, 1)
		l.watcherDied(context.Canceled)
	}
	if l.status != StatusEventsDown {
		t.Fatalf("status = %q, want %q", l.status, StatusEventsDown)
	}

	l.sess = sess
	l.dead = make(chan error, 1)
	l.nextWatch = time.Now().Add(time.Hour)
	l.probe = true
	l.tick(ctx)

	f := h.next(t, func(f agentFrame) bool { return f.Type == "presence" }, "presence frame")
	if f.State != "INGAME" {
		t.Fatalf("presence state = %q, want INGAME - the wire data must keep flowing", f.State)
	}
	if l.status != StatusEventsDown {
		t.Fatalf("status = %q, want it pinned to %q while no watcher runs", l.status, StatusEventsDown)
	}

	l.watchRecovered()
	if l.status != StatusInMatch {
		t.Fatalf("status = %q, want %q once events are back", l.status, StatusInMatch)
	}
}

type noSelfRT struct{ next http.RoundTripper }

func (n noSelfRT) RoundTrip(req *http.Request) (*http.Response, error) {
	if !strings.Contains(req.URL.Path, "/chat/v4/presences") {
		return n.next.RoundTrip(req)
	}
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(`{"presences":[]}`)),
		Request:    req,
	}, nil
}

func TestValorantClosedStopsReadingRiot(t *testing.T) {
	base, err := fixtures.Transport("menus")
	if err != nil {
		t.Fatalf("fixtures: %v", err)
	}
	counter := &countingRT{next: noSelfRT{next: base}}
	l := loopWith(t, "menus", counter)
	ctx := context.Background()

	l.probe = true
	l.tick(ctx)
	if l.status != StatusWaitingValorant {
		t.Fatalf("status = %q, want %q", l.status, StatusWaitingValorant)
	}
	if l.probe {
		t.Fatal("an absent self presence should clear the probe")
	}
	if l.sess == nil || l.dead == nil {
		t.Fatal("a closed game must not drop the session or the watcher")
	}

	reads := counter.count("presences")
	for i := 0; i < 5; i++ {
		l.tick(ctx)
	}
	if got := counter.count("presences"); got != reads {
		t.Fatalf("presence reads = %d, want %d - timer wakeups must not poll riot", got, reads)
	}
	if l.riotFails != 0 {
		t.Fatalf("riotFails = %d, want the session left alone", l.riotFails)
	}
}

func TestValorantClosedForgetsTheLastState(t *testing.T) {
	base, err := fixtures.Transport("ingame")
	if err != nil {
		t.Fatalf("fixtures: %v", err)
	}
	l := loopWith(t, "ingame", &countingRT{next: noSelfRT{next: base}})
	l.lastState = string(localapi.StateIngame)
	l.status = StatusInMatch
	l.eventsDown = true

	l.probe = true
	l.tick(context.Background())
	if l.lastState != "" {
		t.Fatalf("lastState = %q, want it forgotten once the game is gone", l.lastState)
	}

	l.watchRecovered()
	if l.status != StatusWaitingValorant {
		t.Fatalf("status = %q, want %q - recovery must not replay a stale match", l.status, StatusWaitingValorant)
	}
}

func TestSelfPresenceEventDrivesOneFetchAndOneSend(t *testing.T) {
	rt, err := fixtures.NewSwitchable("menus")
	if err != nil {
		t.Fatalf("switchable: %v", err)
	}
	counter := &countingRT{next: rt}
	rs := riotWSServer(t)
	h := wsServer(t, testToken)

	l := loopWith(t, "menus", counter)
	l.sess.Lockfile = lockfile.Lockfile{Port: rs.port, Password: "x"}
	l.dead = nil
	l.nextWatch = time.Time{}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	conn, err := dialServer(ctx, h.url, testToken, connHandlers{})
	if err != nil {
		t.Fatalf("dial server: %v", err)
	}
	defer conn.close()
	l.conn = conn

	l.ensureWatch(ctx)
	defer l.stopWatcher()

	wantPush := func(state string, reads int) {
		t.Helper()
		select {
		case <-l.events:
		case <-time.After(10 * time.Second):
			t.Fatalf("no riot event before %s", state)
		}
		l.watchRecovered()
		l.probe = true
		l.tick(ctx)
		if got := counter.count("presences"); got != reads {
			t.Fatalf("presence reads = %d, want %d at %s", got, reads, state)
		}
		f := h.next(t, func(f agentFrame) bool { return f.Type == "presence" }, "presence "+state)
		if f.State != state {
			t.Fatalf("presence state = %q, want %q", f.State, state)
		}
		if len(f.Presences) < 2 {
			t.Fatalf("presences = %+v, want the whole array", f.Presences)
		}
	}

	wantPush("MENUS", 1)

	if err := rt.SetMode("ingame"); err != nil {
		t.Fatalf("set mode: %v", err)
	}
	for i := 0; i < 3; i++ {
		l.tick(ctx)
	}
	if got := counter.count("presences"); got != 1 {
		t.Fatalf("presence reads = %d, want 1 - timer wakeups must not poll riot", got)
	}

	rs.push <- rs.presenceEvent(l.sess.SelfPUUID)
	wantPush("INGAME", 2)
}

func TestIdleRespectsTheHeartbeat(t *testing.T) {
	l, _ := watchedLoop(t, "menus")
	l.lastSent = time.Now().Add(-heartbeatEvery + 5*time.Second)
	if got := l.idle(); got > 5*time.Second {
		t.Fatalf("idle = %v, want at most the heartbeat remainder", got)
	}
	l.lastSent = time.Now()
	if got := l.idle(); got < watchedIdle-time.Second {
		t.Fatalf("idle = %v, want about %v", got, watchedIdle)
	}
}

func TestBackoffFor(t *testing.T) {
	floor := time.Second
	if got := backoffFor(0, floor); got != time.Second {
		t.Fatalf("backoffFor(0) = %v", got)
	}
	if got := backoffFor(1, floor); got != time.Second {
		t.Fatalf("backoffFor(1) = %v", got)
	}
	if got := backoffFor(3, floor); got != 4*time.Second {
		t.Fatalf("backoffFor(3) = %v", got)
	}
	if got := backoffFor(30, floor); got != maxBackoff {
		t.Fatalf("backoffFor(30) = %v, want %v", got, maxBackoff)
	}
	if got := backoffFor(1, 10*time.Second); got != 10*time.Second {
		t.Fatalf("floor ignored: %v", got)
	}
}

func TestWatchBackoffGrows(t *testing.T) {
	want := []time.Duration{watchRetryBase, 2 * watchRetryBase, 4 * watchRetryBase, 8 * watchRetryBase}
	for i, w := range want {
		if got := watchBackoff(i + 1); got != w {
			t.Errorf("watchBackoff(%d) = %v, want %v", i+1, got, w)
		}
	}
	if got := watchBackoff(30); got != maxBackoff {
		t.Errorf("watchBackoff(30) = %v, want the cap %v", got, maxBackoff)
	}
}
