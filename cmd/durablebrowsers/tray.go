package main

import (
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/winapp"
)

// The tray is a process of its own, never a child of the daemon: the daemon's job object allows no
// breakaway, and the icon must not go when the daemon stops.

const trayPoll = 3 * time.Second

const (
	itemStatus = iota + 1
	itemOpen
	itemPause
	itemStart
	itemQuit
)

type trayStatus struct {
	Up                             bool
	Err                            string
	Live, Starting, Asleep, Failed int
	MaxLive                        int
}

type trayItem struct {
	ID        int
	Label     string
	Enabled   bool
	Separator bool
}

func (s trayStatus) summary() string {
	if !s.Up {
		return "The daemon does not run"
	}
	if s.Err != "" {
		return "The daemon answers, but: " + s.Err
	}
	live := strconv.Itoa(s.Live) + " live"
	if s.MaxLive > 0 {
		live = fmt.Sprintf("%d of %d live", s.Live, s.MaxLive)
	}
	parts := []string{live, strconv.Itoa(s.Asleep) + " asleep"}
	if s.Starting > 0 {
		parts = append(parts, strconv.Itoa(s.Starting)+" starting")
	}
	if s.Failed > 0 {
		parts = append(parts, strconv.Itoa(s.Failed)+" failed")
	}
	return strings.Join(parts, ", ")
}

func (s trayStatus) tip() string { return "durablebrowsers\n" + s.summary() }

func trayMenu(s trayStatus) []trayItem {
	ok := s.Up && s.Err == ""
	items := []trayItem{
		{ID: itemStatus, Label: s.summary()},
		{Separator: true},
		{ID: itemOpen, Label: "Open", Enabled: ok},
	}
	if s.Up {
		items = append(items, trayItem{ID: itemPause, Label: "Pause all", Enabled: ok && s.Live > 0})
	} else {
		items = append(items, trayItem{ID: itemStart, Label: "Start the daemon", Enabled: true})
	}
	return append(items, trayItem{Separator: true}, trayItem{ID: itemQuit, Label: "Quit", Enabled: true})
}

type trayApp struct {
	c      common
	spawn  func(common) error
	window func(common) error
	self   *selfFile
	// restart starts another tray from the binary at a path, which waits for this one's lock.
	restart       func(exe string, c common) error
	binaryVersion func(exe string) (string, error)
	daemonVersion func(c common) (string, bool)

	seen        os.FileInfo
	seenVersion string
}

func newTrayApp(c common) *trayApp {
	return &trayApp{c: c, spawn: spawnDaemon, window: spawnWindow, self: currentSelf(), restart: spawnTrayAgain,
		binaryVersion: binaryVersion, daemonVersion: daemonVersion}
}

type selfFile struct {
	path string
	info os.FileInfo
}

func currentSelf() *selfFile {
	exe, err := os.Executable()
	if err != nil {
		return nil
	}
	return selfFileAt(exe)
}

func selfFileAt(path string) *selfFile {
	info, err := os.Stat(path)
	if err != nil {
		return nil
	}
	// On Windows a FileInfo reads the file's id at its first comparison, from the path: compared once now,
	// it keeps the id of the file of now.
	_ = os.SameFile(info, info)
	return &selfFile{path: path, info: info}
}

func (f *selfFile) is(path string) bool {
	if f == nil {
		return false
	}
	now, err := os.Stat(path)
	return err == nil && os.SameFile(f.info, now)
}

func (f *selfFile) replaced() bool {
	if f == nil {
		return false
	}
	now, err := os.Stat(f.path)
	return err == nil && !os.SameFile(f.info, now)
}

// A rollback puts the tray's own file back, so a tray never starts from a binary that was rolled back.
func (a *trayApp) updated(s trayStatus) bool {
	if !s.Up || s.Err != "" || !a.self.replaced() {
		return false
	}
	now, err := os.Stat(a.self.path)
	if err != nil {
		return false
	}
	if a.seen == nil || !os.SameFile(a.seen, now) || a.seen.ModTime() != now.ModTime() || a.seen.Size() != now.Size() {
		_ = os.SameFile(now, now)
		a.seen, a.seenVersion = now, ""
		if v, err := a.binaryVersion(a.self.path); err == nil {
			a.seenVersion = v
		}
	}
	v, ok := a.daemonVersion(a.c)
	return ok && a.seenVersion != "" && v == a.seenVersion
}

