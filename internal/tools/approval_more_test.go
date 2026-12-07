package tools

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
	"github.com/FichtelSystems/durablebrowsers/internal/host"
)

// refuseWaiting answers the one call that waits, with a refusal, and returns the card it was.
func (g *rig) refuseWaiting(id string, c *handoffCall) string {
	g.t.Helper()
	g.waitingCalls(1)
	if err := g.decide(id, false, "test"); err != nil {
		g.t.Fatal(err)
	}
	return c.result(g.t).Text
}

func TestApprovalMatchesTheAddressTheBrowserIsSent(t *testing.T) {
	g := newRig(t)
	id := g.withApproval(`[{"pattern": "pay.test/confirm", "tools": ["browser_navigate", "browser_tabs"]}, {"pattern": "xn--bcher-kva.example/kasse", "tools": ["browser_navigate"]}]`)
	for _, typed := range []string{"pay.test/confirm", " https://pay.test/confirm", "  https://PAY.test/x/../confirm?a=1", "xn--bcher-kva.example/kasse"} {
		c := g.callOnItsOwn("browser_navigate", `{"url": "`+typed+`"}`)
		if text := g.refuseWaiting(id, c); !strings.Contains(text, "refused") {
			t.Errorf("%q was not held: %s", typed, text)
		}
	}
	c := g.callOnItsOwn("browser_tabs", `{"action": "open", "url": " pay.test/confirm"}`)
	if text := g.refuseWaiting(id, c); !strings.Contains(text, "refused") {
		t.Errorf("a tab opened on an address typed without a scheme was not held: %s", text)
	}
	if res := g.call("browser_tabs", `{"action": "list"}`); res.IsError {
		t.Errorf("listing the tabs was held: %s", res.Text)
	}
}

func TestApprovalOfARetryNeedsItsOwnCard(t *testing.T) {
	g := newRig(t)
	id := g.withApproval(`[{"pattern": "shop.test/checkout", "tools": ["browser_click"]}]`)
	// The first call gives up at once; its caller calls again.
	was := defaultApprovalWait
	defaultApprovalWait = 200 * time.Millisecond
	c := g.callOnItsOwn("browser_click", `{"ref": "e2"}`)
	old := g.waitingCalls(1)[0]
	c.result(t)
	defaultApprovalWait = was
	defer func() { defaultApprovalWait = was }()
	c = g.callOnItsOwn("browser_click", `{"ref": "e2"}`)
	now := g.waitingCalls(1)[0]
	if now.ID == old.ID {
		t.Fatal("the retry has the card of the first call")
	}
	if err := g.r.host.DecideApproval(host.Everywhere(), id, old.ID, true, "", "the owner"); !errors.Is(err, host.ErrStaleApproval) {
		t.Fatalf("the answer to the old card: %v", err)
	}
	if clicks(g) != 0 {
		t.Fatal("the retry acted on the old card")
	}
	_ = g.decide(id, false, "")
	c.result(t)
}

func TestApprovalFailsClosedWhenTheRulesCannotBeRead(t *testing.T) {
	g := newRig(t)
	g.withApproval(`[{"pattern": "other.test", "tools": ["browser_click"]}]`)
	g.setSettings(`"not an object"`)
	res := g.call("browser_click", `{"ref": "e2"}`)
	if !res.IsError || !strings.Contains(res.Text, "could not be read") || !strings.Contains(res.Text, "Nothing was done") {
		t.Errorf("answer:\n%s", res.Text)
	}
	if clicks(g) != 0 {
		t.Error("the click happened")
	}
}

func TestApprovalEndsWhenThePageMovedMeanwhile(t *testing.T) {
	g := newRig(t)
	id := g.withApproval(`[{"pattern": "shop.test/checkout", "tools": ["browser_click"]}]`)
	c := g.callOnItsOwn("browser_click", `{"ref": "e2"}`)
	g.waitingCalls(1)
	tab := g.tab()
	g.browser().Edit(tab.ID, func(t *cdptest.Tab) { t.URL = "https://shop.test/checkout/other" })
	if err := g.decide(id, true, ""); err != nil {
		t.Fatal(err)
	}
	res := c.result(t)
	if !res.IsError || !strings.Contains(res.Text, "the page changed while the call waited") || clicks(g) != 0 {
		t.Errorf("answer:\n%s\nclicks %d", res.Text, clicks(g))
	}
}

func TestApprovalCardSaysWhatWillBeDone(t *testing.T) {
	g := newRig(t)
	id := g.withApproval(`[{"pattern": "shop.test/checkout", "tools": ["browser_click"]}, {"pattern": "pay.test", "tools": ["browser_navigate"]}]`)
	c := g.callOnItsOwn("browser_click", `{"ref": "e2"}`)
	if what := g.waitingCalls(1)[0].What; !strings.Contains(what, `button "Go"`) {
		t.Errorf("what: %q", what)
	}
	_ = g.decide(id, false, "")
	c.result(t)
	c = g.callOnItsOwn("browser_navigate", `{"url": "pay.test/start?token=abc"}`)
	what := g.waitingCalls(1)[0].What
	if !strings.Contains(what, "goes to https://pay.test/start") || !strings.Contains(what, "with a query") || strings.Contains(what, "abc") {
		t.Errorf("what: %q", what)
	}
	_ = g.decide(id, false, "")
	c.result(t)
}

// What the wait is: a tool's own timeout never shortens it, and what the call may take bounds it, so that the
// end the card shows is true.
func TestApprovalWaitIsNotShortenedNorLongerThanTheCall(t *testing.T) {
	k := &call{args: []byte(`{"timeout": 0.05}`)}
	if got := k.approvalWait(context.Background()); got != defaultApprovalWait {
		t.Errorf("a short timeout made the wait %v", got)
	}
	k = &call{args: []byte(`{"timeout": 600}`)}
	if got := k.approvalWait(context.Background()); got != maxApprovalWait {
		t.Errorf("a long timeout made the wait %v", got)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	k = &call{args: []byte(`{}`)}
	if got := k.approvalWait(ctx); got > 3*time.Second {
		t.Errorf("under a deadline of 3 s the wait was %v", got)
	}
}

// "*" holds what writes the page's sign-in too.
func TestApprovalActingCountsCookiesAndStateImport(t *testing.T) {
	for tool, args := range map[string]string{
		"browser_cookies": `{"action": "set"}`, "browser_state": `{"action": "import"}`, "browser_click": `{}`,
	} {
		if !approvalActing(tool, []byte(args)) {
			t.Errorf("%s %s does not count as acting", tool, args)
		}
	}
	for tool, args := range map[string]string{
		"browser_cookies": `{"action": "get"}`, "browser_state": `{"action": "export"}`, "browser_snapshot": `{}`,
	} {
		if approvalActing(tool, []byte(args)) {
			t.Errorf("%s %s counts as acting", tool, args)
		}
	}
	if !approvalActing("browser_cookies", []byte(`{"action": "clear"}`)) {
		t.Error("clearing cookies does not count as acting")
	}
}
