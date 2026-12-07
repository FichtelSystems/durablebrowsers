package tools

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/page"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

func TestRunWorkflowAnswersADialogAClickOpened(t *testing.T) {
	g := newRig(t)
	g.opened()
	id := g.current()
	g.browser().DialogOnClick(g.tab().ID, cdptest.Dialog{Type: "prompt", Message: "Your name?"})
	steps := []WorkflowStep{
		{Tool: "browser_click", Locator: fakeLoc("button", "Go")},
		{Tool: "browser_dialog", Param: "name", Options: &WorkflowOptions{Accept: true}},
	}
	out, err := g.r.RunWorkflow(context.Background(), g.c, WorkflowRun{Session: id, Params: []WorkflowParam{{Name: "name", Kind: store.ParamText}}, Steps: steps, Values: map[string]string{"name": "Ada"}})
	if err != nil || !out.OK || out.Ran != 2 {
		t.Fatalf("the run: %v %+v\n%s", err, out, out.Text)
	}
	if handled, _ := g.browser().Dialogs(g.tab().ID); len(handled) != 1 || handled[0] != "accept Ada" {
		t.Errorf("the page was answered %v", handled)
	}
}

// A step that ended because a dialog opened in it (a click that calls alert, whose reads then get no answer)
// is the step's success, as for a call; a step that meets a dialog that was open before it is refused with
// the dialog's words, and a step that fails with none open fails.
func TestBatchStepTakesADialogItOpened(t *testing.T) {
	g := newRig(t)
	g.opened()
	id := g.current()
	p, err := g.r.host.SelectedPage(host.InWorkspace(g.c.WorkspaceID), id)
	if err != nil {
		t.Fatal(err)
	}
	b := &batchRun{sel: func() *page.Page { return p }}
	boom := errors.New("boom")
	_, err = b.on(context.Background(), p, "browser_click e2", func(context.Context, *page.Page, *strings.Builder) (string, error) { return "", boom })
	if !errors.Is(err, boom) {
		t.Errorf("a step that failed: %v", err)
	}
	res, err := b.on(context.Background(), p, "browser_click e2", func(ctx context.Context, p *page.Page, out *strings.Builder) (string, error) {
		g.browser().OpenDialog(g.tab().ID, cdptest.Dialog{Type: "alert", Message: "Hello"})
		for deadline := time.Now().Add(2 * time.Second); !dialogOpen(p) && time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		}
		out.WriteString("half an answer")
		return "", boom
	})
	if err != nil || res.note != "a dialog opened" || res.Text != "" {
		t.Errorf("a dialog opened in the step: %+v %v", res, err)
	}
	ran := false
	_, err = b.on(context.Background(), p, "browser_snapshot", func(context.Context, *page.Page, *strings.Builder) (string, error) { ran = true; return "", nil })
	if err == nil || ran || !strings.Contains(err.Error(), "alert dialog is open") {
		t.Errorf("a step on a page with a dialog: %v, ran %v", err, ran)
	}
	if _, err = b.on(context.Background(), p, "browser_dialog", func(context.Context, *page.Page, *strings.Builder) (string, error) { return "", nil }); err != nil {
		t.Errorf("the dialog's own step: %v", err)
	}
}

func TestRunWorkflowBoundsEachRead(t *testing.T) {
	g := newRig(t)
	g.opened()
	id := g.current()
	g.browser().Silent["Accessibility.getFullAXTree"] = true
	was := elementWait
	elementWait = 300 * time.Millisecond
	defer func() { elementWait = was }()
	start := time.Now()
	out, err := g.r.RunWorkflow(context.Background(), g.c, WorkflowRun{Session: id, Steps: []WorkflowStep{{Tool: "browser_click", Locator: fakeLoc("button", "Go")}}})
	took := time.Since(start)
	if err != nil || out.OK || out.Stopped == nil || !strings.Contains(out.Stopped.Why, "page could not be read") {
		t.Fatalf("the run: %v %+v\n%s", err, out.Stopped, out.Text)
	}
	if took > elementWait+minRead+snapTime+2*time.Second {
		t.Errorf("the run took %s", took)
	}
}

