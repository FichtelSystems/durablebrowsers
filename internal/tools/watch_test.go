package tools

import (
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
)

func (g *rig) until(what, tool, args, want string) string {
	g.t.Helper()
	var text string
	for i := 0; i < 400; i++ {
		text = g.ok(tool, args)
		if strings.Contains(text, want) {
			return text
		}
		time.Sleep(5 * time.Millisecond)
	}
	g.t.Fatalf("%s: no %q in\n%s", what, want, text)
	return ""
}

func TestWatchToolsAreFull(t *testing.T) {
	n := 0
	for _, tool := range base {
		switch tool.Name {
		case "browser_evaluate", "browser_console", "browser_network":
			n++
			if !tool.Full {
				t.Errorf("%s is in the core set", tool.Name)
			}
		}
	}
	if n != 3 {
		t.Errorf("%d tools", n)
	}
}

// A session that never asked has no buffer and no enabled domain, whatever else its calls did.
func TestWatchNothingRunsUnasked(t *testing.T) {
	g := newRig(t)
	g.open("a")
	g.ok("browser_navigate", `{"url": "http://shop.test/"}`)
	g.ok("browser_snapshot", `{}`)
	for _, c := range g.browsers[0].Calls() {
		if c == "Runtime.enable" || c == "Network.enable" {
			t.Errorf("%s was sent without a call", c)
		}
	}
}

func TestEvaluateTool(t *testing.T) {
	g := newRig(t)
	g.open("a")
	b := g.browsers[0]
	b.Change(func() {
		b.Script["document.title"] = cdptest.Script{Value: "Shop"}
		b.Script["({n: 1})"] = cdptest.Script{JSON: `{"n":1}`}
		b.Script["nope()"] = cdptest.Script{Throw: "ReferenceError: nope is not defined\n    at <anonymous>:1:1"}
		b.Script["big"] = cdptest.Script{JSON: `"` + strings.Repeat("x", 9000) + `"`}
		b.Script["spin"] = cdptest.Script{Hang: true}
	})

	text := g.ok("browser_evaluate", `{"expression": "document.title"}`)
	if !strings.Contains(text, "\n\"Shop\"\n") {
		t.Errorf("a value:\n%s", text)
	}
	if text = g.ok("browser_evaluate", `{"expression": "({n: 1})"}`); !strings.Contains(text, "\n{\"n\":1}\n") {
		t.Errorf("an object:\n%s", text)
	}
	res := g.call("browser_evaluate", `{"expression": "nope()"}`)
	if res.IsError || !strings.Contains(res.Text, "threw: ReferenceError: nope is not defined") || !strings.Contains(res.Text, " · threw\n") {
		t.Errorf("a throw is an answer: %+v", res)
	}
	text = g.ok("browser_evaluate", `{"expression": "big"}`)
	if !strings.Contains(text, "4000 of 9002 characters shown: browser_evaluate {\"offset\": 4000}") {
		t.Errorf("cut:\n%s", text[max(0, len(text)-200):])
	}
	b.Change(func() {})
	n := len(b.Evaluated)
	text = g.ok("browser_evaluate", `{"offset": 4000, "maxChars": 6000}`)
	if strings.Contains(text, "characters shown") || len(b.Evaluated) != n {
		t.Errorf("the rest, without running again:\n%s", text[max(0, len(text)-100):])
	}
	if res := g.call("browser_evaluate", `{}`); !res.IsError {
		t.Error("no expression, no offset")
	}
	text = g.ok("browser_evaluate", `{"expression": "spin", "timeout": 0.2}`)
	if !strings.Contains(text, "timed out after 200ms") || b.Terminated != 1 {
		t.Errorf("a hang: %d\n%s", b.Terminated, text)
	}
}

func (g *rig) pageTab() string {
	g.t.Helper()
	for _, tb := range g.browsers[0].Tabs() {
		if tb.ViewWidth != 0 {
			return tb.ID
		}
	}
	g.t.Fatal("no tab was set up")
	return ""
}

