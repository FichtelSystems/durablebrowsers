package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/winapp"
)

type fakeDaemon struct {
	version string
	done    chan struct{}
	once    sync.Once
}

func newFakeDaemon(version string) *fakeDaemon {
	return &fakeDaemon{version: version, done: make(chan struct{})}
}

func (d *fakeDaemon) exited() <-chan struct{} { return d.done }
func (d *fakeDaemon) end()                    { d.once.Do(func() { close(d.done) }) }
func (d *fakeDaemon) kill()                   { d.end() }

type fakeSystem struct {
	t    *testing.T
	data string
	// behave says what the daemon of a version does: "answers", "never" (runs and never answers), "exits"
	// (ends at its start), "migrates" (migrates the database, then ends) or "other" (ends at its start
	// because another daemon of 1.0.0 took the data folder meanwhile).
	behave   map[string]string
	holdLock int

	mu      sync.Mutex
	up      *fakeDaemon
	started []string
	stopped int
	killed  []string
	stopErr error
}

func newFakeSystem(t *testing.T, behave map[string]string) *fakeSystem {
	f := &fakeSystem{t: t, data: t.TempDir(), behave: behave}
	f.up = newFakeDaemon("1.0.0")
	if err := os.WriteFile(filepath.Join(f.data, dbFile), []byte("1.0.0"), 0o600); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *fakeSystem) db() string {
	b, _ := os.ReadFile(filepath.Join(f.data, dbFile))
	return string(b)
}

func (f *fakeSystem) updater(exe string, out *bytes.Buffer) *updater {
	return &updater{
		c: common{data: f.data, port: 4331}, exe: exe, out: out,
		wait: 2 * time.Second, lockWait: 2 * time.Second,
		version: func(exe string) (string, error) {
			b, err := os.ReadFile(exe)
			if err != nil {
				return "", err
			}
			if len(b) == 0 {
				return "", errors.New("answered no version")
			}
			return string(b), nil
		},
		running: func(c common) (int, bool) {
			f.mu.Lock()
			defer f.mu.Unlock()
			return 50123, f.up != nil
		},
		stop: func(c common) (int, int, error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			if f.stopErr != nil {
				return 0, 0, f.stopErr
			}
			if c.port != 50123 {
				f.t.Errorf("the stop was sent to port %d", c.port)
			}
			f.up, f.stopped = nil, f.stopped+1
			return 2, 1, nil
		},
		free: func(common) bool {
			f.mu.Lock()
			defer f.mu.Unlock()
			if f.holdLock > 0 {
				f.holdLock--
				return false
			}
			return true
		},
		start: func(exe string, c common) (launched, error) {
			if c.port != 50123 {
				f.t.Errorf("a daemon was started on port %d, not the old one's", c.port)
			}
			b, err := os.ReadFile(exe)
			if err != nil {
				return nil, err
			}
			d := newFakeDaemon(string(b))
			f.mu.Lock()
			defer f.mu.Unlock()
			f.started = append(f.started, d.version)
			if newerVersionThan(f.db(), d.version) {
				d.end()
				return &killWatch{d, f}, nil
			}
			switch f.behave[d.version] {
			case "answers":
				f.up = d
			case "exits":
				d.end()
			case "migrates":
				_ = os.WriteFile(filepath.Join(f.data, dbFile), []byte(d.version), 0o600)
				d.end()
			case "other":
				f.up = newFakeDaemon("1.0.0")
				d.end()
			}
			return &killWatch{d, f}, nil
		},
		answering: func(c common) (string, bool) {
			f.mu.Lock()
			defer f.mu.Unlock()
			if f.up == nil {
				return "", false
			}
			return f.up.version, true
		},
		trayRuns: func(common) bool { return true },
	}
}

func newerVersionThan(a, b string) bool { return a > b }

type killWatch struct {
	*fakeDaemon
	f *fakeSystem
}

func (k *killWatch) kill() {
	k.f.mu.Lock()
	k.f.killed = append(k.f.killed, k.version)
	k.f.mu.Unlock()
	k.fakeDaemon.kill()
}

