package tools

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/page"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

func fakeLoc(role, name string) *page.Locator {
	return &page.Locator{V: 1, Role: role, Name: name, Nth: 1, Of: 1}
}

func quick(t *testing.T) {
	t.Helper()
	was := elementWait
	elementWait = 150 * time.Millisecond
	t.Cleanup(func() { elementWait = was })
}

func (g *rig) run(run WorkflowRun) (*RunOutcome, error) {
	g.t.Helper()
	if run.Session == "" {
		g.call("browser_open", `{}`)
		run.Session = g.current()
	}
	return g.r.RunWorkflow(context.Background(), g.c, run)
}

func loginSteps() []WorkflowStep {
	return []WorkflowStep{
		{Tool: "browser_navigate", Value: "https://shop.test/start"},
		{Tool: "browser_type", Locator: fakeLoc("textbox", "Search"), Param: "user", Options: &WorkflowOptions{Clear: true}},
		{Tool: "browser_click", Locator: fakeLoc("link", "Next page"), Expect: &WorkflowExpect{URL: "https://shop.test/next"}},
	}
}

const typedUser = "uniq-kettle-user-7731-qzx"

var userParam = []WorkflowParam{{Name: "user", Kind: store.ParamText}}

func TestRunWorkflowRunsEveryStep(t *testing.T) {
	g := newRig(t)
	const user = `"><script>alert(1)</script> 'x`
	// The typing alone, to read the field before the click moves on.
	if out, err := g.run(WorkflowRun{Params: userParam, Steps: loginSteps()[:2], Values: map[string]string{"user": user}}); err != nil || !out.OK {
		t.Fatalf("typing: %v %+v", err, out)
	}
	if got := g.tab().Field; got != user {
		t.Errorf("the field holds %q", got)
	}
	out, err := g.run(WorkflowRun{Name: "sign-in", Version: 1, Params: userParam, Steps: loginSteps(), Values: map[string]string{"user": user}})
	if err != nil {
		t.Fatal(err)
	}
	if !out.OK || out.Ran != 3 || out.Stopped != nil || !strings.Contains(out.Text, "ran sign-in: 3 steps in ") || !strings.Contains(out.Text, "(limit 60.0 s)") {
		t.Fatalf("the run: %+v\n%s", out, out.Text)
	}
	if tab := g.tab(); !strings.HasSuffix(strings.TrimRight(tab.URL, "/"), "/next") {
		t.Errorf("the tab is at %s", tab.URL)
	}
	// Every acting step is a step of the replay, and its row says no value.
	_, steps := g.replay(5) // the typing alone, then the whole run
	steps = steps[2:]
	for i, tool := range []string{"browser_navigate", "browser_type", "browser_click"} {
		if steps[i].Tool != tool {
			t.Errorf("replay step %d is %s", i+1, steps[i].Tool)
		}
	}
	if strings.Contains(steps[1].Args, "script") {
		t.Errorf("the typed text is in the replay: %s", steps[1].Args)
	}
}

func TestRunWorkflowStopsAtAChangedField(t *testing.T) {
	g := newRig(t)
	quick(t)
	steps := loginSteps()
	steps[1].Locator = fakeLoc("textbox", "Username")
	out, err := g.run(WorkflowRun{Name: "sign-in", Params: userParam, Steps: steps, Values: map[string]string{"user": typedUser}})
	if err != nil {
		t.Fatal(err)
	}
	if out.OK || out.Ran != 1 || out.Stopped == nil || out.Stopped.Step != 2 || out.Stopped.Tool != "browser_type" {
		t.Fatalf("the run: %+v\n%s", out, out.Text)
	}
	if out.Stopped.Looked != `textbox "Username"` || !strings.Contains(out.Stopped.Why, `no element is textbox "Username"`) {
		t.Errorf("the stop: %+v", out.Stopped)
	}
	for _, want := range []string{"stopped at step 2 of 3 (type)", `looked for: textbox "Username"`, `- textbox "Search" [ref=e`, "the page:", `button "Go"`} {
		if !strings.Contains(out.Text, want) {
			t.Errorf("the answer lacks %q:\n%s", want, out.Text)
		}
	}
	if len(out.Text) > 4000 {
		t.Errorf("the answer is %d bytes", len(out.Text))
	}
	if tab := g.tab(); tab.Field != "" || len(tab.Clicks) != 0 {
		t.Errorf("a step after the stop ran: %+v", tab)
	}
	// The log has the call and the step before it, failed, without a value.
	ev, _ := g.r.store.Events(g.current(), 20)
	found := false
	for _, e := range ev {
		if e.Tool == "browser_workflow" && e.Failed {
			found = true
		}
		if strings.Contains(e.Args, typedUser) || strings.Contains(e.Text, typedUser) || strings.Contains(e.Text, "Username") {
			t.Errorf("the log holds a value or a page's text: %+v", e)
		}
	}
	if !found {
		t.Errorf("no failed browser_workflow in the log: %+v", ev)
	}
}

