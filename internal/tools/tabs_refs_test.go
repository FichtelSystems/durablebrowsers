package tools

import (
	"strings"
	"testing"
	"time"
)

// Both tabs number their refs from 1, and a ref of one tab must not act in the other: t1's button is e2, t2's
// is t2e2, and e2 in t2 says which tab it is from.
func TestTabsRefsDoNotCollideAcrossTabs(t *testing.T) {
	g := newRig(t)
	home := g.ok("browser_navigate", `{"url": "https://shop.test/start"}`)
	if !strings.Contains(home, `button "Go" [ref=e2]`) {
		t.Fatalf("t1's snapshot has no e2:\n%s", home)
	}
	g.mu.Lock()
	fb := g.browsers[0]
	g.mu.Unlock()
	fb.OpenPopup(g.tab().ID, "https://shop.test/help")
	var list string
	for i := 0; i < 100 && !strings.Contains(list, "  t2 "); i++ {
		list = g.ok("browser_tabs", `{}`)
		time.Sleep(10 * time.Millisecond)
	}
	sel := g.ok("browser_tabs", `{"action": "select", "tab": "t2"}`)
	if !strings.Contains(sel, `button "Go" [ref=t2e2]`) || strings.Contains(sel, "[ref=e") {
		t.Fatalf("t2's snapshot:\n%s", sel)
	}
	// The ref from t1's old snapshot does not act here.
	res := g.call("browser_click", `{"ref": "e2"}`)
	if !res.IsError || !strings.Contains(res.Text, "ref e2 is from tab t1: select it with browser_tabs or take a new snapshot") {
		t.Fatalf("e2 in t2:\n%s", res.Text)
	}
	for _, tab := range fb.Tabs() {
		if len(tab.Clicks) > 0 {
			t.Fatalf("a click reached tab %s", tab.ID)
		}
	}
	if res := g.call("browser_click", `{"ref": "t2e2"}`); res.IsError {
		t.Errorf("t2e2 in t2:\n%s", res.Text)
	}
	// And the other way: t2's ref in t1.
	back := g.ok("browser_tabs", `{"action": "select", "tab": "t1"}`)
	if !strings.Contains(back, `button "Go" [ref=e2]`) {
		t.Fatalf("t1 again:\n%s", back)
	}
	if res := g.call("browser_click", `{"ref": "t2e2"}`); !res.IsError || !strings.Contains(res.Text, "is from tab t2") {
		t.Errorf("t2e2 in t1:\n%s", res.Text)
	}
	// A log line shows a prefixed ref as a ref.
	if got := argsSummary([]byte(`{"ref": "t2e2"}`)); got != "ref=t2e2" {
		t.Errorf("log %q", got)
	}
}