func updateSetup(t *testing.T, newVersion string) (exe, src string) {
	t.Helper()
	exe = filepath.Join(t.TempDir(), "durablebrowsers.exe")
	src = filepath.Join(t.TempDir(), "durablebrowsers.exe")
	if err := os.WriteFile(exe, []byte("1.0.0"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src, []byte(newVersion), 0o755); err != nil {
		t.Fatal(err)
	}
	return exe, src
}

func fileIs(t *testing.T, p, want string) {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil || string(b) != want {
		t.Fatalf("%s holds %q (%v), want %q", p, b, err, want)
	}
}

func noLeftovers(t *testing.T, exe, data string) {
	t.Helper()
	entries, _ := os.ReadDir(filepath.Dir(exe))
	if len(entries) != 1 {
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Errorf("beside the binary: %v", names)
	}
	if _, err := os.Stat(filepath.Join(data, dbFile+preUpdate)); !os.IsNotExist(err) {
		t.Error("the database's copy is left")
	}
}

func TestUpdateSwaps(t *testing.T) {
	exe, src := updateSetup(t, "2.0.0")
	f := newFakeSystem(t, map[string]string{"1.0.0": "answers", "2.0.0": "answers"})
	var out bytes.Buffer
	if err := f.updater(exe, &out).run(src); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	fileIs(t, exe, "2.0.0")
	noLeftovers(t, exe, f.data)
	if f.stopped != 1 || strings.Join(f.started, ",") != "2.0.0" || f.up == nil || f.up.version != "2.0.0" {
		t.Fatalf("stopped %d, started %v, up %+v", f.stopped, f.started, f.up)
	}
	for _, want := range []string{"2 sessions with a profile sleep", "1 session without a profile closed", "answers on 127.0.0.1:50123", "tray starts itself again"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the output has no %q:\n%s", want, out.String())
		}
	}
}