func TestRunWorkflowChecksWhatAStepExpects(t *testing.T) {
	g := newRig(t)
	quick(t)
	nav := WorkflowStep{Tool: "browser_navigate", Value: "https://shop.test/start"}
	click := func(e WorkflowExpect) []WorkflowStep {
		return []WorkflowStep{nav, {Tool: "browser_click", Locator: fakeLoc("link", "Next page"), Expect: &e}}
	}
	for _, c := range []struct {
		name   string
		expect WorkflowExpect
		ok     bool
		looked string
		why    string
	}{
		{"address", WorkflowExpect{URL: "https://shop.test/next"}, true, "", ""},
		{"wrong address", WorkflowExpect{URL: "https://shop.test/welcome"}, false, "the address to start with https://shop.test/welcome", "the page is at https://shop.test/next"},
		{"shown", WorkflowExpect{Shows: fakeLoc("button", "Go")}, true, "", ""},
		{"not shown", WorkflowExpect{Shows: fakeLoc("button", "Welcome")}, false, `the page to show button "Welcome"`, "it is not on the page"},
		{"gone", WorkflowExpect{Gone: fakeLoc("button", "Welcome")}, true, "", ""},
		{"not gone", WorkflowExpect{Gone: fakeLoc("button", "Go")}, false, `the page to be gone: button "Go"`, "it is still on the page"},
	} {
		out, err := g.run(WorkflowRun{Steps: click(c.expect)})
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		switch {
		case c.ok && !out.OK:
			t.Errorf("%s: stopped: %+v\n%s", c.name, out.Stopped, out.Text)
		case !c.ok && (out.OK || out.Stopped == nil || out.Stopped.Step != 2 || out.Stopped.Looked != c.looked || !strings.Contains(out.Stopped.Why, c.why)):
			t.Errorf("%s: %+v\n%s", c.name, out.Stopped, out.Text)
		}
	}
}

