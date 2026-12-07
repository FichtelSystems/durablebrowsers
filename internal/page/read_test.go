package page

import (
	"strconv"
	"strings"
	"testing"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
)

// n is a node of a page as a test writes it: a role, a name and what it holds.
type n struct {
	role, name string
	url, level string
	kids       []n
}

// nodes flattens a tree of n into the nodes getFullAXTree answers with.
func nodes(root n) []map[string]any {
	var out []map[string]any
	next := 0
	var add func(x n, parent string) string
	add = func(x n, parent string) string {
		next++
		id := strconv.Itoa(next)
		node := map[string]any{
			"nodeId": id, "ignored": false, "backendDOMNodeId": next + 100,
			"role": map[string]any{"type": "role", "value": x.role},
			"name": map[string]any{"type": "computedString", "value": x.name},
		}
		if parent != "" {
			node["parentId"] = parent
		}
		var props []map[string]any
		if x.url != "" {
			props = append(props, map[string]any{"name": "url", "value": map[string]any{"type": "string", "value": x.url}})
		}
		if x.level != "" {
			props = append(props, map[string]any{"name": "level", "value": map[string]any{"type": "integer", "value": x.level}})
		}
		if props != nil {
			node["properties"] = props
		}
		out = append(out, node)
		pos := len(out) - 1
		var ids []string
		for _, k := range x.kids {
			ids = append(ids, add(k, id))
		}
		out[pos]["childIds"] = ids
		return id
	}
	add(root, "")
	return out
}

func tx(s string) n            { return n{role: "StaticText", name: s} }
func el(role string, k ...n) n { return n{role: role, kids: k} }
func head(level, s string) n   { return n{role: "heading", level: level, name: s, kids: []n{tx(s)}} }
func para(k ...n) n            { return el("paragraph", k...) }
func lnk(url, s string) n      { return n{role: "link", url: url, name: s, kids: []n{tx(s)}} }
func li(marker string, k ...n) n {
	return el("listitem", append([]n{{role: "ListMarker", name: marker}}, k...)...)
}
func cell(role, s string) n { return el(role, tx(s)) }

// article is a page with a banner, a menu, an article and a footer.
func article() n {
	return el("RootWebArea",
		el("banner", head("1", "Site name"), el("navigation", el("list", li("• ", lnk("/a", "Home")), li("• ", lnk("/b", "Shop"))))),
		el("generic",
			el("article",
				head("1", "How it works"),
				para(tx("It is "), n{role: "strong", kids: []n{tx("quite")}}, tx(" simple, see "), lnk("https://x.test/doc", "the docs"), tx(".")),
				el("list", li("1. ", para(tx("first"))), li("2. ", para(tx("second")), el("list", li("◦ ", tx("nested"))))),
				el("table",
					el("row", cell("columnheader", "Name"), cell("columnheader", "Size")),
					el("row", cell("cell", "a|b"), cell("cell", "12"))),
				el("Pre", n{role: "StaticText", name: "go build\ngo test\n"}),
				para(tx("Use "), n{role: "code", kids: []n{tx("-race")}}, tx(" too.")),
			),
			el("complementary", head("2", "Related"), para(tx("Not this"))),
		),
		el("contentinfo", para(tx("Copyright"))),
	)
}

func TestReadArticle(t *testing.T) {
	ctx, _, p := fakePage(t, cdptest.NoFrame, func(b *cdptest.Browser) { b.Tree = nodes(article()) })
	r, err := p.Read(ctx, ReadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		"# How it works",
		"It is **quite** simple, see [the docs](https://x.test/doc).",
		"1. first\n2. second\n   - nested",
		"| Name | Size |\n| --- | --- |\n| a\\|b | 12 |",
		"```\ngo build\ngo test\n```",
		"Use `-race` too.",
	}, "\n\n")
	if r.Text != want {
		t.Errorf("read:\n%s\nwant:\n%s", r.Text, want)
	}
	if r.Source != SourceArticle || r.Page != 1 || r.Pages != 1 {
		t.Errorf("source %q page %d of %d", r.Source, r.Page, r.Pages)
	}
}

func TestReadMainAndDensest(t *testing.T) {
	withMain := el("RootWebArea", el("navigation", lnk("/", "Nav")), el("main", para(tx("Body text here."))), para(tx("Outside the main, and much longer than the body text is, to prove the landmark wins.")))
	ctx, _, p := fakePage(t, cdptest.NoFrame, func(b *cdptest.Browser) { b.Tree = nodes(withMain) })
	r, err := p.Read(ctx, ReadOptions{})
	if err != nil || r.Text != "Body text here." || r.Source != SourceMain {
		t.Errorf("main: %q %q %v", r.Text, r.Source, err)
	}

	// No landmark: the block with most of the text, not the menu or the footer.
	para1 := "A long first paragraph of the post, which has plenty to say about things."
	para2 := "A second paragraph that goes on for a while longer than the first one did."
	dense := el("RootWebArea",
		el("generic", el("generic", lnk("/", "Home"), lnk("/b", "Blog"))),
		el("generic", el("generic", head("1", "Post"), para(tx(para1)), para(tx(para2)))),
		el("generic", para(tx("Footer."))),
	)
	ctx, _, p = fakePage(t, cdptest.NoFrame, func(b *cdptest.Browser) { b.Tree = nodes(dense) })
	r, err = p.Read(ctx, ReadOptions{})
	if err != nil || r.Source != SourceDensest || r.Text != "# Post\n\n"+para1+"\n\n"+para2 {
		t.Errorf("densest: %q %q %v", r.Text, r.Source, err)
	}

	// Nothing but links: the whole page.
	menu := el("RootWebArea", el("list", li("• ", lnk("/a", "A")), li("• ", lnk("/b", "B"))))
	ctx, _, p = fakePage(t, cdptest.NoFrame, func(b *cdptest.Browser) { b.Tree = nodes(menu) })
	r, err = p.Read(ctx, ReadOptions{})
	if err != nil || r.Source != SourceWhole || r.Text != "- [A](/a)\n- [B](/b)" {
		t.Errorf("whole: %q %q %v", r.Text, r.Source, err)
	}
}