// spawnTrayAgain starts the tray from the binary at exe, the path the running one started from (its
// own file has another name by now), as a process of its own that waits for this one's lock.
func spawnTrayAgain(exe string, c common) error {
	data, err := filepath.Abs(c.data)
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, "tray", "--data", data, "--port", strconv.Itoa(c.port), "--after-update")
	detach(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// Not a child of the daemon: its job object would end the tray with it.
func startTrayUnlessRuns(c common) error {
	if trayAvailable() != nil {
		return nil
	}
	data, err := filepath.Abs(c.data)
	if err != nil {
		return err
	}
	release, err := lockTray(data)
	if err != nil {
		return nil
	}
	release()
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, "tray", "--data", data, "--port", strconv.Itoa(c.port))
	detach(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// windowCommand is the command line of the window for a daemon, with its data folder absolute: the
// window may run in another folder.
func windowCommand(exe string, c common) (*exec.Cmd, error) {
	data, err := filepath.Abs(c.data)
	if err != nil {
		return nil, err
	}
	return exec.Command(exe, "window", "--data", data, "--port", strconv.Itoa(c.port)), nil
}

// spawnWindow starts the window as a process of its own: it signs itself in, and without WebView2 it
// opens the page as `open` does.
func spawnWindow(c common) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd, err := windowCommand(exe, c)
	if err != nil {
		return err
	}
	detach(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

func (a *trayApp) status() trayStatus {
	if !answers(a.c) {
		return trayStatus{}
	}
	var st struct {
		Counts struct {
			Starting   int `json:"starting"`
			Live       int `json:"live"`
			Hibernated int `json:"hibernated"`
			Failed     int `json:"failed"`
		} `json:"counts"`
		Limits struct {
			MaxLive int `json:"maxLive"`
		} `json:"limits"`
	}
	if err := ownerCall(a.c, http.MethodGet, "/api/v1/state", nil, &st); err != nil {
		return trayStatus{Up: true, Err: err.Error()}
	}
	return trayStatus{Up: true, MaxLive: st.Limits.MaxLive, Live: st.Counts.Live, Starting: st.Counts.Starting,
		Asleep: st.Counts.Hibernated, Failed: st.Counts.Failed}
}

func (a *trayApp) do(id int) (note string, exit bool, err error) {
	switch id {
	case itemOpen:
		// The window, a process of its own: it signs itself in with a login of its own, and without WebView2
		// it opens the page as `open` does.
		return "", false, a.window(a.c)
	case itemPause:
		var out struct {
			Hibernated int `json:"hibernated"`
			Left       int `json:"left"`
		}
		if err := ownerCall(a.c, http.MethodPost, "/api/v1/hibernate", nil, &out); err != nil {
			return "", false, err
		}
		switch out.Hibernated {
		case 0:
			note = "No live session has a profile to sleep with"
		case 1:
			note = "1 session sleeps until its next call"
		default:
			note = strconv.Itoa(out.Hibernated) + " sessions sleep until their next call"
		}
		if out.Left > 0 {
			note += "; " + plural(out.Left, "session without a profile stays", "sessions without a profile stay") + " live"
		}
		return note + ".", false, nil
	case itemStart:
		if err := startUnlessUp(a.c, a.spawn); err != nil {
			return "", false, fmt.Errorf("the daemon did not start: %w", err)
		}
		return "", false, nil
	case itemQuit:
		if !answers(a.c) {
			return "", true, nil
		}
		if err := stopAt(a.c); err != nil {
			return "", false, err
		}
		return "", true, nil
	}
	return "", false, nil
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}

// It starts the daemon unless one answers, so that the logon entry needs nothing else.
func trayCommand(args []string) error {
	fs := flag.NewFlagSet("tray", flag.ExitOnError)
	var c common
	c.add(fs)
	afterUpdate := fs.Bool("after-update", false, "started by the tray of the binary an update replaced: wait for its lock")
	_ = fs.Parse(args)
	if err := trayAvailable(); err != nil {
		return err
	}
	var err error
	if c.data, err = filepath.Abs(c.data); err != nil {
		return err
	}
	if err := os.MkdirAll(c.data, 0o700); err != nil {
		return err
	}
	wait := time.Duration(0)
	if *afterUpdate {
		wait = 20 * time.Second
	}
	release, err := lockTrayWait(c.data, wait)
	if errors.Is(err, errTrayRuns) {
		// The logon entry and a window started from the Start menu may race for it.
		fmt.Fprintln(os.Stderr, err)
		return nil
	}
	if err != nil {
		return err
	}
	defer release()
	if *afterUpdate {
		if exe, err := os.Executable(); err == nil {
			go func() {
				for range 10 {
					time.Sleep(3 * time.Second)
					winapp.RemoveLeftovers(exe)
				}
			}()
		}
	}
	a := newTrayApp(c)
	var first error
	if err := startUnlessUp(c, a.spawn); err != nil {
		first = fmt.Errorf("the daemon did not start: %w", err)
	}
	return runTray(a, first)
}

// lockTrayWait is lockTray that tries again for up to wait.
func lockTrayWait(dir string, wait time.Duration) (release func(), err error) {
	for deadline := time.Now().Add(wait); ; time.Sleep(200 * time.Millisecond) {
		release, err = lockTray(dir)
		if err == nil || !time.Now().Before(deadline) {
			return release, err
		}
	}
}

// errTrayRuns is lockTray's answer when another tray holds the data folder.
var errTrayRuns = errors.New("runs already")

// lockTray makes this process the one tray of a data folder: a second one, from a terminal next to the
// one of the logon, would be a second icon.
func lockTray(dir string) (release func(), err error) {
	f, err := os.OpenFile(filepath.Join(dir, "tray.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := lockFile(f); err != nil {
		f.Close()
		return nil, fmt.Errorf("a tray for the data folder %s %w", dir, errTrayRuns)
	}
	return func() { f.Close() }, nil
}
