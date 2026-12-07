package host_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/page"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

var token = [][2]string{{"token", "t-123"}}

// asleep opens a session on a profile, at an address with a token in its sessionStorage, and puts it
// to sleep with its tab saved.
func (b *bench) asleep(client, profile string) store.Session {
	b.t.Helper()
	x := b.open(client, profile)
	b.navigate(x.ID, "https://a.test/inbox")
	b.last().Edit("T0", func(tab *cdptest.Tab) { tab.ScrollY, tab.Storage = 300, token })
	if err := b.h.Close(host.Everywhere(), x.ID, true, "paused"); err != nil {
		b.t.Fatal(err)
	}
	if b.saved(x.ID) == nil {
		b.t.Fatal("no tab was saved")
	}
	return x
}

func (b *bench) saved(id string) *page.Tab {
	b.t.Helper()
	t, err := b.st.SavedTab(id)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		b.t.Fatal(err)
	}
	var tab page.Tab
	if err := json.Unmarshal([]byte(t.Tab), &tab); err != nil {
		b.t.Fatal(err)
	}
	return &tab
}

func (b *bench) setFail(fail map[string]string) {
	b.mu.Lock()
	b.fail = fail
	b.mu.Unlock()
}

func (b *bench) setSilent(methods ...string) {
	b.mu.Lock()
	b.silent = methods
	b.mu.Unlock()
}

func TestShutdownWaitsForIdleSleep(t *testing.T) {
	b := setup(t, 4)
	hold := make(chan struct{})
	b.hold = hold
	x := b.open("a", "gitlab")
	b.navigate(x.ID, "https://a.test/inbox")
	fb := b.last()
	fb.Edit("T0", func(tab *cdptest.Tab) { tab.Storage = token })

	slept := make(chan struct{})
	go func() { b.later(10 * time.Minute); close(slept) }()
	select {
	case <-fb.asked:
	case <-time.After(5 * time.Second):
		t.Fatal("the idle sleep never asked the browser to quit")
	}
	stopped := make(chan struct{})
	go func() { b.h.Shutdown(); close(stopped) }()
	select {
	case <-stopped:
		t.Fatal("Shutdown returned while an idle sleep held a browser")
	case <-time.After(200 * time.Millisecond):
	}
	close(hold)
	within(t, "Shutdown", func() <-chan error {
		done := make(chan error, 1)
		go func() { <-stopped; done <- nil }()
		return done
	}())
	<-slept
	if state, reason := b.state(x.ID); state != store.StateHibernated || reason != "nobody used it for 10m" {
		t.Errorf("after the stop: %s (%s)", state, reason)
	}
	if tab := b.saved(x.ID); tab == nil || tab.URL != "https://a.test/inbox" || !slices.Equal(tab.Storage, token) {
		t.Errorf("the saved tab after the stop: %+v", tab)
	}
}

func TestFailedWakeKeepsTheTab(t *testing.T) {
	b := setup(t, 4)
	x := b.asleep("a", "gitlab")

	b.setFail(map[string]string{"Page.navigate": "net::ERR_CONNECTION_REFUSED"})
	if seen := b.call(x.ID); !seen.Woke {
		t.Fatal("the call did not wake the session")
	}
	if tab := b.saved(x.ID); tab == nil || tab.URL != "https://a.test/inbox" {
		t.Fatalf("a wake that did not load dropped the tab: %+v", tab)
	}
	if err := b.h.Close(host.Everywhere(), x.ID, true, "paused"); err != nil {
		t.Fatal(err)
	}
	if tab := b.saved(x.ID); tab == nil || tab.URL != "https://a.test/inbox" || !slices.Equal(tab.Storage, token) {
		t.Fatalf("a blank page replaced the saved tab: %+v", tab)
	}

	b.setFail(nil)
	if seen := b.call(x.ID); !seen.Woke {
		t.Fatal("the next call did not wake the session")
	}
	if tab, ok := b.last().TabAt("https://a.test/inbox"); !ok || tab.ScrollY != 300 || !slices.Equal(tab.Storage, token) {
		t.Errorf("woke at %+v (found %v)", tab, ok)
	}
	if tab := b.saved(x.ID); tab != nil {
		t.Errorf("the tab is still saved after a wake that loaded: %+v", tab)
	}
}

func TestCloseDuringWakeKeepsTheTab(t *testing.T) {
	b := setup(t, 4)
	x := b.asleep("a", "gitlab")
	launched := len(b.browsers)

	b.setSilent("Page.navigate")
	called := make(chan error, 1)
	go func() {
		called <- b.h.Do(context.Background(), host.Everywhere(), x.ID, "", func(context.Context, *page.Page, bool) error { return nil })
	}()
	waitFor(t, "the wake to load its page", func() bool {
		b.mu.Lock()
		defer b.mu.Unlock()
		return len(b.browsers) > launched && slices.Contains(b.browsers[len(b.browsers)-1].Calls(), "Page.navigate")
	})
	if err := b.h.Close(host.Everywhere(), x.ID, true, "paused by the owner"); err != nil {
		t.Fatal(err)
	}
	if err := within(t, "the wake", called); !errors.Is(err, host.ErrInterrupted) {
		t.Errorf("the wake that was closed: %v", err)
	}
	if live, _ := b.h.LiveCount(); live != 0 {
		t.Errorf("%d live after the close", live)
	}
	if state, _ := b.state(x.ID); state != store.StateHibernated {
		t.Errorf("after the close: %s", state)
	}
	if tab := b.saved(x.ID); tab == nil || !slices.Equal(tab.Storage, token) {
		t.Fatalf("the close during the wake dropped the tab: %+v", tab)
	}

	b.setSilent()
	b.call(x.ID)
	if tab, ok := b.last().TabAt("https://a.test/inbox"); !ok || !slices.Equal(tab.Storage, token) {
		t.Errorf("woke at %+v (found %v)", tab, ok)
	}
}