func TestReadPaging(t *testing.T) {
	var ps []n
	for i := 0; i < 10; i++ {
		ps = append(ps, para(tx(strings.Repeat("word ", 10)+strconv.Itoa(i))))
	}
	ctx, _, p := fakePage(t, cdptest.NoFrame, func(b *cdptest.Browser) { b.Tree = nodes(el("RootWebArea", el("main", ps...))) })
	var all []string
	for i := 1; ; i++ {
		r, err := p.Read(ctx, ReadOptions{Page: i, MaxChars: 130})
		if err != nil {
			t.Fatal(err)
		}
		if len(r.Text) > 130 || r.Page != i {
			t.Errorf("page %d: %d characters, page %d", i, len(r.Text), r.Page)
		}
		all = append(all, r.Text)
		if i == r.Pages {
			if i != 5 {
				t.Errorf("%d pages, want 5 (two paragraphs each)", i)
			}
			break
		}
	}
	if got := len(strings.Fields(strings.Join(all, " "))); got != 110 {
		t.Errorf("%d words over the pages, want 110", got)
	}
	if _, err := p.Read(ctx, ReadOptions{Page: 9, MaxChars: 130}); err == nil || !strings.Contains(err.Error(), "5 pages") {
		t.Errorf("a page past the end: %v", err)
	}
	// A block longer than a page is cut at its lines.
	code := strings.TrimSuffix(strings.Repeat("line of code\n", 30), "\n")
	got := pageBlocks([]string{"```\n" + code + "\n```"}, 100)
	for _, g := range got {
		if len(g) > 100 {
			t.Errorf("a piece of %d characters", len(g))
		}
	}
	if len(got) < 4 {
		t.Errorf("%d pieces", len(got))
	}
}

func TestReadFrame(t *testing.T) {
	ctx, _, p := fakePage(t, cdptest.LocalFrame)
	r, err := p.Read(ctx, ReadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// What a snapshot shows of the frame, its heading, is in the reading.
	if !strings.Contains(r.Text, "# Fake page") || !strings.Contains(r.Text, "## Contact us") {
		t.Errorf("read:\n%s", r.Text)
	}
}

func TestFind(t *testing.T) {
	page := el("RootWebArea",
		head("2", "Alice"),
		el("list", el("listitem", tx("Alice Smith"), n{role: "button", name: "Edit"}), el("listitem", tx("Bob Jones"), n{role: "button", name: "Edit"})),
		head("2", "Billing"),
		n{role: "button", name: "Pay"},
		n{role: "link", name: "Pay later", url: "/later"},
	)
	ctx, _, p := fakePage(t, cdptest.NoFrame, func(b *cdptest.Browser) { b.Tree = nodes(page) })
	f, err := p.Find(ctx, FindOptions{Text: "EDIT"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{`button "Edit" [ref=e1] (in "Alice Smith")`, `button "Edit" [ref=e2] (in "Bob Jones")`}
	if strings.Join(f.Lines, "\n") != strings.Join(want, "\n") || f.Total != 2 {
		t.Errorf("find: %q", f.Lines)
	}
	f, _ = p.Find(ctx, FindOptions{Text: "pay"})
	if strings.Join(f.Lines, "|") != `button "Pay" [ref=e3]|link "Pay later" [ref=e4]` {
		t.Errorf("unique names carry no context: %q", f.Lines)
	}
	if f, _ = p.Find(ctx, FindOptions{Text: "pay", Role: "link"}); len(f.Lines) != 1 || f.Total != 1 {
		t.Errorf("by role: %q", f.Lines)
	}
	if f, _ = p.Find(ctx, FindOptions{Text: "pay", Limit: 1}); len(f.Lines) != 1 || f.Total != 2 {
		t.Errorf("limit: %q of %d", f.Lines, f.Total)
	}
	if _, err = p.Find(ctx, FindOptions{}); err == nil {
		t.Error("find without text or role")
	}
	// The refs are the snapshot's.
	s := snap(t, ctx, p, SnapshotOptions{})
	if !strings.Contains(s.Text, `link "Pay later" [ref=e4]`) {
		t.Errorf("snapshot:\n%s", s.Text)
	}
}
