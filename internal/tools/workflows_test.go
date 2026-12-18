package tools

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/FichtelSystems/durablebrowsers/internal/page"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

// The issue's done check: a workflow saved from a sign-in, its user name marked as a parameter and its
// password filled from a secret, has one parameter and no password, and no user name, in its file.
func TestWorkflowFromASignIn(t *testing.T) {
	g, _, _ := secretRig(t, nil)
	const user = "kettle-user-7731"
	g.ok("browser_navigate", `{"url": "https://shop.test/login"}`)
	g.ok("browser_snapshot", `{}`)
	g.ok("browser_type", `{"ref": "e1", "text": "`+user+`", "submit": false, "clear": true}`)
	g.ok("browser_fill_secret", `{"ref": "e1", "secret": "shop"}`)
	g.ok("browser_click", `{"ref": "e2"}`)
	x, steps := g.replay(4)

	site, flow, params, err := WorkflowFromReplay(steps, []WorkflowPick{{Step: 1}, {Step: 2, Param: "user"}, {Step: 3}, {Step: 4}})
	if err != nil {
		t.Fatal(err)
	}
	if site != "shop.test" || len(flow) != 4 {
		t.Fatalf("site %q, %d steps", site, len(flow))
	}
	if len(params) != 1 || params[0] != (WorkflowParam{Name: "user", Kind: store.ParamText}) {
		t.Errorf("the parameters: %+v", params)
	}
	nav, typed, fill, click := flow[0], flow[1], flow[2], flow[3]
	if nav.Tool != "browser_navigate" || nav.Value != "https://shop.test/login" || nav.Locator != nil || nav.From != 1 {
		t.Errorf("the navigation: %+v", nav)
	}
	if typed.Locator == nil || typed.Locator.Role != "textbox" || typed.Param != "user" || typed.Value != "" || typed.Options == nil || !typed.Options.Clear || typed.Options.Submit || typed.Line == "" {
		t.Errorf("the typing: %+v %+v", typed, typed.Options)
	}
	if fill.Tool != "browser_fill_secret" || fill.Secret != "shop" || fill.Value != "" || fill.Param != "" || fill.Locator == nil {
		t.Errorf("the fill of the secret: %+v", fill)
	}
	if click.Locator == nil || click.Value != "" {
		t.Errorf("the click: %+v", click)
	}

	file, _ := json.Marshal(map[string]any{"format": WorkflowFormat, "site": site, "params": params, "steps": flow})
	for _, never := range []string{fillValue, fillSeed, user} {
		if strings.Contains(string(file), never) {
			t.Errorf("the workflow's file holds %q: %s", never, file)
		}
	}

	// Through the store and back it is the same.
	ps, ss := WorkflowToStore(params, flow)
	w, err := g.r.store.CreateWorkflow(store.Workflow{WorkspaceID: g.c.WorkspaceID, Name: "sign-in", Site: site}, store.WorkflowVersion{FromSession: x, Params: ps, Steps: ss})
	if err != nil {
		t.Fatal(err)
	}
	v, err := g.r.store.WorkflowVersionOf(w.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	gotParams, gotSteps := WorkflowFromStore(v)
	back, _ := json.Marshal(map[string]any{"format": WorkflowFormat, "site": site, "params": gotParams, "steps": gotSteps})
	if string(back) != string(file) {
		t.Errorf("stored and read back:\n%s\nwant\n%s", back, file)
	}

	// Without the parameter, the typed step has no value: it is refused and says what to do.
	_, _, _, err = WorkflowFromReplay(steps, []WorkflowPick{{Step: 1}, {Step: 2}})
	var inv *WorkflowInvalid
	if !errors.As(err, &inv) || inv.Field != "from.steps.1.value" || !strings.Contains(inv.Want, "parameter") {
		t.Errorf("a typed step without a value: %v", err)
	}
	// The fake page's field is a password field: the replay says so, and a value for it is refused; a parameter
	// is not stored, and is taken.
	if !strings.Contains(steps[1].Elements, `"password":true`) {
		t.Errorf("the typed password field is not marked: %s", steps[1].Elements)
	}
	if _, _, _, err := WorkflowFromReplay(steps, []WorkflowPick{{Step: 2, Value: "someone"}}); err == nil || !strings.Contains(err.Error(), "took a password") {
		t.Errorf("a value for a password field: %v", err)
	}
	// The secret may be a parameter: of kind secret, its default the name.
	_, flow, params, err = WorkflowFromReplay(steps, []WorkflowPick{{Step: 3, Param: "account"}})
	if err != nil || flow[0].Secret != "" || flow[0].Param != "account" || len(params) != 1 || params[0].Kind != store.ParamSecret || params[0].Default != "shop" {
		t.Errorf("a secret as a parameter: %+v %+v %v", flow, params, err)
	}
	if _, _, _, err := WorkflowFromReplay(steps, []WorkflowPick{{Step: 3, Value: fillValue}}); err == nil {
		t.Error("a fill of a secret took a value")
	}
	if _, _, _, err := WorkflowFromReplay(steps, []WorkflowPick{{Step: 9}}); err == nil {
		t.Error("a step that is not in the replay was taken")
	}
}

// A step a workflow does not take, a failed one and one whose element was not found again are refused with
// the step's number.
func TestWorkflowFromReplayRefuses(t *testing.T) {
	loc := `[{"ref":"e1","line":"button \"Go\" [ref=e1]","locator":{"v":1,"role":"button","name":"Go","nth":1,"of":1}}]`
	steps := []store.Step{
		{N: 1, Tool: "browser_evaluate", Args: "code=••••", URLBefore: "https://a.test/"},
		{N: 2, Tool: "browser_click", Args: "ref=e1", Elements: loc, URLBefore: "https://a.test/", Failed: true},
		{N: 3, Tool: "browser_click", Args: "ref=e1", Elements: `[{"ref":"e1"}]`, URLBefore: "https://a.test/"},
		{N: 4, Tool: "browser_click", Args: "ref=e1", Elements: loc, URLBefore: "about:blank"},
		{N: 5, Tool: "browser_click", Args: "ref=e1 double=true", Elements: loc, URLBefore: "https://a.test/list?q=••••", URLAfter: "https://a.test/item/7"},
		{N: 6, Tool: "browser_press", Args: "key=Enter", URLBefore: "https://a.test/"},
		{N: 7, Tool: "browser_press", Args: "key=••••", URLBefore: "https://a.test/"},
		{N: 8, Tool: "browser_fill", Args: "fields=••••", Elements: loc[:len(loc)-1] + "," + loc[1:], URLBefore: "https://a.test/"},
		{N: 9, Tool: "browser_type", Args: "ref=e1 submit=true text=••••", Elements: loc, URLBefore: "https://a.test/", URLAfter: "https://a.test/search/x"},
		{N: 10, Tool: "browser_click", Args: "ref=e1 x=•••• y=••••", Elements: loc, URLBefore: "https://a.test/"},
	}
	for _, c := range []struct {
		pick WorkflowPick
		want string
	}{
		{WorkflowPick{Step: 1}, "which a workflow does not"},
		{WorkflowPick{Step: 2}, "failed"},
		{WorkflowPick{Step: 3}, "no locator"},
		{WorkflowPick{Step: 4}, "no web page"},
		{WorkflowPick{Step: 7}, "mark it as a parameter"},
		{WorkflowPick{Step: 8, Value: "x"}, "pick each by its field"},
		{WorkflowPick{Step: 5, Field: 1}, "only a step of browser_fill"},
		{WorkflowPick{Step: 10}, "at a point in its element"},
	} {
		if _, _, _, err := WorkflowFromReplay(steps, []WorkflowPick{c.pick}); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%+v: %v, want %q", c.pick, err, c.want)
		}
	}
	site, flow, _, err := WorkflowFromReplay(steps, []WorkflowPick{{Step: 5}, {Step: 6}, {Step: 8, Field: 2, Param: "q"}, {Step: 8, Field: 1, Param: "q"}})
	if err != nil {
		t.Fatal(err)
	}
	if site != "a.test" || flow[0].Options == nil || !flow[0].Options.Double {
		t.Errorf("a double click: %q %+v", site, flow[0])
	}
	if flow[0].Expect == nil || flow[0].Expect.URL != "https://a.test/item/7" {
		t.Errorf("a click that went to another page expects it: %+v", flow[0].Expect)
	}
	if flow[1].Value != "Enter" || flow[1].Locator != nil || flow[1].Expect != nil {
		t.Errorf("a press of a named key: %+v", flow[1])
	}
	if flow[2].Param != "q" || flow[3].Param != "q" || flow[2].From != 8 {
		t.Errorf("the fields of a fill: %+v", flow[2:])
	}
	if _, flow, _, err := WorkflowFromReplay(steps, []WorkflowPick{{Step: 9, Param: "q"}}); err != nil || flow[0].Expect != nil {
		t.Errorf("a typed step with a parameter: %+v %v", flow, err)
	}
}

