package tools

import (
	"strings"
	"testing"
	"time"
)

func (g *rig) failing(tool, args string) string {
	g.t.Helper()
	res := g.call(tool, args)
	if !res.IsError {
		g.t.Fatalf("%s %s: %s", tool, args, res.Text)
	}
	return res.Text
}

func TestTabsPopupSelectAndClose(t *testing.T) {
	g := newRig(t)
	g.call("browser_navigate", `{"url": "https://shop.test/start"}`)
	g.call("browser_snapshot", `{}`)
	opener := g.tab().ID
	g.mu.Lock()
	fb := g.browsers[0]
	g.mu.Unlock()
	fb.OpenPopup(opener, "https://shop.test/popup/child")

	var res *Result
	for i := 0; i < 100; i++ { // the browser's report may come after the click
		res = g.call("browser_click", `{"ref": "e2"}`)
		if strings.Contains(res.Text, "a new tab opened: t2 https://shop.test/popup/child") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(res.Text, "a new tab opened: t2 https://shop.test/popup/child") {
		t.Fatalf("the click's answer does not say a tab opened:\n%s", res.Text)
	}
	if strings.Contains(res.Text, "tab t1") && !strings.Contains(res.Text, "(2 open)") {
		t.Errorf("head of a session with two tabs:\n%s", res.Text)
	}

	list := g.call("browser_tabs", `{}`)
	if list.IsError || !strings.Contains(list.Text, "> t1 ") || !strings.Contains(list.Text, "  t2 ") ||
		!strings.Contains(list.Text, "https://shop.test/popup/child") {
		t.Fatalf("list:\n%s", list.Text)
	}
	if len(list.Text) > 400 {
		t.Errorf("a list of two tabs is %d characters", len(list.Text))
	}

	sel := g.call("browser_tabs", `{"action": "select", "tab": "t2"}`)
	if sel.IsError || !strings.Contains(sel.Text, "selected t2") || !strings.Contains(sel.Text, "tab t2 (2 open)") || !strings.Contains(sel.Text, "[ref=t2e2]") {
		t.Fatalf("select:\n%s", sel.Text)
	}
	if sel.Address != "https://shop.test/popup/child" {
		t.Errorf("the answer's address is %q", sel.Address)
	}
	// Calls act on the pop-up now: its snapshot, and a click in it.
	if click := g.call("browser_click", `{"ref": "t2e2"}`); click.IsError || !strings.Contains(click.Text, "tab t2") {
		t.Errorf("click in the pop-up:\n%s", click.Text)
	}
	var clicked bool
	for _, tab := range fb.Tabs() {
		if tab.ID != opener && len(tab.Clicks) > 0 {
			clicked = true
		}
	}
	if !clicked {
		t.Error("the click did not reach the pop-up")
	}

	cl := g.call("browser_tabs", `{"action": "close", "tab": "t2"}`)
	if cl.IsError || !strings.Contains(cl.Text, "closed t2, back on t1") || !strings.Contains(cl.Text, "shop.test/start") || strings.Contains(cl.Text, "(2 open)") {
		t.Fatalf("close:\n%s", cl.Text)
	}
}

func TestTabsRefsDoNotCrossASwitch(t *testing.T) {
	g := newRig(t)
	g.call("browser_navigate", `{"url": "https://shop.test/start"}`)
	opened := g.call("browser_tabs", `{"action": "open", "url": "https://other.test/"}`)
	if opened.IsError || !strings.Contains(opened.Text, "opened t2") || !strings.Contains(opened.Text, "[ref=t2e2]") {
		t.Fatalf("open:\n%s", opened.Text)
	}
	g.mu.Lock()
	fb := g.browsers[0]
	g.mu.Unlock()
	tab, ok := fb.TabAt("https://other.test/")
	if !ok {
		t.Fatal("no tab at the address")
	}
	fb.CloseTab(tab.ID) // the page closed itself: t1 is selected again
	for i := 0; i < 100; i++ {
		if res := g.call("browser_tabs", `{}`); strings.Contains(res.Text, "> t1") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	res := g.call("browser_click", `{"ref": "e2"}`)
	if !res.IsError || !strings.Contains(res.Text, "take a new snapshot") {
		t.Errorf("a ref of the tab that went, in the one that is back:\n%s", res.Text)
	}
	if res := g.call("browser_snapshot", `{}`); !strings.Contains(res.Text, "[ref=e2]") {
		t.Errorf("snapshot:\n%s", res.Text)
	}
	if res := g.call("browser_click", `{"ref": "e2"}`); res.IsError {
		t.Errorf("click after a snapshot:\n%s", res.Text)
	}
}

func TestTabsErrors(t *testing.T) {
	g := newRig(t)
	g.call("browser_navigate", `{"url": "https://shop.test/start"}`)
	if text := g.failing("browser_tabs", `{"action": "select", "tab": "t7"}`); !strings.Contains(text, "no tab") {
		t.Errorf("an unknown tab: %s", text)
	}
	if text := g.failing("browser_tabs", `{"action": "select"}`); !strings.Contains(text, "needs a tab") {
		t.Errorf("select without a tab: %s", text)
	}
	if text := g.failing("browser_tabs", `{"action": "close", "tab": "t1"}`); !strings.Contains(text, "only tab") {
		t.Errorf("closing the only tab: %s", text)
	}
	if text := g.failing("browser_tabs", `{"action": "bury"}`); !strings.Contains(text, "list, open, select or close") {
		t.Errorf("an unknown action: %s", text)
	}
	// An address the rules refuse is refused for a new tab too.
	if text := g.failing("browser_tabs", `{"action": "open", "url": "javascript:alert(1)"}`); text == "" {
		t.Error("javascript: opened in a tab")
	}
}

// The log keeps the structure of a tabs call: the action and the tab's id, an address only as its origin.
func TestTabsArgsInTheLog(t *testing.T) {
	got := argsSummary([]byte(`{"action": "open", "url": "https://u:p@shop.test/a?x=1", "tab": "t2", "session": "s_abc"}`))
	want := "action=open session=s_abc tab=t2 url=https://shop.test"
	if got != want {
		t.Errorf("log %q, want %q", got, want)
	}
	if got := argsSummary([]byte(`{"tab": "see https://u:p@x.test"}`)); strings.Contains(got, "x.test") {
		t.Errorf("a tab that is no id was shown: %q", got)
	}
}