func TestUpdateSwapsTheLauncher(t *testing.T) {
	for _, had := range []bool{true, false} {
		exe, src := updateSetup(t, "2.0.0")
		launcher := filepath.Join(filepath.Dir(exe), winapp.LauncherName)
		if had {
			if err := os.WriteFile(launcher, []byte("launcher 1"), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(filepath.Dir(src), winapp.LauncherName), []byte("launcher 2"), 0o755); err != nil {
			t.Fatal(err)
		}
		f := newFakeSystem(t, map[string]string{"1.0.0": "answers", "2.0.0": "answers"})
		var out bytes.Buffer
		if err := f.updater(exe, &out).run(src); err != nil {
			t.Fatalf("%v\n%s", err, out.String())
		}
		fileIs(t, exe, "2.0.0")
		fileIs(t, launcher, "launcher 2")
		if said := strings.Contains(out.String(), "`durablebrowsers install`"); said == had {
			t.Errorf("launcher there before: %v; the output:\n%s", had, out.String())
		}
		if entries, _ := os.ReadDir(filepath.Dir(exe)); len(entries) != 2 {
			t.Errorf("beside the binary: %v", entries)
		}
	}
}

func TestUpdateRollbackKeepsTheLauncher(t *testing.T) {
	exe, src := updateSetup(t, "2.0.0")
	launcher := filepath.Join(filepath.Dir(exe), winapp.LauncherName)
	if err := os.WriteFile(launcher, []byte("launcher 1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(src), winapp.LauncherName), []byte("launcher 2"), 0o755); err != nil {
		t.Fatal(err)
	}
	f := newFakeSystem(t, map[string]string{"1.0.0": "answers", "2.0.0": "exits"})
	var out bytes.Buffer
	if err := f.updater(exe, &out).run(src); err == nil {
		t.Fatal("an update whose daemon ends went through")
	}
	fileIs(t, exe, "1.0.0")
	fileIs(t, launcher, "launcher 1")
}

// A new daemon that never answers is killed after the wait, the old binary comes back and its daemon
// answers again.
func TestUpdateRollsBackADaemonThatNeverAnswers(t *testing.T) {
	exe, src := updateSetup(t, "2.0.0")
	f := newFakeSystem(t, map[string]string{"1.0.0": "answers", "2.0.0": "never"})
	var out bytes.Buffer
	u := f.updater(exe, &out)
	u.wait = 300 * time.Millisecond
	err := u.run(src)
	if err == nil || !strings.Contains(err.Error(), "did not answer within") || !strings.Contains(err.Error(), "Rolled back: 1.0.0 is back and its daemon answers") {
		t.Fatalf("err = %v", err)
	}
	fileIs(t, exe, "1.0.0")
	noLeftovers(t, exe, f.data)
	if strings.Join(f.started, ",") != "2.0.0,1.0.0" || strings.Join(f.killed, ",") != "2.0.0" || f.up == nil || f.up.version != "1.0.0" {
		t.Fatalf("started %v, killed %v, up %+v", f.started, f.killed, f.up)
	}
}

func TestUpdateRollsBackADaemonThatEnds(t *testing.T) {
	exe, src := updateSetup(t, "2.0.0")
	f := newFakeSystem(t, map[string]string{"1.0.0": "answers", "2.0.0": "exits"})
	var out bytes.Buffer
	u := f.updater(exe, &out)
	u.wait = time.Minute
	began := time.Now()
	err := u.run(src)
	if err == nil || !strings.Contains(err.Error(), "ended at its start") {
		t.Fatalf("err = %v", err)
	}
	if time.Since(began) > 20*time.Second {
		t.Error("the rollback waited for the whole bound")
	}
	fileIs(t, exe, "1.0.0")
	if f.up == nil || f.up.version != "1.0.0" {
		t.Fatalf("up %+v", f.up)
	}
}

func TestUpdateRollbackRestoresTheDatabase(t *testing.T) {
	exe, src := updateSetup(t, "2.0.0")
	f := newFakeSystem(t, map[string]string{"1.0.0": "answers", "2.0.0": "migrates"})
	if err := os.WriteFile(filepath.Join(f.data, dbFile+"-wal"), []byte("log of 1.0.0"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	err := f.updater(exe, &out).run(src)
	if err == nil || !strings.Contains(err.Error(), "Rolled back: 1.0.0 is back and its daemon answers") {
		t.Fatalf("err = %v", err)
	}
	if got := f.db(); got != "1.0.0" {
		t.Fatalf("the database after the rollback is of %s", got)
	}
	fileIs(t, filepath.Join(f.data, dbFile+"-wal"), "log of 1.0.0")
	if f.up == nil || f.up.version != "1.0.0" {
		t.Fatalf("up %+v", f.up)
	}
	noLeftovers(t, exe, f.data)
}

func TestUpdateInterruptedRollsBack(t *testing.T) {
	exe, src := updateSetup(t, "2.0.0")
	f := newFakeSystem(t, map[string]string{"1.0.0": "answers", "2.0.0": "never"})
	var out bytes.Buffer
	u := f.updater(exe, &out)
	u.wait = time.Minute
	sig := make(chan os.Signal, 1)
	u.interrupted = sig
	start := u.start
	u.start = func(exe string, c common) (launched, error) {
		p, err := start(exe, c)
		if b, _ := os.ReadFile(exe); string(b) == "2.0.0" {
			sig <- os.Interrupt
		}
		return p, err
	}
	err := u.run(src)
	if err == nil || !strings.Contains(err.Error(), "interrupted") || !strings.Contains(err.Error(), "Rolled back: 1.0.0 is back and its daemon answers") {
		t.Fatalf("err = %v", err)
	}
	fileIs(t, exe, "1.0.0")
	noLeftovers(t, exe, f.data)
}

func TestUpdateInterruptedBeforeTheSwap(t *testing.T) {
	exe, src := updateSetup(t, "2.0.0")
	f := newFakeSystem(t, map[string]string{"1.0.0": "answers", "2.0.0": "answers"})
	var out bytes.Buffer
	u := f.updater(exe, &out)
	sig := make(chan os.Signal, 1)
	u.interrupted = sig
	stop := u.stop
	u.stop = func(c common) (int, int, error) {
		sig <- os.Interrupt
		return stop(c)
	}
	err := u.run(src)
	if err == nil || !strings.Contains(err.Error(), "interrupted: nothing was swapped; its daemon answers again") {
		t.Fatalf("err = %v", err)
	}
	fileIs(t, exe, "1.0.0")
	noLeftovers(t, exe, f.data)
	if strings.Join(f.started, ",") != "1.0.0" {
		t.Fatalf("started %v", f.started)
	}
}

func TestUpdateWaitsForTheDataFolder(t *testing.T) {
	exe, src := updateSetup(t, "2.0.0")
	f := newFakeSystem(t, map[string]string{"1.0.0": "answers", "2.0.0": "answers"})
	f.holdLock = 3
	var out bytes.Buffer
	if err := f.updater(exe, &out).run(src); err != nil {
		t.Fatal(err)
	}
	if f.holdLock != 0 {
		t.Fatal("the swap did not wait for the lock")
	}
	fileIs(t, exe, "2.0.0")

	exe, src = updateSetup(t, "2.0.0")
	f = newFakeSystem(t, map[string]string{"1.0.0": "answers", "2.0.0": "answers"})
	f.holdLock = 1 << 30
	u := f.updater(exe, &out)
	u.lockWait = 300 * time.Millisecond
	err := u.run(src)
	if err == nil || !strings.Contains(err.Error(), "still holds the data folder") || !strings.Contains(err.Error(), "nothing was swapped") {
		t.Fatalf("err = %v", err)
	}
	fileIs(t, exe, "1.0.0")
	noLeftovers(t, exe, f.data)
}

func TestUpdateStopFails(t *testing.T) {
	exe, src := updateSetup(t, "2.0.0")
	f := newFakeSystem(t, map[string]string{"1.0.0": "answers"})
	f.stopErr = errors.New("the daemon answered 500")
	var out bytes.Buffer
	err := f.updater(exe, &out).run(src)
	if err == nil || !strings.Contains(err.Error(), "did not stop, nothing was changed") {
		t.Fatalf("err = %v", err)
	}
	fileIs(t, exe, "1.0.0")
	noLeftovers(t, exe, f.data)
	if len(f.started) != 0 {
		t.Fatalf("started %v", f.started)
	}
}

func TestUpdateAnotherDaemonAnswersMeanwhile(t *testing.T) {
	exe, src := updateSetup(t, "2.0.0")
	f := newFakeSystem(t, map[string]string{"1.0.0": "answers", "2.0.0": "other"})
	var out bytes.Buffer
	err := f.updater(exe, &out).run(src)
	if err == nil || !strings.Contains(err.Error(), "a daemon 1.0.0 answers already") {
		t.Fatalf("err = %v", err)
	}
	fileIs(t, exe, "1.0.0")
	noLeftovers(t, exe, f.data)
	if strings.Join(f.started, ",") != "2.0.0" {
		t.Fatalf("started %v", f.started)
	}
}

func TestUpdateRefusesABinaryThatDoesNotRun(t *testing.T) {
	exe, src := updateSetup(t, "")
	f := newFakeSystem(t, map[string]string{"1.0.0": "answers"})
	var out bytes.Buffer
	err := f.updater(exe, &out).run(src)
	if err == nil || !strings.Contains(err.Error(), "does not run, nothing was changed") {
		t.Fatalf("err = %v", err)
	}
	fileIs(t, exe, "1.0.0")
	noLeftovers(t, exe, f.data)
	if f.stopped != 0 || len(f.started) != 0 {
		t.Fatalf("stopped %d, started %v", f.stopped, f.started)
	}
	if err := f.updater(exe, &out).run(exe); err == nil || !strings.Contains(err.Error(), "installed binary itself") {
		t.Fatalf("over itself: %v", err)
	}
}

func TestUpdateRefusesWhatACutShortUpdateLeft(t *testing.T) {
	exe, src := updateSetup(t, "2.0.0")
	if err := os.WriteFile(filepath.Join(filepath.Dir(exe), "durablebrowsers.old.exe"), []byte("0.9.0"), 0o755); err != nil {
		t.Fatal(err)
	}
	f := newFakeSystem(t, map[string]string{"1.0.0": "answers"})
	var out bytes.Buffer
	err := f.updater(exe, &out).run(src)
	if err == nil || !strings.Contains(err.Error(), "an update was cut short") {
		t.Fatalf("err = %v", err)
	}
	if f.stopped != 0 {
		t.Fatal("the daemon was stopped")
	}
}

func TestUpdateWithoutADaemon(t *testing.T) {
	exe, src := updateSetup(t, "2.0.0")
	f := newFakeSystem(t, map[string]string{"2.0.0": "answers"})
	f.up = nil
	var out bytes.Buffer
	u := f.updater(exe, &out)
	u.running = func(common) (int, bool) { return 0, false }
	u.c.port = 50123
	if err := u.run(src); err != nil {
		t.Fatal(err)
	}
	if f.stopped != 0 || !strings.Contains(out.String(), "no daemon ran") {
		t.Fatalf("stopped %d\n%s", f.stopped, out.String())
	}
	fileIs(t, exe, "2.0.0")
}

func TestUpdateCommitWait(t *testing.T) {
	exe, _ := updateSetup(t, "2.0.0")
	u := &updater{commitWait: 10 * time.Second, self: selfFileAt(exe)}
	old := filepath.Join(filepath.Dir(exe), "durablebrowsers.old.exe")
	if err := os.Rename(exe, old); err != nil {
		t.Fatal(err)
	}
	if got := u.commitWaitFor(old); got != 0 {
		t.Errorf("waits %s for its own file", got)
	}
	u.self = nil
	if got := u.commitWaitFor(old); got != 10*time.Second {
		t.Errorf("waits %s for another's file", got)
	}
}

func TestTraySeesItsBinaryReplaced(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "durablebrowsers.exe")
	if err := os.WriteFile(exe, []byte("1"), 0o755); err != nil {
		t.Fatal(err)
	}
	daemon := "1"
	asked := 0
	a := &trayApp{self: selfFileAt(exe),
		binaryVersion: func(p string) (string, error) {
			asked++
			b, err := os.ReadFile(p)
			return string(b), err
		},
		daemonVersion: func(common) (string, bool) { return daemon, true },
	}
	up := trayStatus{Up: true}
	if a.updated(up) {
		t.Fatal("updated before any update")
	}
	old := filepath.Join(dir, "durablebrowsers.old.exe")
	if err := os.Rename(exe, old); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, []byte("2"), 0o755); err != nil {
		t.Fatal(err)
	}
	if a.updated(trayStatus{}) {
		t.Error("restarts while the daemon is down")
	}
	if a.updated(up) {
		t.Error("restarts while a daemon of another version answers")
	}
	daemon = "2"
	if !a.updated(up) {
		t.Error("does not see the binary replaced")
	}
	if asked != 1 {
		t.Errorf("the binary's version was read %d times", asked)
	}
	if err := os.Remove(exe); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(old, exe); err != nil {
		t.Fatal(err)
	}
	if a.updated(up) {
		t.Error("restarts after a rollback")
	}
	if (&trayApp{}).updated(up) {
		t.Error("a tray without its file restarts")
	}
}

func TestUpdateTarget(t *testing.T) {
	exe, _ := updateSetup(t, "2.0.0")
	if got, err := updateTarget(exe); err != nil || got != exe {
		t.Fatalf("target: %s %v", got, err)
	}
	if _, err := updateTarget(filepath.Join(t.TempDir(), "durablebrowsers.exe")); err == nil {
		t.Fatal("a target that is not there was taken")
	}
}
