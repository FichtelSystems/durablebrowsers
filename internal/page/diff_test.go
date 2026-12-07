package page

import (
	"fmt"
	"strings"
	"testing"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
)

// dn is a node of a page for the fake browser: a role, a name, properties and what it holds.
type dn struct {
	role, name string
	id         int // the backend node id, when the element must keep it wherever it is
	props      map[string]any
	kids       []dn
}

func dnode(role, name string, kids ...dn) dn { return dn{role: role, name: name, kids: kids} }

func dtext(s string) dn { return dn{role: "StaticText", name: s} }

func (t dn) named(id int) dn {
	t.id = id
	return t
}

func (t dn) with(k string, v any) dn {
	p := map[string]any{}
	for a, b := range t.props {
		p[a] = b
	}
	p[k] = v
	t.props = p
	return t
}

// nodes writes a page as the nodes Accessibility.getFullAXTree answers with.
func dnodes(root dn) []map[string]any {
	var out []map[string]any
	var walk func(t dn, parent string) string
	walk = func(t dn, parent string) string {
		id := fmt.Sprint(len(out) + 1)
		node := map[string]any{
			"nodeId": id, "ignored": false, "backendDOMNodeId": backend(t, len(out)),
			"role": map[string]any{"type": "role", "value": t.role},
			"name": map[string]any{"type": "computedString", "value": t.name},
		}
		if parent != "" {
			node["parentId"] = parent
		}
		var props []map[string]any
		for k, v := range t.props {
			props = append(props, map[string]any{"name": k, "value": map[string]any{"value": v}})
		}
		if len(props) > 0 {
			node["properties"] = props
		}
		out = append(out, node)
		var kids []string
		for _, k := range t.kids {
			kids = append(kids, walk(k, id))
		}
		node["childIds"] = kids
		return id
	}
	walk(root, "")
	return out
}

// backend is a node's id: its own, or where it stands in the page.
func backend(t dn, at int) int {
	if t.id != 0 {
		return 1000 + t.id
	}
	return 100 + at
}

func dlink(name string) dn   { return dnode("link", name, dtext(name)).with("focusable", true) }
func dbutton(name string) dn { return dnode("button", name, dtext(name)).with("focusable", true) }

// spa is the fixture's single-page app: a navigation and a view.
func dspa(view, body string) dn {
	return dnode("RootWebArea", "App: "+view,
		dnode("main", "",
			dnode("navigation", "", dlink("Home"), dlink("About"), dlink("Settings")),
			dnode("heading", view, dtext(view)).with("level", 1),
			dnode("paragraph", "", dtext(body))))
}

// menu is the fixture's menu, closed or open.
func dmenu(open bool) dn {
	options := dbutton("Options").with("expanded", open)
	m := []dn{dnode("heading", "Menu", dtext("Menu")).with("level", 1), options}
	if open {
		m = append(m, dnode("menu", "",
			dnode("menuitem", "Profile").with("focusable", true),
			dnode("menuitem", "Billing").with("focusable", true)))
	}
	return dnode("RootWebArea", "Menu", dnode("main", "", m...))
}

