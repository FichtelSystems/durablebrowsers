package tools

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

const under = ` under heading "Fake page at shop.test"`

func (g *rig) flow(args string) string {
	g.t.Helper()
	return g.ok("browser_workflow", args)
}

func (g *rig) searchSteps(text string) {
	g.t.Helper()
	page := g.ok("browser_navigate", `{"url": "https://shop.test/start"}`)
	g.ok("browser_type", `{"ref": "`+refIn(g.t, page, "textbox", "Search")+`", "text": "`+text+`"}`)
	g.ok("browser_click", `{"ref": "`+refIn(g.t, page, "link", "Next page")+`"}`)
}

func TestWorkflowToolSavesNamesAndRuns(t *testing.T) {
	g := newRig(t)
	g.c.Project = "C:/code/app"
	const typed = "uniq-kettle-typed-5512"
	g.searchSteps(typed)

	saved := g.flow(`{"action": "save", "name": "Find"}`)
	for _, want := range []string{
		` · saved "Find" for shop.test · version 1 · 3 steps`,
		"\nparams: search (text)\n",
		"\n1 navigate https://shop.test/start\n",
		"\n2 type textbox \"Search\"" + under + " ← search\n",
		"\n3 click link \"Next page\"" + under + " · then at https://shop.test/next\n",
		`run it: browser_workflow {"action": "run", "name": "Find", "params": {"search": "…"}}`,
	} {
		if !strings.Contains(saved, want) {
			t.Errorf("the save lacks %q:\n%s", want, saved)
		}
	}
	list, err := g.r.store.Workflows(g.c.WorkspaceID, "shop.test")
	if err != nil || len(list) != 1 || list[0].ProjectID == "" || list[0].Name != "Find" {
		t.Fatalf("the store: %+v %v", list, err)
	}
	v, _ := g.r.store.WorkflowVersionOf(list[0].ID, 0)
	if row, _ := json.Marshal(v); strings.Contains(string(row), typed) || v.Client != "owner" || v.FromSession == "" {
		t.Errorf("the version: %s", row)
	}

	if got := g.flow(`{"action": "list"}`); !strings.Contains(got, " · 1 workflow for shop.test\n- \"Find\" (search) · 3 steps · this project's\n") {
		t.Errorf("the list:\n%s", got)
	}
	if got := g.flow(`{"action": "show", "name": "find"}`); !strings.Contains(got, `"Find" for shop.test · version 1 · 3 steps`) || !strings.Contains(got, "2 type textbox \"Search\""+under+" ← search") {
		t.Errorf("show:\n%s", got)
	}

	// Away and back: the first answer on the site names it, the next does not.
	g.ok("browser_navigate", `{"url": "https://else.test/"}`)
	back := g.ok("browser_navigate", `{"url": "https://shop.test/start"}`)
	const line = `workflows saved for shop.test: "Find"; browser_workflow {"action": "list"} shows them`
	if lines := strings.Split(back, "\n"); len(lines) < 2 || lines[1] != line {
		t.Errorf("arriving:\n%s\nwant line 2: %s", back, line)
	}
	if again := g.ok("browser_navigate", `{"url": "https://shop.test/other"}`); strings.Contains(again, "workflows saved") {
		t.Errorf("a second answer on the site:\n%s", again)
	}

	ran := g.flow(`{"action": "run", "name": "find", "params": {"search": "teapot"}}`)
	if !strings.Contains(ran, "ran Find: 3 steps in ") {
		t.Fatalf("the run:\n%s", ran)
	}
	if tab := g.tab(); !strings.HasSuffix(strings.TrimRight(tab.URL, "/"), "/next") {
		t.Errorf("the tab is at %s", tab.URL)
	}

	if again := g.flow(`{"action": "save", "name": "find"}`); !strings.Contains(again, `saved "Find" for shop.test · version 2 · 3 steps`) {
		t.Errorf("a second save:\n%s", again)
	}

	// The log: one line a call, the action shown, no value.
	ev, _ := g.r.store.Events(g.current(), 100)
	actions := map[string]bool{}
	for _, e := range ev {
		if strings.Contains(e.Args+e.Text, typed) || strings.Contains(e.Args+e.Text, "teapot") {
			t.Errorf("the log holds a value: %+v", e)
		}
		if e.Tool == "browser_workflow" {
			actions[e.Args] = true
		}
	}
	for _, want := range []string{"action=save name=Find", "action=list", "action=show name=find", "action=run name=find params=••••"} {
		if !actions[want] {
			t.Errorf("no browser_workflow line %q in %v", want, actions)
		}
	}
}

