package host_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
	"github.com/FichtelSystems/durablebrowsers/internal/chrome"
	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/page"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

func (b *bench) targetOf(id string) string {
	b.t.Helper()
	var target string
	if err := b.h.Do(context.Background(), host.Everywhere(), id, "", func(_ context.Context, p *page.Page, _ bool) error {
		target = p.TargetID()
		return nil
	}); err != nil {
		b.t.Fatal(err)
	}
	return target
}

func (b *bench) wake(id string) (woke bool, url string) {
	b.t.Helper()
	err := b.h.Do(context.Background(), host.Everywhere(), id, "", func(ctx context.Context, p *page.Page, w bool) error {
		woke = w
		url, _, _ = p.Info(ctx)
		return nil
	})
	if err != nil {
		b.t.Fatalf("the call: %v", err)
	}
	return woke, url
}

func (b *bench) waitState(id, state string) store.Session {
	b.t.Helper()
	waitFor(b.t, "the session to be "+state, func() bool { s, _ := b.state(id); return s == state })
	return b.session(id)
}

// A tab of a session's own browser that crashes while the browser lives puts the session to rest: the
// browser is asked to quit, so that it writes its cookies, and the next call wakes the session on its
// page in a new one.
func TestCrashedTabOfItsOwnBrowser(t *testing.T) {
	b := setup(t, 4)
	x := b.open("a", "gitlab")
	b.navigate(x.ID, "https://a.test/inbox")
	first := b.last()
	if !first.CrashTab(b.targetOf(x.ID)) {
		t.Fatal("no such tab")
	}
	got := b.waitState(x.ID, store.StateHibernated)
	if got.Reason != "its tab crashed" || got.URL != "https://a.test/inbox" {
		t.Errorf("after the crash: %+v", got)
	}
	select {
	case <-first.asked:
	default:
		t.Error("the browser whose tab crashed was not asked to quit")
	}
	if woke, url := b.wake(x.ID); !woke || url != "https://a.test/inbox" {
		t.Errorf("the call after the crash: woke %v at %q", woke, url)
	}
	if b.last() == first {
		t.Error("the call woke the session in the browser whose tab crashed")
	}
	if got := b.session(x.ID); got.State != store.StateLive || got.Reason != "" {
		t.Errorf("after waking: %+v", got)
	}
}

func TestCrashedTabOfTheSharedBrowser(t *testing.T) {
	b := setup(t, 4)
	x := b.open("a", "")
	y := b.open("b", "")
	b.navigate(x.ID, "https://a.test/one")
	b.navigate(y.ID, "https://b.test/two")
	shared := b.last()
	shared.CrashTab(b.targetOf(x.ID))
	if got := b.waitState(x.ID, store.StateHibernated); got.Reason != "its tab crashed" {
		t.Errorf("after the crash: %+v", got)
	}
	if got := b.session(y.ID); got.State != store.StateLive {
		t.Errorf("the other session: %+v", got)
	}
	if woke, url := b.wake(y.ID); woke || url != "https://b.test/two" {
		t.Errorf("the other session's call: woke %v at %q", woke, url)
	}
	if woke, url := b.wake(x.ID); !woke || url != "https://a.test/one" {
		t.Errorf("the call after the crash: woke %v at %q", woke, url)
	}
	if b.last() != shared {
		t.Error("a crashed tab started another shared browser")
	}

	shared.CloseTab(b.targetOf(y.ID))
	got := b.waitState(y.ID, store.StateHibernated)
	if got.Reason != "its tab was detached" && got.Reason != "its tab was closed" {
		t.Errorf("after the tab was closed: %+v", got)
	}
	if woke, url := b.wake(y.ID); !woke || url != "https://b.test/two" {
		t.Errorf("the call after the tab was closed: woke %v at %q", woke, url)
	}
}

