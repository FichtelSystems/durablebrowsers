package tools

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/FichtelSystems/durablebrowsers/internal/page"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

func TestShippedPacks(t *testing.T) {
	packs, err := ShippedPacks()
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	for _, p := range packs {
		ids[p.ID] = p.Site
		if err := CheckPack(p); err != nil {
			t.Errorf("%s: %v", p.ID, err)
		}
		for _, w := range p.Workflows {
			if !startsOn(w.Steps, p.Site) {
				t.Errorf("%s %q does not begin with a navigation to %s", p.ID, w.Name, p.Site)
			}
		}
	}
	if ids["wikipedia"] != "en.wikipedia.org" || ids["npm"] != "www.npmjs.com" {
		t.Errorf("the shipped packs: %v", ids)
	}
}

func shopPack() Pack {
	return Pack{
		Format: PackFormat, ID: "shop", Version: 2, Title: "Shop", About: "The fake shop.", Site: "shop.test",
		Workflows: []PackWorkflow{{
			Name: "find", About: "Search the shop.",
			Params: []WorkflowParam{{Name: "search", Kind: store.ParamText}},
			Steps: []WorkflowStep{
				{Tool: "browser_navigate", Value: "https://shop.test/start"},
				{Tool: "browser_type", Locator: fakeLoc("textbox", "Search"), Param: "search", Options: &WorkflowOptions{Clear: true}},
				{Tool: "browser_click", Locator: fakeLoc("link", "Next page"), Expect: &WorkflowExpect{URL: "https://shop.test/next"}},
			},
		}},
	}
}

// CheckPack holds a pack to a saved workflow's rules and its own: its site only, no secret's name of its own.
func TestCheckPackRefuses(t *testing.T) {
	if err := CheckPack(shopPack()); err != nil {
		t.Fatal(err)
	}
	for want, change := range map[string]func(p *Pack){
		"format":                         func(p *Pack) { p.Format = "workflow" },
		"id":                             func(p *Pack) { p.ID = "Shop Pack" },
		"version":                        func(p *Pack) { p.Version = 0 },
		"title":                          func(p *Pack) { p.Title = "two\nlines" },
		"site":                           func(p *Pack) { p.Site = "Shop.Test" },
		"workflows":                      func(p *Pack) { p.Workflows = nil },
		"workflows.0.name":               func(p *Pack) { p.Workflows[0].Name = " find" },
		"workflows.1.name":               func(p *Pack) { p.Workflows = append(p.Workflows, p.Workflows[0]); p.Workflows[1].Name = "FIND" },
		"workflows.0.steps.1.param":      func(p *Pack) { p.Workflows[0].Steps[1].Param = "nope" },
		"workflows.0.steps.0.value":      func(p *Pack) { p.Workflows[0].Steps[0].Value = "https://else.test/start" },
		"workflows.0.steps.2.expect.url": func(p *Pack) { p.Workflows[0].Steps[2].Expect.URL = "https://else.test/next" },
		"workflows.0.steps.3.secret": func(p *Pack) {
			p.Workflows[0].Steps = append(p.Workflows[0].Steps, WorkflowStep{Tool: "browser_fill_secret", Locator: fakeLoc("textbox", "Search"), Secret: "shop"})
		},
	} {
		p := shopPack()
		change(&p)
		var inv *WorkflowInvalid
		if err := CheckPack(p); !errors.As(err, &inv) || inv.Field != want {
			t.Errorf("%s: %v", want, err)
		}
	}
}

// A pack's file is read whole and strictly: a field it does not know, a file named for another pack and a
// pack that does not check are refused.
func TestReadPacks(t *testing.T) {
	good, _ := json.Marshal(shopPack())
	if packs, err := readPacks(fstest.MapFS{"packs/shop.json": {Data: good}}); err != nil || len(packs) != 1 || packs[0].Workflows[0].Steps[1].Locator.Name != "Search" {
		t.Fatalf("a good pack: %+v %v", packs, err)
	}
	unknown := strings.Replace(string(good), `"format"`, `"code": "alert(1)", "format"`, 1)
	bad := shopPack()
	bad.Workflows[0].Steps[0].Value = "https://else.test/"
	badData, _ := json.Marshal(bad)
	for name, files := range map[string]fstest.MapFS{
		"an unknown field": {"packs/shop.json": {Data: []byte(unknown)}},
		"another name":     {"packs/store.json": {Data: good}},
		"another site":     {"packs/shop.json": {Data: badData}},
	} {
		if _, err := readPacks(files); err == nil {
			t.Errorf("%s: read", name)
		}
	}
}

