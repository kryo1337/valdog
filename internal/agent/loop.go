package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/kryo1337/valdog/internal/lockfile"
	"github.com/kryo1337/valdog/pkg/localapi"
)

const (
	DefaultInterval = 5 * time.Second
	reconnectWait   = 10 * time.Second
	heartbeatEvery  = 60 * time.Second
	maxBackoff      = 60 * time.Second
	watchedIdle     = 60 * time.Second
	eventCoalesce   = 2 * time.Second
	watchRetryBase  = 5 * time.Second

	riotFailsBeforeReconnect = 3
	watchFailsBeforeNotice   = 3
)

const (
	StatusIdle            = "idle"
	StatusInMatch         = "in match"
	StatusWaitingValorant = "waiting for VALORANT"
	StatusEventsDown      = "riot events unavailable"
	StatusNotLoggedIn     = "not logged in"
	StatusAuthFailed      = "auth failed"
)

const eventsDownNotice = "Cannot subscribe to Riot Client events - tracking is paused until it reconnects."

const (
	wireWaitingValorant = "waiting_valorant"
	wireMenus           = "menus"
	wirePregame         = "pregame"
	wireIngame          = "ingame"
)

type LoopOptions struct {
	Server      string
	Token       string
	Interval    time.Duration
	Session     Options
	Log         io.Writer
	ReloadToken func() (string, error)
	OnStatus    func(status string)
	OnUpdate    func(latest string)
}

type serverConfig struct {
	clientVersion string
	appVersion    string
}

type loop struct {
	o         LoopOptions
	sess      *Session
	exec      *executor
	lastSent  time.Time
	lastState string
	riotFails int
	authFail  bool
	lastMsg   string
	lastRiot  string
	status    string
	wire      string

	events        chan struct{}
	alive         chan struct{}
	configs       chan serverConfig
	clientVersion string
	appVersion    string
	dead          chan error
	stopWatch     context.CancelFunc
	probe         bool
	resend        bool
	lastCheck     time.Time
	localState    localapi.PrivatePresence
	lastPresences []localapi.Presence
	watchFails    int
	eventsDown    bool
	nextWatch     time.Time

	conn      *serverConn
	dialFails int
	nextDial  time.Time
}

func Loop(ctx context.Context, o LoopOptions) error {
	if o.Server == "" || o.Token == "" {
		return errors.New("service: not logged in - log in from the tray menu")
	}
	if o.Interval <= 0 {
		o.Interval = DefaultInterval
	}
	if o.Log == nil {
		o.Log = io.Discard
	}
	l := &loop{
		o:       o,
		exec:    newExecutor(),
		events:  make(chan struct{}, 1),
		alive:   make(chan struct{}, 1),
		configs: make(chan serverConfig, 1),
	}
	defer l.shutdown()
	for {
		wait := l.tick(ctx)
		select {
		case <-ctx.Done():
			return nil
		case <-l.events:
			l.probe = true
			if !sleep(ctx, eventCoalesce-time.Since(l.lastCheck)) {
				return nil
			}
		case <-l.alive:
			l.watchRecovered()
		case err := <-l.dead:
			l.watcherDied(err)
		case c := <-l.configs:
			l.setConfig(c)
		case <-l.connDone():
			l.dropConn()
		case <-time.After(wait):
		}
	}
}

