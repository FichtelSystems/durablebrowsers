package host_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
	"github.com/FichtelSystems/durablebrowsers/internal/chrome"
	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/page"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

func contextAt(t *testing.T, fb *browser, address string) string {
	t.Helper()
	tab, ok := fb.TabAt(address)
	if !ok {
		t.Fatalf("no tab at %s", address)
	}
	return tab.Context
}

func (b *bench) callSeen(id string) (host.Seen, error) {
	var seen host.Seen
	err := b.h.Call(context.Background(), host.Everywhere(), id, "browser_snapshot", store.Actor{KeyID: "k_a", Client: "a"}, func(_ context.Context, _ *page.Page, s host.Seen) error {
		seen = s
		return nil
	})
	return seen, err
}

func TestDrainedIdleSharedBrowserEnds(t *testing.T) {
	b := setup(t, 4)
	b.set(noIdle)
	x := b.open("a", "")
	old := b.last()
	if err := b.h.Close(host.Everywhere(), x.ID, false, "done"); err != nil {
		t.Fatal(err)
	}
	if asked(old) {
		t.Fatal("the shared browser ended with its last session before it was due")
	}
	b.later(2 * time.Hour)
	b.open("b", "")
	if !asked(old) || b.h.DrainingBrowsers() != 0 || b.count() != 2 {
		t.Errorf("the idle drained browser ended %v; %d drain; %d browsers", asked(old), b.h.DrainingBrowsers(), b.count())
	}
}

// A session without a profile keeps its cookies across a recycle, and the answer and the event say
// that other site data was not kept.
func TestRecycleKeepsCookies(t *testing.T) {
	b := setup(t, 4)
	b.set(noIdle)
	x := b.open("a", "")
	b.navigate(x.ID, "https://a.test/account")
	old := b.last()
	login := cdptest.Cookie{Name: "user", Value: "dw", Domain: "a.test", Path: "/"}
	old.SetCookie(contextAt(t, old, "https://a.test/account"), login)

	b.later(2 * time.Hour)
	seen := b.call(x.ID)
	if !seen.Woke || !strings.Contains(seen.Recycled, "its cookies were kept; other site data was not") {
		t.Errorf("the call after the recycle saw %+v", seen)
	}
	fresh := b.last()
	if fresh == old {
		t.Fatal("not recycled")
	}
	if got := fresh.Cookies(contextAt(t, fresh, "https://a.test/account")); !slices.Contains(got, login) {
		t.Errorf("the new context's cookies: %+v", got)
	}
	if !b.hasEvent(x.ID, "recycled: the browser ran for its 1h; its cookies were kept; other site data was not") {
		t.Error("the event does not say what was kept")
	}
}

