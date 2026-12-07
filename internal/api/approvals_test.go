package api_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type approvalState struct {
	NeedsYou struct {
		Approvals []struct {
			ID, WorkspaceID, SessionID, Client, Tool, Address, Rule, What string
			CreatedAt, WaitEndsAt                                         int64
		}
	}
}

func (d *daemon) waitApprovals(n int) approvalState {
	d.t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(3 * time.Millisecond) {
		var s approvalState
		if code := d.call("GET", "/api/v1/state", d.owner.Token(), nil, &s); code != 200 {
			d.t.Fatalf("state: %d", code)
		}
		if len(s.NeedsYou.Approvals) == n {
			return s
		}
	}
	d.t.Fatalf("the state never showed %d approvals", n)
	return approvalState{}
}

func clickCall(cs *mcp.ClientSession, ref string) <-chan string {
	out := make(chan string, 1)
	go func() {
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "browser_click", Arguments: map[string]any{"ref": ref}})
		if err != nil {
			out <- "error: " + err.Error()
			return
		}
		text := ""
		for _, c := range res.Content {
			if tc, ok := c.(*mcp.TextContent); ok {
				text += tc.Text
			}
		}
		if res.IsError {
			text = "isError: " + text
		}
		out <- text
	}()
	return out
}

func (d *daemon) clicks() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	n := 0
	for _, b := range d.browsers {
		for _, t := range b.Tabs() {
			n += len(t.Clicks)
		}
	}
	return n
}

// A click that a rule of the workspace covers waits under Needs you, and happens when the owner approves over
// REST; refused it does not happen and the call's answer says so and why.
func TestApprovalOverREST(t *testing.T) {
	d := start(t, t.TempDir(), false)
	cs := d.agent(d.keyWith("claude", "full"), "worker-1")
	snap := tool(t, cs, false, "browser_navigate", map[string]any{"url": "https://shop.test/buy?x=1"})
	id := sessionOf(t, snap)
	ref := refIn(t, tool(t, cs, false, "browser_snapshot", nil), "button")
	owner := d.owner.Token()
	if code := d.call("PATCH", "/api/v1/workspaces/default", owner,
		json.RawMessage(`{"settings": {"approvals": [{"pattern": "shop.test/buy", "tools": ["browser_click"]}]}}`), nil); code != 200 {
		t.Fatalf("set the rule: %d", code)
	}
	// A workspace key may not lift the rule.
	if code := d.call("PATCH", "/api/v1/workspaces/default", d.key("other"), json.RawMessage(`{"settings": {"approvals": []}}`), nil); code != 403 {
		t.Errorf("a key changed the rules: %d", code)
	}

	got := clickCall(cs, ref)
	ap := d.waitApprovals(1).NeedsYou.Approvals[0]
	if ap.SessionID != id || ap.Tool != "browser_click" || ap.Address != "https://shop.test/buy" || ap.Rule != "shop.test/buy" || ap.Client != "worker-1" ||
		!strings.HasPrefix(ap.ID, "a_") || !strings.Contains(ap.What, "button") {
		t.Fatalf("the approval in the state: %+v", ap)
	}
	if n := d.clicks(); n != 0 {
		t.Fatalf("%d clicks before approval", n)
	}
	byID := func(approval string) map[string]string { return map[string]string{"id": approval} }
	var app struct{ Secret string }
	if code := d.call("POST", "/api/v1/app-keys", owner, map[string]any{"name": "an-app"}, &app); code != 201 {
		t.Fatalf("make an app key: %d", code)
	}
	for who, key := range map[string]string{"a workspace key": d.key("other"), "an app key": app.Secret} {
		if code := d.call("POST", "/api/v1/sessions/"+id+"/approval/approve", key, byID(ap.ID), nil); code != 403 {
			t.Errorf("%s approved: %d", who, code)
		}
	}
	if code := d.call("POST", "/api/v1/sessions/s_nothing/approval/approve", owner, byID(ap.ID), nil); code != 404 {
		t.Errorf("approve on no session: %d", code)
	}
	if code := d.call("POST", "/api/v1/sessions/"+id+"/approval/approve", owner, map[string]string{}, nil); code != 400 {
		t.Errorf("approve without an id: %d", code)
	}
	if code := d.call("POST", "/api/v1/sessions/"+id+"/approval/approve", owner, byID("a_stale000"), nil); code != 409 {
		t.Errorf("approve another call's card: %d", code)
	}
	d.waitApprovals(1)
	if n := d.clicks(); n != 0 {
		t.Fatalf("%d clicks after answers that were refused", n)
	}
	if code := d.call("POST", "/api/v1/sessions/"+id+"/approval/approve", d.login().Value, byID(ap.ID), nil); code != 204 {
		t.Fatalf("approve: %d", code)
	}
	if text := handoffAnswer(t, got); strings.HasPrefix(text, "isError") || !strings.Contains(text, "clicked") {
		t.Errorf("the approved call:\n%s", text)
	}
	d.waitApprovals(0)
	if n := d.clicks(); n != 1 {
		t.Errorf("%d clicks after approval", n)
	}
	if code := d.call("POST", "/api/v1/sessions/"+id+"/approval/approve", owner, byID(ap.ID), nil); code != 404 {
		t.Errorf("approve twice: %d", code)
	}

	got = clickCall(cs, ref)
	ap = d.waitApprovals(1).NeedsYou.Approvals[0]
	if code := d.call("POST", "/api/v1/sessions/"+id+"/approval/refuse", owner, map[string]string{"id": ap.ID, "reason": "not today"}, nil); code != 204 {
		t.Fatalf("refuse: %d", code)
	}
	if text := handoffAnswer(t, got); !strings.HasPrefix(text, "isError") || !strings.Contains(text, "refused") || !strings.Contains(text, "not today") {
		t.Errorf("the refused call:\n%s", text)
	}
	if n := d.clicks(); n != 1 {
		t.Errorf("%d clicks after the refusal", n)
	}

	// A refusal needs no reason.
	got = clickCall(cs, ref)
	ap = d.waitApprovals(1).NeedsYou.Approvals[0]
	if code := d.call("POST", "/api/v1/sessions/"+id+"/approval/refuse", owner, byID(ap.ID), nil); code != 204 {
		t.Fatalf("refuse without a reason: %d", code)
	}
	if text := handoffAnswer(t, got); !strings.Contains(text, "no reason given") {
		t.Errorf("the refused call:\n%s", text)
	}
	var raw json.RawMessage
	if code := d.call("GET", "/api/v1/sessions/"+id+"/events", owner, nil, &raw); code != 200 || !strings.Contains(string(raw), "approval decided: refused by the owner: not today") {
		t.Errorf("the log of the session (%d):\n%s", code, raw)
	}
}