func TestWorkflowToolRunsWithoutASession(t *testing.T) {
	g := newRig(t)
	g.saveFlow("sign-in", "", userParam, loginSteps()[:2])
	res := g.call("browser_workflow", `{"action": "run", "name": "SIGN-IN", "params": {"user": "alice"}}`)
	if res.IsError || !strings.Contains(res.Text, "new browser") || !strings.Contains(res.Text, "ran sign-in: 2 steps") {
		t.Fatalf("the run:\n%s", res.Text)
	}
	if g.tab().Field != "alice" {
		t.Errorf("the field holds %q", g.tab().Field)
	}
	// A value the workflow lacks, and one it needs, are refused before a step.
	for args, want := range map[string]string{
		`{"action": "run", "name": "sign-in"}`:                                       "params.user: this run needs a value",
		`{"action": "run", "name": "sign-in", "params": {"user": "a", "nick": "b"}}`: "params.nick: not one of its parameters: user",
		`{"action": "run", "name": "nope"}`:                                          `no workflow "nope"`,
		`{"action": "run"}`:                                                          "name: the workflow's name",
	} {
		if got := g.failing("browser_workflow", args); !strings.Contains(got, want) {
			t.Errorf("%s: %s", args, got)
		}
	}
}

func (g *rig) saveFlow(name, project string, params []WorkflowParam, steps []WorkflowStep) store.Workflow {
	g.t.Helper()
	ps, ss := WorkflowToStore(params, steps)
	w, err := g.r.store.CreateWorkflow(store.Workflow{WorkspaceID: g.c.WorkspaceID, Name: name, Site: "shop.test", ProjectID: project},
		store.WorkflowVersion{Client: "owner", Params: ps, Steps: ss})
	if err != nil {
		g.t.Fatal(err)
	}
	return w
}

func TestWorkflowToolProjects(t *testing.T) {
	g := newRig(t)
	st, ws := g.r.store, g.c.WorkspaceID
	mine, _ := st.EnsureProject(ws, "C:/code/app", "app", "")
	other, _ := st.EnsureProject(ws, "C:/code/other", "other", "")
	third, _ := st.EnsureProject(ws, "C:/code/third", "third", "")
	g.c.Project = "C:/code/app"
	g.saveFlow("zeta", mine.ID, userParam, loginSteps())
	g.saveFlow("alpha", "", userParam, loginSteps())
	g.saveFlow("theirs", other.ID, userParam, loginSteps())
	g.saveFlow("both", other.ID, userParam, loginSteps())
	g.saveFlow("both", third.ID, userParam, loginSteps())
	g.saveFlow("Alpha", other.ID, nil, loginSteps()[:1])

	arrived := g.ok("browser_navigate", `{"url": "https://shop.test/start"}`)
	if !strings.Contains(arrived, "\n"+`workflows saved for shop.test: "zeta", "alpha", 4 workflows of other projects; browser_workflow {"action": "list"} shows them`+"\n") {
		t.Errorf("arriving:\n%s", arrived)
	}
	list := g.flow(`{"action": "list"}`)
	for _, want := range []string{
		"6 workflows for shop.test\n",
		"\n- \"zeta\" (user) · 3 steps · this project's\n- \"alpha\" (user) · 3 steps\n",
		"\n- \"theirs\" (user) · 3 steps · project \"other\"'s\n",
	} {
		if !strings.Contains(list, want) {
			t.Errorf("the list lacks %q:\n%s", want, list)
		}
	}
	if got := g.flow(`{"action": "show", "name": "theirs"}`); !strings.Contains(got, `"theirs" for shop.test`) {
		t.Errorf("another project's: %s", got)
	}
	// Of equal names that of every project wins over another project's.
	if got := g.flow(`{"action": "show", "name": "ALPHA"}`); !strings.Contains(got, `"alpha" for shop.test · version 1 · 3 steps`) {
		t.Errorf("alpha: %s", got)
	}
	if got := g.failing("browser_workflow", `{"action": "show", "name": "both"}`); !strings.Contains(got, `"both" is saved by 2 other projects for shop.test`) {
		t.Errorf("two other projects': %s", got)
	}
	// The same from another site, where the name is looked for on every site.
	g.ok("browser_navigate", `{"url": "https://else.test/"}`)
	if got := g.failing("browser_workflow", `{"action": "show", "name": "both"}`); !strings.Contains(got, `"both" is saved by 2 other projects for shop.test`) {
		t.Errorf("two other projects' from another site: %s", got)
	}
	g.c.Project = ""
	if got := g.flow(`{"action": "list"}`); !strings.Contains(got, "6 workflows for every site\n- shop.test \"alpha\" (user) · 3 steps\n- shop.test \"Alpha\" · 1 step · project \"other\"'s\n") {
		t.Errorf("no project:\n%s", got)
	}
}