func TestConsoleAndNetworkTools(t *testing.T) {
	g := newRig(t)
	g.open("a")
	b := g.browsers[0]
	text := g.ok("browser_console", `{}`)
	if !strings.Contains(text, "recording the console from now on") {
		t.Errorf("first call:\n%s", text)
	}
	g.ok("browser_network", `{}`)
	id := g.pageTab()
	b.Console(id, "log", "hello\nworld")
	b.Exception(id, "TypeError: x is undefined\n    at app.js:7", "https://dw:hunter2@shop.test/app.js", 7)
	text = g.until("console", "browser_console", `{"level": "error"}`, "Uncaught TypeError")
	if !strings.Contains(text, " · https://shop.test/app.js:7\n") || strings.Contains(text, "hunter2") || strings.Contains(text, "hello") {
		t.Errorf("console:\n%s", text)
	}
	text = g.ok("browser_console", `{"since": 0}`)
	if !strings.Contains(text, "hello ↵ world") || !strings.Contains(text, "2 messages") {
		t.Errorf("console again:\n%s", text)
	}

	b.NetGet(id, "1", "https://shop.test/api/cart", "XHR", 404, 12)
	b.NetStart(id, "2", "GET", "https://ads.test/p.gif", "Image")
	b.NetFailed(id, "2", "net::ERR_BLOCKED_BY_CLIENT", "")
	text = g.until("network", "browser_network", `{"since": 0, "status": "failed"}`, "ads.test")
	if !strings.Contains(text, "failed (blocked by the address rules) image") || strings.Contains(text, "cart") {
		t.Errorf("failed:\n%s", text)
	}
	text = g.ok("browser_network", `{"status": "4xx"}`)
	if !strings.Contains(text, "GET 404 xhr 12 B 100 ms https://shop.test/api/cart") {
		t.Errorf("a 404:\n%s", text)
	}
	if res := g.call("browser_network", `{"status": "oops"}`); !res.IsError {
		t.Error("a bad status")
	}
	text = g.ok("browser_network", `{"since": 0, "limit": 1}`)
	if !strings.Contains(text, `1 more: browser_network {"since": 1}`) {
		t.Errorf("limit:\n%s", text)
	}
}

func TestWatchToolsAreInNoEvent(t *testing.T) {
	g := newRig(t)
	id := g.open("a")
	b := g.browsers[0]
	b.Change(func() {
		b.Script["fetch('/hunter2?token=abc')"] = cdptest.Script{JSON: `"hunter2 jsessionid"`}
		b.Script["throw 'hunter2'"] = cdptest.Script{Throw: "hunter2 1A2B"}
	})
	g.ok("browser_navigate", `{"url": "http://shop.test/"}`)
	calls := []struct{ tool, args string }{
		{"browser_evaluate", `{"expression": "fetch('/hunter2?token=abc')"}`},
		{"browser_evaluate", `{"expression": "throw 'hunter2'"}`},
		{"browser_evaluate", `{"expression": "hunter2", "ref": "hunter2"}`},
		{"browser_evaluate", `{"expression": "hunter2", "ref": "e99"}`},
		{"browser_console", `{"text": "hunter2", "level": "hunter2"}`},
		{"browser_console", `{"text": "token=abc", "level": "error"}`},
		{"browser_network", `{"address": "hunter2?sig=x", "status": "hunter2", "type": "1A2B", "method": "typed-by-hand"}`},
		{"browser_network", `{"address": "pa/ss", "status": "404"}`},
	}
	for _, c := range calls {
		g.call(c.tool, c.args)
	}
	events, err := g.r.store.Events(id, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) < len(calls) {
		t.Fatalf("%d events for %d calls", len(events), len(calls))
	}
	evaluates := 0
	for _, e := range events {
		all := strings.Join([]string{e.Text, e.Args, e.Tool, e.Actor}, "\n")
		for _, secret := range leaks {
			if strings.Contains(all, secret) {
				t.Errorf("the event holds %q: %+v", secret, e)
			}
		}
		if e.Tool == "browser_evaluate" {
			evaluates++
			if !strings.Contains(e.Args, "expression=••••") {
				t.Errorf("the expression is not masked: %q", e.Args)
			}
		}
	}
	if evaluates != 4 {
		t.Errorf("%d evaluate events", evaluates)
	}
}