func TestCrashedTabEndsTheCallOnIt(t *testing.T) {
	b := setup(t, 4)
	x := b.open("a", "gitlab")
	target := b.targetOf(x.ID)
	running := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- b.h.Do(context.Background(), host.Everywhere(), x.ID, "", func(ctx context.Context, _ *page.Page, _ bool) error {
			close(running)
			<-ctx.Done()
			return context.Cause(ctx)
		})
	}()
	<-running
	b.last().CrashTab(target)
	if err := within(t, "the call on the crashed tab", done); !errors.Is(err, host.ErrInterrupted) {
		t.Errorf("the call on the crashed tab: %v", err)
	}
	b.waitState(x.ID, store.StateHibernated)
	if woke, _ := b.wake(x.ID); !woke {
		t.Error("the next call did not wake the session")
	}
}

func TestThreeCrashesFailASession(t *testing.T) {
	b := setup(t, 4)
	x := b.open("a", "gitlab")
	b.navigate(x.ID, "https://a.test/inbox")
	for i := range 2 {
		b.last().Crash()
		b.waitState(x.ID, store.StateHibernated)
		b.later(time.Minute)
		if woke, _ := b.wake(x.ID); !woke {
			t.Fatalf("the call after crash %d did not wake", i+1)
		}
	}
	b.last().SetLog("[1206/101112.131415:FATAL:render_process_host.cc(1)] out of memory")
	b.last().CrashTab(b.targetOf(x.ID))
	got := b.waitState(x.ID, store.StateFailed)
	if !strings.Contains(got.Reason, "3 times in 10 min") || !strings.Contains(got.Reason, "its tab crashed") || !strings.Contains(got.Reason, "out of memory") {
		t.Errorf("the reason: %q", got.Reason)
	}
	if woke, url := b.wake(x.ID); !woke || url != "https://a.test/inbox" {
		t.Errorf("the call after it failed: woke %v at %q", woke, url)
	}
	if got := b.session(x.ID); got.State != store.StateLive {
		t.Errorf("after the call: %+v", got)
	}

	for range 2 {
		b.last().Crash()
		b.waitState(x.ID, store.StateHibernated)
		b.wake(x.ID)
	}
	y := b.open("b", "shop")
	for i := range 3 {
		b.last().Crash()
		if got := b.waitState(y.ID, store.StateHibernated); got.Reason != "the browser ended on its own" {
			t.Fatalf("crash %d: %+v", i+1, got)
		}
		b.later(6 * time.Minute)
		b.wake(y.ID)
	}
}

func TestStartOnAHeldProfileFolder(t *testing.T) {
	var mu sync.Mutex
	var ended []string
	holders := 1
	b := setupWith(t, 4, t.TempDir(), func(c *host.Config) {
		c.LaunchWait = 2 * time.Second
		c.EndHolders = func(dir string) (int, error) {
			mu.Lock()
			defer mu.Unlock()
			ended = append(ended, dir)
			n := holders
			holders = 0
			return n, nil
		}
	})
	tries := 0
	b.setBefore(func(string) error {
		if tries++; tries <= 2 {
			return fmt.Errorf("%w: the pipe closed", chrome.ErrNoAnswer)
		}
		return nil
	})
	x := b.open("a", "gitlab")
	mu.Lock()
	n := len(ended)
	mu.Unlock()
	if tries != 3 || n != 2 || filepath.Base(filepath.Dir(ended[0])) != "profiles" || filepath.Base(ended[0]) != x.ProfileID {
		t.Fatalf("%d starts, ended what holds %v", tries, ended)
	}

	b.navigate(x.ID, "https://a.test/inbox")
	if err := b.h.Close(host.Everywhere(), x.ID, true, "sleep"); err != nil {
		t.Fatal(err)
	}
	tries = 0
	b.setBefore(func(string) error { tries++; return errors.New("no Chrome here") })
	if err := b.h.Do(context.Background(), host.Everywhere(), x.ID, "", idle); err == nil || tries != 1 {
		t.Errorf("a start that failed for another reason: %d tries, %v", tries, err)
	}

	tries = 0
	b.setBefore(func(string) error { tries++; return fmt.Errorf("%w: the pipe closed", chrome.ErrNoAnswer) })
	began := time.Now()
	err := b.h.Do(context.Background(), host.Everywhere(), x.ID, "", idle)
	if err == nil || !strings.Contains(err.Error(), "still held") || tries < 3 || time.Since(began) > 5*time.Second {
		t.Errorf("a folder held for good: %d tries in %s, %v", tries, time.Since(began), err)
	}
	if got := b.session(x.ID); got.State != store.StateHibernated || got.URL != "https://a.test/inbox" {
		t.Errorf("after giving up: %+v", got)
	}
}

