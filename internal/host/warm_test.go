package host_test

import (
	"slices"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/host"
)

func quit(fb *browser) bool {
	select {
	case <-fb.Exited():
		return true
	default:
		return false
	}
}

func (b *bench) pool() []int { return b.h.SharedBrowsers() }

func (b *bench) look() {
	b.t.Helper()
	if !host.LookNow(b.h) {
		b.t.Fatal("no keeper runs")
	}
}

func TestWarmBrowserIsKeptReadyAndUsed(t *testing.T) {
	b := setupWith(t, 10, t.TempDir(), sharedOf(2))
	b.set(noIdle)
	if b.count() != 0 {
		t.Fatalf("a browser before the keeper started: %d", b.count())
	}
	b.h.StartWarm()
	b.look()
	if !slices.Equal(b.pool(), []int{0}) || b.count() != 1 {
		t.Fatalf("the warm browser: %d browsers, pool %v", b.count(), b.pool())
	}
	if !guarded(b.browser(0)) {
		t.Error("the warm browser has no guard")
	}
	if contexts(b.browser(0)) != 1 || !slices.Contains(b.browser(0).Calls(), "Target.disposeBrowserContext") {
		t.Errorf("the warm browser was not primed: %v", b.browser(0).Calls())
	}
	b.open("a", "")
	if b.count() != 1 || contexts(b.browser(0)) != 2 {
		t.Fatalf("the session did not open in the warm browser: %d browsers, %d contexts", b.count(), contexts(b.browser(0)))
	}
	b.open("b", "")
	b.look()
	if got := b.pool(); !slices.Equal(got, []int{2, 0}) {
		t.Fatalf("after the first is full: pool %v", got)
	}
	b.open("c", "")
	b.look()
	if b.count() != 2 || contexts(b.browser(1)) != 2 || !slices.Equal(b.pool(), []int{2, 1}) {
		t.Fatalf("the third session: %d browsers, %v", b.count(), b.pool())
	}
}

func TestWarmBrowserIsReplacedAfterACrash(t *testing.T) {
	b := setup(t, 10)
	b.h.StartWarm()
	b.look()
	b.clock.Advance(time.Minute)
	b.browser(0).Crash()
	waitFor(t, "a new warm browser", func() bool { return b.count() == 2 && slices.Equal(b.pool(), []int{0}) })

	// At once again: a Chrome that crashes as it starts is not started in a loop.
	b.browser(1).Crash()
	waitFor(t, "the crash seen", func() bool { return len(b.pool()) == 0 })
	if b.count() != 2 {
		t.Fatalf("started again at once after a crash at its start: %d browsers", b.count())
	}
	b.clock.Advance(5 * time.Second)
	b.look()
	if b.count() != 3 || !slices.Equal(b.pool(), []int{0}) {
		t.Fatalf("after the wait: %d browsers, pool %v", b.count(), b.pool())
	}
	b.browser(2).Crash()
	waitFor(t, "the second crash seen", func() bool { return len(b.pool()) == 0 })
	b.clock.Advance(5 * time.Second)
	b.look()
	if b.count() != 3 {
		t.Fatalf("the second wait did not double: %d browsers", b.count())
	}
	b.clock.Advance(5 * time.Second)
	b.look()
	if b.count() != 4 {
		t.Fatalf("after the doubled wait: %d browsers", b.count())
	}
}

// Only the kept browser's own life forgives the failures: an old browser that sessions fill does not,
// or a Chrome that crashes at its start would be started every 5 s for ever.
func TestWarmBrowserFailuresAreForgivenOnlyByItsOwnLife(t *testing.T) {
	b := setupWith(t, 10, t.TempDir(), sharedOf(1))
	b.set(noIdle)
	b.h.StartWarm()
	b.look()
	b.open("a", "")
	b.look()
	if b.count() != 2 {
		t.Fatalf("%d browsers", b.count())
	}
	b.clock.Advance(time.Minute)
	b.browser(1).Crash()
	waitFor(t, "browser 2", func() bool { return b.count() == 3 && slices.Equal(b.pool(), []int{1, 0}) })
	b.browser(2).Crash()
	waitFor(t, "the crash seen", func() bool { return slices.Equal(b.pool(), []int{1}) })
	b.clock.Advance(5 * time.Second)
	b.look()
	if b.count() != 4 {
		t.Fatalf("after 5 s: %d browsers", b.count())
	}
	b.browser(3).Crash()
	waitFor(t, "the crash seen", func() bool { return slices.Equal(b.pool(), []int{1}) })
	b.clock.Advance(5 * time.Second)
	b.look()
	if b.count() != 4 {
		t.Fatalf("an old full browser forgave the failures: %d browsers", b.count())
	}
	b.clock.Advance(5 * time.Second)
	b.look()
	if b.count() != 5 {
		t.Fatalf("after 10 s: %d browsers", b.count())
	}
}

// A kept browser nobody uses that is due for recycling is replaced on the keeper's own look, so that
// no session waits for the drain.
func TestWarmBrowserIsRecycledWhileIdle(t *testing.T) {
	b := setup(t, 10)
	b.h.StartWarm()
	b.look()
	b.clock.Advance(12*time.Hour + time.Minute)
	b.look()
	if b.count() != 2 || !quit(b.browser(0)) || !slices.Equal(b.pool(), []int{0}) {
		t.Fatalf("%d browsers, the old one ended %v, pool %v", b.count(), quit(b.browser(0)), b.pool())
	}
}