func TestPackWorkflowsInTheTool(t *testing.T) {
	g := newRig(t)
	g.r.packs = []Pack{shopPack()}
	st, ws := g.r.store, g.c.WorkspaceID
	other, _ := st.EnsureProject(ws, "C:/code/other", "other", "")
	g.c.Project = "C:/code/app"

	arrived := g.ok("browser_navigate", `{"url": "https://shop.test/start"}`)
	if !strings.Contains(arrived, "\n"+`workflows for shop.test: "find" (pack shop); browser_workflow {"action": "list"} shows them`+"\n") {
		t.Errorf("arriving:\n%s", arrived)
	}
	if got := g.flow(`{"action": "list"}`); !strings.Contains(got, " · 1 workflow for shop.test\n- \"find\" (search) · 3 steps · pack shop v2\n") {
		t.Errorf("the list:\n%s", got)
	}
	show := g.flow(`{"action": "show", "name": "FIND"}`)
	for _, want := range []string{
		`"find" for shop.test · pack shop v2 · 3 steps`, "\nabout: Search the shop.\n", "\nparams: search (text)\n",
		"\n2 type textbox \"Search\" ← search clear\n", "a pack's workflow is not changed in place",
	} {
		if !strings.Contains(show, want) {
			t.Errorf("show lacks %q:\n%s", want, show)
		}
	}
	if ran := g.flow(`{"action": "run", "name": "find", "params": {"search": "kettle"}}`); !strings.Contains(ran, "ran find: 3 steps in ") {
		t.Fatalf("the run:\n%s", ran)
	}
	if tab := g.tab(); !strings.HasSuffix(strings.TrimRight(tab.URL, "/"), "/next") {
		t.Errorf("the tab is at %s", tab.URL)
	}

	// Off in this workspace: none of it is offered or runs.
	if err := st.SetPackOn(ws, "shop", false); err != nil {
		t.Fatal(err)
	}
	if got := g.flow(`{"action": "list"}`); !strings.Contains(got, "no workflows for shop.test") {
		t.Errorf("off, the list:\n%s", got)
	}
	if got := g.failing("browser_workflow", `{"action": "run", "name": "find", "params": {"search": "x"}}`); !strings.Contains(got, `no workflow "find"`) {
		t.Errorf("off, a run: %s", got)
	}
	g.ok("browser_navigate", `{"url": "https://else.test/"}`)
	if back := g.ok("browser_navigate", `{"url": "https://shop.test/start"}`); strings.Contains(back, "workflows") {
		t.Errorf("off, arriving:\n%s", back)
	}
	if err := st.SetPackOn(ws, "shop", true); err != nil {
		t.Fatal(err)
	}

	// The caller's project saves its own "find": it takes precedence there.
	g.searchSteps("teapot")
	saved := g.flow(`{"action": "save", "name": "find"}`)
	if !strings.Contains(saved, `saved "find" for shop.test · version 1 · 3 steps`) || !strings.Contains(saved, `it takes precedence over the pack shop's "find"`) {
		t.Errorf("the save:\n%s", saved)
	}
	if got := g.flow(`{"action": "list"}`); !strings.Contains(got, "1 workflow for shop.test\n- \"find\" (search) · 3 steps · this project's\n") {
		t.Errorf("the list after a save:\n%s", got)
	}
	if got := g.flow(`{"action": "show", "name": "find"}`); !strings.Contains(got, `"find" for shop.test · version 1 · 3 steps`) {
		t.Errorf("show after a save:\n%s", got)
	}

	g.c.Project = other.Path
	if got := g.flow(`{"action": "list"}`); !strings.Contains(got, "2 workflows for every site\n- shop.test \"find\" (search) · 3 steps · pack shop v2\n- shop.test \"find\" (search) · 3 steps · project \"app\"'s\n") {
		t.Errorf("another project's list:\n%s", got)
	}
	if got := g.flow(`{"action": "show", "name": "find"}`); !strings.Contains(got, "pack shop v2") {
		t.Errorf("another project's show:\n%s", got)
	}
	// One of every project takes precedence for everyone.
	g.saveFlow("Find", "", userParam, loginSteps())
	if got := g.flow(`{"action": "list"}`); strings.Contains(got, "pack shop") || !strings.Contains(got, "- shop.test \"Find\" (user) · 3 steps\n") {
		t.Errorf("with every project's:\n%s", got)
	}
}