// A save leaves out a click at a point, as it does a step a workflow does not take, and says so.
func TestSaveLeavesOutAClickAtAPoint(t *testing.T) {
	steps := []store.Step{
		{N: 1, Tool: "browser_navigate", Args: "url=https://a.test"},
		{N: 2, Tool: "browser_click", Args: "ref=e1 x=•••• y=••••"},
		{N: 3, Tool: "browser_click", Args: "ref=e2"},
	}
	picks, left, _ := lastSteps(steps, nil)
	if len(picks) != 2 || picks[0].Step != 1 || picks[1].Step != 3 || !slices.Equal(left, []string{"click at a point (1)"}) {
		t.Errorf("picks %+v, left %q", picks, left)
	}
}

// The site is the host a first navigation asked for; a navigation another site answered, picks of two tabs, a
// select of several options, a dialog's masked answer without a value and a value for a password field are
// refused.
func TestWorkflowFromReplaySitesAndTabs(t *testing.T) {
	loc := `[{"ref":"e1","locator":{"v":1,"role":"textbox","name":"Q","nth":1,"of":1}}]`
	pass := `[{"ref":"e1","locator":{"v":1,"role":"textbox","name":"P","nth":1,"of":1},"password":true}]`
	steps := []store.Step{
		{N: 1, Tool: "browser_navigate", Args: "url=https://shop.test", URLBefore: "https://google.com/search?q=••••", URLAfter: "https://shop.test/"},
		{N: 2, Tool: "browser_navigate", Args: "url=https://shop.test", URLBefore: "https://shop.test/", URLAfter: "https://sso.test/login?next=••••"},
		{N: 3, Tool: "browser_click", Args: "ref=e1", Elements: loc, URLBefore: "https://shop.test/", Tab: "t2"},
		{N: 4, Tool: "browser_select", Args: "ref=e1 values=••••(2)", Elements: loc, URLBefore: "https://shop.test/"},
		{N: 5, Tool: "browser_dialog", Args: "accept=true text=••••", URLBefore: "https://shop.test/"},
		{N: 6, Tool: "browser_type", Args: "ref=e1 text=••••", Elements: pass, URLBefore: "https://shop.test/"},
		{N: 7, Tool: "browser_navigate", Args: "url=http://[::1]:8080", URLBefore: "about:blank", URLAfter: "http://[::1]:8080/"},
		{N: 8, Tool: "browser_navigate", Args: "url=https://example.com", URLBefore: "https://shop.test/", URLAfter: "https://www.example.com/"},
	}
	site, _, _, err := WorkflowFromReplay(steps, []WorkflowPick{{Step: 1}})
	if err != nil || site != "shop.test" {
		t.Errorf("a first navigation from another site: %q %v", site, err)
	}
	if site, _, _, err := WorkflowFromReplay(steps, []WorkflowPick{{Step: 7}}); err != nil || site != "[::1]:8080" {
		t.Errorf("an IPv6 site: %q %v", site, err)
	}
	if site, _, _, err := WorkflowFromReplay(steps, []WorkflowPick{{Step: 8}}); err != nil || site != "example.com" {
		t.Errorf("a navigation that landed on www.: %q %v", site, err)
	}
	for _, c := range []struct {
		picks []WorkflowPick
		want  string
	}{
		{[]WorkflowPick{{Step: 2}}, "landed on sso.test"},
		{[]WorkflowPick{{Step: 1}, {Step: 3}}, "another tab"},
		{[]WorkflowPick{{Step: 4, Value: "x"}}, "several options"},
		{[]WorkflowPick{{Step: 5}}, "mark it as a parameter"},
		{[]WorkflowPick{{Step: 6, Value: "hunter2"}}, "took a password"},
	} {
		if _, _, _, err := WorkflowFromReplay(steps, c.picks); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%+v: %v, want %q", c.picks, err, c.want)
		}
	}
	if _, flow, _, err := WorkflowFromReplay(steps, []WorkflowPick{{Step: 5, Param: "answer"}}); err != nil || flow[0].Param != "answer" || flow[0].Options == nil || !flow[0].Options.Accept {
		t.Errorf("a dialog's answer as a parameter: %+v %v", flow, err)
	}
	if _, flow, _, err := WorkflowFromReplay(steps, []WorkflowPick{{Step: 6, Param: "pw"}}); err != nil || flow[0].Param != "pw" {
		t.Errorf("a password field with a parameter: %+v %v", flow, err)
	}
}

