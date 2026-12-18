package tools

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

func batchOn(t *testing.T) *rig {
	t.Helper()
	g := newRig(t)
	g.ok("browser_navigate", `{"url": "https://shop.test/start"}`)
	return g
}

// The steps run in order, in one call, and what changed is told once.
func TestBatchRunsStepsInOrder(t *testing.T) {
	g := batchOn(t)
	text := g.ok("browser_batch", `{"steps": [
		{"tool": "type", "args": {"ref": "e1", "text": "dw"}},
		{"tool": "browser_click", "args": {"ref": "e2"}}]}`)
	head, rest, _ := strings.Cut(text, "\n")
	if !strings.Contains(head, "batch: 2 of 2 steps ran") {
		t.Errorf("head: %q", head)
	}
	for _, want := range []string{"1 type · typed into textbox \"Search\"", "2 click · clicked button \"Go\"", `textbox "Search" [ref=e1]`} {
		if !strings.Contains(rest, want) {
			t.Errorf("the answer lacks %q:\n%s", want, text)
		}
	}
	if g.tab().Field != "dw" {
		t.Errorf("the field holds %q", g.tab().Field)
	}
	// One turn: the session knows one call, with the batch's name.
	x, err := g.r.store.Session(strings.Fields(text)[0])
	if err != nil || x.LastAction != "browser_batch" {
		t.Errorf("the session's last action: %q, %v", x.LastAction, err)
	}
}

func TestBatchLoginEndsOnTheNewPage(t *testing.T) {
	g := batchOn(t)
	text := g.ok("browser_batch", `{"steps": [
		{"tool": "fill", "args": {"fields": [{"ref": "e1", "value": "dw"}]}},
		{"tool": "click", "args": {"ref": "e3"}}]}`)
	for _, want := range []string{"batch: 2 of 2 steps ran", "2 click · clicked link \"Next page\" (navigated)", `heading "Fake page at shop.test" [level=1]`, "[ref=e"} {
		if !strings.Contains(text, want) {
			t.Errorf("the answer lacks %q:\n%s", want, text)
		}
	}
	if strings.Count(text, `button "Go"`) != 1 {
		t.Errorf("the page is told once:\n%s", text)
	}
}

func TestBatchStopsAtTheFirstError(t *testing.T) {
	g := batchOn(t)
	res := g.call("browser_batch", `{"steps": [
		{"tool": "type", "args": {"ref": "e1", "text": "dw"}},
		{"tool": "hover", "args": {"ref": "e2"}},
		{"tool": "click", "args": {"ref": "e99"}},
		{"tool": "press", "args": {"key": "Enter"}}]}`)
	if !res.IsError {
		t.Fatalf("not an error:\n%s", res.Text)
	}
	head, _, _ := strings.Cut(res.Text, "\n")
	for _, want := range []string{"1 type", "2 hover", "3 click · failed:", "batch stopped at step 3 of 4: steps 1-2 ran"} {
		if !strings.Contains(res.Text, want) {
			t.Errorf("the answer lacks %q:\n%s", want, res.Text)
		}
	}
	if strings.Contains(res.Text, "4 press") || !strings.Contains(head, "stopped at step 3") {
		t.Errorf("step 4 ran or the head is wrong:\n%s", res.Text)
	}
	if g.tab().Field != "dw" || len(g.tab().Keys) != 0 {
		t.Errorf("field %q, keys %v", g.tab().Field, g.tab().Keys)
	}
}

func TestBatchRefsEndAtANavigation(t *testing.T) {
	g := batchOn(t)
	res := g.call("browser_batch", `{"steps": [
		{"tool": "click", "args": {"ref": "e3"}},
		{"tool": "click", "args": {"ref": "e2"}}]}`)
	if !res.IsError || !strings.Contains(res.Text, "2 click · failed: a ref ends with the document or the tab it was taken in, and step 1 changed one") ||
		!strings.Contains(res.Text, "steps 1-1 ran") && !strings.Contains(res.Text, "step 1 ran") {
		t.Fatalf("%v:\n%s", res.IsError, res.Text)
	}
	if !strings.Contains(res.Text, `button "Go" [ref=e`) {
		t.Errorf("the new page is not shown:\n%s", res.Text)
	}
	if len(g.tab().Clicks) != 1 {
		t.Errorf("clicks: %v", g.tab().Clicks)
	}
	// A step without a ref goes on after a navigation.
	g = batchOn(t)
	res = g.call("browser_batch", `{"steps": [
		{"tool": "click", "args": {"ref": "e3"}},
		{"tool": "press", "args": {"key": "Escape"}}]}`)
	if res.IsError {
		t.Errorf("a step without a ref after a navigation: %s", res.Text)
	}
}

