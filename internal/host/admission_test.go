package host_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/page"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

const sleepless = `{"retention": {"idleHibernate": "never"}}`

func (b *bench) openIn(ws, client, profile string, wait time.Duration) (host.Opened, error) {
	ctx := host.WithWait(context.Background(), wait)
	return b.h.Open(ctx, host.OpenRequest{WorkspaceID: ws, KeyID: "k_" + client, Client: client, Profile: profile, New: true})
}

func (b *bench) step(d time.Duration, what string, ok func() bool) {
	b.t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
		if ok() {
			return
		}
		b.clock.Advance(d)
		time.Sleep(3 * time.Millisecond)
	}
	b.t.Fatalf("turned the clock for 10 s and %s did not happen", what)
}

func (b *bench) inLine(n int) []host.Waiting {
	b.t.Helper()
	waitFor(b.t, fmt.Sprintf("%d calls in line", n), func() bool { return len(b.h.Line()) == n })
	return b.h.Line()
}

// Thirty sessions with profiles under a cap of five live: every call of every session answers, the
// line waiting for sessions that sleep to make room, and never more than five are live.
func TestThirtySessionsUnderFiveLive(t *testing.T) {
	b := setup(t, 5)
	b.set(sleepless)
	const sessions, calls = 30, 3
	// The calls wait longer than b.step can turn the fake clock in its 10 s (30 s a turn, a turn at most
	// every 3 ms: under 28 hours), so a call is refused only when the line really refuses it, not because
	// a slow machine let the loop turn the clock past the wait.
	const wait = 1000 * time.Hour
	var wg sync.WaitGroup
	errs := make(chan error, sessions*(calls+1))
	answered := make(chan struct{}, sessions*(calls+1))
	for i := range sessions {
		wg.Go(func() {
			client := fmt.Sprint("c", i)
			o, err := b.openIn(b.ws, client, fmt.Sprint("p", i), wait)
			if err != nil {
				errs <- fmt.Errorf("open %d: %w", i, err)
				return
			}
			answered <- struct{}{}
			by := store.Actor{KeyID: "k_" + client, Client: client}
			for range calls {
				ctx := host.WithWait(context.Background(), wait)
				err := b.h.Call(ctx, host.Everywhere(), o.ID, "browser_snapshot", by, func(context.Context, *page.Page, host.Seen) error { return nil })
				if err != nil {
					errs <- fmt.Errorf("call on %d: %w", i, err)
					return
				}
				answered <- struct{}{}
			}
		})
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	over := false
	b.step(30*time.Second, "every call answered", func() bool {
		if live, _ := b.h.LiveCount(); live > 5 {
			t.Errorf("%d live under a cap of 5", live)
		}
		select {
		case <-done:
			over = true
		default:
		}
		return over
	})
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	if n := len(answered); n != sessions*(calls+1) {
		t.Errorf("%d of %d calls answered", n, sessions*(calls+1))
	}
	open, err := b.st.OpenSessions(b.ws)
	if err != nil {
		t.Fatal(err)
	}
	live, slept := 0, 0
	for _, x := range open {
		switch {
		case x.State == store.StateLive:
			live++
		case x.State == store.StateHibernated && strings.Contains(x.Reason, "make room"):
			slept++
		default:
			t.Errorf("session %s is %s: %s", x.ID, x.State, x.Reason)
		}
	}
	if live > 5 || live+slept != sessions || slept < sessions-5 {
		t.Errorf("%d live and %d asleep for room of %d", live, slept, sessions)
	}
}

func TestRecentSessionIsNotPutToSleep(t *testing.T) {
	b := setup(t, 1)
	b.set(sleepless)
	a := b.open("a", "pa")
	start := b.clock.Now()
	b.later(time.Minute)

	got := make(chan error, 1)
	go func() {
		_, err := b.openIn(b.ws, "b", "pb", 10*time.Minute)
		got <- err
	}()
	line := b.inLine(1)
	if w := line[0]; w.WorkspaceID != b.ws || w.By.Client != "b" || w.Place != 1 || w.Since != b.clock.Now().UnixMilli() || w.Until != w.Since+(10*time.Minute).Milliseconds() {
		t.Errorf("the line: %+v", line)
	}
	for b.clock.Now().Before(start.Add(2*time.Minute - 10*time.Second)) {
		b.later(10 * time.Second)
		time.Sleep(3 * time.Millisecond)
		if state, _ := b.state(a.ID); state != store.StateLive {
			t.Fatalf("a session used %s ago was put to sleep for another", b.clock.Now().Sub(start))
		}
	}
	select {
	case err := <-got:
		t.Fatalf("the caller did not wait: %v", err)
	default:
	}
	b.step(5*time.Second, "the waiting open", func() bool { return len(got) == 1 })
	if err := <-got; err != nil {
		t.Fatalf("the waiting open: %v", err)
	}
	if b.clock.Now().Before(start.Add(2 * time.Minute)) {
		t.Errorf("put to sleep %s after its last use", b.clock.Now().Sub(start))
	}
	b.waitState(a.ID, store.StateHibernated)
	if state, reason := b.state(a.ID); !strings.Contains(reason, "make room") {
		t.Errorf("the idle session: %s %q", state, reason)
	}
	if len(b.h.Line()) != 0 {
		t.Errorf("the line after: %+v", b.h.Line())
	}
}

func TestWorkspacesTakeTurns(t *testing.T) {
	b := setup(t, 1)
	b.set(sleepless)
	other, err := b.st.CreateWorkspace("other", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.st.UpdateWorkspace(other.ID, "", func(string) (string, error) { return sleepless, nil }); err != nil {
		t.Fatal(err)
	}
	held := b.open("h", "ph")
	stop, _, err := b.h.Watch(host.Everywhere(), held.ID, 480, func([]byte) {})
	if err != nil {
		t.Fatal(err)
	}

	order := make(chan string, 6)
	errs := make(chan error, 6)
	enqueue := func(ws, name string, n int) {
		go func() {
			if _, err := b.openIn(ws, name, name, time.Hour); err != nil {
				errs <- fmt.Errorf("%s: %w", name, err)
				return
			}
			order <- name
		}()
		b.inLine(n)
	}
	enqueue(b.ws, "a1", 1)
	enqueue(b.ws, "a2", 2)
	enqueue(b.ws, "a3", 3)
	enqueue(other.ID, "b1", 4)
	enqueue(other.ID, "b2", 5)
	enqueue(other.ID, "b3", 6)
	line := b.h.Line()
	for i, want := range []string{"a1", "b1", "a2", "b2", "a3", "b3"} {
		if line[i].By.Client != want || line[i].Place != i+1 {
			t.Errorf("place %d in line: %+v, want %s", i+1, line[i], want)
		}
	}

	stop()
	if err := b.h.Close(host.Everywhere(), held.ID, true, "made way"); err != nil {
		t.Fatal(err)
	}
	var got []string
	for remaining := 6; remaining > 0; remaining-- {
		b.step(30*time.Second, "the next place given", func() bool { return len(b.h.Line()) < remaining })
		select {
		case err := <-errs:
			t.Fatal(err)
		case name := <-order:
			got = append(got, name)
		case <-time.After(10 * time.Second):
			t.Fatalf("a place was given and its caller did not answer within 10 s; got %v", got)
		}
	}
	if want := "a1 b1 a2 b2 a3 b3"; strings.Join(got, " ") != want {
		t.Errorf("the places went to %v, want %s", got, want)
	}
}

// A watched session, a session the owner holds and an ephemeral one are never put to sleep or closed
// to make room, however long they are idle: the caller waits for its wait and answers busy with its
// place in line.
func TestWhatIsNeverPutToSleepForRoom(t *testing.T) {
	b := setup(t, 3)
	b.set(sleepless)
	watched := b.open("w", "pw")
	stop, _, err := b.h.Watch(host.Everywhere(), watched.ID, 480, func([]byte) {})
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	owners, err := b.h.Open(context.Background(), host.OpenRequest{WorkspaceID: b.ws, Profile: "po", New: true})
	if err != nil {
		t.Fatal(err)
	}
	ephemeral := b.open("e", "")
	b.later(time.Hour)

	got := make(chan error, 1)
	go func() {
		_, err := b.openIn(b.ws, "c", "pc", time.Minute)
		got <- err
	}()
	b.inLine(1)
	b.step(10*time.Second, "the end of the wait", func() bool { return len(got) == 1 })
	err = <-got
	var busy *host.BusyError
	if !errors.Is(err, host.ErrBusy) || !errors.As(err, &busy) || busy.Place != 1 || busy.Waiting != 1 || busy.Waited != time.Minute || busy.Full {
		t.Fatalf("after its wait: %v (%+v)", err, busy)
	}
	if !strings.Contains(err.Error(), "place 1 of 1 in line") {
		t.Errorf("the answer does not say its place: %v", err)
	}
	for _, x := range []store.Session{watched, owners.Session, ephemeral} {
		if state, reason := b.state(x.ID); state != store.StateLive {
			t.Errorf("session %s (key %q, profile %q) was put to rest for room: %s %q", x.ID, x.KeyID, x.ProfileID, state, reason)
		}
	}
	if len(b.h.Line()) != 0 {
		t.Errorf("a caller that gave up is still in line: %+v", b.h.Line())
	}

	_, err = b.openIn(b.ws, "d", "pd", 0)
	if !errors.As(err, &busy) || busy.Place != 1 || busy.Waited != 0 {
		t.Errorf("without a wait: %v", err)
	}
}

func TestWorkspaceCaps(t *testing.T) {
	b := setup(t, 5)
	b.set(`{"limits": {"maxLive": 1, "maxSessions": 3}, "retention": {"idleHibernate": "never"}}`)
	other, err := b.st.CreateWorkspace("other", "")
	if err != nil {
		t.Fatal(err)
	}
	stranger, err := b.openIn(other.ID, "s", "ps", 0)
	if err != nil {
		t.Fatal(err)
	}
	a := b.open("a", "pa")
	_, err = b.openIn(b.ws, "b", "pb", 0)
	var limit *host.LimitError
	if !errors.Is(err, host.ErrBusy) || !errors.As(err, &limit) || limit.Workspace != "default" || limit.Setting != "maxLive" || limit.Used != 1 {
		t.Fatalf("a second live session in a workspace of maxLive 1: %v", err)
	}
	b.later(3 * time.Minute)
	if _, err := b.openIn(b.ws, "b", "pb", time.Minute); err != nil {
		t.Fatalf("with an idle session of its own: %v", err)
	}
	b.waitState(a.ID, store.StateHibernated)
	if state, _ := b.state(stranger.ID); state != store.StateLive {
		t.Errorf("a session of another workspace was put to sleep for a workspace's own cap: %s", state)
	}
	b.later(3 * time.Minute)
	if _, err := b.openIn(b.ws, "c", "pc", time.Minute); err != nil {
		t.Fatal(err)
	}
	_, err = b.openIn(b.ws, "d", "pd", time.Minute)
	if !errors.As(err, &limit) || limit.Setting != "maxSessions" || limit.Workspace != "default" || limit.Used != 3 {
		t.Errorf("a fourth session in a workspace of maxSessions 3: %v", err)
	}
	if _, err := b.st.ProfileByName(b.ws, "pd"); err == nil {
		t.Errorf("a refused session made its profile")
	}
}

func TestFullLine(t *testing.T) {
	b := setup(t, 1)
	b.set(sleepless)
	held := b.open("h", "ph")
	stop, _, err := b.h.Watch(host.Everywhere(), held.ID, 480, func([]byte) {})
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	errs := make(chan error, host.MaxLinePerApp)
	for i := range host.MaxLinePerApp {
		go func() {
			_, err := b.openIn(b.ws, fmt.Sprint("c", i), fmt.Sprint("p", i), time.Hour)
			errs <- err
		}()
	}
	b.inLine(host.MaxLinePerApp)
	_, err = b.openIn(b.ws, "late", "late", time.Hour)
	var busy *host.BusyError
	if !errors.As(err, &busy) || !busy.Full || busy.Waiting != host.MaxLinePerApp || !strings.Contains(err.Error(), "the line is full") {
		t.Fatalf("a call more than the line holds: %v", err)
	}
	b.h.Shutdown()
	for range host.MaxLinePerApp {
		if err := within(t, "a wait at the stop", errs); err == nil {
			t.Error("a wait got a browser from a daemon that stopped")
		}
	}
}
