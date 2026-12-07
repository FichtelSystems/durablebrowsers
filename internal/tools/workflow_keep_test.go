package tools

import (
	"strings"
	"testing"
)

func keepRig(t *testing.T, params []WorkflowParam, steps []WorkflowStep) *rig {
	t.Helper()
	g := newRig(t)
	g.saveFlow("login", "", params, steps)
	return g
}

var (
	seedNav  = WorkflowStep{Tool: "browser_navigate", Value: "https://shop.test/start"}
	seedType = WorkflowStep{Tool: "browser_type", Param: "username"}
)

func TestSaveKeepsTheParameterName(t *testing.T) {
	g := keepRig(t, []WorkflowParam{{Name: "username", Kind: "text"}}, []WorkflowStep{seedNav, seedType})
	g.searchSteps("abc") // the field is named Search: it would be "search"
	saved := g.flow(`{"action": "save", "name": "login"}`)
	if !strings.Contains(saved, "version 2") || !strings.Contains(saved, "← username") || strings.Contains(saved, "← search") {
		t.Errorf("the name is not kept:\n%s", saved)
	}
	if strings.Contains(saved, "params changed") || !strings.Contains(saved, `"params": {"username"`) {
		t.Errorf("nothing changed for a caller:\n%s", saved)
	}
	shown := g.flow(`{"action": "show", "name": "login"}`)
	if !strings.Contains(shown, "username") || strings.Contains(shown, "← search") {
		t.Errorf("show:\n%s", shown)
	}
}

func TestSaveSaysANewParameter(t *testing.T) {
	g := keepRig(t, nil, []WorkflowStep{seedNav})
	g.searchSteps("abc")
	saved := g.flow(`{"action": "save", "name": "login"}`)
	if !strings.Contains(saved, "params changed since the previous version (callers change): added search\n") {
		t.Errorf("a new parameter:\n%s", saved)
	}
}

func TestSaveSaysARemovedParameter(t *testing.T) {
	g := keepRig(t, []WorkflowParam{{Name: "username", Kind: "text"}}, []WorkflowStep{seedNav, seedType})
	page := g.ok("browser_navigate", `{"url": "https://shop.test/start"}`)
	g.ok("browser_click", `{"ref": "`+refIn(t, page, "link", "Next page")+`"}`)
	saved := g.flow(`{"action": "save", "name": "login"}`)
	if !strings.Contains(saved, "params changed since the previous version (callers change): removed username\n") {
		t.Errorf("a removed parameter:\n%s", saved)
	}
}

func TestKeepParamsRules(t *testing.T) {
	text := func(n string) WorkflowParam { return WorkflowParam{Name: n, Kind: "text"} }
	secret := func(n, s string) WorkflowParam { return WorkflowParam{Name: n, Kind: "secret", Default: s} }
	flow := func(tool, param string) WorkflowStep { return WorkflowStep{Tool: tool, Param: param} }

	// The same secret keeps its name though it moved; then position.
	prev := []WorkflowParam{secret("pw", "shop"), secret("pin", "bank"), text("username")}
	prevSteps := []WorkflowStep{flow("browser_fill_secret", "pw"), flow("browser_fill_secret", "pin"), flow("browser_type", "username")}
	ps := []WorkflowParam{secret("code", "bank"), secret("password", "shop"), text("login_name")}
	ss := []WorkflowStep{flow("browser_fill_secret", "code"), flow("browser_fill_secret", "password"), flow("browser_type", "login_name")}
	if line := keepParams(prev, prevSteps, ps, ss); line != "" || ps[0].Name != "pin" || ps[1].Name != "pw" || ps[2].Name != "username" || ss[0].Param != "pin" || ss[2].Param != "username" {
		t.Errorf("secret then position: %q %v %v", line, ps, ss)
	}

	// The same position but another tool is not the same value.
	ps = []WorkflowParam{text("pick")}
	ss = []WorkflowStep{flow("browser_select", "pick")}
	if line := keepParams([]WorkflowParam{text("username")}, []WorkflowStep{flow("browser_type", "username")}, ps, ss); ps[0].Name != "pick" || !strings.Contains(line, "renamed username → pick") {
		t.Errorf("another tool: %q %v", line, ps)
	}

	// An unmatched new name that an old name kept equals is numbered.
	ps = []WorkflowParam{text("login_name"), text("username")}
	ss = []WorkflowStep{flow("browser_type", "login_name"), flow("browser_click", "username")}
	keepParams([]WorkflowParam{text("username")}, []WorkflowStep{flow("browser_type", "username")}, ps, ss)
	if ps[0].Name != "username" || ps[1].Name != "username_2" || ss[1].Param != "username_2" {
		t.Errorf("a name taken: %v %v", ps, ss)
	}
}

func TestSaveKeepsNamesOfTheWorkflowItShadows(t *testing.T) {
	g := newRig(t)
	g.saveFlow("login", "/src/other", []WorkflowParam{{Name: "username", Kind: "text"}}, []WorkflowStep{seedNav, seedType})
	g.searchSteps("abc")
	saved := g.flow(`{"action": "save", "name": "login"}`)
	if !strings.Contains(saved, "version 1") || !strings.Contains(saved, "← username") || strings.Contains(saved, "params changed") {
		t.Errorf("the shadowing save:\n%s", saved)
	}
}