func TestWorkflowToolWho(t *testing.T) {
	g := newRig(t)
	g.c.KeyID = "k_one"
	g.searchSteps("abc")
	id := g.current()
	g.c.KeyID = "k_two"
	if got := g.failing("browser_workflow", `{"action": "save", "name": "x", "session": "`+id+`"}`); !strings.Contains(got, "held by another caller") {
		t.Errorf("another key's session: %s", got)
	}
	g.c.KeyID = "k_one"
	if got := g.failing("browser_workflow", `{"action": "save", "name": "x", "params": {"search": "abc"}}`); !strings.Contains(got, "params: only run takes them") {
		t.Errorf("params on save: %s", got)
	}
	if got := g.failing("browser_workflow", `{"action": "save", "name": " x"}`); !strings.Contains(got, "name: 1 to 80") {
		t.Errorf("a bad name: %s", got)
	}
	if got := g.flow(`{"action": "save", "name": "x"}`); !strings.Contains(got, `saved "x"`) {
		t.Errorf("the holder's save:\n%s", got)
	}
	g.c.View = true
	if _, err := g.r.Call(context.Background(), g.c, "browser_workflow", json.RawMessage(`{"action": "list"}`)); !errors.Is(err, ErrViewRole) {
		t.Errorf("a view key: %v", err)
	}
	// A key whose set lacks a step's tool runs none of it.
	g.c.View, g.c.Tools = false, "browser_workflow,browser_navigate"
	if got := g.failing("browser_workflow", `{"action": "run", "name": "x", "params": {"search": "q"}}`); !strings.Contains(got, "step 2: browser_type is not in") {
		t.Errorf("a step outside the set: %s", got)
	}

	// A fresh session with no steps has nothing to save.
	h := newRig(t)
	h.ok("browser_open", `{}`)
	if got := h.failing("browser_workflow", `{"action": "save", "name": "x"}`); !strings.Contains(got, "no steps to save yet") {
		t.Errorf("nothing done: %s", got)
	}
	if got := newRig(t).failing("browser_workflow", `{"action": "save", "name": "x"}`); !strings.Contains(got, "no session") {
		t.Errorf("no session: %s", got)
	}
}

func TestWorkflowToolSaveCountsBack(t *testing.T) {
	g := newRig(t)
	g.searchSteps("abc")
	g.ok("browser_scroll", `{"direction": "down"}`)
	g.failing("browser_click", `{"ref": "e999"}`)
	got := g.flow(`{"action": "save", "name": "two", "steps": 2}`)
	if !strings.Contains(got, "· 2 steps\n") || !strings.Contains(got, "1 type textbox") || !strings.Contains(got, "left out: scroll (1)") {
		t.Errorf("two steps:\n%s", got)
	}
	if got := g.failing("browser_workflow", `{"action": "save", "name": "two", "steps": 0}`); !strings.Contains(got, "steps: 1 to 100") {
		t.Errorf("steps 0: %s", got)
	}
	if got := g.failing("browser_workflow", `{"action": "list", "steps": 2}`); !strings.Contains(got, "steps: only save") {
		t.Errorf("steps on a list: %s", got)
	}
}

// A fill of a secret is saved by the secret's name and runs by it; a field the agent typed a password into is
// a parameter, never a value, and the answer says to use a secret.
func TestWorkflowToolSecrets(t *testing.T) {
	g, _, _ := secretRig(t, nil)
	page := g.ok("browser_navigate", `{"url": "https://shop.test/start"}`)
	field, link := refIn(t, page, "textbox", "Search"), refIn(t, page, "link", "Next page")
	g.ok("browser_fill_secret", `{"ref": "`+field+`", "secret": "shop"}`)
	g.ok("browser_click", `{"ref": "`+link+`"}`)
	saved := g.flow(`{"action": "save", "name": "login"}`)
	if !strings.Contains(saved, "2 fill_secret textbox \"Search\""+under+" ← secret shop") || strings.Contains(saved, "params:") {
		t.Errorf("the save:\n%s", saved)
	}
	ran := g.flow(`{"action": "run", "name": "login"}`)
	if !strings.Contains(ran, "ran login: 3 steps") || strings.Contains(ran, fillValue) {
		t.Errorf("the run:\n%s", ran)
	}

	h, _, _ := secretRig(t, nil)
	page = h.ok("browser_navigate", `{"url": "https://shop.test/start"}`)
	h.ok("browser_type", `{"ref": "`+refIn(t, page, "textbox", "Search")+`", "text": "typed-pass-9921"}`)
	saved = h.flow(`{"action": "save", "name": "typed"}`)
	if !strings.Contains(saved, "2 type textbox \"Search\""+under+" ← search") || !strings.Contains(saved, "search took a password") || strings.Contains(saved, "typed-pass-9921") {
		t.Errorf("a typed password:\n%s", saved)
	}
}

func TestParamFor(t *testing.T) {
	used := map[string]bool{}
	for _, c := range [][3]string{
		{"Username or email", "text", "username_or_email"},
		{"Username or email", "text", "username_or_email_2"},
		{"", "text", "text"},
		{"2FA code", "text", "text_2fa_code"},
		{"Größe", "option", "gr_e"},
		{"!!!", "key", "key"},
		{strings.Repeat("long ", 20), "text", "long_long_long_long_long_long_long"},
	} {
		got := paramFor(c[0], c[1], used)
		if got != c[2] || !paramName.MatchString(got) {
			t.Errorf("paramFor(%q) = %q, want %q", c[0], got, c[2])
		}
	}
}