func TestRunWorkflowLimit(t *testing.T) {
	g := newRig(t)
	out, err := g.run(WorkflowRun{Limit: 20 * time.Second, Params: userParam, Steps: loginSteps()[:2], Values: map[string]string{"user": "x"}})
	if err != nil || !out.OK || out.Limit != 20*time.Second || !strings.Contains(out.Text, "(limit 20.0 s)") {
		t.Fatalf("%v %+v\n%s", err, out, out.Text)
	}
}

func TestRunWorkflowInsideACallIsLoggedOnce(t *testing.T) {
	g := newRig(t)
	g.call("browser_open", `{}`)
	id := g.current()
	k := &call{r: g.r, c: g.c, tool: "browser_workflow", args: json.RawMessage(`{"session": "` + id + `"}`), started: time.Now()}
	by, _ := g.r.Actor(g.c)
	k.by = by
	res, out, err := k.runWorkflow(context.Background(), WorkflowRun{Session: id, Steps: loginSteps()[:1]})
	if err != nil || !out.OK || res.IsError {
		t.Fatalf("%v %+v", err, res)
	}
	ev, _ := g.r.store.Events(id, 20)
	for _, e := range ev {
		if e.Tool == "browser_workflow" {
			t.Errorf("runWorkflow logged the run itself: %+v", e)
		}
	}
}

// expect.url is the origin, exactly, and then the path as a prefix.
func TestRunWorkflowURLIsOriginThenPrefix(t *testing.T) {
	for _, c := range []struct {
		want, got string
		ok        bool
	}{
		{"https://shop.test", "https://shop.test/", true},
		{"https://shop.test", "https://shop.test/account?x=1", true},
		{"https://shop.test/account", "https://shop.test/account/orders", true},
		{"https://shop.test/account", "https://shop.test/other", false},
		{"https://shop.test", "https://shop.test.evil.example/", false},
		{"https://shop.test", "https://shop.test@evil.example/", false},
		{"https://shop.test", "http://shop.test/", false},
		{"https://shop.test", "https://shop.test:8443/", false},
		{"https://shop.test:8443/a", "https://shop.test:8443/a/b", true},
		{"https://SHOP.test/a", "https://shop.test/a", true},
	} {
		if got := urlHolds(c.want, c.got); got != c.ok {
			t.Errorf("urlHolds(%q, %q) = %v", c.want, c.got, got)
		}
	}
	g := newRig(t)
	quick(t)
	steps := []WorkflowStep{{Tool: "browser_navigate", Value: "https://shop.test.evil.example/x", Expect: nil}}
	steps = append(steps, WorkflowStep{Tool: "browser_hover", Locator: fakeLoc("button", "Go"), Expect: &WorkflowExpect{URL: "https://shop.test"}})
	out, err := g.run(WorkflowRun{Steps: steps})
	if err != nil || out.OK || out.Stopped == nil || out.Stopped.Step != 2 || !strings.Contains(out.Stopped.Looked, "the address to start with https://shop.test") {
		t.Errorf("a longer host held: %v %+v\n%s", err, out.Stopped, out.Text)
	}
}

func TestFlowArgs(t *testing.T) {
	vals := map[string]string{"v": `x"},{"ref":"e9`, "acct": "shop"}
	for _, c := range []struct {
		st   WorkflowStep
		want string
	}{
		{WorkflowStep{Tool: "browser_navigate", Param: "v"}, `{"url":"x\"},{\"ref\":\"e9"}`},
		{WorkflowStep{Tool: "browser_click", Options: &WorkflowOptions{Double: true}}, `{"double":true,"ref":"e3"}`},
		{WorkflowStep{Tool: "browser_type", Param: "v", Options: &WorkflowOptions{Clear: true, Submit: true}}, `{"clear":true,"ref":"e3","submit":true,"text":"x\"},{\"ref\":\"e9"}`},
		{WorkflowStep{Tool: "browser_fill", Value: "Ada"}, `{"fields":[{"ref":"e3","value":"Ada"}]}`},
		{WorkflowStep{Tool: "browser_select", Value: "Deutsch"}, `{"ref":"e3","values":["Deutsch"]}`},
		{WorkflowStep{Tool: "browser_press", Value: "Enter"}, `{"key":"Enter","ref":"e3"}`},
		{WorkflowStep{Tool: "browser_hover"}, `{"ref":"e3"}`},
		{WorkflowStep{Tool: "browser_fill_secret", Param: "acct", Options: &WorkflowOptions{Code: true}}, `{"code":true,"ref":"e3","secret":"shop"}`},
		{WorkflowStep{Tool: "browser_fill_secret", Secret: "bank"}, `{"ref":"e3","secret":"bank"}`},
		{WorkflowStep{Tool: "browser_dialog", Value: "Ada", Options: &WorkflowOptions{Accept: true}}, `{"accept":true,"ref":"e3","text":"Ada"}`},
		{WorkflowStep{Tool: "browser_dialog"}, `{"accept":false,"ref":"e3"}`},
	} {
		ref := "e3"
		if c.st.Tool == "browser_navigate" {
			ref = ""
		}
		got, err := flowArgs(c.st, ref, vals)
		if err != nil || string(got) != c.want {
			t.Errorf("%s: %s, %v; want %s", c.st.Tool, got, err, c.want)
		}
	}
	// A press with no element has no ref.
	if got, _ := flowArgs(WorkflowStep{Tool: "browser_press", Value: "Escape"}, "", nil); string(got) != `{"key":"Escape"}` {
		t.Errorf("a press without an element: %s", got)
	}
}

