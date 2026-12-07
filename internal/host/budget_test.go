package host_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/page"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

const noSleep = `"retention":{"idleHibernate":"never"}`

func budgetBench(t *testing.T, f *fakeProcs, budget uint64) *bench {
	t.Helper()
	var b *bench
	b = setupWith(t, 10, t.TempDir(), func(c *host.Config) {
		c.Launch = func(dir string) (host.Browser, error) { return f.add(b, dir) }
		c.Processes = f.holders
		c.ProcessMemory = f.memory
		c.MemoryBudget = budget
	})
	b.set(`{` + noSleep + `}`)
	return b
}

func fourProfiles(b *bench) []store.Session {
	var xs []store.Session
	for _, n := range []string{"p0", "p1", "p2", "p3"} {
		xs = append(xs, b.open(n, "prof-"+n))
		b.later(time.Minute)
	}
	b.later(3 * time.Minute)
	return xs
}

func (b *bench) over() int {
	b.h.ReadMemory()
	return b.h.ApplyBudget()
}

func (b *bench) live(id string) bool { return b.session(id).State == store.StateLive }

func eventsOf(t *testing.T, b *bench, id string) []string {
	t.Helper()
	evs, err := b.st.Events(id, 50)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range evs {
		out = append(out, e.Text)
	}
	return out
}

func TestBudgetSleepsTheLeastRecentlyUsed(t *testing.T) {
	f := newFakeProcs()
	b := budgetBench(t, f, 200<<20)
	xs := fourProfiles(b)
	b.call(xs[0].ID)
	b.later(3 * time.Minute)

	if n := b.over(); n != 2 {
		t.Fatalf("%d sessions slept, want 2 (280 MB down to 140 MB, under 180)", n)
	}
	for i, want := range []bool{true, false, false, true} {
		if b.live(xs[i].ID) != want {
			t.Errorf("session %d live %v, want %v", i, !want, want)
		}
	}
	if _, reason := b.state(xs[1].ID); !strings.Contains(reason, "for memory") || !strings.Contains(reason, "280.0MB") {
		t.Errorf("reason %q", reason)
	}
	var found bool
	for _, e := range eventsOf(t, b, xs[1].ID) {
		if strings.HasPrefix(e, "hibernated: memory over the budget") {
			found = true
			for _, part := range []string{"the daemon", "200.0MB", "used 280.0MB before", "about 210.0MB after", "held 70.0MB"} {
				if !strings.Contains(e, part) {
					t.Errorf("event %q lacks %q", e, part)
				}
			}
		}
	}
	if !found {
		t.Errorf("no event: %v", eventsOf(t, b, xs[1].ID))
	}
	if ev := eventsOf(t, b, xs[2].ID); !strings.Contains(strings.Join(ev, "|"), "used 210.0MB before, about 140.0MB after") {
		t.Errorf("second event: %v", ev)
	}

	if seen := b.call(xs[1].ID); !seen.Woke {
		t.Error("the call on the session that slept did not wake it")
	}
}

func TestBudgetHysteresis(t *testing.T) {
	f := newFakeProcs()
	b := budgetBench(t, f, 300<<20)
	xs := fourProfiles(b)
	if n := b.over(); n != 0 {
		t.Fatalf("280 MB of 300: %d slept", n)
	}
	f.set(f.browsers[3].pid, 90<<20)
	if n := b.over(); n != 1 || b.live(xs[0].ID) {
		t.Fatalf("320 MB of 300: %d slept, first live %v; one sleep takes it to 250, under 270", n, b.live(xs[0].ID))
	}
	f.set(f.browsers[1].pid, 90<<20)
	if n := b.over(); n != 0 {
		t.Fatalf("290 MB of 300: %d slept", n)
	}
	f.set(f.browsers[1].pid, 130<<20)
	if n := b.over(); n != 1 || b.live(xs[1].ID) {
		t.Fatalf("310 MB of 300: %d slept", n)
	}
	if n := b.over(); n != 0 {
		t.Fatalf("at the next reading: %d slept", n)
	}
}

func TestBudgetActsOnTheMemoryTimer(t *testing.T) {
	f := newFakeProcs()
	b := budgetBench(t, f, 100<<20)
	xs := fourProfiles(b)
	b.h.StartMemory()
	b.clock.Advance(5 * time.Second)
	waitFor(t, "the timer puts sessions to sleep", func() bool { return !b.live(xs[0].ID) && !b.live(xs[1].ID) && !b.live(xs[2].ID) })
	if !b.live(xs[3].ID) {
		t.Error("the last session slept too")
	}
}