// No browser starts on a profile folder while anything still holds it (issue 91): the processes of a
// browser of a killed daemon linger, and a Chrome started while its network service still has the
// cookie database open runs signed out.
func TestNoStartWhileAProfileFolderIsHeld(t *testing.T) {
	var mu sync.Mutex
	lingering := []string{"2 processes of a browser hold it", "1 processes of a browser hold it", "Default/Network/Cookies is open in another process"}
	asks, ends := 0, 0
	stuck := false
	b := setupWith(t, 4, t.TempDir(), func(c *host.Config) {
		c.LaunchWait = 3 * time.Second
		c.Held = func(dir string) (string, error) {
			mu.Lock()
			defer mu.Unlock()
			asks++
			if stuck {
				return "Default/Network/Cookies is open in another process", nil
			}
			if len(lingering) == 0 {
				return "", nil
			}
			why := lingering[0]
			lingering = lingering[1:]
			return why, nil
		}
		c.EndHolders = func(string) (int, error) {
			mu.Lock()
			defer mu.Unlock()
			ends++
			return 0, nil
		}
	})
	starts := 0
	b.setBefore(func(string) error {
		mu.Lock()
		defer mu.Unlock()
		starts++
		if len(lingering) > 0 || stuck {
			t.Errorf("a browser started while its folder was held: %v", lingering)
		}
		return nil
	})
	x := b.open("a", "gitlab")
	mu.Lock()
	if starts != 1 || asks != 4 || ends != 3 {
		t.Errorf("%d starts after %d asks and %d ends", starts, asks, ends)
	}
	mu.Unlock()

	b.navigate(x.ID, "https://a.test/inbox")
	if err := b.h.Close(host.Everywhere(), x.ID, true, "sleep"); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	stuck, starts = true, 0
	mu.Unlock()
	began := time.Now()
	err := b.h.Do(context.Background(), host.Everywhere(), x.ID, "", idle)
	if err == nil || !strings.Contains(err.Error(), "still held") || !strings.Contains(err.Error(), "Cookies is open in another process") || time.Since(began) > 5*time.Second {
		t.Errorf("a folder held for good: after %s, %v", time.Since(began), err)
	}
	mu.Lock()
	if starts != 0 {
		t.Errorf("%d starts on a folder held for good", starts)
	}
	mu.Unlock()
	if got := b.session(x.ID); got.State != store.StateHibernated || got.URL != "https://a.test/inbox" {
		t.Errorf("after giving up: %+v", got)
	}
}

func TestSweepRemovesOnlyOrphanFolders(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ws, err := st.CreateWorkspace("default", "")
	if err != nil {
		t.Fatal(err)
	}
	p, err := st.EnsureProfile(ws.ID, "gitlab")
	if err != nil {
		t.Fatal(err)
	}
	open, err := st.CreateSession(store.Session{WorkspaceID: ws.ID, Kind: store.KindBrowser, State: store.StateHibernated, ProfileID: p.ID})
	if err != nil {
		t.Fatal(err)
	}
	closed, err := st.CreateSession(store.Session{WorkspaceID: ws.ID, Kind: store.KindTab, State: store.StateLive})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetState(closed.ID, store.StateClosed, "done"); err != nil {
		t.Fatal(err)
	}
	mk := func(parts ...string) string {
		path := filepath.Join(append([]string{dir}, parts...)...)
		if err := os.MkdirAll(path, 0o700); err != nil {
			t.Fatal(err)
		}
		return path
	}
	keep := []string{mk("sessions", open.ID), mk("profiles", p.ID), mk("profiles", "p_orphan")}
	gone := []string{mk("pool", "abc"), mk("pool", "def"), mk("sessions", closed.ID), mk("sessions", "s_unknown")}
	note := filepath.Join(dir, "sessions", "note.txt")
	if err := os.WriteFile(note, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	keep = append(keep, note)

	var mu sync.Mutex
	held := map[string]bool{filepath.Join(dir, "sessions", "s_unknown"): true}
	h, err := host.New(host.Config{Addresses: testRule{}, Store: st, DataDir: dir, Clock: host.NewFakeClock(time.Now()),
		Launch: func(string) (host.Browser, error) { return cdptest.New(), nil },
		RemoveAll: func(path string) error {
			mu.Lock()
			defer mu.Unlock()
			if held[path] {
				delete(held, path)
				return errors.New("the folder is in use")
			}
			return os.RemoveAll(path)
		}})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Shutdown()
	for _, path := range gone {
		waitFor(t, "the sweep to remove "+path, func() bool { _, err := os.Stat(path); return os.IsNotExist(err) })
	}
	for _, path := range keep {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("the sweep removed %s: %v", path, err)
		}
	}
}

