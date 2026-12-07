package tools

import (
	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
	"strings"
	"testing"
	"time"
)

func waitTree(line string) []map[string]any {
	if line == "" {
		return fakeTree()
	}
	return fakeTree(map[string]any{
		"nodeId": "6", "ignored": false, "parentId": "1", "backendDOMNodeId": 60,
		"role": map[string]any{"value": "paragraph"}, "name": map[string]any{"value": line},
	})
}

func waitRig(t *testing.T) *rig {
	t.Helper()
	g := newRig(t)
	g.call("browser_navigate", `{"url": "https://shop.test/start"}`)
	g.call("browser_snapshot", `{}`)
	return g
}

func timed(t *testing.T, g *rig, args string) (string, time.Duration) {
	t.Helper()
	start := time.Now()
	res := g.call("browser_wait", args)
	if res.IsError {
		t.Fatalf("browser_wait %s: %s", args, res.Text)
	}
	return res.Text, time.Since(start)
}

func TestWaitForTextAnswersWhenItAppears(t *testing.T) {
	g := waitRig(t)
	go func() {
		time.Sleep(500 * time.Millisecond)
		g.browser().SetTree(waitTree("Order placed"))
	}()
	text, took := timed(t, g, `{"text": "order placed", "timeout": 8}`)
	if took < 450*time.Millisecond || took > 3*time.Second {
		t.Errorf("answered after %v", took)
	}
	if !strings.Contains(text, "text appeared") || !strings.Contains(text, `paragraph "Order placed"`) {
		t.Errorf("the answer:\n%s", text)
	}
}

func TestWaitForTextToGo(t *testing.T) {
	g := waitRig(t)
	g.browser().SetTree(waitTree("Loading"))
	g.call("browser_snapshot", `{}`)
	go func() {
		time.Sleep(300 * time.Millisecond)
		g.browser().SetTree(waitTree(""))
	}()
	text, took := timed(t, g, `{"gone": "Loading", "timeout": 8}`)
	if took > 3*time.Second || !strings.Contains(text, "text is gone") || !strings.Contains(text, "- paragraph") {
		t.Errorf("after %v:\n%s", took, text)
	}
}

func TestWaitForTheAddress(t *testing.T) {
	g := waitRig(t)
	go func() {
		time.Sleep(300 * time.Millisecond)
		g.browser().Edit(g.pageTab(), func(tb *cdptest.Tab) { tb.URL = "https://shop.test/checkout/done" })
	}()
	text, took := timed(t, g, `{"address": "https://shop.test/checkout/*", "timeout": 8}`)
	if took > 4*time.Second || !strings.Contains(text, "address matches") {
		t.Errorf("after %v:\n%s", took, text)
	}
}

func TestWaitForTime(t *testing.T) {
	g := waitRig(t)
	text, took := timed(t, g, `{"time": 0.3}`)
	if took < 290*time.Millisecond || took > 3*time.Second || !strings.Contains(text, "time passed") {
		t.Errorf("after %v:\n%s", took, text)
	}
}

func TestWaitForAQuietNetwork(t *testing.T) {
	g := waitRig(t)
	b, tab := g.browser(), g.pageTab()
	go func() {
		for i := 0; i < 500 && !b.Enabled(tab, "Network"); i++ {
			time.Sleep(2 * time.Millisecond)
		}
		b.NetStart(tab, "1", "GET", "https://shop.test/api", "XHR")
		time.Sleep(300 * time.Millisecond)
		b.NetFinished(tab, "1", 5)
	}()
	text, took := timed(t, g, `{"quiet": 200}`)
	if took < 480*time.Millisecond || took > 4*time.Second || !strings.Contains(text, "network quiet for 200 ms") {
		t.Errorf("after %v:\n%s", took, text)
	}
}

func TestWaitTimesOutAndSaysSo(t *testing.T) {
	g := waitRig(t)
	text, took := timed(t, g, `{"text": "never", "timeout": 0.3}`)
	if took > 3*time.Second || !strings.Contains(text, "timed out after 0.3 s") || !strings.Contains(text, "nothing changed") {
		t.Errorf("after %v:\n%s", took, text)
	}
}

func TestWaitIsTakenOneConditionAtATime(t *testing.T) {
	g := waitRig(t)
	for _, args := range []string{`{}`, `{"text": "a", "gone": "b"}`, `{"time": 99}`, `{"time": 1, "quiet": 100}`, `{"text": "a", "timeout": -1}`} {
		if res := g.call("browser_wait", args); !res.IsError {
			t.Errorf("%s: %s", args, res.Text)
		}
	}
}

func TestACloseEndsAWaitAtOnce(t *testing.T) {
	g := waitRig(t)
	type answer struct {
		res  *Result
		took time.Duration
	}
	done := make(chan answer, 1)
	go func() {
		start := time.Now()
		res := g.call("browser_wait", `{"text": "never", "timeout": 12}`)
		done <- answer{res, time.Since(start)}
	}()
	time.Sleep(300 * time.Millisecond)
	g.call("browser_close", `{}`)
	select {
	case a := <-done:
		if !a.res.IsError || a.took > 5*time.Second {
			t.Errorf("after %v: %+v", a.took, a.res)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("the wait went on after the close")
	}
}

func TestWaitArgumentsAreMasked(t *testing.T) {
	got := argsSummary([]byte(`{"text": "s3cret", "gone": "hunter2", "address": "*/reset/tok", "quiet": 500, "time": 2, "timeout": 5}`))
	want := "address=•••• gone=•••• quiet=•••• text=•••• time=•••• timeout=••••"
	if got != want {
		t.Errorf("%q, want %q", got, want)
	}
}