func TestBatchRefsEndAtATabSwitch(t *testing.T) {
	g := batchOn(t)
	g.mu.Lock()
	fb := g.browsers[0]
	g.mu.Unlock()
	fb.OpenPopup(g.tab().ID, "https://shop.test/help")
	var list string
	for i := 0; i < 100 && !strings.Contains(list, "  t2 "); i++ {
		list = g.ok("browser_tabs", `{}`)
		time.Sleep(10 * time.Millisecond)
	}
	res := g.call("browser_batch", `{"steps": [
		{"tool": "tabs", "args": {"action": "select", "tab": "t2"}},
		{"tool": "click", "args": {"ref": "t2e2"}}]}`)
	if !res.IsError || !strings.Contains(res.Text, "2 click · failed: a ref ends") || !strings.Contains(res.Text, "tab t2") {
		t.Fatalf("%v:\n%s", res.IsError, res.Text)
	}
	for _, tab := range fb.Tabs() {
		if len(tab.Clicks) > 0 {
			t.Errorf("a click reached tab %s", tab.ID)
		}
	}
}

func TestBatchRefusesBeforeItRuns(t *testing.T) {
	g := batchOn(t)
	for args, want := range map[string]string{
		`{"steps": [{"tool": "click", "args": {"ref": "e2"}}, {"tool": "batch", "args": {"steps": []}}]}`: "step 2: a batch does not run a batch",
		`{"steps": [{"tool": "click", "args": {"ref": "e2"}}, {"tool": "browser_close"}]}`:                "step 2: \"browser_close\" is not a tool a step may be",
		`{"steps": [{"tool": "open"}]}`:                                           "step 1: \"browser_open\" is not",
		`{"steps": [{"tool": "cookies"}]}`:                                        "not a tool a step may be",
		`{"steps": [{"tool": "nothing"}]}`:                                        "not a tool a step may be",
		`{"steps": [{"tool": "click", "args": {"ref": "e2", "session": "s_x"}}]}`: "give session once",
		`{"steps": [{"tool": "click", "args": [1]}]}`:                             "args is an object",
		`{"steps": []}`: "1 to 20 steps",
	} {
		res := g.call("browser_batch", args)
		if !res.IsError || !strings.Contains(res.Text, want) {
			t.Errorf("%s:\n%v %s\nwant %q", args, res.IsError, res.Text, want)
		}
	}
	if len(g.tab().Clicks) != 0 {
		t.Errorf("a refused batch clicked: %v", g.tab().Clicks)
	}
}

// The cap: 20 steps run, 21 are refused.
func TestBatchCap(t *testing.T) {
	g := batchOn(t)
	step := `{"tool": "press", "args": {"key": "Escape"}}`
	many := func(n int) string {
		return `{"steps": [` + strings.TrimSuffix(strings.Repeat(step+",", n), ",") + `]}`
	}
	if res := g.call("browser_batch", many(20)); res.IsError || !strings.Contains(res.Text, "20 of 20 steps ran") {
		t.Errorf("20 steps: %s", res.Text)
	}
	if res := g.call("browser_batch", many(21)); !res.IsError || !strings.Contains(res.Text, "1 to 20 steps, this one has 21") {
		t.Errorf("21 steps: %s", res.Text)
	}
}

func TestBatchStepsAreHeldToTheToolSet(t *testing.T) {
	g := newRig(t)
	g.c.KeyID = "k1"
	g.ok("browser_navigate", `{"url": "https://shop.test/start"}`)
	steps := `{"steps": [{"tool": "click", "args": {"ref": "e2"}}, {"tool": "hover", "args": {"ref": "e2"}}]}`
	// core has the batch's tool only in full: a list names it, and click, and not hover.
	g.c.Tools = "browser_batch,browser_click"
	res, err := g.r.Call(context.Background(), g.c, "browser_batch", json.RawMessage(steps))
	if !errors.Is(err, ErrNotInSet) || !strings.Contains(err.Error(), "step 2: browser_hover") {
		t.Fatalf("a step outside the set: %v %+v", err, res)
	}
	if len(g.tab().Clicks) != 0 {
		t.Errorf("step 1 ran: %v", g.tab().Clicks)
	}
	g.c.Tools = "browser_batch,browser_click,browser_hover"
	if res := g.call("browser_batch", steps); res.IsError {
		t.Errorf("both in the set: %s", res.Text)
	}
	g.c.Tools = SetCore
	if _, err := g.r.Call(context.Background(), g.c, "browser_batch", json.RawMessage(steps)); !errors.Is(err, ErrNotInSet) {
		t.Errorf("core: %v", err)
	}
	g.c.Tools, g.c.View = SetFull, true
	if _, err := g.r.Call(context.Background(), g.c, "browser_batch", json.RawMessage(steps)); !errors.Is(err, ErrViewRole) {
		t.Errorf("a view key: %v", err)
	}
	g.c.KeyID, g.c.View, g.c.Tools = "", false, SetCore
	g.ok("browser_navigate", `{"url": "https://shop.test/start"}`)
	if res := g.call("browser_batch", steps); res.IsError {
		t.Errorf("the owner: %s", res.Text)
	}
}