func TestRestingEphemeralSessionClosesWhenIdle(t *testing.T) {
	b := setup(t, 4)
	x := b.open("a", "")
	b.navigate(x.ID, "https://a.test/one")
	b.last().CrashTab(b.targetOf(x.ID))
	b.waitState(x.ID, store.StateHibernated)
	b.later(9 * time.Minute)
	if state, _ := b.state(x.ID); state != store.StateHibernated {
		t.Fatalf("before its idle time: %s", state)
	}
	b.later(time.Minute)
	b.waitState(x.ID, store.StateClosed)
	if state, reason := b.state(x.ID); state != store.StateClosed || reason != "nobody used it for 10m" {
		t.Errorf("after its idle time: %s %q", state, reason)
	}

	// A workspace that never put it to sleep, and then does: the next call closes it rather than wake it.
	b.set(`{"retention": {"idleHibernate": "never"}}`)
	y := b.open("b", "")
	b.navigate(y.ID, "https://b.test/two")
	b.last().CrashTab(b.targetOf(y.ID))
	b.waitState(y.ID, store.StateHibernated)
	b.later(30 * time.Minute)
	if state, _ := b.state(y.ID); state != store.StateHibernated {
		t.Fatalf("in a workspace that never puts sessions to sleep: %s", state)
	}
	b.set(`{"retention": {"idleHibernate": "20m"}}`)
	if err := b.h.Do(context.Background(), host.Everywhere(), y.ID, "", idle); !errors.Is(err, host.ErrClosed) {
		t.Errorf("a call on it after its idle time: %v", err)
	}
	if state, _ := b.state(y.ID); state != store.StateClosed {
		t.Errorf("after the call: %s", state)
	}

	z := b.open("c", "gitlab")
	b.last().Crash()
	b.waitState(z.ID, store.StateHibernated)
	b.later(time.Hour)
	if state, _ := b.state(z.ID); state != store.StateHibernated {
		t.Errorf("a profile session at rest: %s", state)
	}
}

func TestLateWatchSparesTheNewRuntime(t *testing.T) {
	b := setup(t, 4)
	x := b.open("a", "gitlab")
	target := b.targetOf(x.ID)
	seen, release := make(chan struct{}), make(chan struct{})
	defer host.SetGoneSeen(func() {
		close(seen)
		<-release
	})()
	b.last().CrashTab(target)
	<-seen
	inFn, finish := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	var woke bool
	go func() {
		done <- b.h.Do(context.Background(), host.Everywhere(), x.ID, "", func(ctx context.Context, _ *page.Page, w bool) error {
			woke = w
			close(inFn)
			select {
			case <-finish:
				return nil
			case <-ctx.Done():
				return context.Cause(ctx)
			}
		})
	}()
	<-inFn
	close(release)
	time.Sleep(100 * time.Millisecond)
	close(finish)
	if err := within(t, "the call", done); err != nil || !woke {
		t.Errorf("the call on the new runtime: woke %v, %v", woke, err)
	}
	if got := b.session(x.ID); got.State != store.StateLive {
		t.Errorf("after the call: %+v", got)
	}
}