// However a session is closed, its saved tab, tokens and all, goes with it.
func TestEveryCloseForgetsTheTab(t *testing.T) {
	b := setup(t, 4)

	closed := b.asleep("a", "one")
	if err := b.h.Close(host.Everywhere(), closed.ID, false, "done"); err != nil {
		t.Fatal(err)
	}
	trashed := b.asleep("b", "two")
	if err := b.h.TrashProfile(trashed.ProfileID, "trashed"); err != nil {
		t.Fatal(err)
	}
	gone := b.asleep("c", "three")
	if err := b.st.TrashProfile(gone.ProfileID, b.clock.Now().UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if err := b.h.Do(context.Background(), host.Everywhere(), gone.ID, "", func(context.Context, *page.Page, bool) error { return nil }); !errors.Is(err, host.ErrClosed) {
		t.Fatalf("a call on a trashed profile: %v", err)
	}
	other, err := b.st.CreateWorkspace("other", "")
	if err != nil {
		t.Fatal(err)
	}
	o, err := b.h.Open(context.Background(), host.OpenRequest{WorkspaceID: other.ID, KeyID: "k_d", Client: "d", Profile: "four", New: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := b.h.Close(host.Everywhere(), o.ID, true, "paused"); err != nil {
		t.Fatal(err)
	}
	if b.saved(o.ID) == nil {
		t.Fatal("no tab was saved")
	}
	if err := b.st.DeleteWorkspace(other.ID); err != nil {
		t.Fatal(err)
	}
	if err := b.h.Do(context.Background(), host.Everywhere(), o.ID, "", func(context.Context, *page.Page, bool) error { return nil }); !errors.Is(err, host.ErrClosed) {
		t.Fatalf("a call in a deleted workspace: %v", err)
	}

	for _, id := range []string{closed.ID, trashed.ID, gone.ID, o.ID} {
		if state, reason := b.state(id); state != store.StateClosed {
			t.Errorf("%s: %s (%s)", id, state, reason)
		}
		if tab := b.saved(id); tab != nil {
			t.Errorf("%s is closed and keeps its tab: %+v", id, tab)
		}
	}
}

func TestViewerDuringIdleSleep(t *testing.T) {
	b := setup(t, 4)
	x := b.open("a", "gitlab")
	var stop func()
	undo := host.SetIdleChecked(func() {
		var err error
		if stop, _, err = b.h.Watch(host.Everywhere(), x.ID, 480, func([]byte) {}); err != nil {
			t.Errorf("watch: %v", err)
		}
	})
	b.later(10 * time.Minute)
	undo()
	if state, _ := b.state(x.ID); state != store.StateLive {
		t.Fatalf("a session watched at the last moment: %s", state)
	}
	if stop == nil {
		t.Fatal("the hook never ran")
	}
	stop()
	b.later(10 * time.Minute)
	if state, _ := b.state(x.ID); state != store.StateHibernated {
		t.Errorf("10 min after the viewer left: %s", state)
	}
}

func TestNoIdleTimerAfterTheRuntime(t *testing.T) {
	b := setup(t, 4)
	x := b.open("a", "one")
	if n := b.clock.Waiting(); n != 1 {
		t.Fatalf("%d timers for one live session", n)
	}
	if err := b.h.Close(host.Everywhere(), x.ID, false, "done"); err != nil {
		t.Fatal(err)
	}
	if n := b.clock.Waiting(); n != 0 {
		t.Errorf("%d timers after the close", n)
	}

	y := b.open("b", "two")
	b.last().Crash()
	waitFor(t, "the lost runtime to be put to rest", func() bool {
		state, _ := b.state(y.ID)
		return state == store.StateHibernated
	})
	if n := b.clock.Waiting(); n != 0 {
		t.Errorf("%d timers after the browser ended", n)
	}

	b.call(y.ID)
	b.later(10 * time.Minute)
	if state, _ := b.state(y.ID); state != store.StateHibernated {
		t.Fatalf("idle: %s", state)
	}
	if n := b.clock.Waiting(); n != 0 {
		t.Errorf("%d timers after the idle sleep", n)
	}
}

func TestSleptIsUnknownWithoutTab(t *testing.T) {
	b := setup(t, 4)
	x := b.open("a", "gitlab")
	b.last().Crash()
	waitFor(t, "the lost runtime to be put to rest", func() bool {
		state, _ := b.state(x.ID)
		return state == store.StateHibernated
	})
	b.later(time.Hour)
	if seen := b.call(x.ID); !seen.Woke || seen.Slept != 0 {
		t.Errorf("the wake after the crash saw %+v", seen)
	}
}
