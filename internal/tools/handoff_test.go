package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

type handoffCall struct{ res chan *Result }

func (g *rig) handoff(args string) (*handoffCall, string) {
	g.t.Helper()
	id, _, _ := strings.Cut(g.call("browser_navigate", `{"url": "https://shop.test/start"}`).Text, " ")
	g.browser().SetTree(fakeTree())
	g.call("browser_snapshot", `{}`)
	return g.startHandoff(args), id
}

func (g *rig) startHandoff(args string) *handoffCall {
	c := &handoffCall{res: make(chan *Result, 1)}
	go func() {
		res, err := g.r.Call(context.Background(), g.c, "browser_handoff", json.RawMessage(args))
		if err != nil {
			res = &Result{Text: err.Error(), IsError: true}
		}
		c.res <- res
	}()
	return c
}

func (g *rig) openHandoffs(n int) []host.Handoff {
	g.t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(2 * time.Millisecond) {
		if l := g.r.host.Handoffs(); len(l) == n {
			return l
		}
	}
	g.t.Fatalf("%d hand-offs did not come", n)
	return nil
}

func (c *handoffCall) result(t *testing.T) *Result {
	t.Helper()
	select {
	case r := <-c.res:
		return r
	case <-time.After(10 * time.Second):
		t.Fatal("the call did not return")
		return nil
	}
}

func TestHandoffReturnsWithThePageAsTheOwnerLeftIt(t *testing.T) {
	g := newRig(t)
	c, id := g.handoff(`{"reason": "type the code from your phone"}`)
	hd := g.openHandoffs(1)[0]
	if hd.SessionID != id || hd.Ask != "type the code from your phone" || hd.Client != "test" {
		t.Fatalf("the hand-off: %+v", hd)
	}
	added := map[string]any{
		"nodeId": "6", "ignored": false, "parentId": "1", "backendDOMNodeId": 60,
		"role": map[string]any{"value": "link"}, "name": map[string]any{"value": "Account"},
	}
	g.browser().SetTree(fakeTree(added))
	if err := g.r.host.EndHandoff(host.Everywhere(), id, host.HandoffDone); err != nil {
		t.Fatal(err)
	}
	res := c.result(t)
	if res.IsError || !strings.Contains(res.Text, "the owner is done") || !strings.Contains(res.Text, `+ - link "Account"`) {
		t.Errorf("the answer:\n%s", res.Text)
	}
	if len(g.r.host.Handoffs()) != 0 {
		t.Error("the hand-off is still listed")
	}
}

func TestHandoffStillWaiting(t *testing.T) {
	g := newRig(t)
	c, id := g.handoff(`{"reason": "a captcha", "timeout": 0.05}`)
	res := c.result(t)
	if res.IsError || !strings.Contains(res.Text, "still waiting") || !strings.HasPrefix(res.Text, id+" ") {
		t.Fatalf("after the wait:\n%s", res.Text)
	}
	first := g.openHandoffs(1)[0]
	c = g.startHandoff(`{"reason": "something else entirely", "timeout": 0.05}`)
	if res := c.result(t); !strings.Contains(res.Text, "still waiting") {
		t.Fatalf("the second wait:\n%s", res.Text)
	}
	if l := g.openHandoffs(1); l[0].ID != first.ID || l[0].Ask != "a captcha" {
		t.Errorf("a later call made another hand-off: %+v", l)
	}
	if err := g.r.host.EndHandoff(host.Everywhere(), id, host.HandoffDone); err != nil {
		t.Fatal(err)
	}
	if res := g.startHandoff(`{"reason": "a captcha"}`).result(t); !strings.Contains(res.Text, "the owner is done") {
		t.Errorf("the call after Done:\n%s", res.Text)
	}
	for _, bad := range []string{`{}`, `{"reason": "  "}`, `{"reason": "x", "timeout": 0}`, `{"reason": "x", "timeout": -1}`} {
		if res := g.call("browser_handoff", bad); !res.IsError {
			t.Errorf("%s was taken", bad)
		}
	}
	if maxHandoffWait > 45*time.Second || defaultHandoffWait >= maxHandoffWait {
		t.Errorf("the wait is %v, at most %v", defaultHandoffWait, maxHandoffWait)
	}
}

func TestHandoffCancelled(t *testing.T) {
	g := newRig(t)
	c, id := g.handoff(`{"reason": "log in"}`)
	g.openHandoffs(1)
	if err := g.r.host.EndHandoff(host.Everywhere(), id, host.HandoffCancelled); err != nil {
		t.Fatal(err)
	}
	if res := c.result(t); res.IsError || !strings.Contains(res.Text, "cancelled") {
		t.Errorf("after the cancel:\n%s", res.Text)
	}
}

func TestHandoffEndedByAClose(t *testing.T) {
	g := newRig(t)
	c, id := g.handoff(`{"reason": "log in"}`)
	g.openHandoffs(1)
	if err := g.r.host.Close(host.Everywhere(), id, false, "closed by the test"); err != nil {
		t.Fatal(err)
	}
	if res := c.result(t); res.IsError || !strings.Contains(res.Text, "session ended") {
		t.Errorf("after the close:\n%s", res.Text)
	}
	if res := g.call("browser_handoff", `{"reason": "log in", "session": "`+id+`"}`); !res.IsError {
		t.Errorf("a hand-off on a closed session:\n%s", res.Text)
	}
}

// The activity log keeps that a hand-off was asked and with which arguments, never the reason, which is the
// agent's text.
func TestHandoffReasonIsMasked(t *testing.T) {
	g := newRig(t)
	c, id := g.handoff(`{"reason": "secret-ish words the agent wrote", "timeout": 0.05}`)
	c.result(t)
	evs, err := g.r.store.Events(id, 50)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range evs {
		if strings.Contains(e.Text+e.Args, "secret-ish") {
			t.Errorf("the log has the reason: %+v", e)
		}
		if e.Tool == "browser_handoff" && e.Kind == store.EventCall {
			found = true
			if !strings.Contains(e.Args, "reason=••••") {
				t.Errorf("the arguments of the call: %q", e.Args)
			}
		}
	}
	if !found {
		t.Error("the call is not in the log")
	}
}