func TestRunWorkflowFillAndPress(t *testing.T) {
	g := newRig(t)
	g.call("browser_open", `{"url": "https://shop.test/start"}`)
	steps := []WorkflowStep{
		{Tool: "browser_fill", Locator: fakeLoc("textbox", "Search"), Param: "q"},
		{Tool: "browser_press", Locator: fakeLoc("textbox", "Search"), Value: "Enter"},
	}
	out, err := g.run(WorkflowRun{Params: []WorkflowParam{{Name: "q", Kind: store.ParamText}}, Steps: steps, Values: map[string]string{"q": "kettle"}})
	if err != nil || !out.OK {
		t.Fatalf("%v %+v\n%s", err, out.Stopped, out.Text)
	}
	if g.tab().Field != "kettle" {
		t.Errorf("the field holds %q", g.tab().Field)
	}
}

func TestRunWorkflowApprovalOnNavigationAndStar(t *testing.T) {
	g := newRig(t)
	g.call("browser_open", `{"url": "https://shop.test/start"}`)
	id := g.current()
	g.setSettings(`{"approvals": [{"pattern": "shop.test/checkout", "tools": ["browser_navigate"]}]}`)
	steps := []WorkflowStep{{Tool: "browser_navigate", Value: "https://shop.test/checkout/pay"}}
	start := func(steps []WorkflowStep) chan *RunOutcome {
		done := make(chan *RunOutcome, 1)
		go func() {
			out, err := g.r.RunWorkflow(context.Background(), g.c, WorkflowRun{Session: id, Steps: steps})
			if err != nil {
				t.Error(err)
			}
			done <- out
		}()
		return done
	}
	done := start(steps)
	if ap := g.waitingCalls(1)[0]; ap.Tool != "browser_navigate" || !strings.Contains(ap.What, "shop.test/checkout/pay") && ap.Address == "" {
		t.Fatalf("the approval: %+v", ap)
	}
	if u := g.tab().URL; strings.Contains(u, "checkout") {
		t.Fatalf("the page went before the owner said so: %s", u)
	}
	if err := g.decide(id, false, "no"); err != nil {
		t.Fatal(err)
	}
	if out := <-done; out.OK || out.Stopped == nil || out.Stopped.Step != 1 || !strings.Contains(out.Stopped.Why, "refused") || strings.Contains(g.tab().URL, "checkout") {
		t.Fatalf("refused: %+v\n%s", out.Stopped, out.Text)
	}

	g.setSettings(`{"approvals": [{"pattern": "shop.test", "tools": ["*"]}]}`)
	both := []WorkflowStep{steps[0], {Tool: "browser_click", Locator: fakeLoc("button", "Go")}}
	done = start(both)
	for i := 0; i < 2; i++ {
		g.waitingCalls(1)
		if err := g.decide(id, true, ""); err != nil {
			t.Fatal(err)
		}
	}
	if out := <-done; !out.OK || clicks(g) != 1 {
		t.Fatalf("approved twice: %+v clicks %d\n%s", out.Stopped, clicks(g), out.Text)
	}
}