// A rule that names a tool the daemon does not have is refused, not stored.
func TestApprovalRulesNameKnownTools(t *testing.T) {
	d := start(t, t.TempDir(), false)
	var e struct{ Error struct{ Field string } }
	if code := d.call("PATCH", "/api/v1/workspaces/default", d.owner.Token(),
		json.RawMessage(`{"settings": {"approvals": [{"pattern": "shop.test", "tools": ["browser_click", "browser_clik"]}]}}`), &e); code != 400 || e.Error.Field != "settings.approvals[0].tools" {
		t.Errorf("an unknown tool: %d %+v", code, e)
	}
	// The place is the one in the patch as it was sent, with a repeat before it.
	if code := d.call("PATCH", "/api/v1/workspaces/default", d.owner.Token(),
		json.RawMessage(`{"settings": {"approvals": [{"pattern": "a.test", "tools": ["browser_click"]}, {"pattern": "a.test", "tools": ["browser_click"]}, {"pattern": "b.test", "tools": ["browser_clik"]}]}}`), &e); code != 400 || e.Error.Field != "settings.approvals[2].tools" {
		t.Errorf("an unknown tool after a repeat: %d %+v", code, e)
	}
	if code := d.call("PATCH", "/api/v1/workspaces/default", d.owner.Token(),
		json.RawMessage(`{"settings": {"approvals": [{"pattern": "shop.test", "tools": ["browser_click", "*"]}]}}`), nil); code != 200 {
		t.Errorf("known tools: %d", code)
	}
}
