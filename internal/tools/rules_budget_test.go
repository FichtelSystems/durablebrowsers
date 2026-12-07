package tools

import (
	"fmt"
	"strings"
	"testing"

	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

func TestStoppedRequestsHaveABudgetOfLines(t *testing.T) {
	g := newRig(t)
	g.call("browser_navigate", `{"url": "https://shop.test/"}`)
	g.setSettings(`{"addresses":{"blockedHosts":["*.bad.test"]}}`)
	b := g.browser()
	tab := g.tab()
	const n = 100
	for i := range n {
		b.Request(tab.ID, fmt.Sprintf("https://h%d.bad.test/x", i))
	}
	waitStopped(t, b, n)
	evs, _, err := g.r.store.EventPage(store.EventQuery{WorkspaceID: g.c.WorkspaceID, Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	lines, spent := 0, 0
	for _, e := range evs {
		if e.Kind == store.EventStopped {
			lines++
			if strings.Contains(e.Text, "budget") {
				spent++
			}
		}
	}
	if lines > 22 || spent != 1 {
		t.Errorf("%d lines for %d requests, %d that say the budget is spent", lines, n, spent)
	}
	head, _, _ := strings.Cut(g.call("browser_snapshot", `{}`).Text, "\n")
	if !strings.Contains(head, fmt.Sprintf("stopped %d requests", n)) {
		t.Errorf("the note: %q", head)
	}
}