// A secret on a page of another site is not typed: the run stops with the words of the refusal and the field
// stays empty.
func TestRunWorkflowSecretOnAnotherSiteIsNotFilled(t *testing.T) {
	g, _, _ := secretRig(t, nil)
	g.call("browser_open", `{"url": "https://elsewhere.test/login"}`)
	id := g.current()
	out, err := g.r.RunWorkflow(context.Background(), g.c, WorkflowRun{Session: id, Steps: []WorkflowStep{{Tool: "browser_fill_secret", Locator: fakeLoc("textbox", "Search"), Secret: "shop"}}})
	if err != nil || out.OK || out.Stopped == nil || !strings.Contains(out.Stopped.Why, "the secret was not filled") {
		t.Fatalf("%v %+v\n%s", err, out.Stopped, out.Text)
	}
	if f := g.tab().Field; f != "" {
		t.Errorf("the field holds %q", f)
	}
	if strings.Contains(out.Text, fillValue) {
		t.Errorf("the answer holds the secret:\n%s", out.Text)
	}
}

// The address rules answer a parameter that is an address as they answer a call: the daemon's own and a
// private one are refused with their words, and nothing is opened.
func TestRunWorkflowAddressRulesWords(t *testing.T) {
	g := newRig(t)
	g.r.Self = []string{"127.0.0.1:4331"}
	g.setSettings(`{"addresses":{"allowPrivate":false}}`)
	g.call("browser_open", `{"url": "https://shop.test/start"}`)
	id := g.current()
	params := []WorkflowParam{{Name: "to", Kind: store.ParamText}}
	for _, to := range []string{"http://127.0.0.1:4331/api/v1/state", "http://10.0.0.5/admin"} {
		want := g.r.Refused(g.c.WorkspaceID, to)
		if want == "" {
			t.Fatalf("%s is not refused", to)
		}
		out, err := g.r.RunWorkflow(context.Background(), g.c, WorkflowRun{Session: id, Params: params, Steps: []WorkflowStep{{Tool: "browser_navigate", Param: "to"}}, Values: map[string]string{"to": to}})
		if err != nil || out.OK || out.Stopped == nil || out.Stopped.Why != "the step failed: "+want {
			t.Errorf("%s: %v %+v, want %q", to, err, out.Stopped, want)
		}
		if u := g.tab().URL; strings.Contains(u, "127.0.0.1") || strings.Contains(u, "10.0.0.5") {
			t.Errorf("the tab opened %s", u)
		}
	}
	if want := g.r.Refused(g.c.WorkspaceID, "http://10.0.0.5/admin"); want != whyPrivate {
		t.Errorf("a private address: %q", want)
	}
	if want := g.r.Refused(g.c.WorkspaceID, "http://127.0.0.1:4331/"); want != isSelf {
		t.Errorf("the daemon's own address: %q", want)
	}
}

func TestRunWorkflowEndsWithItsRequestAndItsSession(t *testing.T) {
	g := newRig(t)
	g.call("browser_open", `{"url": "https://shop.test/start"}`)
	id := g.current()
	g.setSettings(`{"approvals": [{"pattern": "shop.test", "tools": ["browser_click"]}]}`)
	steps := []WorkflowStep{{Tool: "browser_click", Locator: fakeLoc("button", "Go")}}
	begin := func(ctx context.Context) chan *RunOutcome {
		done := make(chan *RunOutcome, 1)
		go func() {
			out, err := g.r.RunWorkflow(ctx, g.c, WorkflowRun{Session: id, Steps: steps})
			if err != nil {
				t.Error(err)
			}
			done <- out
		}()
		return done
	}
	result := func(done chan *RunOutcome) *RunOutcome {
		t.Helper()
		select {
		case out := <-done:
			return out
		case <-time.After(10 * time.Second):
			t.Fatal("the run did not end")
			return nil
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := begin(ctx)
	g.waitingCalls(1)
	cancel()
	if out := result(done); out.OK || clicks(g) != 0 {
		t.Errorf("a cancelled request: %+v clicks %d\n%s", out.Stopped, clicks(g), out.Text)
	}

	done = begin(context.Background())
	g.waitingCalls(1)
	closed := g.call("browser_close", `{}`)
	if closed.IsError {
		t.Fatalf("close: %s", closed.Text)
	}
	if out := result(done); out.OK || clicks(g) != 0 {
		t.Errorf("a session closed under the run: %+v clicks %d\n%s", out.Stopped, clicks(g), out.Text)
	}
}
