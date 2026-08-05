package tray

import (
	"context"
	"strings"
	"sync"

	"fyne.io/systray"

	"github.com/kryo1337/valdog/internal/agent"
	"github.com/kryo1337/valdog/internal/autostart"
)

const releasesURL = "https://github.com/kryo1337/valdog/releases/latest"

type tray struct {
	version string
	server  string

	status    *systray.MenuItem
	track     *systray.MenuItem
	login     *systray.MenuItem
	startWith *systray.MenuItem
	update    *systray.MenuItem

	mu     sync.Mutex
	cancel context.CancelFunc
	gen    uint64
}

func Run(version, server string) error {
	t := &tray{version: version, server: server}
	systray.Run(t.ready, t.stop)
	return nil
}

func (t *tray) ready() {
	systray.SetIcon(iconGray)
	systray.SetTitle("valdog")
	systray.SetTooltip("valdog " + t.version)

	t.status = systray.AddMenuItem(statusLabel(agent.StatusNotLoggedIn), "valdog "+t.version)
	t.status.Disable()
	systray.AddSeparator()
	open := systray.AddMenuItem("> open web app", "")
	t.track = systray.AddMenuItem("> start tracking", "")
	on, _ := autostart.Enabled()
	t.startWith = systray.AddMenuItemCheckbox("autostart", "", on)
	t.login = systray.AddMenuItem("> log in", "")
	t.update = systray.AddMenuItem("> update available", "")
	t.update.Hide()
	systray.AddSeparator()
	systray.AddMenuItem("valdog "+t.version, "").Disable()
	quit := systray.AddMenuItem("quit", "")

	t.start()

	go func() {
		for {
			select {
			case <-open.ClickedCh:
				go openWeb(t.server)
			case <-t.track.ClickedCh:
				go t.toggleTracking()
			case <-t.startWith.ClickedCh:
				toggleAutostart(t.startWith)
			case <-t.login.ClickedCh:
				go t.doLogin()
			case <-t.update.ClickedCh:
				go openWeb(releasesURL)
			case <-quit.ClickedCh:
				systray.Quit()
				return
			}
		}
	}()
}

func (t *tray) start() {
	cfg, err := agent.LoadConfig()
	if err != nil || cfg.Token == "" {
		t.setStatus(agent.StatusNotLoggedIn)
		t.setTracking(false)
		t.login.Show()
		return
	}
	t.login.Hide()

	ctx, cancel := context.WithCancel(context.Background())
	t.mu.Lock()
	if t.cancel != nil {
		t.cancel()
	}
	t.cancel = cancel
	t.gen++
	gen := t.gen
	t.mu.Unlock()

	t.setStatus(agent.StatusIdle)
	t.setTracking(true)
	go agent.Loop(ctx, agent.LoopOptions{
		Server:      t.server,
		Token:       cfg.Token,
		Interval:    agent.DefaultInterval,
		ReloadToken: agent.ConfigToken,
		OnStatus:    func(status string) { t.setStatusFrom(gen, status) },
		OnUpdate:    func(latest string) { t.setUpdateFrom(gen, latest) },
	})
}

func (t *tray) stop() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.cancel != nil {
		t.cancel()
		t.cancel = nil
		t.gen++
	}
}

func (t *tray) tracking() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.cancel != nil
}

func (t *tray) toggleTracking() {
	if !t.tracking() {
		t.start()
		return
	}
	t.stop()
	t.setTracking(false)
	t.setStatus("stopped")
}

func (t *tray) doLogin() {
	token, err := agent.Login(context.Background(), agent.LoginOptions{Server: t.server, Open: agent.OpenBrowser})
	if err != nil {
		t.setStatus(agent.StatusAuthFailed)
		return
	}
	if _, err := agent.SaveConfig(agent.Config{Token: token}); err != nil {
		t.setStatus(agent.StatusAuthFailed)
		return
	}
	t.start()
}

func (t *tray) setStatus(status string) {
	t.status.SetTitle(statusLabel(status))
	systray.SetIcon(statusIcon(status))
	if status == agent.StatusAuthFailed {
		t.login.Show()
	}
}

func (t *tray) setStatusFrom(gen uint64, status string) {
	t.mu.Lock()
	stale := gen != t.gen
	t.mu.Unlock()
	if stale {
		return
	}
	t.setStatus(status)
}

func (t *tray) setUpdateFrom(gen uint64, latest string) {
	t.mu.Lock()
	stale := gen != t.gen
	t.mu.Unlock()
	if stale {
		return
	}
	title, show := updateEntry(latest, t.version)
	if !show {
		t.update.Hide()
		return
	}
	t.update.SetTitle(title)
	t.update.Show()
}

func (t *tray) setTracking(on bool) {
	if on {
		t.track.SetTitle("> stop tracking")
		return
	}
	t.track.SetTitle("> start tracking")
}

func statusLabel(status string) string {
	return "[ STATUS: " + strings.ToUpper(status) + " ]"
}

func openWeb(server string) {
	_ = agent.OpenBrowser(server)
}

func toggleAutostart(item *systray.MenuItem) {
	if item.Checked() {
		if err := autostart.Disable(); err == nil {
			item.Uncheck()
		}
		return
	}
	if err := autostart.Enable(); err == nil {
		item.Check()
	}
}