func TestWarmBrowserReplacesADueOneWithSessions(t *testing.T) {
	b := setupWith(t, 10, t.TempDir(), sharedOf(2))
	b.set(noIdle)
	b.h.StartWarm()
	b.look()
	x := b.open("a", "")
	b.clock.Advance(12*time.Hour + time.Minute)
	b.look()
	if b.count() != 2 || !slices.Equal(b.pool(), []int{0}) || b.h.DrainingBrowsers() != 1 || quit(b.browser(0)) {
		t.Fatalf("%d browsers, pool %v, draining %d, the old one ended %v", b.count(), b.pool(), b.h.DrainingBrowsers(), quit(b.browser(0)))
	}
	b.open("b", "")
	if contexts(b.browser(1)) != 2 || b.count() != 2 {
		t.Fatalf("the next session did not go to the replacement: %d browsers", b.count())
	}
	if err := b.h.Close(host.Everywhere(), x.ID, false, "done"); err != nil {
		t.Fatal(err)
	}
	if !quit(b.browser(0)) {
		t.Error("the drained browser outlived its last session")
	}
}

func TestWarmBrowserEndsSpares(t *testing.T) {
	b := setupWith(t, 10, t.TempDir(), sharedOf(1))
	b.set(noIdle)
	b.h.StartWarm()
	b.look()
	x := b.open("a", "")
	b.look()
	y := b.open("b", "")
	b.look()
	if b.count() != 3 || !slices.Equal(b.pool(), []int{1, 1, 0}) {
		t.Fatalf("%d browsers, pool %v", b.count(), b.pool())
	}
	for _, id := range []string{x.ID, y.ID} {
		if err := b.h.Close(host.Everywhere(), id, false, "done"); err != nil {
			t.Fatal(err)
		}
	}
	b.look()
	if !slices.Equal(b.pool(), []int{0}) || !quit(b.browser(0)) || !quit(b.browser(1)) || quit(b.browser(2)) {
		t.Fatalf("pool %v; ended %v %v %v", b.pool(), quit(b.browser(0)), quit(b.browser(1)), quit(b.browser(2)))
	}
}

func TestWarmBrowserEndsOnStop(t *testing.T) {
	b := setup(t, 10)
	b.h.StartWarm()
	b.look()
	b.h.Shutdown()
	fb := b.browser(0)
	if !quit(fb) {
		t.Fatal("the warm browser outlived the stop")
	}
	select {
	case c := <-fb.asked:
		if !c.deadline || c.err != nil {
			t.Errorf("closed on a context that %v, deadline %v", c.err, c.deadline)
		}
	default:
		t.Error("the warm browser was not asked to close")
	}
	b.h.StartWarm()
	if host.LookNow(b.h) || b.count() != 1 {
		t.Errorf("a keeper or a browser after the stop: %d", b.count())
	}
}

func TestWarmBrowserOff(t *testing.T) {
	b := setup(t, 10)
	b.set(noIdle)
	b.h.StartWarm()
	b.look()
	b.h.SetWarm(false)
	if !quit(b.browser(0)) || len(b.pool()) != 0 || b.h.Warm() {
		t.Fatalf("off: the kept browser ended %v, pool %v", quit(b.browser(0)), b.pool())
	}
	x := b.open("a", "")
	b.look()
	if b.count() != 2 || !slices.Equal(b.pool(), []int{1}) {
		t.Fatalf("off: %d browsers, pool %v", b.count(), b.pool())
	}
	if err := b.h.Close(host.Everywhere(), x.ID, false, "done"); err != nil {
		t.Fatal(err)
	}
	if !quit(b.browser(1)) || len(b.pool()) != 0 {
		t.Fatalf("off: the shared browser outlived its last session, pool %v", b.pool())
	}
	b.look()
	if b.count() != 2 {
		t.Fatalf("off: a browser started: %d", b.count())
	}
	b.h.SetWarm(true)
	b.look()
	if b.count() != 3 || !slices.Equal(b.pool(), []int{0}) {
		t.Fatalf("on again: %d browsers, pool %v", b.count(), b.pool())
	}
}

func TestWarmBrowserCountsInMemory(t *testing.T) {
	f := newFakeProcs()
	b := memoryBench(t, f)
	b.h.StartWarm()
	b.look()
	b.h.ReadMemory()
	if m := b.h.Memory(); m.Total != 70<<20 || len(m.Sessions) != 0 {
		t.Fatalf("idle warm browser: total %d, sessions %v; want 70 MB and none", m.Total, m.Sessions)
	}
}

func TestBudgetEndsTheWarmBrowserFirst(t *testing.T) {
	f := newFakeProcs()
	b := budgetBench(t, f, 100<<20)
	b.h.StartWarm()
	b.look()
	x := b.open("p", "prof")
	b.later(5 * time.Minute)
	if n := b.over(); n != 0 {
		t.Fatalf("%d sessions slept: the warm browser was there to end first", n)
	}
	if !quit(b.browser(0)) || !b.live(x.ID) {
		t.Fatalf("warm browser ended %v, profile session live %v", quit(b.browser(0)), b.live(x.ID))
	}
	b.look()
	if b.count() != 2 {
		t.Fatalf("the keeper started one again near the budget: %d browsers", b.count())
	}
	b.h.SetMemoryBudget(1 << 30)
	b.look()
	if b.count() != 3 || !slices.Equal(b.pool(), []int{0}) {
		t.Fatalf("with room in the budget: %d browsers, pool %v", b.count(), b.pool())
	}
}

func TestNoWarmBrowserWithoutTheKeeper(t *testing.T) {
	b := setup(t, 10)
	if host.LookNow(b.h) || b.count() != 0 {
		t.Fatalf("%d browsers without the keeper", b.count())
	}
}