// The values of a run are checked before anything runs: one that is missing, one that is not a parameter, a
// secret's name that is not one.
func TestRunWorkflowChecksItsValues(t *testing.T) {
	g := newRig(t)
	for _, c := range []struct {
		name   string
		params []WorkflowParam
		values map[string]string
		want   string
	}{
		{"missing", userParam, nil, "params.user: this run needs a value"},
		{"unknown", userParam, map[string]string{"user": "a", "nick": "b"}, "params.nick: not one of its parameters: user"},
		{"long", userParam, map[string]string{"user": strings.Repeat("x", maxStepValue+1)}, "params.user: at most"},
		{"nul", userParam, map[string]string{"user": "a\x00b"}, "no NUL"},
	} {
		_, err := g.r.RunWorkflow(context.Background(), g.c, WorkflowRun{Session: "s_none", Params: c.params, Steps: loginSteps(), Values: c.values})
		var bad *RunValueError
		if !errors.As(err, &bad) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	// A default is the value when a run gives none.
	p := []WorkflowParam{{Name: "user", Kind: store.ParamText, Default: "alice"}}
	if out, err := g.run(WorkflowRun{Params: p, Steps: loginSteps()[:2]}); err != nil || !out.OK {
		t.Fatalf("a default: %v %+v", err, out)
	}
	if g.tab().Field != "alice" {
		t.Errorf("the field holds %q", g.tab().Field)
	}
	// Steps that are not a workflow are refused as when they were saved.
	var inv *WorkflowInvalid
	if _, err := g.r.RunWorkflow(context.Background(), g.c, WorkflowRun{Steps: []WorkflowStep{{Tool: "browser_evaluate"}}}); !errors.As(err, &inv) {
		t.Errorf("a step that is no workflow's: %v", err)
	}
}

func TestRunWorkflowHoldsTheCallersLimits(t *testing.T) {
	g := newRig(t)
	g.call("browser_open", `{}`)
	id := g.current()
	steps := []WorkflowStep{{Tool: "browser_navigate", Value: "https://shop.test/a"}, {Tool: "browser_select", Locator: fakeLoc("button", "Go"), Value: "a"}}

	view := g.c
	view.KeyID, view.View = "k_view", true
	if _, err := g.r.RunWorkflow(context.Background(), view, WorkflowRun{Session: id, Steps: steps}); !errors.Is(err, ErrViewRole) {
		t.Errorf("a view key: %v", err)
	}
	core := g.c
	core.KeyID, core.Tools = "k_core", SetCore
	if _, err := g.r.RunWorkflow(context.Background(), core, WorkflowRun{Session: id, Steps: steps}); !errors.Is(err, ErrNotInSet) || !strings.Contains(err.Error(), "step 2") {
		t.Errorf("a core key and browser_select: %v", err)
	}
	if n := len(g.tab().Clicks); n != 0 || g.tab().URL != "about:blank" && !strings.Contains(g.tab().URL, "blank") {
		t.Errorf("a step ran for a refused caller: %+v", g.tab())
	}

	other, err := g.r.store.CreateWorkspace("other", "")
	if err != nil {
		t.Fatal(err)
	}
	stranger := Caller{WorkspaceID: other.ID, Client: "test", Tools: SetFull}
	out, err := g.r.RunWorkflow(context.Background(), stranger, WorkflowRun{Session: id, Steps: steps[:1]})
	if err != nil || out.OK || out.Stopped != nil || out.Ran != 0 || !strings.Contains(out.Text, "no session "+id) {
		t.Errorf("a session of another workspace: %v %+v\n%s", err, out, out.Text)
	}
	if strings.Contains(g.tab().URL, "shop.test/a") {
		t.Error("a stranger navigated the session")
	}
}

// The address rules hold for a navigation of a run, as for a call: a parameter that is an address the
// workspace refuses stops the run at that step, and nothing is opened.
func TestRunWorkflowKeepsTheAddressRules(t *testing.T) {
	g := newRig(t)
	g.setSettings(`{"allowSchemes": ["https"]}`)
	steps := []WorkflowStep{{Tool: "browser_navigate", Param: "to"}}
	out, err := g.run(WorkflowRun{Params: []WorkflowParam{{Name: "to", Kind: store.ParamText}}, Steps: steps, Values: map[string]string{"to": "file:///etc/passwd"}})
	if err != nil {
		t.Fatal(err)
	}
	if out.OK || out.Stopped == nil || out.Stopped.Step != 1 || !strings.Contains(out.Stopped.Why, "refused") && !strings.Contains(out.Stopped.Why, "not") {
		t.Fatalf("a refused address: %+v\n%s", out.Stopped, out.Text)
	}
	if u := g.tab().URL; strings.HasPrefix(u, "file:") {
		t.Errorf("the tab opened %s", u)
	}
}

// A step a rule covers waits for the owner like any call: the run goes on when the owner approves, and stops
// there, with the step not done, when the owner refuses.
func TestRunWorkflowWaitsForApproval(t *testing.T) {
	g := newRig(t)
	g.call("browser_open", `{"url": "https://shop.test/start"}`)
	id := g.current()
	g.setSettings(`{"approvals": [{"pattern": "shop.test", "tools": ["browser_click"]}]}`)
	steps := []WorkflowStep{{Tool: "browser_click", Locator: fakeLoc("button", "Go")}}
	start := func() chan *RunOutcome {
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
	done := start()
	ap := g.waitingCalls(1)[0]
	if ap.Tool != "browser_click" || ap.SessionID != id {
		t.Fatalf("the approval: %+v", ap)
	}
	if n := clicks(g); n != 0 {
		t.Fatalf("%d clicks before the owner said so", n)
	}
	if err := g.decide(id, true, ""); err != nil {
		t.Fatal(err)
	}
	if out := <-done; !out.OK || clicks(g) != 1 {
		t.Fatalf("approved: %+v clicks %d\n%s", out.Stopped, clicks(g), out.Text)
	}

	done = start()
	g.waitingCalls(1)
	if err := g.decide(id, false, "not this one"); err != nil {
		t.Fatal(err)
	}
	out := <-done
	if out.OK || out.Stopped == nil || !strings.Contains(out.Stopped.Why, "refused") || clicks(g) != 1 {
		t.Fatalf("refused: %+v clicks %d\n%s", out.Stopped, clicks(g), out.Text)
	}
}

// A secret is filled from the vault by its name, which may be a parameter: the value is in no answer of the
// run, and a value that is not a secret's name is refused before the run.
func TestRunWorkflowFillsASecretByName(t *testing.T) {
	g, _, _ := secretRig(t, nil)
	g.call("browser_open", `{"url": "https://shop.test/login"}`)
	id := g.current()
	steps := []WorkflowStep{{Tool: "browser_fill_secret", Locator: fakeLoc("textbox", "Search"), Param: "account"}}
	params := []WorkflowParam{{Name: "account", Kind: store.ParamSecret, Default: "shop"}}
	out, err := g.r.RunWorkflow(context.Background(), g.c, WorkflowRun{Session: id, Params: params, Steps: steps})
	if err != nil {
		t.Fatal(err)
	}
	if !out.OK || strings.Contains(out.Text, fillValue) {
		t.Fatalf("the run: %+v\n%s", out.Stopped, out.Text)
	}
	if _, err := g.r.RunWorkflow(context.Background(), g.c, WorkflowRun{Session: id, Params: params, Steps: steps, Values: map[string]string{"account": fillValue + " not a name"}}); err == nil {
		t.Error("a value that is no secret's name was taken")
	}
	// A secret that is not the workspace's stops the run at the step.
	out, err = g.r.RunWorkflow(context.Background(), g.c, WorkflowRun{Session: id, Params: params, Steps: steps, Values: map[string]string{"account": "nothere"}})
	if err != nil || out.OK || out.Stopped == nil || !strings.Contains(out.Stopped.Why, "no secret nothere") {
		t.Errorf("an unknown secret: %v %+v", err, out)
	}
	// A secret on another site is not typed.
	g.call("browser_navigate", `{"url": "https://elsewhere.test/login"}`)
	out, err = g.r.RunWorkflow(context.Background(), g.c, WorkflowRun{Session: id, Params: params, Steps: steps})
	if err != nil || out.OK || out.Stopped == nil || strings.Contains(out.Text, fillValue) {
		t.Errorf("a secret on another site: %v %+v", err, out)
	}
}

func TestRunWorkflowIsBounded(t *testing.T) {
	g := newRig(t)
	if got := runBudget(loginSteps()); got != 60*time.Second {
		t.Errorf("the budget of three steps: %s", got)
	}
	if got := runBudget(loginSteps()[:1]); got != navigateTime {
		t.Errorf("the budget of a navigation: %s", got)
	}
	was := maxRunTime
	maxRunTime = time.Nanosecond
	defer func() { maxRunTime = was }()
	out, err := g.run(WorkflowRun{Params: userParam, Steps: loginSteps(), Values: map[string]string{"user": "alice"}})
	if err != nil {
		t.Fatal(err)
	}
	if out.OK || out.Stopped == nil || !strings.Contains(out.Stopped.Why, "time") || out.Limit != time.Nanosecond {
		t.Errorf("the run: %+v\n%s", out.Stopped, out.Text)
	}
}
