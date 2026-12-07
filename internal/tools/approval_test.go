package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/host"
)

func (g *rig) callOnItsOwn(tool, args string) *handoffCall {
	c := &handoffCall{res: make(chan *Result, 1)}
	go func() {
		res, err := g.r.Call(context.Background(), g.c, tool, json.RawMessage(args))
		if err != nil {
			res = &Result{Text: err.Error(), IsError: true}
		}
		c.res <- res
	}()
	return c
}

func (g *rig) decide(session string, approve bool, reason string) error {
	for _, a := range g.r.host.Approvals() {
		if a.SessionID == session {
			return g.r.host.DecideApproval(host.Everywhere(), session, a.ID, approve, reason, "the owner")
		}
	}
	return host.ErrNoApproval
}

func (g *rig) waitingCalls(n int) []host.Approval {
	g.t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(2 * time.Millisecond) {
		if l := g.r.host.Approvals(); len(l) == n {
			return l
		}
	}
	g.t.Fatalf("%d calls did not wait", n)
	return nil
}

func (g *rig) withApproval(rules string) string {
	g.t.Helper()
	id, _, _ := strings.Cut(g.call("browser_navigate", `{"url": "https://shop.test/checkout/pay?card=1"}`).Text, " ")
	g.browser().SetTree(fakeTree())
	g.call("browser_snapshot", `{}`)
	g.setSettings(`{"approvals": ` + rules + `}`)
	return id
}

func clicks(g *rig) int { return len(g.tab().Clicks) }

// A click that a rule covers waits under Needs you, and happens when the owner approves; refused, it does not
// happen and the answer says why.
func TestApprovalHoldsAClickUntilTheOwnerDecides(t *testing.T) {
	g := newRig(t)
	id := g.withApproval(`[{"pattern": "shop.test/checkout", "tools": ["browser_click"]}]`)
	c := g.callOnItsOwn("browser_click", `{"ref": "e2"}`)
	ap := g.waitingCalls(1)[0]
	if ap.SessionID != id || ap.Tool != "browser_click" || ap.Address != "https://shop.test/checkout/pay" || ap.Rule != "shop.test/checkout" || ap.Client != "test" {
		t.Fatalf("the approval: %+v", ap)
	}
	if n := clicks(g); n != 0 {
		t.Fatalf("%d clicks before the owner said so", n)
	}
	if err := g.decide(id, true, ""); err != nil {
		t.Fatal(err)
	}
	if res := c.result(t); res.IsError || !strings.Contains(res.Text, `clicked button "Go"`) {
		t.Fatalf("approved:\n%s", res.Text)
	}
	if n := clicks(g); n != 1 {
		t.Errorf("%d clicks after the approval", n)
	}

	c = g.callOnItsOwn("browser_click", `{"ref": "e2"}`)
	g.waitingCalls(1)
	if err := g.decide(id, false, "not this one"); err != nil {
		t.Fatal(err)
	}
	res := c.result(t)
	if !res.IsError || !strings.Contains(res.Text, "refused") || !strings.Contains(res.Text, "not this one") || !strings.Contains(res.Text, "Nothing was done") {
		t.Fatalf("refused:\n%s", res.Text)
	}
	if n := clicks(g); n != 1 {
		t.Errorf("%d clicks after the refusal", n)
	}
}

func TestApprovalTimesOut(t *testing.T) {
	g := newRig(t)
	g.withApproval(`[{"pattern": "shop.test", "tools": ["browser_click"]}]`)
	was := defaultApprovalWait
	defaultApprovalWait = 50 * time.Millisecond
	defer func() { defaultApprovalWait = was }()
	res := g.call("browser_click", `{"ref": "e2"}`)
	if !res.IsError || !strings.Contains(res.Text, "did not answer") || !strings.Contains(res.Text, "call again") {
		t.Errorf("timed out:\n%s", res.Text)
	}
	if n := clicks(g); n != 0 || len(g.r.host.Approvals()) != 0 {
		t.Errorf("%d clicks, approvals %+v", n, g.r.host.Approvals())
	}
	if maxApprovalWait > 45*time.Second || was >= maxApprovalWait {
		t.Errorf("the wait is %v, at most %v", was, maxApprovalWait)
	}
}

func TestApprovalRulesCoverOnlyWhatTheyName(t *testing.T) {
	g := newRig(t)
	g.withApproval(`[{"pattern": "shop.test/cart", "tools": ["browser_click"]}, {"pattern": "other.test", "tools": ["*"]}, {"pattern": "shop.test/checkout", "tools": ["browser_type"]}]`)
	for _, call := range []struct{ tool, args string }{
		{"browser_click", `{"ref": "e2"}`}, {"browser_snapshot", `{}`},
	} {
		if res := g.call(call.tool, call.args); res.IsError {
			t.Errorf("%s: %s", call.tool, res.Text)
		}
	}
	if clicks(g) != 1 {
		t.Error("the click did not happen")
	}
}

func TestApprovalHoldsANavigationAndAny(t *testing.T) {
	g := newRig(t)
	id := g.withApproval(`[{"pattern": "pay.test/start", "tools": ["browser_navigate"]}, {"pattern": "shop.test", "tools": ["*"]}]`)
	c := g.callOnItsOwn("browser_navigate", `{"url": "https://pay.test/start"}`)
	g.waitingCalls(1)
	if err := g.decide(id, false, ""); err != nil {
		t.Fatal(err)
	}
	if res := c.result(t); !res.IsError || !strings.Contains(res.Text, "no reason given") {
		t.Errorf("navigation:\n%s", res.Text)
	}
	if res := g.call("browser_snapshot", `{}`); res.IsError {
		t.Errorf("a read was held by *: %s", res.Text)
	}
	c = g.callOnItsOwn("browser_type", `{"ref": "e1", "text": "x"}`)
	g.waitingCalls(1)
	_ = g.decide(id, false, "")
	c.result(t)
}

func TestApprovalHoldsABatchStep(t *testing.T) {
	g := newRig(t)
	id := g.withApproval(`[{"pattern": "shop.test/checkout", "tools": ["browser_click"]}]`)
	c := g.callOnItsOwn("browser_batch", `{"steps": [{"tool": "browser_click", "args": {"ref": "e2"}}]}`)
	g.waitingCalls(1)
	if err := g.decide(id, false, "no"); err != nil {
		t.Fatal(err)
	}
	if res := c.result(t); !strings.Contains(res.Text, "refused") || clicks(g) != 0 {
		t.Errorf("batch:\n%s", res.Text)
	}
}
