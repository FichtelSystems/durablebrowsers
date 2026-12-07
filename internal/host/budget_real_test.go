package host_test

import (
	"context"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/chrome"
	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/page"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

// The memory is the real private working set of real browsers, read by chrome.Holders on the test's
// data folder; the host's clock is turned past evictAfterIdle between the sessions.
func TestRealMemoryBudget(t *testing.T) {
	if os.Getenv("DURABLEBROWSERS_REAL_CHROME") == "" {
		t.Skip("set DURABLEBROWSERS_REAL_CHROME=1 to start a real browser")
	}
	rows := rowsPage(t)
	dir := t.TempDir()
	var mu sync.Mutex
	launched := 0
	b := setupWith(t, 8, dir, func(c *host.Config) {
		c.MemoryBudget = 100 << 30
		c.Launch = func(dir string) (host.Browser, error) {
			p, err := chrome.Launch(chrome.Options{UserDataDir: dir})
			if err != nil {
				return nil, err
			}
			mu.Lock()
			launched++
			mu.Unlock()
			return realChrome{p}, nil
		}
	})
	b.set(`{"retention":{"idleHibernate":"never"}}`)

	mb := func(n uint64) float64 { return float64(n) / (1 << 20) }
	var ids []string
	open := func(i int) {
		x := b.open("c"+string(rune('0'+i)), "budget"+string(rune('0'+i)))
		b.navigate(x.ID, rows)
		ids = append(ids, x.ID)
		b.later(time.Minute)
	}
	for i := range 3 {
		open(i)
	}
	b.later(3 * time.Minute)
	b.h.ReadMemory()
	m := b.h.Memory()
	var held uint64
	for i, id := range ids {
		if m.Sessions[id] == 0 {
			t.Fatalf("session %d has no memory", i)
		}
		held += m.Sessions[id]
		t.Logf("session %d holds %.0f MB", i, mb(m.Sessions[id]))
	}
	budget := held / 3 * 7 / 2
	b.h.SetMemoryBudget(budget)
	if n := b.h.ApplyBudget(); n != 0 {
		t.Fatalf("three sessions, %.0f MB of a budget of %.0f MB: %d slept", mb(m.Total), mb(budget), n)
	}

	open(3)
	b.later(3 * time.Minute)
	b.h.ReadMemory()
	before := b.h.Memory()
	// The budget is now set from what the four hold: over it by half of the first, so that the first
	// asleep is room enough and nothing asleep is not.
	if before.Sessions[ids[0]] == 0 {
		t.Fatal("the first session has no memory")
	}
	budget = before.Total - before.Sessions[ids[0]]/2
	b.h.SetMemoryBudget(budget)
	n := b.h.ApplyBudget()
	t.Logf("four sessions hold %.0f MB (the browsers %.0f MB) against a budget of %.0f MB; %d put to sleep", mb(sum(before, ids)), mb(before.Total), mb(budget), n)
	if n != 1 {
		t.Fatalf("%d slept, want the first", n)
	}
	for i, id := range ids {
		if live := b.session(id).State == store.StateLive; live != (i != 0) {
			t.Errorf("session %d live %v", i, live)
		}
	}
	reason := b.session(ids[0]).Reason
	t.Logf("its reason: %s", reason)
	if !strings.Contains(reason, "for memory") {
		t.Errorf("reason %q", reason)
	}
	for _, e := range eventsOf(t, b, ids[0]) {
		if strings.HasPrefix(e, "hibernated: memory") {
			t.Logf("its event: %s", e)
		}
	}
	var after host.Memory
	deadline := time.Now().Add(20 * time.Second)
	for b.h.ReadMemory(); time.Now().Before(deadline); b.h.ReadMemory() {
		if after = b.h.Memory(); after.Total < before.Total {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	t.Logf("the browsers hold %.0f MB after (%.0f MB before), under nine tenths of the budget (%.0f MB): %v", mb(after.Total), mb(before.Total), mb(budget/10*9), after.Total <= budget/10*9)

	woke := 0
	for round := range 2 {
		for i, id := range ids {
			b.later(3 * time.Minute)
			var title string
			var seen host.Seen
			err := b.h.Call(context.Background(), host.Everywhere(), id, "browser_snapshot", store.Actor{KeyID: "k_a", Client: "a"}, func(ctx context.Context, p *page.Page, s host.Seen) error {
				seen = s
				snap, err := p.Snapshot(ctx, page.SnapshotOptions{})
				title = snap.Text
				return err
			})
			if err != nil {
				t.Fatalf("round %d, call on session %d: %v", round, i, err)
			}
			if !strings.Contains(title, "Row number 5") && !strings.Contains(title, "Rows") {
				t.Errorf("round %d, session %d answered %.80q", round, i, title)
			}
			if seen.Woke {
				woke++
			}
			b.h.ReadMemory()
			if n := b.h.ApplyBudget(); n > 0 {
				t.Logf("round %d: after the call on session %d, %d more put to sleep", round, i, n)
			}
		}
	}
	if woke == 0 {
		t.Error("no call woke a session")
	}
	final := 0
	for _, id := range ids {
		if b.session(id).State == store.StateLive {
			final++
		}
	}
	t.Logf("%d calls woke a session; %d of 4 live at the end; %d browsers started", woke, final, launched)
}

func sum(m host.Memory, ids []string) uint64 {
	var s uint64
	for _, id := range ids {
		s += m.Sessions[id]
	}
	return s
}