func sleep(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

func (l *loop) tick(ctx context.Context) time.Duration {
	return l.clampDial(l.step(ctx))
}

func (l *loop) step(ctx context.Context) time.Duration {
	l.dial(ctx)

	if l.lockfileMoved() {
		l.restartSession()
	}

	if l.sess == nil {
		s, err := New(ctx, l.o.Session)
		if err != nil {
			l.logOnce("waiting for VALORANT (%v)", err)
			l.setStatus(StatusWaitingValorant, wireWaitingValorant)
			return reconnectWait
		}
		s.SetClientVersion(l.clientVersion)
		l.sess = s
		l.exec.setClient(s.client)
		l.probe = true
		l.localState = localapi.PrivatePresence{}
		l.lastPresences = nil
		l.logf("connected to Riot Client")
	}

	l.ensureWatch(ctx)

	probed := l.probe
	poll := !l.eventDriven()
	send := l.resend || (l.lastPresences != nil && time.Since(l.lastSent) >= heartbeatEvery)
	if !probed && !poll && !send {
		return l.idle()
	}

	changed := false
	if probed || poll || l.lastPresences == nil {
		presences, err := l.sess.Presences(ctx)
		if err != nil {
			return l.riotFail(err)
		}
		priv, err := selfPresence(presences, l.sess.SelfPUUID)
		if err != nil {
			if errors.Is(err, errSelfAbsent) {
				return l.valorantClosed()
			}
			return l.riotFail(err)
		}
		l.riotFails = 0
		changed = priv != l.localState || l.lastPresences == nil
		l.localState = priv
		l.lastPresences = presences
		l.probe = false
		l.lastCheck = time.Now()
	}
	if !probed && !send && !changed {
		return l.idle()
	}

	l.resend = false
	return l.push(l.localState, l.lastPresences)
}

func (l *loop) valorantClosed() time.Duration {
	l.riotFails = 0
	l.probe = false
	l.resend = false
	l.localState = localapi.PrivatePresence{}
	l.lastPresences = nil
	l.lastState = ""
	l.lastCheck = time.Now()
	l.logOnce("waiting for VALORANT (not running or still loading)")
	l.setStatus(StatusWaitingValorant, wireWaitingValorant)
	return l.idle()
}

func (l *loop) push(priv localapi.PrivatePresence, presences []localapi.Presence) time.Duration {
	state := string(priv.SessionLoopState)
	if l.conn == nil {
		l.resend = true
		return l.dialWait()
	}
	if err := l.conn.sendPresence(l.sess.SelfPUUID, state, l.sess.Region, l.sess.Shard, presences); err != nil {
		l.logOnce("presence: %v", err)
		l.dropConn()
		l.resend = true
		return l.dialWait()
	}
	l.dialFails = 0
	l.lastRiot = ""
	l.lastSent = time.Now()
	l.lastState = state
	l.logf("sent presence state=%s", state)
	status := matchStatus(state)
	if l.eventsDown {
		status = l.status
	}
	l.setStatus(status, wireState(state))
	return l.idle()
}

func (l *loop) riotFail(err error) time.Duration {
	l.riotFails++
	l.logOnce("riot: %v", err)
	if l.riotFails < riotFailsBeforeReconnect {
		return l.o.Interval
	}
	l.riotFails = 0
	l.dropSession(nil)
	return reconnectWait
}

func (l *loop) idle() time.Duration {
	d := l.baseWait()
	if hb := heartbeatEvery - time.Since(l.lastSent); hb > 0 && hb < d {
		d = hb
	}
	return d
}

func (l *loop) baseWait() time.Duration {
	if l.sess != nil && !l.eventDriven() {
		return l.o.Interval
	}
	if l.dead != nil {
		return watchedIdle
	}
	return l.watchWait()
}

func (l *loop) clampDial(d time.Duration) time.Duration {
	if l.conn != nil {
		return d
	}
	if w := l.dialWait(); w < d {
		return w
	}
	return d
}

func (l *loop) eventDriven() bool {
	return l.sess != nil && l.sess.Lockfile.Port != 0
}

func (l *loop) watchWait() time.Duration {
	if d := time.Until(l.nextWatch); d > time.Second {
		return d
	}
	return time.Second
}

func (l *loop) dialWait() time.Duration {
	if d := time.Until(l.nextDial); d > 0 {
		return d
	}
	return l.o.Interval
}

func (l *loop) ensureWatch(ctx context.Context) {
	if !l.eventDriven() || l.dead != nil || time.Now().Before(l.nextWatch) {
		return
	}
	wctx, cancel := context.WithCancel(ctx)
	dead := make(chan error, 1)
	lf := l.sess.Lockfile
	puuid := l.sess.SelfPUUID
	go func() { dead <- watchPresences(wctx, lf, puuid, l.events, l.alive) }()
	l.stopWatch = cancel
	l.dead = dead
}

func (l *loop) stopWatcher() {
	if l.stopWatch != nil {
		l.stopWatch()
		l.stopWatch = nil
	}
	l.dead = nil
}

func (l *loop) watcherDied(err error) {
	l.stopWatcher()
	l.watchFails++
	l.nextWatch = time.Now().Add(watchBackoff(l.watchFails))
	if err != nil && err.Error() != l.lastRiot {
		l.lastRiot = err.Error()
		l.logf("riot websocket: %v", err)
	}
	if l.watchFails < watchFailsBeforeNotice {
		return
	}
	l.dropSession(nil)
	if l.eventsDown {
		return
	}
	l.eventsDown = true
	l.setStatus(StatusEventsDown, wireWaitingValorant)
	l.o.Session.notify(eventsDownNotice)
	l.logf("riot events unavailable, tracking paused until reconnect")
}

func (l *loop) watchRecovered() {
	if l.eventsDown {
		l.eventsDown = false
		l.logf("riot events restored")
		l.o.Session.notify("Riot Client events restored.")
		if l.lastState != "" {
			l.setStatus(matchStatus(l.lastState), wireState(l.lastState))
		}
	}
	l.watchFails = 0
	l.nextWatch = time.Time{}
	l.lastRiot = ""
}

func (l *loop) lockfileMoved() bool {
	if l.o.Session.Mock != "" || l.sess == nil {
		return false
	}
	if l.watchFails == 0 && l.riotFails == 0 {
		return false
	}
	path, err := lockfile.DefaultPath()
	if err != nil {
		return false
	}
	lf, err := lockfile.Read(path)
	if err != nil {
		return false
	}
	return lf.Port != l.sess.Lockfile.Port || lf.Password != l.sess.Lockfile.Password
}

func (l *loop) restartSession() {
	l.logf("riot client restarted, reconnecting")
	l.watchFails, l.riotFails = 0, 0
	l.nextWatch = time.Time{}
	l.dropSession(nil)
}

func (l *loop) dropSession(err error) {
	l.stopWatcher()
	l.sess = nil
	l.exec.setClient(nil)
	l.lastPresences = nil
	if err != nil && err.Error() != l.lastRiot {
		l.lastRiot = err.Error()
		l.logf("riot websocket: %v", err)
	}
	l.setStatus(StatusWaitingValorant, wireWaitingValorant)
}

func (l *loop) setConfig(c serverConfig) {
	l.setClientVersion(c.clientVersion)
	l.setAppVersion(c.appVersion)
}

func (l *loop) setClientVersion(v string) {
	if v == "" || v == l.clientVersion {
		return
	}
	l.clientVersion = v
	if l.sess != nil {
		l.sess.SetClientVersion(v)
	}
}

func (l *loop) setAppVersion(v string) {
	if v == "" || v == l.appVersion {
		return
	}
	l.appVersion = v
	if l.o.OnUpdate != nil {
		l.o.OnUpdate(v)
	}
}

func (l *loop) connDone() <-chan struct{} {
	if l.conn == nil {
		return nil
	}
	return l.conn.done()
}

func (l *loop) dial(ctx context.Context) {
	if l.conn != nil || time.Now().Before(l.nextDial) {
		return
	}
	c, err := dialServer(ctx, l.o.Server, l.o.Token, connHandlers{
		config: l.offerConfig,
		fetch:  func(sc *serverConn, cmd fetchCmd) { l.exec.handle(ctx, sc, cmd) },
	})
	if err != nil {
		if errors.Is(err, ErrUnauthorized) && l.adoptToken() {
			l.logf("picked up a new token from the config, retrying")
			return
		}
		l.dialFails++
		l.nextDial = time.Now().Add(backoffFor(l.dialFails, l.o.Interval))
		if errors.Is(err, ErrUnauthorized) {
			if !l.authFail {
				l.authFail = true
				l.logf("authentication failed - log in from the tray menu")
			}
			l.setStatus(StatusAuthFailed, "")
			return
		}
		l.logOnce("server websocket unavailable (%v)", err)
		return
	}
	l.conn = c
	l.authFail = false
	l.dialFails = 0
	l.resend = true
	l.logf("streaming to the server over websocket")
	l.pushStatus()
}

func (l *loop) offerConfig(clientVersion, appVersion string) {
	select {
	case l.configs <- serverConfig{clientVersion: clientVersion, appVersion: appVersion}:
	default:
	}
}

func (l *loop) dropConn() {
	if l.conn == nil {
		return
	}
	l.conn.close()
	l.conn = nil
	l.dialFails++
	l.nextDial = time.Now().Add(backoffFor(l.dialFails, l.o.Interval))
	l.logf("server websocket closed, reconnecting")
}

func (l *loop) adoptToken() bool {
	if l.o.ReloadToken == nil {
		return false
	}
	token, err := l.o.ReloadToken()
	if err != nil || token == "" || token == l.o.Token {
		return false
	}
	l.o.Token = token
	l.dropConn()
	l.dialFails = 0
	l.nextDial = time.Time{}
	return true
}

func backoffFor(fails int, floor time.Duration) time.Duration {
	d := time.Second << min(max(fails-1, 0), 6)
	if d > maxBackoff {
		d = maxBackoff
	}
	if d < floor {
		d = floor
	}
	return d
}

func watchBackoff(fails int) time.Duration {
	d := watchRetryBase << min(max(fails-1, 0), 6)
	if d > maxBackoff {
		d = maxBackoff
	}
	return d
}

func matchStatus(state string) string {
	if state == string(localapi.StatePregame) || state == string(localapi.StateIngame) {
		return StatusInMatch
	}
	return StatusIdle
}

func wireState(state string) string {
	switch localapi.ParseState(state) {
	case localapi.StateMenus:
		return wireMenus
	case localapi.StatePregame:
		return wirePregame
	case localapi.StateIngame:
		return wireIngame
	}
	return wireWaitingValorant
}

func (l *loop) setStatus(status, wire string) {
	if status != l.status {
		l.status = status
		if l.o.OnStatus != nil {
			l.o.OnStatus(status)
		}
	}
	if wire == "" || wire == l.wire {
		return
	}
	l.wire = wire
	l.pushStatus()
}

func (l *loop) pushStatus() {
	if l.conn == nil || l.wire == "" {
		return
	}
	if err := l.conn.sendStatus(l.wire); err != nil {
		l.dropConn()
	}
}

func (l *loop) shutdown() {
	l.stopWatcher()
	if l.conn != nil {
		l.conn.close()
		l.conn = nil
	}
}

func (l *loop) logf(format string, args ...any) {
	l.lastMsg = fmt.Sprintf(format, args...)
	fmt.Fprintln(l.o.Log, l.lastMsg)
}

func (l *loop) logOnce(format string, args ...any) {
	if msg := fmt.Sprintf(format, args...); msg != l.lastMsg {
		l.logf("%s", msg)
	}
}