func TestBatchEndsWhenTheSessionCloses(t *testing.T) {
	g := batchOn(t)
	done := make(chan *Result)
	go func() {
		done <- g.call("browser_batch", `{"steps": [
			{"tool": "press", "args": {"key": "Escape"}},
			{"tool": "wait", "args": {"text": "never there", "timeout": 10}},
			{"tool": "press", "args": {"key": "Enter"}}]}`)
	}()
	deadline := time.Now().Add(5 * time.Second)
	for len(g.tab().Keys) == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	started := time.Now()
	g.call("browser_close", `{}`)
	select {
	case res := <-done:
		if !res.IsError || !strings.Contains(res.Text, "step 1 ran") || !strings.Contains(res.Text, "2 wait · failed") || strings.Contains(res.Text, "3 press") {
			t.Errorf("the batch:\n%s", res.Text)
		}
		if took := time.Since(started); took > 3*time.Second {
			t.Errorf("the close took %s to end the batch", took)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("the batch did not end")
	}
	events, _, err := g.r.store.EventPage(store.EventQuery{WorkspaceID: g.c.WorkspaceID, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range events {
		if e.Tool == "browser_batch" && e.Text != ReasonEnded {
			t.Errorf("the batch's line: %+v", e)
		}
	}
}

func TestBatchDeadline(t *testing.T) {
	step := func(tool, args string) batchStep { return batchStep{Tool: tool, Args: json.RawMessage(args)} }
	if got := batchTime([]batchStep{step("browser_click", `{}`), step("browser_type", `{}`)}); got != 2*stepTime {
		t.Errorf("two actions: %s", got)
	}
	if got := batchTime([]batchStep{step("browser_wait", `{"timeout": 12}`)}); got != 12*time.Second+stepTime {
		t.Errorf("a wait: %s", got)
	}
	var many []batchStep
	for range 5 {
		many = append(many, step("browser_navigate", `{}`))
	}
	if got := batchTime(many); got != maxBatchTime {
		t.Errorf("five navigations: %s", got)
	}
}

func TestBatchLogsEachStep(t *testing.T) {
	g := batchOn(t)
	g.ok("browser_batch", `{"steps": [
		{"tool": "type", "args": {"ref": "e1", "text": "hunter2"}},
		{"tool": "click", "args": {"ref": "e2"}}]}`)
	events, _, err := g.r.store.EventPage(store.EventQuery{WorkspaceID: g.c.WorkspaceID, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range events {
		if strings.Contains(e.Args+e.Text, "hunter2") {
			t.Errorf("a secret in the log: %+v", e)
		}
		got = append(got, e.Tool+" "+e.Args)
	}
	slices.Reverse(got) // newest first
	for _, want := range []string{"browser_type step=1/2 ref=e1 text=••••", "browser_click step=2/2 ref=e2", "browser_batch steps=••••"} {
		if !slices.Contains(got, want) {
			t.Errorf("the log lacks %q: %q", want, got)
		}
	}
}

func TestBatchEveryToolIsDecided(t *testing.T) {
	notSteps := []string{"browser_batch", "browser_open", "browser_close", "browser_viewport", "browser_screenshot", "browser_animation", "browser_watch", "browser_cookies", "browser_state", "browser_downloads", "browser_transcript", "browser_handoff", "browser_fill_secret", "browser_workflow", "browser_render", "browser_pdf"}
	for _, tool := range base {
		if !slices.Contains(batchSteps, tool.Name) && !slices.Contains(notSteps, tool.Name) {
			t.Errorf("%s is neither a step nor left out of the batch's steps on purpose (batch.go, batch_test.go)", tool.Name)
		}
	}
	for _, name := range batchSteps {
		if (&Registry{tools: base}).tool(name) == nil {
			t.Errorf("step %s is not a tool", name)
		}
	}
}
