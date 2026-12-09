package main

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/FichtelSystems/durablebrowsers/internal/api"
	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
	"github.com/FichtelSystems/durablebrowsers/internal/chrome/cfttest"
	"github.com/FichtelSystems/durablebrowsers/internal/connect"
	"github.com/FichtelSystems/durablebrowsers/internal/connect/connecttest"
	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/keys"
	"github.com/FichtelSystems/durablebrowsers/internal/mcpserver"
	"github.com/FichtelSystems/durablebrowsers/internal/secrets"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
	"github.com/FichtelSystems/durablebrowsers/internal/tools"
)

// trayDaemon is a daemon in this process on the fake browser, with its owner.token in its data folder,
// as `serve` leaves it.
type trayDaemon struct {
	c     common
	token string
	quits atomic.Int32
	// connect is the machine the daemon sets Claude Code up on.
	connect *connecttest.Fake
}

func startTrayDaemon(t *testing.T) *trayDaemon {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "durablebrowsers.db"))
	if err != nil {
		t.Fatal(err)
	}
	owner, err := keys.LoadOwner(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateWorkspace("default", ""); err != nil {
		t.Fatal(err)
	}
	srv := &api.Server{Store: st, Owner: owner, Version: "test", Page: http.NotFoundHandler(), DataDir: dir}
	h, err := host.New(host.Config{Store: st, DataDir: dir, OnChange: srv.Changed, MaxLive: 4,
		Launch:     func(string) (host.Browser, error) { return cdptest.New(), nil },
		BuildIndex: cfttest.New(t, "131.0.6778.85", "130.0.6723.116").Index()})
	if err != nil {
		t.Fatal(err)
	}
	reg := tools.New(h, st)
	reg.OnChange = srv.Changed
	sealer, err := secrets.NewSealer(dir)
	if err != nil {
		t.Fatal(err)
	}
	reg.Secrets = secrets.New(st, sealer)
	srv.Secrets = reg.Secrets
	srv.Host, srv.Tools, srv.MCP = h, reg, mcpserver.New(reg, st, "test")
	hs := httptest.NewServer(srv.Handler())
	reg.Self = []string{strings.TrimPrefix(hs.URL, "http://")}
	d := &trayDaemon{token: owner.Token(), connect: connecttest.New(filepath.Join(dir, "home"))}
	d.connect.Distros = []*connecttest.Distro{{Name: "Ubuntu", Running: true, Claude: "/home/me/.local/bin/claude", Interop: true}}
	srv.Connect = connect.New(connect.Config{System: d.connect, Windows: runtime.GOOS == "windows", Exe: `C:\db\durablebrowsers.exe`, DataDir: dir})
	var once sync.Once
	end := func() { once.Do(func() { h.Shutdown(); hs.Close() }) }
	srv.Quit = func() { d.quits.Add(1); end() }
	t.Cleanup(func() { end(); st.Close() })
	d.c.data = dir
	d.c.port, _ = strconv.Atoi(hs.URL[strings.LastIndex(hs.URL, ":")+1:])
	announce(t, dir, hs.URL)
	return d
}

func (d *trayDaemon) baseURL() string { return "http://127.0.0.1:" + strconv.Itoa(d.c.port) }

