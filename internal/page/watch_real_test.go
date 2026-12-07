package page

import (
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/fixture"
)

// A script runs in the page's main world, with what the page has: a value, a function on a ref, a promise, something JSON cannot say, a throw and a loop that never ends, which is stopped and leaves the page usable.
func TestRealEvaluate(t *testing.T) {
	site := fixture.Start(t)
	ctx, p := realPage(t)
	if _, err := p.Navigate(ctx, site.URL+"/devtools"); err != nil {
		t.Fatal(err)
	}
	s, err := p.Snapshot(ctx, SnapshotOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ref := refOf(t, s, `button "Go"`)
	for expr, want := range map[string]string{
		"answer * 2":     "84",
		"document.title": `"Devtools"`,
		"void 0":         "undefined",
		"({a: [1, 2n]})": `{"a":[1,"2n"]}`,
		"await new Promise(r => setTimeout(() => r('late'), 100))": `"late"`,
		"(() => { const o = {}; o.me = o; return o })()":           `{"me":"[circular or repeated]"}`,
		"[document.body, () => 1].length":                          "2",
		"new Map([[1, 'a']])":                                      `{"[Map]":[[1,"a"]]}`,
		"Promise.resolve(NaN)":                                     "NaN",
	} {
		r, err := p.Evaluate(ctx, expr, "", 0)
		if err != nil || r.Text != want || r.Threw {
			t.Errorf("%s: %+v, %v (want %s)", expr, r, err, want)
		}
	}
	r, err := p.Evaluate(ctx, "el => el.textContent", ref, 0)
	if err != nil || r.Text != `"Go"` {
		t.Errorf("a function on a ref: %+v, %v", r, err)
	}
	r, _ = p.Evaluate(ctx, "nothingIsCalledThis()", "", 0)
	if !r.Threw || !strings.Contains(r.Text, "ReferenceError: nothingIsCalledThis is not defined") {
		t.Errorf("a throw: %+v", r)
	}
	r, _ = p.Evaluate(ctx, "Promise.reject(new Error('later'))", "", 0)
	if !r.Threw || !strings.Contains(r.Text, "later") {
		t.Errorf("a rejection: %+v", r)
	}
	r, _ = p.Evaluate(ctx, "1", ref, 0)
	if !r.Threw {
		t.Errorf("a ref with a value: %+v", r)
	}
	r, err = p.Evaluate(ctx, "'x'.repeat(10000)", "", 0)
	if err != nil || len(r.Text) != 10002 {
		t.Errorf("a long string: %d, %v", len(r.Text), err)
	}
	start := time.Now()
	r, err = p.Evaluate(ctx, "while (true) {}", "", 500*time.Millisecond)
	if err != nil || !r.TimedOut || time.Since(start) > 5*time.Second {
		t.Fatalf("a loop: %+v, %v after %s", r, err, time.Since(start))
	}
	if r, err = p.Evaluate(ctx, "1 + 1", "", 0); err != nil || r.Text != "2" {
		t.Errorf("the page after the loop: %+v, %v", r, err)
	}
	r, err = p.Evaluate(ctx, "new Promise(() => {})", "", 300*time.Millisecond)
	if err != nil || !r.TimedOut {
		t.Errorf("a promise that never settles: %+v, %v", r, err)
	}
}

// A click on the fixture's button is seen by the console (an error, a message with an object, an uncaught error) and the network (a 404 and a 200 with their sizes), both begun by a first call before the click.
func TestRealConsoleAndNetwork(t *testing.T) {
	site := fixture.Start(t)
	ctx, p := realPage(t)
	if _, err := p.Navigate(ctx, site.URL+"/devtools"); err != nil {
		t.Fatal(err)
	}
	s, err := p.Snapshot(ctx, SnapshotOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if c, err := p.Console(ctx, ConsoleQuery{}); err != nil || !c.Started {
		t.Fatalf("%+v, %v", c, err)
	}
	if n, err := p.Network(ctx, NetworkQuery{}); err != nil || !n.Started || len(n.Requests) != 0 {
		t.Fatalf("%+v, %v", n, err)
	}
	if _, _, err := p.Click(ctx, refOf(t, s, `button "Go"`)); err != nil {
		t.Fatal(err)
	}
	zero := 0
	deadline := time.Now().Add(10 * time.Second)
	var c ConsoleReport
	var n NetworkReport
	for time.Now().Before(deadline) {
		c, _ = p.Console(ctx, ConsoleQuery{Since: &zero})
		n, _ = p.Network(ctx, NetworkQuery{Since: &zero})
		if len(c.Entries) >= 3 && len(n.Requests) >= 2 && n.Requests[len(n.Requests)-1].Done && n.Requests[len(n.Requests)-2].Done {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	var found struct{ errorLine, object, uncaught bool }
	for _, e := range c.Entries {
		t.Logf("console: %s %q %s:%d uncaught=%v", e.Level, e.Text, e.Source, e.Line, e.Uncaught)
		switch {
		case e.Level == "error" && e.Text == "order failed: code 7":
			found.errorLine = true
			if !strings.HasSuffix(e.Source, "/devtools") {
				t.Errorf("the message's place: %q", e.Source)
			}
		case e.Level == "log" && strings.HasPrefix(e.Text, "clicked Object {n: 1, name: \"go\"}"):
			found.object = true
		case e.Uncaught && strings.Contains(e.Text, "Error: boom from a timer"):
			found.uncaught = true
		}
	}
	if !found.errorLine || !found.object || !found.uncaught {
		t.Errorf("the console missed something: %+v", found)
	}
	byPath := map[string]Request{}
	for _, q := range n.Requests {
		t.Logf("request: %s %d %s %d B %d ms %s %q", q.Method, q.Status, q.Type, q.Size, q.Millis, q.URL, q.Failed)
		byPath[strings.TrimPrefix(q.URL, site.URL)] = q
	}
	if q := byPath["/devtools/missing"]; q.Status != 404 || q.Method != "GET" || q.Type != "fetch" || !q.Done || q.Failed != "" {
		t.Errorf("the 404: %+v", q)
	}
	if q := byPath["/devtools/data"]; q.Status != 200 || q.Size < 12 || !q.Done || q.Mime != "text/plain" {
		t.Errorf("the 200: %+v", q)
	}
	if rs, _ := p.Network(ctx, NetworkQuery{Since: &zero, Status: "404"}); len(rs.Requests) != 1 {
		t.Errorf("the filter: %+v", rs.Requests)
	}
	// A failed request: nothing listens there.
	if _, err := p.Evaluate(ctx, "fetch('http://127.0.0.1:1/x').catch(() => 0)", "", 0); err != nil {
		t.Fatal(err)
	}
	var failed Request
	for time.Now().Before(deadline) {
		rs, _ := p.Network(ctx, NetworkQuery{Status: "failed"})
		if len(rs.Requests) > 0 {
			failed = rs.Requests[0]
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if failed.Failed == "" || failed.Blocked || !strings.HasPrefix(failed.URL, "http://127.0.0.1:1/") {
		t.Errorf("a refused connection: %+v", failed)
	}
}
