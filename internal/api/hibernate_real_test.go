package api_test

import (
	"context"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/page"
)

func (d *daemon) tabOf(id string) page.Tab {
	d.t.Helper()
	var tab page.Tab
	err := d.h.Do(context.Background(), host.Everywhere(), id, "", func(ctx context.Context, p *page.Page, _ bool) error {
		var err error
		tab, err = p.Save(ctx)
		return err
	})
	if err != nil {
		d.t.Fatalf("read the tab: %v", err)
	}
	return tab
}

// A session scrolled halfway down a long page, signed in by a value in sessionStorage, falls asleep when
// nobody calls it and wakes on the next call at the same address and scroll position, with that value, still
// signed in: the page read it as it loaded.
func TestRealIdleWakeKeepsTheTab(t *testing.T) {
	d, site, cs := startReal(t, "worker-1")
	opened := tool(t, cs, false, "browser_open", map[string]any{"profile": "site", "url": site.URL + "/session"})
	id := sessionOf(t, opened)
	if !strings.Contains(opened, `heading "Signed out" [level=1]`) {
		t.Fatalf("the page was not read:\n%s", opened)
	}
	tool(t, cs, false, "browser_type", map[string]any{"ref": refIn(t, opened, `textbox "Name"`), "text": "alice", "submit": true})
	// A click scrolls its element into view: the button is halfway down.
	tool(t, cs, false, "browser_click", map[string]any{"ref": refIn(t, opened, `button "Middle"`)})
	before := d.tabOf(id)
	if before.URL != site.URL+"/session" || before.ScrollY < 2000 || !slices.Contains(before.Storage, [2]string{"login", "alice"}) {
		t.Fatalf("before the sleep: %+v", before)
	}

	d.later(10 * time.Minute)
	if state, reason := d.stateOf(id); state != "hibernated" {
		t.Fatalf("after 10 min without a call: %s (%s)", state, reason)
	}
	d.later(5 * time.Minute)

	// It slept 5 min: it fell asleep 10 min after the last call.
	woke := tool(t, cs, false, "browser_snapshot", nil)
	t.Logf("after the sleep:\n%s", woke)
	if sessionOf(t, woke) != id || !strings.Contains(firstLine(woke), "woke after 5 min asleep; the page was loaded again") {
		t.Errorf("the first line after the sleep: %s", firstLine(woke))
	}
	if !strings.Contains(woke, `heading "Signed in as alice" [level=1]`) {
		t.Errorf("woke signed out:\n%s", woke)
	}
	after := d.tabOf(id)
	if after.URL != before.URL || math.Abs(after.ScrollY-before.ScrollY) > 1 || !slices.Contains(after.Storage, [2]string{"login", "alice"}) {
		t.Errorf("woke at %+v, want %+v", after, before)
	}
}
