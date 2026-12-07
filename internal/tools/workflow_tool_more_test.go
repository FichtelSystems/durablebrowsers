package tools

import (
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/secrets"
)

// Run by name from a page on another site, one that does not go to its site first is refused and nothing is
// done (a checkout made on one shop never types into another's form and clicks its Pay); on a new browser it
// is refused before a browser is opened.
func TestWorkflowToolRunsOnlyOnItsSite(t *testing.T) {
	g := newRig(t)
	g.saveFlow("checkout", "", userParam, loginSteps()[1:]) // type, click: no navigation
	g.ok("browser_navigate", `{"url": "https://else.test/start"}`)
	before, _ := g.r.store.Steps(g.current(), 0, 100)
	got := g.failing("browser_workflow", `{"action": "run", "name": "checkout", "params": {"user": "4111-card"}}`)
	if !strings.Contains(got, `"checkout" is for shop.test: go there first, or run it on a session that is there`) {
		t.Errorf("the refusal: %s", got)
	}
	if tab := g.tab(); tab.Field != "" || len(tab.Clicks) != 0 || !strings.Contains(tab.URL, "else.test") {
		t.Errorf("something was done: %+v", tab)
	}
	if after, _ := g.r.store.Steps(g.current(), 0, 100); len(after) != len(before) {
		t.Errorf("the replay has %d steps, had %d", len(after), len(before))
	}

	// One that goes to its site first runs from the other site.
	g.saveFlow("sign-in", "", userParam, loginSteps()[:2])
	if got := g.flow(`{"action": "run", "name": "sign-in", "params": {"user": "alice"}}`); !strings.Contains(got, "ran sign-in: 2 steps") {
		t.Errorf("with its navigation:\n%s", got)
	}
	if tab := g.tab(); tab.Field != "alice" || !strings.Contains(tab.URL, "shop.test") {
		t.Errorf("the tab: %+v", tab)
	}
	// On its own site the one without a navigation runs.
	if got := g.flow(`{"action": "run", "name": "checkout", "params": {"user": "bob"}}`); !strings.Contains(got, "ran checkout: 2 steps") {
		t.Errorf("on its site:\n%s", got)
	}

	// Without a session: refused, and no browser was started.
	h := newRig(t)
	h.saveFlow("checkout", "", userParam, loginSteps()[1:])
	if got := h.failing("browser_workflow", `{"action": "run", "name": "checkout", "params": {"user": "x"}}`); !strings.Contains(got, `"checkout" is for shop.test`) {
		t.Errorf("no session: %s", got)
	}
	h.mu.Lock()
	n := len(h.browsers)
	h.mu.Unlock()
	if n != 0 {
		t.Errorf("%d browsers were started", n)
	}
}

func TestWorkflowToolSaveNeedsANavigation(t *testing.T) {
	g := newRig(t)
	g.ok("browser_navigate", `{"url": "https://shop.test/start"}`)
	opened := g.ok("browser_tabs", `{"action": "open", "url": "https://shop.test/start"}`)
	g.ok("browser_type", `{"ref": "`+refIn(t, opened, "textbox", "Search")+`", "text": "abc"}`)
	got := g.failing("browser_workflow", `{"action": "save", "name": "x"}`)
	if !strings.Contains(got, "not saved: your last steps have no navigation to begin with") {
		t.Errorf("no navigation: %s", got)
	}
	if list, _ := g.r.store.Workflows(g.c.WorkspaceID, ""); len(list) != 0 {
		t.Errorf("saved: %+v", list)
	}
	// Counted, the steps are of the site the page is on: saved.
	if got := g.flow(`{"action": "save", "name": "x", "steps": 1}`); !strings.Contains(got, `saved "x" for shop.test · version 1 · 1 step`) {
		t.Errorf("one step:\n%s", got)
	}
}

func TestRunWorkflowDeadline(t *testing.T) {
	g := newRig(t)
	vals := map[string]string{"user": "a"}
	out, err := g.run(WorkflowRun{Params: userParam, Steps: loginSteps()[:2], Values: vals, Deadline: time.Now()})
	if err != nil || !strings.Contains(out.Text, "(limit 5.0 s)") {
		t.Errorf("a deadline that passed: %v\n%s", err, out.Text)
	}
	out, err = g.run(WorkflowRun{Params: userParam, Steps: loginSteps()[:2], Values: vals, Deadline: time.Now().Add(time.Hour)})
	if err != nil || !strings.Contains(out.Text, "(limit 46.0 s)") {
		t.Errorf("a far deadline: %v\n%s", err, out.Text)
	}
}

// probesSeen is a guard of secret refusals for a test.
type probesSeen struct {
	refused map[string]int
	held    bool
}

func (p *probesSeen) Held(string) bool   { return p.held }
func (p *probesSeen) Refused(who string) { p.refused[who]++ }

// A save whose kept value is a secret's value is refused and counted with REST's refusals; a caller held is
// refused unchecked.
func TestWorkflowToolSaveCountsSecretRefusals(t *testing.T) {
	g, _, _ := secretRig(t, nil)
	sites, value := []string{"shop.test"}, "https://shop.test/start"
	if _, _, err := g.r.Secrets.Set(g.c.WorkspaceID, "addr", secrets.Change{Sites: &sites, Value: &value}); err != nil {
		t.Fatal(err)
	}
	p := &probesSeen{refused: map[string]int{}}
	g.r.Probes = p
	page := g.ok("browser_navigate", `{"url": "https://shop.test/start"}`)
	g.ok("browser_click", `{"ref": "`+refIn(t, page, "link", "Next page")+`"}`)
	if got := g.failing("browser_workflow", `{"action": "save", "name": "x"}`); !strings.Contains(got, "is one of the workspace's secrets") {
		t.Errorf("the refusal: %s", got)
	}
	if p.refused["owner"] != 1 {
		t.Errorf("counted: %v", p.refused)
	}
	p.held = true
	if got := g.failing("browser_workflow", `{"action": "save", "name": "x"}`); !strings.Contains(got, "wait before saving again") || p.refused["owner"] != 1 {
		t.Errorf("held: %s %v", got, p.refused)
	}
}