// What never sleeps for memory: a session whose last call was not evictAfterIdle ago, one under a
// call, one watched, one in a hand-off, one the owner controls or keeps, one a hook holds (the open
// door), and one without a profile.
func TestBudgetLeavesAloneWhatMustNotSleep(t *testing.T) {
	cases := []struct {
		name string
		hold func(t *testing.T, b *bench, x store.Session) (undo func())
	}{
		{"watched", func(t *testing.T, b *bench, x store.Session) func() {
			stop, _, err := b.h.WatchAs(host.Everywhere(), x.ID, 480, true, func([]byte) {})
			if err != nil {
				t.Fatal(err)
			}
			return stop
		}},
		{"handoff", func(t *testing.T, b *bench, x store.Session) func() { b.raise(x.ID, "sign in"); return func() {} }},
		{"owner control", func(t *testing.T, b *bench, x store.Session) func() {
			if err := b.h.SetControl(host.Everywhere(), x.ID, host.ControlYou); err != nil {
				t.Fatal(err)
			}
			return func() {}
		}},
		{"kept", func(t *testing.T, b *bench, x store.Session) func() {
			if err := b.st.SetKeep(x.ID, true); err != nil {
				t.Fatal(err)
			}
			return func() {}
		}},
		{"held by a hook", func(t *testing.T, b *bench, x store.Session) func() {
			b.h.HoldFromBudget(func(id string) bool { return id == x.ID })
			return func() {}
		}},
		{"a call runs", func(t *testing.T, b *bench, x store.Session) func() {
			release := make(chan struct{})
			started := make(chan struct{})
			done := make(chan struct{})
			go func() {
				defer close(done)
				_ = b.h.Do(context.Background(), host.Everywhere(), x.ID, "browser_snapshot", func(context.Context, *page.Page, bool) error {
					close(started)
					<-release
					return nil
				})
			}()
			<-started
			return func() { close(release); <-done }
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFakeProcs()
			b := budgetBench(t, f, 200<<20)
			xs := fourProfiles(b)
			undo := c.hold(t, b, xs[0])
			defer undo()
			b.over()
			if !b.live(xs[0].ID) {
				t.Errorf("the oldest session slept although it is %s", c.name)
			}
			if b.live(xs[1].ID) {
				t.Error("the next one did not sleep in its place")
			}
		})
	}
}

func TestBudgetWaitsForEvictAfterIdle(t *testing.T) {
	f := newFakeProcs()
	b := budgetBench(t, f, 100<<20)
	xs := []store.Session{b.open("a", "pa")}
	b.later(time.Second)
	xs = append(xs, b.open("b", "pb"))
	b.later(time.Minute)
	if n := b.over(); n != 0 {
		t.Fatalf("%d slept a minute after their use", n)
	}
	b.later(90 * time.Second)
	if n := b.over(); n != 1 || b.live(xs[0].ID) {
		t.Fatalf("%d slept after 2.5 minutes", n)
	}
}

// A session without a profile is skipped, never closed: the profile session that is idle sleeps
// instead, and when there is none nothing is closed.
func TestBudgetSkipsSessionsWithoutAProfile(t *testing.T) {
	f := newFakeProcs()
	b := budgetBench(t, f, 100<<20)
	e1 := b.open("e1", "")
	p := b.open("p", "prof")
	b.later(5 * time.Minute)
	b.over()
	if !b.live(e1.ID) {
		t.Errorf("the session without a profile is %s", b.session(e1.ID).State)
	}
	if b.live(p.ID) {
		t.Error("the profile session did not sleep")
	}
	if n := b.over(); n != 0 || !b.live(e1.ID) {
		t.Errorf("with only a session without a profile left: %d slept, it is %s", n, b.session(e1.ID).State)
	}
}

