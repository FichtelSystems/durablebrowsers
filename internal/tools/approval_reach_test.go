package tools

import (
	"strings"
	"testing"
)

// Chrome maps a host with the full UTS 46 rules (full-width letters, other dots, soft hyphens, normal forms);
// the daemon cannot, so a call that names a host with a letter outside ASCII is refused while rules exist,
// and the navigation does not happen.
func TestApprovalRefusesAHostOutsideASCII(t *testing.T) {
	g := newRig(t)
	g.withApproval(`[{"pattern": "shop.test/checkout", "tools": ["browser_navigate", "browser_tabs"]}]`)
	hosts := map[string]string{
		"full-width letters": "ｓｈｏｐ.test/checkout/confirm",
		"ideographic stop":   "shop。test/checkout/confirm",
		"full-width stop":    "shop．test/checkout/confirm",
		"half-width stop":    "shop｡test/checkout/confirm",
		"soft hyphen":        "sho\u00adp.test/checkout/confirm",
		"NFD":                "bu\u0308cher.example/kasse",
		"NFC":                "bücher.example/kasse",
	}
	for what, typed := range hosts {
		for _, call := range []struct{ tool, args string }{
			{"browser_navigate", `{"url": "https://` + typed + `"}`},
			{"browser_navigate", `{"url": "` + typed + `"}`},
			{"browser_tabs", `{"action": "open", "url": "` + typed + `"}`},
		} {
			res := g.call(call.tool, call.args)
			if !res.IsError || !strings.Contains(res.Text, "write the host in ASCII") || !strings.Contains(res.Text, "Nothing was done") {
				t.Errorf("%s, %s %s:\n%s", what, call.tool, call.args, res.Text)
			}
		}
	}
	if n := len(g.r.host.Approvals()); n != 0 {
		t.Errorf("%d approvals were raised: a refusal is not a card", n)
	}
}

func TestApprovalLeavesAHostOutsideASCIIAloneWithoutRules(t *testing.T) {
	g := newRig(t)
	g.call("browser_navigate", `{"url": "https://shop.test/start"}`)
	if res := g.call("browser_navigate", `{"url": "https://bücher.example/kasse"}`); strings.Contains(res.Text, "write the host in ASCII") {
		t.Errorf("held with no rules:\n%s", res.Text)
	}
}

func TestApprovalHoldsWhatIsWrittenForAnotherSite(t *testing.T) {
	g := newRig(t)
	id := g.withApproval(`[{"pattern": "pay.test/checkout", "tools": ["*"]}, {"pattern": "*.deep.test", "tools": ["*"]}]`)
	for what, call := range map[string]struct{ tool, args string }{
		"a cookie of the host":      {"browser_cookies", `{"action": "set", "cookies": [{"name": "a", "value": "b", "domain": "pay.test"}]}`},
		"a cookie of a url":         {"browser_cookies", `{"action": "set", "cookies": [{"name": "a", "value": "b", "url": "https://pay.test/checkout/x"}]}`},
		"a cookie of its subdomain": {"browser_cookies", `{"action": "set", "cookies": [{"name": "a", "value": "b", "domain": ".deep.test"}]}`},
		"a clear of a site":         {"browser_cookies", `{"action": "clear", "site": "pay.test"}`},
		"a clear by an address":     {"browser_cookies", `{"action": "clear", "site": "https://sub.deep.test/"}`},
		"a state's cookie":          {"browser_state", `{"action": "import", "state": {"cookies": [{"name": "a", "value": "b", "domain": "pay.test", "path": "/"}], "origins": []}}`},
		"a state's origin":          {"browser_state", `{"action": "import", "state": {"cookies": [], "origins": [{"origin": "https://pay.test", "localStorage": [{"name": "a", "value": "b"}]}]}}`},
	} {
		c := g.callOnItsOwn(call.tool, call.args)
		if text := g.refuseWaiting(id, c); !strings.Contains(text, "refused") {
			t.Errorf("%s was not held:\n%s", what, text)
		}
	}
	// A cookie for a site no rule covers, and a read, are not held.
	for _, args := range []string{
		`{"action": "set", "cookies": [{"name": "a", "value": "b", "domain": "elsewhere.test"}]}`,
		`{"action": "set", "cookies": [{"name": "a", "value": "b", "domain": "pay.test", "path": "/cart"}]}`,
		`{"action": "get", "site": "pay.test"}`,
	} {
		if res := g.call("browser_cookies", args); res.IsError {
			t.Errorf("%s was held or failed:\n%s", args, res.Text)
		}
	}
}

func TestApprovalCardShowsWhereANavigationAwayGoes(t *testing.T) {
	g := newRig(t)
	id := g.withApproval(`[{"pattern": "shop.test/checkout", "tools": ["*"]}]`)
	c := g.callOnItsOwn("browser_navigate", `{"url": "other.test/x?q=1"}`)
	what := g.waitingCalls(1)[0].What
	if !strings.Contains(what, "goes to https://other.test/x") || !strings.Contains(what, "with a query") {
		t.Errorf("what: %q", what)
	}
	_ = g.decide(id, false, "")
	c.result(t)
}