// A session of a workspace whose recycleAfter is never is not moved when another workspace's session
// drains the shared browser: it stays on the old browser, which ends with it.
func TestNeverWorkspaceIsNotMoved(t *testing.T) {
	b := setup(t, 6)
	b.set(noIdle)
	other, err := b.st.CreateWorkspace("other", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.st.UpdateWorkspace(other.ID, "", func(string) (string, error) {
		return `{"recycleAfter":"never","retention":{"idleHibernate":"never"}}`, nil
	}); err != nil {
		t.Fatal(err)
	}
	o, err := b.h.Open(context.Background(), host.OpenRequest{WorkspaceID: other.ID, KeyID: "k_w", Client: "w", New: true})
	if err != nil {
		t.Fatal(err)
	}
	w := o.Session
	x := b.open("a", "")
	b.navigate(w.ID, "https://a.test/w")
	old := b.last()

	b.later(2 * time.Hour)
	if seen := b.call(x.ID); !seen.Woke || b.count() != 2 {
		t.Fatalf("x was not recycled: %+v, %d browsers", seen, b.count())
	}
	if b.h.DrainingBrowsers() != 1 {
		t.Fatalf("%d drain", b.h.DrainingBrowsers())
	}
	if seen := b.call(w.ID); seen.Woke || seen.Recycled != "" {
		t.Errorf("the never workspace's session was moved: %+v", seen)
	}
	if _, ok := old.TabAt("https://a.test/w"); !ok || asked(old) {
		t.Errorf("the never session's tab left the old browser, or it ended (%v)", asked(old))
	}
	b.later(48 * time.Hour)
	if seen := b.call(w.ID); seen.Woke {
		t.Error("the never session was moved two days later")
	}
	if err := b.h.Close(host.Everywhere(), w.ID, false, "done"); err != nil {
		t.Fatal(err)
	}
	if !asked(old) || b.h.DrainingBrowsers() != 0 {
		t.Errorf("the old browser ended %v with its last session; %d drain", asked(old), b.h.DrainingBrowsers())
	}
}

func TestRecycleKeepsItsPlace(t *testing.T) {
	b := setup(t, 1)
	b.set(noIdle)
	hold := make(chan struct{})
	b.hold = hold
	x := b.open("a", "gitlab")
	old := b.last()
	b.later(2 * time.Hour)

	called := make(chan error, 1)
	go func() { _, err := b.callSeen(x.ID); called <- err }()
	select {
	case <-old.asked:
	case <-time.After(5 * time.Second):
		t.Fatal("the recycle never asked the old browser to quit")
	}
	if _, err := b.h.Open(context.Background(), host.OpenRequest{WorkspaceID: b.ws, KeyID: "k_z", Client: "z", New: true}); !errors.Is(err, host.ErrBusy) {
		t.Errorf("an open while the recycle held the place: %v", err)
	}
	close(hold)
	if err := within(t, "the recycled call", called); err != nil {
		t.Fatalf("the recycled call: %v", err)
	}
	if live, _ := b.h.LiveCount(); live != 1 {
		t.Errorf("%d live", live)
	}
	if got := b.session(x.ID); got.State != store.StateLive {
		t.Errorf("after the recycle: %s (%s)", got.State, got.Reason)
	}
}

func TestCloseDuringRecycle(t *testing.T) {
	for _, how := range []string{"close", "trash"} {
		t.Run(how, func(t *testing.T) {
			b := setup(t, 4)
			b.set(noIdle)
			hold := make(chan struct{})
			b.hold = hold
			x := b.open("a", "gitlab")
			old := b.last()
			b.later(2 * time.Hour)

			called := make(chan error, 1)
			go func() { _, err := b.callSeen(x.ID); called <- err }()
			select {
			case <-old.asked:
			case <-time.After(5 * time.Second):
				t.Fatal("the recycle never asked the old browser to quit")
			}
			closed := make(chan error, 1)
			go func() {
				if how == "close" {
					closed <- b.h.Close(host.Everywhere(), x.ID, false, "done")
				} else {
					closed <- b.h.TrashProfile(x.ProfileID, "trashed")
				}
			}()
			time.Sleep(50 * time.Millisecond)
			close(hold)
			if err := within(t, "the recycled call", called); !errors.Is(err, host.ErrInterrupted) {
				t.Errorf("the call a close cut short: %v", err)
			}
			if err := within(t, "the close", closed); err != nil {
				t.Fatal(err)
			}
			if b.count() != 1 {
				t.Errorf("%d browsers: a recycle that was closed started one", b.count())
			}
			if live, _ := b.h.LiveCount(); live != 0 {
				t.Errorf("%d live", live)
			}
			if state, reason := b.state(x.ID); state != store.StateClosed {
				t.Errorf("after the close: %s (%s)", state, reason)
			}
		})
	}
}

func TestCrashBeforeRecycle(t *testing.T) {
	b := setup(t, 4)
	b.set(noIdle)
	x := b.open("a", "gitlab")
	b.navigate(x.ID, "https://a.test/inbox")
	old := b.last()
	b.later(2 * time.Hour)
	old.Crash()
	seen := b.call(x.ID)
	if !seen.Woke || seen.Recycled != "" || b.count() != 2 {
		t.Errorf("after the crash: %+v, %d browsers", seen, b.count())
	}
	if b.hasEvent(x.ID, "recycled") || !b.hasEvent(x.ID, "hibernated: the browser ended on its own") {
		t.Error("the crash was taken for a recycle")
	}
	if got := b.session(x.ID); got.State != store.StateLive || got.URL != "https://a.test/inbox" {
		t.Errorf("after the wake: %+v", got)
	}
}

func TestRecycleOnAHeldFolder(t *testing.T) {
	b := setup(t, 4)
	b.set(noIdle)
	x := b.open("a", "gitlab")
	b.navigate(x.ID, "https://a.test/inbox")
	b.last().Edit("T0", func(tab *cdptest.Tab) { tab.Storage = token })
	b.later(2 * time.Hour)

	var tries atomic.Int32
	b.setBefore(func(string) error {
		if tries.Add(1) == 1 {
			return fmt.Errorf("%w: closed", chrome.ErrNoAnswer)
		}
		return nil
	})
	if seen := b.call(x.ID); !seen.Woke {
		t.Errorf("the recycle saw %+v", seen)
	}
	if tries.Load() != 2 {
		t.Errorf("%d launches", tries.Load())
	}
	if tab, ok := b.last().TabAt("https://a.test/inbox"); !ok || !slices.Equal(tab.Storage, token) {
		t.Errorf("woke at %+v (found %v)", tab, ok)
	}
}

func TestFailedRecycleRestsAndCloses(t *testing.T) {
	b := setup(t, 4)
	b.set(`{"recycleAfter":"1h","retention":{"idleHibernate":"3h"}}`)
	x := b.open("a", "")
	b.navigate(x.ID, "https://a.test/x")
	b.later(2 * time.Hour)
	b.call(x.ID)
	b.later(time.Hour)

	b.setBefore(func(string) error { return errors.New("no browser") })
	if _, err := b.callSeen(x.ID); err == nil {
		t.Fatal("a recycle whose browser did not start succeeded")
	}
	if state, reason := b.state(x.ID); state == store.StateLive || state == store.StateClosed || strings.HasPrefix(reason, "recycled: ") {
		t.Fatalf("after the failed recycle: %s (%s)", state, reason)
	}
	b.later(3 * time.Hour)
	if state, reason := b.state(x.ID); state != store.StateClosed {
		t.Errorf("3h after the failed recycle: %s (%s)", state, reason)
	}
}
