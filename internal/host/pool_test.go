package host_test

import (
	"slices"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

func sharedOf(n int) func(*host.Config) {
	return func(c *host.Config) { c.SharedContexts = n }
}

func guarded(fb *browser) bool { return slices.Contains(fb.Calls(), "Fetch.enable") }

func TestSharedBrowsersHoldABoundedNumber(t *testing.T) {
	b := setupWith(t, 10, t.TempDir(), sharedOf(2))
	b.set(noIdle)
	var xs []store.Session
	for _, c := range []string{"a", "b", "c", "d", "e"} {
		xs = append(xs, b.open(c, ""))
	}
	if b.count() != 3 || !slices.Equal(b.h.SharedBrowsers(), []int{2, 2, 1}) {
		t.Fatalf("%d browsers holding %v", b.count(), b.h.SharedBrowsers())
	}
	for i := range 3 {
		if !guarded(b.browser(i)) {
			t.Errorf("shared browser %d has no guard", i)
		}
	}
	if err := b.h.Close(host.Everywhere(), xs[0].ID, false, "done"); err != nil {
		t.Fatal(err)
	}
	if got := b.h.SharedBrowsers(); !slices.Equal(got, []int{1, 2, 1}) {
		t.Fatalf("after a close: %v", got)
	}
	b.open("f", "")
	if contexts(b.browser(0)) != 3 || b.count() != 3 {
		t.Fatalf("the new session did not go to the oldest of the least loaded: %d contexts, %d browsers", contexts(b.browser(0)), b.count())
	}
	b.open("g", "")
	if got := b.h.SharedBrowsers(); !slices.Equal(got, []int{2, 2, 2}) || b.count() != 3 {
		t.Fatalf("%d browsers holding %v", b.count(), got)
	}
	b.open("h", "")
	if got := b.h.SharedBrowsers(); !slices.Equal(got, []int{2, 2, 2, 1}) || b.count() != 4 {
		t.Fatalf("all full: %d browsers holding %v", b.count(), got)
	}
	b.open("i", "mail")
	if got := b.h.SharedBrowsers(); !slices.Equal(got, []int{2, 2, 2, 1}) || b.count() != 5 {
		t.Fatalf("with a profile session: %d browsers holding %v", b.count(), got)
	}
}

// A shared browser that crashes ends only the tabs in it: the sessions of the other one stay live, and
// the sessions that lost theirs wake in a browser that has room, never in the one that ended.
func TestCrashOfOneSharedBrowser(t *testing.T) {
	b := setupWith(t, 10, t.TempDir(), sharedOf(2))
	b.set(noIdle)
	x := b.open("a", "")
	y := b.open("b", "")
	z := b.open("c", "")
	b.navigate(x.ID, "https://a.test/x")
	b.navigate(z.ID, "https://c.test/z")
	first, second := b.browser(0), b.browser(1)
	first.Crash()
	b.waitState(x.ID, store.StateHibernated)
	b.waitState(y.ID, store.StateHibernated)
	if woke, url := b.wake(z.ID); woke || url != "https://c.test/z" {
		t.Fatalf("the session in the other browser: woke %v at %q", woke, url)
	}
	if woke, url := b.wake(x.ID); !woke || url != "https://a.test/x" {
		t.Fatalf("the call after the crash: woke %v at %q", woke, url)
	}
	if contexts(second) != 2 || b.count() != 2 {
		t.Fatalf("the woken session did not go to the browser with room: %d contexts, %d browsers", contexts(second), b.count())
	}
	if woke, _ := b.wake(y.ID); !woke {
		t.Fatal("the second session did not wake")
	}
	if b.count() != 3 || contexts(b.browser(2)) != 1 {
		t.Fatalf("%d browsers: a full one took a third session", b.count())
	}
	if got := b.h.SharedBrowsers(); !slices.Equal(got, []int{2, 1}) {
		t.Errorf("the crashed browser is still placed in: %v", got)
	}
	if !guarded(b.browser(2)) {
		t.Error("the browser started after the crash has no guard")
	}
}

func TestOnlyTheDueSharedBrowserDrains(t *testing.T) {
	b := setupWith(t, 10, t.TempDir(), sharedOf(2))
	b.set(noIdle)
	x := b.open("a", "")
	b.open("b", "")
	b.later(40 * time.Minute)
	y := b.open("c", "")
	if b.count() != 2 {
		t.Fatalf("%d browsers", b.count())
	}
	b.later(30 * time.Minute)
	b.open("d", "")
	old, young := b.browser(0), b.browser(1)
	if b.count() != 2 || contexts(young) != 2 {
		t.Fatalf("the new session did not go to the young browser: %d browsers, %d contexts", b.count(), contexts(young))
	}
	if b.h.DrainingBrowsers() != 1 || asked(old) {
		t.Fatalf("%d drain; the old one ended %v", b.h.DrainingBrowsers(), asked(old))
	}
	if got := b.h.SharedBrowsers(); !slices.Equal(got, []int{2}) {
		t.Fatalf("placed in: %v", got)
	}
	if seen := b.call(x.ID); !seen.Woke {
		t.Errorf("the session in the drained browser did not move: %+v", seen)
	}
	if b.count() != 3 || contexts(b.browser(2)) != 1 {
		t.Fatalf("%d browsers after the move", b.count())
	}
	if seen := b.call(y.ID); seen.Woke {
		t.Error("the session in the young browser moved")
	}
}
