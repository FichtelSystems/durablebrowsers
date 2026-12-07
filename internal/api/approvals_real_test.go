package api_test

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"
)

// The fixture's Buy button under an approval rule, on a real Chrome: the click waits under Needs you, is
// approved over REST and then happens; the next is refused and does not.
func TestRealApprovalHoldsTheBuyButton(t *testing.T) {
	d, site, cs := startReal(t, "worker-1")
	page := tool(t, cs, false, "browser_open", map[string]any{"url": site.URL + "/buy", "motion": "off"})
	id := sessionOf(t, page)
	buy := refIn(t, page, `button "Buy"`)
	u, err := url.Parse(site.URL)
	if err != nil {
		t.Fatal(err)
	}
	owner := d.owner.Token()
	rule := `{"settings": {"approvals": [{"pattern": "` + u.Host + `/buy", "tools": ["browser_click"]}]}}`
	if code := d.call("PATCH", "/api/v1/workspaces/default", owner, json.RawMessage(rule), nil); code != 200 {
		t.Fatalf("set the rule: %d", code)
	}

	got := clickCall(cs, buy)
	ap := d.waitApprovals(1).NeedsYou.Approvals[0]
	if ap.SessionID != id || ap.Tool != "browser_click" || ap.Address != site.URL+"/buy" {
		t.Fatalf("the approval: %+v", ap)
	}
	// The waiting click holds the session's turn, so nothing else reads the page meanwhile; the refused click
	// below shows that a held click does nothing (and this test's clock is a fake one: a wait never times out).
	if code := d.call("POST", "/api/v1/sessions/"+id+"/approval/approve", owner, map[string]string{"id": ap.ID}, nil); code != 204 {
		t.Fatalf("approve: %d", code)
	}
	if text := handoffAnswer(t, got); strings.HasPrefix(text, "isError") || !strings.Contains(text, `clicked button "Buy"`) || !strings.Contains(text, "Bought.") {
		t.Errorf("the approved click:\n%s", text)
	}

	tool(t, cs, false, "browser_navigate", map[string]any{"url": site.URL + "/buy"})
	buy = refIn(t, tool(t, cs, false, "browser_snapshot", nil), `button "Buy"`)
	got = clickCall(cs, buy)
	ap = d.waitApprovals(1).NeedsYou.Approvals[0]
	if code := d.call("POST", "/api/v1/sessions/"+id+"/approval/refuse", owner, map[string]string{"id": ap.ID, "reason": "too dear"}, nil); code != 204 {
		t.Fatalf("refuse: %d", code)
	}
	if text := handoffAnswer(t, got); !strings.HasPrefix(text, "isError") || !strings.Contains(text, "too dear") {
		t.Errorf("the refused click:\n%s", text)
	}
	if now := tool(t, cs, false, "browser_snapshot", nil); strings.Contains(now, "Bought.") {
		t.Errorf("a refused click happened:\n%s", now)
	}
}