func TestWorkflowNames(t *testing.T) {
	for name, ok := range map[string]bool{"sign-in": true, "Sign in 2": true, " sign-in": false, "sign-in ": false, "sign  in": false, "": false, "a/b": false} {
		if err := ValidWorkflowName(name); (err == nil) != ok {
			t.Errorf("%q: %v", name, err)
		}
	}
	for site, ok := range map[string]bool{"shop.test": true, "127.0.0.1:8080": true, "[::1]:8080": true, "[::1]": true, "Shop.test": false, "shop.test/x": false} {
		if err := ValidSite(site); (err == nil) != ok {
			t.Errorf("site %q: %v", site, err)
		}
	}
}

func TestCheckWorkflow(t *testing.T) {
	button := &page.Locator{V: 1, Role: "button", Name: "Go", Nth: 1, Of: 1}
	ok := func() ([]WorkflowParam, []WorkflowStep) {
		return []WorkflowParam{{Name: "who", Kind: "text"}}, []WorkflowStep{
			{Tool: "browser_navigate", Value: "https://a.test/"},
			{Tool: "browser_type", Locator: button, Param: "who"},
			{Tool: "browser_click", Locator: button, Expect: &WorkflowExpect{URL: "https://a.test/done", Shows: button}},
		}
	}
	if err := CheckWorkflow(ok()); err != nil {
		t.Fatalf("a good workflow: %v", err)
	}
	for _, c := range []struct {
		field  string
		change func(p []WorkflowParam, s []WorkflowStep) ([]WorkflowParam, []WorkflowStep)
	}{
		{"steps", func(p []WorkflowParam, s []WorkflowStep) ([]WorkflowParam, []WorkflowStep) { return nil, nil }},
		{"steps.0.tool", func(p []WorkflowParam, s []WorkflowStep) ([]WorkflowParam, []WorkflowStep) {
			s[0].Tool = "browser_evaluate"
			return p, s
		}},
		{"steps.0.value", func(p []WorkflowParam, s []WorkflowStep) ([]WorkflowParam, []WorkflowStep) {
			s[0].Value = "javascript:alert(1)"
			return p, s
		}},
		{"steps.0.value", func(p []WorkflowParam, s []WorkflowStep) ([]WorkflowParam, []WorkflowStep) {
			s[0].Value = "https://a.test/?q=••••"
			return p, s
		}},
		{"steps.0.value", func(p []WorkflowParam, s []WorkflowStep) ([]WorkflowParam, []WorkflowStep) {
			s[0].Value = "https://user:pass@a.test/"
			return p, s
		}},
		{"steps.2.expect.url", func(p []WorkflowParam, s []WorkflowStep) ([]WorkflowParam, []WorkflowStep) {
			s[2].Expect.URL = "https://user:pass@a.test/done"
			return p, s
		}},
		{"steps.1.locator", func(p []WorkflowParam, s []WorkflowStep) ([]WorkflowParam, []WorkflowStep) {
			s[1].Locator = &page.Locator{V: 1, Role: "button", Nth: 0}
			return p, s
		}},
		{"steps.0.locator", func(p []WorkflowParam, s []WorkflowStep) ([]WorkflowParam, []WorkflowStep) {
			s[0].Locator = button
			return p, s
		}},
		{"steps.1.param", func(p []WorkflowParam, s []WorkflowStep) ([]WorkflowParam, []WorkflowStep) {
			s[1].Param = "nobody"
			return p, s
		}},
		{"steps.1.value", func(p []WorkflowParam, s []WorkflowStep) ([]WorkflowParam, []WorkflowStep) {
			s[1].Value = "also"
			return p, s
		}},
		{"params.0", func(p []WorkflowParam, s []WorkflowStep) ([]WorkflowParam, []WorkflowStep) {
			s[1].Param, s[1].Value = "", "fixed"
			return p, s
		}},
		{"params.0.kind", func(p []WorkflowParam, s []WorkflowStep) ([]WorkflowParam, []WorkflowStep) {
			p[0].Kind = "password"
			return p, s
		}},
		{"steps.1.param", func(p []WorkflowParam, s []WorkflowStep) ([]WorkflowParam, []WorkflowStep) {
			p[0].Kind = "secret"
			return p, s
		}},
		{"steps.2.options.submit", func(p []WorkflowParam, s []WorkflowStep) ([]WorkflowParam, []WorkflowStep) {
			s[2].Options = &WorkflowOptions{Submit: true}
			return p, s
		}},
		{"steps.2.expect.url", func(p []WorkflowParam, s []WorkflowStep) ([]WorkflowParam, []WorkflowStep) {
			s[2].Expect.URL = "/done"
			return p, s
		}},
		{"steps.2.secret", func(p []WorkflowParam, s []WorkflowStep) ([]WorkflowParam, []WorkflowStep) {
			s[2].Secret = "shop"
			return p, s
		}},
		{"steps.2.value", func(p []WorkflowParam, s []WorkflowStep) ([]WorkflowParam, []WorkflowStep) {
			s[2] = WorkflowStep{Tool: "browser_fill_secret", Locator: button, Secret: "shop", Value: "hunter2"}
			return p, s
		}},
		{"steps.2.secret", func(p []WorkflowParam, s []WorkflowStep) ([]WorkflowParam, []WorkflowStep) {
			s[2] = WorkflowStep{Tool: "browser_fill_secret", Locator: button}
			return p, s
		}},
	} {
		p, s := ok()
		err := CheckWorkflow(c.change(p, s))
		var inv *WorkflowInvalid
		if !errors.As(err, &inv) || inv.Field != c.field {
			t.Errorf("want a refusal of %s, have %v", c.field, err)
		}
	}
}