func TestBudgetOfAWorkspace(t *testing.T) {
	f := newFakeProcs()
	b := budgetBench(t, f, 10<<30)
	other, err := b.st.CreateWorkspace("other", "")
	if err != nil {
		t.Fatal(err)
	}
	open := func(ws, client, profile string) store.Session {
		x, err := b.h.Open(context.Background(), host.OpenRequest{WorkspaceID: ws, KeyID: "k_" + client, Client: client, Profile: profile, New: true})
		if err != nil {
			t.Fatal(err)
		}
		return x.Session
	}
	o := open(other.ID, "o", "po")
	b.later(time.Minute)
	a0 := open(b.ws, "a0", "pa0")
	b.later(time.Minute)
	a1 := open(b.ws, "a1", "pa1")
	b.later(5 * time.Minute)
	b.set(`{"limits":{"memoryBudget":"100MB"},` + noSleep + `}`)
	if n := b.over(); n != 1 {
		t.Fatalf("%d slept; the workspace holds 140 MB of 100 MB, 70 is under 90", n)
	}
	if !b.live(o.ID) || b.live(a0.ID) || !b.live(a1.ID) {
		t.Errorf("live: other %v, first %v, second %v", b.live(o.ID), b.live(a0.ID), b.live(a1.ID))
	}
	if ev := strings.Join(eventsOf(t, b, a0.ID), "|"); !strings.Contains(ev, `workspace "default"`) {
		t.Errorf("event %q does not name the workspace", ev)
	}
}

func TestBudgetRecyclesASessionOverItsLimit(t *testing.T) {
	f := newFakeProcs()
	b := budgetBench(t, f, 10<<30)
	b.set(`{"limits":{"maxSessionMemory":"100MB"},` + noSleep + `}`)
	x := b.open("a", "prof")
	b.h.ReadMemory()
	seen, err := b.callSeen(x.ID)
	if err != nil || seen.Recycled != "" {
		t.Fatalf("70 MB under a limit of 100: %q %v", seen.Recycled, err)
	}
	browsers := b.count()
	f.set(f.browsers[0].pid, 300<<20)
	b.h.ReadMemory()
	seen, err = b.callSeen(x.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(seen.Recycled, "memory: it held 320.0MB, over its limit of 100.0MB") {
		t.Fatalf("recycled %q", seen.Recycled)
	}
	if b.count() != browsers+1 {
		t.Errorf("%d browsers, want one more", b.count())
	}
	if !b.hasEvent(x.ID, "recycled: ") {
		t.Errorf("no event: %v", eventsOf(t, b, x.ID))
	}
	if seen, err = b.callSeen(x.ID); err != nil || seen.Recycled != "" {
		t.Errorf("a second call: %q %v", seen.Recycled, err)
	}
	f.mu.Lock()
	delete(f.bytes, f.browsers[0].pid)
	delete(f.bytes, f.browsers[0].pid+1)
	f.mu.Unlock()
	b.later(2 * time.Minute)
	b.h.ReadMemory()
	if seen, err = b.callSeen(x.ID); err != nil || seen.Recycled != "" {
		t.Errorf("a call after a reading of the new browser: %q %v", seen.Recycled, err)
	}
}

// A managed tab over its limit is replaced without draining the shared browser the others are in, also
// in a workspace whose recycleAfter is never.
func TestBudgetRecycleOfATabLeavesItsBrowserAlone(t *testing.T) {
	f := newFakeProcs()
	b := budgetBench(t, f, 10<<30)
	b.set(`{"limits":{"maxSessionMemory":"100MB"},"recycleAfter":"never",` + noSleep + `}`)
	t1 := b.open("t1", "")
	b.open("t2", "")
	f.set(f.browsers[0].pid, 400<<20)
	b.h.ReadMemory()
	seen, err := b.callSeen(t1.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(seen.Recycled, "memory: it held") {
		t.Fatalf("recycled %q", seen.Recycled)
	}
	if n := b.h.DrainingBrowsers(); n != 0 {
		t.Errorf("%d browsers drain", n)
	}
}

func TestNoBudgetNoSleep(t *testing.T) {
	f := newFakeProcs()
	var b *bench
	b = setupWith(t, 10, t.TempDir(), func(c *host.Config) {
		c.Launch = func(dir string) (host.Browser, error) { return f.add(b, dir) }
		c.Processes = f.holders
		c.ProcessMemory = f.memory
		c.MemoryBudget = 1<<64 - 1
	})
	b.set(`{` + noSleep + `}`)
	xs := fourProfiles(b)
	f.set(f.browsers[0].pid, 8<<30)
	if n := b.over(); n != 0 || !b.live(xs[0].ID) {
		t.Errorf("%d slept", n)
	}
}