func TestShippedPacksOnTheirSites(t *testing.T) {
	quick(t)
	g := newRig(t)
	g.r.packs = shipped
	if got := g.failing("browser_workflow", `{"action": "run", "name": "search", "params": {"query": "x"}}`); !strings.Contains(got, `"search" is saved for en.wikipedia.org, www.npmjs.com`) {
		t.Errorf("a name of two sites: %s", got)
	}
	arrived := g.ok("browser_navigate", `{"url": "https://www.npmjs.com/"}`)
	if !strings.Contains(arrived, `workflows for www.npmjs.com: "search" (pack npm), "sign in" (pack npm);`) {
		t.Errorf("arriving on npm:\n%s", arrived)
	}
	list := g.flow(`{"action": "list"}`)
	for _, want := range []string{
		"2 workflows for www.npmjs.com\n",
		"- \"search\" (query) · 2 steps · pack npm v1\n",
		"- \"sign in\" (password, username) · 4 steps · pack npm v1\n",
	} {
		if !strings.Contains(list, want) {
			t.Errorf("the list on npm lacks %q:\n%s", want, list)
		}
	}
	if show := g.flow(`{"action": "show", "name": "sign in"}`); !strings.Contains(show, "params: username (text) \"the npm user name\", password (secret, default \"npm\")") ||
		!strings.Contains(show, "3 fill_secret textbox \"Password\" ← the secret password names") {
		t.Errorf("show:\n%s", show)
	}
	g.ok("browser_navigate", `{"url": "https://en.wikipedia.org/wiki/Main_Page"}`)
	res := g.call("browser_workflow", `{"action": "run", "name": "search", "params": {"query": "Ada Lovelace"}}`)
	if !res.IsError || !strings.Contains(res.Text, "search stopped at step 2 of 2") || !strings.Contains(res.Text, `looked for: searchbox "Search Wikipedia"`) {
		t.Errorf("the run on the fake page:\n%s", res.Text)
	}
}

func retarget(t *testing.T, p Pack, addrs map[string]string) Pack {
	t.Helper()
	data, _ := json.Marshal(p)
	var out Pack
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	to := func(a string) string {
		b, ok := addrs[a]
		if !ok {
			t.Fatalf("the copy of %s has no page for %s", p.Site, a)
		}
		return b
	}
	for i := range out.Workflows {
		for j := range out.Workflows[i].Steps {
			st := &out.Workflows[i].Steps[j]
			if st.Tool == "browser_navigate" && st.Value != "" {
				st.Value = to(st.Value)
				out.Site = WorkflowSite(st.Value)
			}
			if st.Expect != nil && st.Expect.URL != "" {
				st.Expect.URL = to(st.Expect.URL)
			}
		}
	}
	if err := CheckPack(out); err != nil {
		t.Fatalf("the pack on its copy: %v", err)
	}
	return out
}

func shippedPack(t *testing.T, id string) Pack {
	t.Helper()
	for _, p := range shipped {
		if p.ID == id {
			return p
		}
	}
	t.Fatalf("no pack %s", id)
	return Pack{}
}

func TestRetarget(t *testing.T) {
	p := retarget(t, shippedPack(t, "wikipedia"), map[string]string{
		"https://en.wikipedia.org/wiki/Main_Page": "http://127.0.0.1:9/wikipedia",
		"https://en.wikipedia.org/":               "http://127.0.0.1:9/wikipedia/",
	})
	if p.Site != "127.0.0.1:9" || p.Workflows[0].Steps[0].Value != "http://127.0.0.1:9/wikipedia" ||
		!reflect.DeepEqual(*p.Workflows[0].Steps[1].Locator, page.Locator{V: 1, Role: "searchbox", Name: "Search Wikipedia", Nth: 1, Of: 1}) {
		t.Errorf("retargeted: %+v", p)
	}
}