func TestStepArgsShowSwitches(t *testing.T) {
	for _, c := range []struct{ tool, args, want string }{
		{"browser_type", `{"ref": "e1", "text": "true", "submit": true, "clear": false}`, "clear=false ref=e1 submit=true text=••••"},
		{"browser_press", `{"key": "Enter"}`, "key=Enter"},
		{"browser_press", `{"key": "Control+Shift+a"}`, "key=Control+Shift+a"},
		{"browser_press", `{"key": "a"}`, "key=••••"},
		{"browser_press", `{"key": "Shift+a"}`, "key=••••"},
		{"browser_dialog", `{"accept": true, "text": "secret"}`, "accept=true text=••••"},
		{"browser_select", `{"ref": "e3", "values": ["true"]}`, "ref=e3 values=••••"},
		{"browser_select", `{"ref": "e3", "values": ["a", "b"]}`, "ref=e3 values=••••(2)"},
		{"browser_type", `{"ref": "e1", "text": "x", "submit": null}`, "ref=e1 text=••••"},
	} {
		if got := stepArgs(c.tool, json.RawMessage(c.args)); got != c.want {
			t.Errorf("%s %s: %q, want %q", c.tool, c.args, got, c.want)
		}
	}
}

func TestWorkflowSite(t *testing.T) {
	for raw, want := range map[string]string{
		"https://Shop.Test/login":      "shop.test",
		"https://shop.test:443/":       "shop.test",
		"http://127.0.0.1:8080/x?y=1":  "127.0.0.1:8080",
		"http://localhost:80/":         "localhost",
		"about:blank":                  "",
		"file:///C:/x":                 "",
		"https://user:pw@shop.test/x":  "shop.test",
		"chrome://settings":            "",
		"https://shop.test:8443/x#a=b": "shop.test:8443",
	} {
		if got := WorkflowSite(raw); got != want {
			t.Errorf("%s: %q, want %q", raw, got, want)
		}
	}
}