// changesOf opens a page, takes its snapshot, changes the page and asks for what changed.
func changesOf(t *testing.T, before, after dn) Snapshot {
	t.Helper()
	ctx, b, p := fakePage(t, cdptest.NoFrame, func(b *cdptest.Browser) { b.Tree = dnodes(before) })
	snap(t, ctx, p, SnapshotOptions{})
	b.SetTree(dnodes(after))
	got, err := p.Changes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestChangesRouteChangeIsTheNewPartOnly(t *testing.T) {
	got := changesOf(t, dspa("Home", "Welcome to the app."), dspa("About", "This app never reloads.")).Text
	want := "changed:\n" +
		"    - navigation\n" +
		"+   - heading \"About\" [level=1]\n" +
		"+   - paragraph: This app never reloads.\n"
	if got != want {
		t.Errorf("a route change:\n%s\nwant\n%s", got, want)
	}
	checkChange(t, "/fake:route", got)
}

func TestChangesMenuOpens(t *testing.T) {
	got := changesOf(t, dmenu(false), dmenu(true)).Text
	want := "changed:\n" +
		"    - heading \"Menu\" [level=1]\n" +
		"+   - button \"Options\" [expanded] [ref=e1]\n" +
		"+   - menu\n" +
		"+     - menuitem \"Profile\" [ref=e2]\n" +
		"+     - menuitem \"Billing\" [ref=e3]\n"
	if got != want {
		t.Errorf("a menu that opens:\n%s\nwant\n%s", got, want)
	}
	checkChange(t, "/fake:menu", got)
}

// A click that changes one line says that line and the one above it, and the refs in it are the snapshot's.
func TestChangesAClickChangesOneLine(t *testing.T) {
	form := func(on bool) dn {
		return dnode("RootWebArea", "Form", dnode("main", "",
			dnode("textbox", "Name").with("focusable", true),
			dnode("checkbox", "Remember me").with("focusable", true).with("checked", on),
			dbutton("Sign in")))
	}
	got := changesOf(t, form(false), form(true)).Text
	want := "changed:\n" +
		"    - textbox \"Name\" [ref=e1]\n" +
		"+   - checkbox \"Remember me\" [checked] [ref=e2]\n"
	if got != want {
		t.Errorf("a click:\n%s\nwant\n%s", got, want)
	}
	checkChange(t, "/fake:click", got)
}

// A line that moved is not new, and what went away is named when few and counted when many.
func TestChangesMovedAndGone(t *testing.T) {
	list := func(names ...string) dn {
		var kids []dn
		for _, s := range names {
			kids = append(kids, dlink(s).named(int(s[0])))
		}
		return dnode("RootWebArea", "List", dnode("main", "", dnode("list", "", kids...)))
	}
	got := changesOf(t, list("a", "b", "c", "d"), list("b", "c", "d", "a")).Text
	if want := "1 lines moved\n"; got != want {
		t.Errorf("a move: %q", got)
	}
	got = changesOf(t, list("a", "b", "c", "d"), list("a", "c")).Text
	if want := "went away:\n  - link \"b\" [ref=e2]\n  - link \"d\" [ref=e4]\n"; got != want {
		t.Errorf("two gone: %q", got)
	}
	got = changesOf(t, list("a", "b", "c", "d", "e", "f"), list("a")).Text
	if want := "5 lines went away\n"; got != want {
		t.Errorf("five gone: %q", got)
	}
	if got := changesOf(t, list("a", "b"), list("a", "b")).Text; got != "nothing changed on the page\n" {
		t.Errorf("nothing: %q", got)
	}
}

// A dialog that opens is mentioned in a line of its own, ahead of its lines.
func TestChangesDialog(t *testing.T) {
	page := func(open bool) dn {
		kids := []dn{dbutton("Buy")}
		if open {
			kids = append(kids, dnode("dialog", "Cookies", dbutton("Accept")))
		}
		return dnode("RootWebArea", "Shop", dnode("main", "", kids...))
	}
	got := changesOf(t, page(false), page(true)).Text
	if !strings.HasPrefix(got, "a dialog opened: dialog \"Cookies\"\n") || !strings.Contains(got, "+     - button \"Accept\"") {
		t.Errorf("a dialog:\n%s", got)
	}
}

// Past the cap the answer says that much changed and asks for a snapshot.
func TestChangesCap(t *testing.T) {
	rows := func(k int) dn {
		var kids []dn
		for i := 0; i < k; i++ {
			kids = append(kids, dlink(fmt.Sprintf("item %d", i)))
		}
		return dnode("RootWebArea", "Many", dnode("main", "", dnode("list", "", kids...)))
	}
	got := changesOf(t, rows(2), rows(200)).Text
	if !strings.HasPrefix(got, "much changed on the page (198 lines new or changed, 0 went away): browser_snapshot shows it") || strings.Count(got, "\n") != 1 {
		t.Errorf("a cap:\n%s", got)
	}
	checkChange(t, "/fake:many", got)
	// Just under it the lines are all there.
	got = changesOf(t, rows(2), rows(2+maxChangeLines-1)).Text
	if strings.Contains(got, "much changed") || strings.Count(got, "+ ") != maxChangeLines-1 {
		t.Errorf("under the cap:\n%s", got)
	}
}

// A navigation, a new document, answers with the new page and not with a difference; the page is cut at the snapshot's size and says where it goes on.
func TestChangesNavigationIsThePage(t *testing.T) {
	ctx, b, p := fakePage(t, cdptest.NoFrame, func(b *cdptest.Browser) { b.Tree = dnodes(dspa("Home", "Welcome to the app.")) })
	snap(t, ctx, p, SnapshotOptions{})
	b.SetTree(dnodes(dmenu(false)))
	if _, err := p.Navigate(ctx, "https://shop.test/menu"); err != nil {
		t.Fatal(err)
	}
	got, err := p.Changes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := "- main\n  - heading \"Menu\" [level=1]\n  - button \"Options\" [collapsed] [ref=e1]\n"
	if got.Text != want {
		t.Errorf("after a navigation:\n%s\nwant\n%s", got.Text, want)
	}
}

// What the daemon's own code reports with Notice comes ahead of the lines, once.
func TestChangesNotice(t *testing.T) {
	ctx, _, p := fakePage(t, cdptest.NoFrame, func(b *cdptest.Browser) { b.Tree = dnodes(dmenu(false)) })
	snap(t, ctx, p, SnapshotOptions{})
	p.Notice("a new tab opened: https://shop.test/\n")
	got, err := p.Changes(ctx)
	if err != nil || got.Text != "a new tab opened: https://shop.test/\n" {
		t.Errorf("a notice: %q, %v", got.Text, err)
	}
	if got, err = p.Changes(ctx); err != nil || got.Text != "nothing changed on the page\n" {
		t.Errorf("again: %q, %v", got.Text, err)
	}
}

// checkChange holds the size of an answer to its budget in testdata/budget.txt.
func checkChange(t *testing.T, path, answer string) {
	t.Helper()
	budget, err := readBudget()
	if err != nil {
		t.Fatal(err)
	}
	checkBudget(t, budget, budgetKey(path, modeChange), len(answer), func(int) int { return 0 })
}