func (d *trayDaemon) open(t *testing.T, profile string) {
	t.Helper()
	body := `{"profile": "` + profile + `", "url": "https://site.test/"}`
	req, _ := http.NewRequest("POST", d.c.url()+"/api/v1/workspaces/default/sessions", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+d.token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 201 {
		t.Fatalf("open a session: %s", res.Status)
	}
}

func labels(items []trayItem) (all []string, enabled []string) {
	for _, it := range items {
		if it.Separator {
			all = append(all, "-")
			continue
		}
		all = append(all, it.Label)
		if it.Enabled {
			enabled = append(enabled, it.Label)
		}
	}
	return all, enabled
}

func TestTrayMenuFollowsTheState(t *testing.T) {
	d := startTrayDaemon(t)
	a := newTrayApp(d.c)
	a.spawn = func(common) error { t.Fatal("a running daemon was started again"); return nil }

	s := a.status()
	if !s.Up || s.Err != "" || s.Live != 0 || s.summary() != "0 of 4 live, 0 asleep" {
		t.Fatalf("an empty daemon: %+v %q", s, s.summary())
	}
	all, enabled := labels(trayMenu(s))
	if strings.Join(all, "|") != "0 of 4 live, 0 asleep|-|Open|Pause all|-|Quit" || strings.Join(enabled, "|") != "Open|Quit" {
		t.Errorf("the menu of an empty daemon: %v, enabled %v", all, enabled)
	}

	d.open(t, "gitlab")
	d.open(t, "")
	s = a.status()
	if s.Live != 2 || s.Asleep != 0 || !strings.Contains(s.tip(), "2 of 4 live, 0 asleep") {
		t.Fatalf("two live sessions: %+v %q", s, s.tip())
	}
	if _, enabled := labels(trayMenu(s)); strings.Join(enabled, "|") != "Open|Pause all|Quit" {
		t.Errorf("enabled with live sessions: %v", enabled)
	}

	note, exit, err := a.do(itemPause)
	if err != nil || exit || note != "1 session sleeps until its next call; 1 session without a profile stays live." {
		t.Fatalf("pause: %q %v %v", note, exit, err)
	}
	if s = a.status(); s.Live != 1 || s.Asleep != 1 || s.summary() != "1 of 4 live, 1 asleep" {
		t.Errorf("after the pause: %+v", s)
	}
	if note, _, err := a.do(itemPause); err != nil || !strings.HasPrefix(note, "No live session has a profile") {
		t.Errorf("a second pause: %q %v", note, err)
	}
	if _, exit, err := a.do(itemStart); err != nil || exit {
		t.Errorf("start with a daemon: %v %v", exit, err)
	}
}

func TestTrayOpenStartsTheWindow(t *testing.T) {
	c := common{data: t.TempDir(), port: 4398}
	a := newTrayApp(c)
	var started []common
	a.window = func(c common) error { started = append(started, c); return nil }
	if note, exit, err := a.do(itemOpen); err != nil || exit || note != "" || len(started) != 1 || started[0] != c {
		t.Fatalf("open: %q %v %v, started %v", note, exit, err, started)
	}
	a.window = func(common) error { return errors.New("no binary") }
	if _, exit, err := a.do(itemOpen); err == nil || exit {
		t.Errorf("a window that does not start: %v %v", exit, err)
	}
}

func TestWindowCommandHasAnAbsoluteDataFolder(t *testing.T) {
	cmd, err := windowCommand("durablebrowsers.exe", common{data: filepath.Join("..", "x", "data"), port: 4399})
	if err != nil {
		t.Fatal(err)
	}
	want, _ := filepath.Abs(filepath.Join("..", "x", "data"))
	if got := strings.Join(cmd.Args[1:], " "); got != "window --data "+want+" --port 4399" {
		t.Errorf("the window's command: %q, want the data folder %s", got, want)
	}
}

func TestTrayQuitStopsTheDaemonAndTheTray(t *testing.T) {
	d := startTrayDaemon(t)
	d.open(t, "gitlab")
	a := newTrayApp(d.c)
	note, exit, err := a.do(itemQuit)
	if err != nil || !exit || note != "" || d.quits.Load() != 1 {
		t.Fatalf("quit: %q %v %v, quits %d", note, exit, err, d.quits.Load())
	}
	if answers(d.c) {
		t.Error("the daemon still answers after quit")
	}
	s := a.status()
	all, enabled := labels(trayMenu(s))
	if s.Up || strings.Join(all, "|") != "The daemon does not run|-|Open|Start the daemon|-|Quit" || strings.Join(enabled, "|") != "Start the daemon|Quit" {
		t.Errorf("the menu without a daemon: %+v %v %v", s, all, enabled)
	}
	if _, exit, err := a.do(itemQuit); err != nil || !exit || d.quits.Load() != 1 {
		t.Errorf("quit without a daemon: %v %v", exit, err)
	}
}

func TestTrayStartsTheDaemonOnlyWhenNoneAnswers(t *testing.T) {
	c := common{data: t.TempDir(), port: freePort(t)}
	a := newTrayApp(c)
	var spawned []common
	a.spawn = func(c common) error { spawned = append(spawned, c); return nil }
	if _, exit, err := a.do(itemStart); err != nil || exit || len(spawned) != 1 || spawned[0] != c {
		t.Errorf("start: %v %v %v", exit, err, spawned)
	}
	a.spawn = func(common) error { return errors.New("no binary") }
	if _, _, err := a.do(itemStart); err == nil || !strings.Contains(err.Error(), "did not start: no binary") {
		t.Errorf("a start that fails: %v", err)
	}
}

func TestTrayWithAWrongToken(t *testing.T) {
	d := startTrayDaemon(t)
	if err := os.WriteFile(filepath.Join(d.c.data, "owner.token"), []byte("not-the-token"), 0o600); err != nil {
		t.Fatal(err)
	}
	// What answers cannot prove it holds this token: it is not this data folder's daemon, and nothing is
	// sent to it.
	s := newTrayApp(d.c).status()
	if s.Up || strings.Contains(s.Err, "not-the-token") {
		t.Fatalf("a wrong token: %+v", s)
	}
}

func TestOneTrayPerDataFolder(t *testing.T) {
	dir := t.TempDir()
	release, err := lockTray(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lockTray(dir); !errors.Is(err, errTrayRuns) || !strings.Contains(err.Error(), "runs already") {
		t.Errorf("a second tray: %v", err)
	}
	if rel, err := lockData(dir); err != nil {
		t.Errorf("the daemon beside the tray: %v", err)
	} else {
		rel()
	}
	release()
}
