package page

import (
	"encoding/json"
	"errors"
	"io/fs"
	"strings"
	"testing"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
	"github.com/FichtelSystems/durablebrowsers/internal/fixture"
)

func btn(name string) n { return n{role: "button", name: name} }

// itemsOf is a tree as a snapshot reads it, with refs from e1.
func itemsOf(root n) []*item {
	raw, _ := json.Marshal(nodes(root))
	var t axTree
	if err := json.Unmarshal([]byte(`{"nodes":`+string(raw)+`}`), &t); err != nil {
		panic(err)
	}
	p := &Page{refs: map[refKey]int{}, nodes: map[int]node{}}
	return p.items(&t)
}

// refNamed is the ref of the element whose line has text, the nth such line from 1.
func refNamed(t *testing.T, items []*item, text string, nth int) int {
	t.Helper()
	all, _ := place(items)
	for _, e := range all {
		if strings.Contains(e.line(), text) {
			if nth--; nth == 0 {
				return e.it.ref
			}
		}
	}
	t.Fatalf("no element %d with %q", nth, text)
	return 0
}

func mustLocator(t *testing.T, items []*item, ref int) Locator {
	t.Helper()
	l, ok := locatorOf(items, ref)
	if !ok {
		t.Fatalf("no locator for e%d", ref)
	}
	return l
}

// A page with two buttons "Delete", each in a section of its own.
func twoSections(first, second string) n {
	sec := func(title string) n {
		return el("region", head("2", title), btn("Delete"))
	}
	return el("RootWebArea", el("main", sec(first), sec(second)))
}

func TestLocatorFields(t *testing.T) {
	items := itemsOf(el("RootWebArea",
		el("navigation", btn("Menu")),
		el("main", head("1", "Orders"), btn("Delete"), btn("Delete")),
		btn("Help"),
	))
	got := mustLocator(t, items, refNamed(t, items, `button "Delete"`, 2))
	want := Locator{V: 1, Role: "button", Name: "Delete", Nth: 2, Of: 2, Near: &Mark{Role: "heading", Name: "Orders"}}
	if got.String() != want.String() || !got.Near.same(want.Near) || got.Nth != 2 || got.Of != 2 || got.V != 1 {
		t.Errorf("locator %+v, want %+v", got, want)
	}
	if s := got.String(); s != `button "Delete" (2 of 2) under heading "Orders"` {
		t.Errorf("said as %q", s)
	}
	menu := mustLocator(t, items, refNamed(t, items, `button "Menu"`, 1))
	if !menu.Near.same(&Mark{Role: "navigation"}) || menu.String() != `button "Menu" in navigation` {
		t.Errorf("a button in a landmark without a heading is in the landmark: %s", menu)
	}
	help := mustLocator(t, items, refNamed(t, items, `button "Help"`, 1))
	if help.Near != nil {
		t.Errorf("a heading in a landmark that is closed is not what comes after it: %s", help)
	}

	// The JSON is the contract recordings and workflows keep.
	data, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if s := string(data); s != `{"v":1,"role":"button","name":"Delete","nth":2,"of":2,"near":{"role":"heading","name":"Orders"}}` {
		t.Errorf("JSON %s", s)
	}
	var back Locator
	if err := json.Unmarshal(data, &back); err != nil || back.String() != got.String() {
		t.Errorf("read back %+v: %v", back, err)
	}
}

// Two buttons of the same name under different headings are told apart by the heading, also when their order changed.
func TestLocateByMarkWhenOrderChanged(t *testing.T) {
	before := itemsOf(twoSections("Alpha", "Beta"))
	beta := mustLocator(t, before, refNamed(t, before, `button "Delete"`, 2))
	if beta.Nth != 2 || !beta.Near.same(&Mark{Role: "heading", Name: "Beta"}) {
		t.Fatalf("locator %s", beta)
	}
	after := itemsOf(twoSections("Beta", "Alpha"))
	f := locate(after, beta)
	// Beta's button is the first now: its place says the other one.
	if f.Ref != "e1" || !strings.Contains(f.Line, `under heading "Beta"`) {
		t.Errorf("the mark should win over the place:\n%s", f.Text())
	}
}

// Two buttons of the same name under the same heading are told apart by their place while there are as many.
func TestLocateByPlace(t *testing.T) {
	page := el("RootWebArea", el("main", head("1", "Cart"), btn("Remove"), btn("Remove"), btn("Remove")))
	items := itemsOf(page)
	second := mustLocator(t, items, refNamed(t, items, `button "Remove"`, 2))
	again := itemsOf(page)
	if f := locate(again, second); f.Ref != "e2" {
		t.Errorf("the second of three:\n%s", f.Text())
	}
}

// When the count of equals changed and no mark tells them apart, the answer is the equals, never a guess.
func TestLocateRefusesWithCandidates(t *testing.T) {
	items := itemsOf(el("RootWebArea", el("main", head("1", "Cart"), btn("Remove"), btn("Remove"))))
	second := mustLocator(t, items, refNamed(t, items, `button "Remove"`, 2))
	more := itemsOf(el("RootWebArea", el("main", head("1", "Cart"), btn("Remove"), btn("Remove"), btn("Remove"))))
	f := locate(more, second)
	if f.Ref != "" || f.Total != 3 || len(f.Candidates) != 3 {
		t.Fatalf("three where two were: %+v", f)
	}
	text := f.Text()
	for _, want := range []string{
		`not found: 3 elements are button "Remove" where 2 were, so the place 2 of 2 does not decide, and 3 are under heading "Cart"`,
		`- button "Remove" [ref=e1] (under heading "Cart")`,
		`- button "Remove" [ref=e3] (under heading "Cart")`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in\n%s", want, text)
		}
	}

	// One of two is left, under another heading: it may not be the one.
	one := itemsOf(el("RootWebArea", el("main", head("1", "Saved"), btn("Remove"))))
	if f := locate(one, second); f.Ref != "" || f.Total != 1 || !strings.Contains(f.Why, `none is under heading "Cart"`) {
		t.Errorf("one left where two were, under another heading:\n%s", f.Text())
	}
	// One that was alone and is alone is the one, wherever it went.
	alone := itemsOf(el("RootWebArea", btn("Remove")))
	l := mustLocator(t, alone, 1)
	if f := locate(itemsOf(el("RootWebArea", el("main", head("1", "Moved"), btn("Remove")))), l); f.Ref != "e1" {
		t.Errorf("the only one:\n%s", f.Text())
	}
}

func TestLocateNone(t *testing.T) {
	items := itemsOf(el("RootWebArea", btn("Save"), n{role: "link", name: "Save"}, btn("Cancel")))
	l := mustLocator(t, items, refNamed(t, items, `button "Save"`, 1))
	gone := itemsOf(el("RootWebArea", n{role: "link", name: "Save"}, btn("Cancel"), btn("Close")))
	f := locate(gone, l)
	if f.Ref != "" || f.Why != `no element is button "Save"` {
		t.Fatalf("%+v", f)
	}
	// The same name first, then the same role.
	want := []string{`link "Save" [ref=e1]`, `button "Cancel" [ref=e2]`, `button "Close" [ref=e3]`}
	if strings.Join(f.Candidates, "|") != strings.Join(want, "|") {
		t.Errorf("candidates %q, want %q", f.Candidates, want)
	}
	// Capped.
	var many []n
	for range 9 {
		many = append(many, btn("Other"))
	}
	f = locate(itemsOf(el("RootWebArea", many...)), l)
	if len(f.Candidates) != maxCandidates || f.Total != 9 || !strings.Contains(f.Text(), "… 4 more") {
		t.Errorf("capped:\n%s", f.Text())
	}
}

// An element in a frame is an equal only of elements of the same frame.
func TestLocatorFrames(t *testing.T) {
	tree := &axTree{
		Nodes: []*axNode{
			axn("1", "", "RootWebArea", "Page", 1, "2", "3", "4"),
			axn("2", "1", "button", "Send", 5),
			axn("3", "1", "Iframe", "Contact", 6),
			axn("4", "1", "Iframe", "Contact", 7),
		},
		Frames: map[string]*axTree{
			"6": {Nodes: []*axNode{axn("1", "", "RootWebArea", "A", 1, "2"), axn("2", "1", "button", "Send", 8)}},
			"7": {Nodes: []*axNode{axn("1", "", "RootWebArea", "B", 1, "2"), axn("2", "1", "button", "Send", 9)}},
		},
	}
	p := &Page{refs: map[refKey]int{}, nodes: map[int]node{}}
	items := p.items(tree)
	// e1 Send, e2 frame, e3 Send in it, e4 frame, e5 Send in it.
	l := mustLocator(t, items, 5)
	if l.Nth != 1 || l.Of != 1 || len(l.Frames) != 1 || l.Frames[0] != (FrameStep{Name: "Contact", Nth: 2}) {
		t.Fatalf("locator %+v", l)
	}
	if s := l.String(); s != `button "Send" in iframe "Contact" (2)` {
		t.Errorf("said as %q", s)
	}
	if f := locate(items, l); f.Ref != "e5" {
		t.Errorf("in the second frame:\n%s", f.Text())
	}
	if f := locate(items, mustLocator(t, items, 1)); f.Ref != "e1" {
		t.Errorf("outside the frames:\n%s", f.Text())
	}
	frame := mustLocator(t, items, 4)
	if frame.Role != "iframe" || frame.Nth != 2 || frame.Of != 2 || len(frame.Frames) != 0 {
		t.Errorf("the frame's own locator %+v", frame)
	}
}

func TestLocatorCheck(t *testing.T) {
	for _, tc := range []struct {
		l    Locator
		want string
	}{
		{Locator{Role: "button", Nth: 1, Of: 1}, "no version"},
		{Locator{V: 2, Role: "button", Nth: 1, Of: 1}, "newer"},
		{Locator{V: 1, Nth: 1, Of: 1}, "no role"},
		{Locator{V: 1, Role: "button", Nth: 0, Of: 1}, "counts from 1"},
		{Locator{V: 1, Role: "button", Nth: 3, Of: 2}, "at least nth"},
		{Locator{V: 1, Role: "button", Nth: 1, Of: 1, Frames: []FrameStep{{Name: "x"}}}, "frame"},
	} {
		if err := tc.l.check(); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%+v: %v, want %q", tc.l, err, tc.want)
		}
	}
	if err := (Locator{V: 1, Role: "button", Nth: 1, Of: 1}).check(); err != nil {
		t.Error(err)
	}
}

// LocatorOf and Locate on the fake browser: the locator is made on one document and found on the next, with a ref that acts there.
func TestLocatePage(t *testing.T) {
	ctx, b, p := fakePage(t, cdptest.NoFrame, func(b *cdptest.Browser) {
		b.SetTree(nodes(twoSections("Alpha", "Beta")))
	})
	s := snap(t, ctx, p, SnapshotOptions{})
	ref := refOf(t, Snapshot{Text: strings.Join(lineAfter(s.Text, `heading "Beta"`), "\n")}, `button "Delete"`)
	l, err := p.LocatorOf(ctx, ref)
	if err != nil {
		t.Fatal(err)
	}
	if !l.Near.same(&Mark{Role: "heading", Name: "Beta"}) {
		t.Fatalf("locator %s", l)
	}
	if _, err := p.LocatorOf(ctx, "e99"); err == nil {
		t.Error("a ref that is not on the page has no locator")
	}
	if _, err := p.Locate(ctx, Locator{Role: "button"}); err == nil {
		t.Error("a locator without version was taken")
	}

	b.SetTree(nodes(twoSections("Beta", "Alpha")))
	if _, err := p.Navigate(ctx, "https://shop.test/again"); err != nil {
		t.Fatal(err)
	}
	f, err := p.Locate(ctx, l)
	if err != nil {
		t.Fatal(err)
	}
	if f.Ref == "" {
		t.Fatalf("not found:\n%s", f.Text())
	}
	if _, err := p.node(f.Ref); err != nil {
		t.Errorf("the fresh ref %s does not act: %v", f.Ref, err)
	}
	after := snap(t, ctx, p, SnapshotOptions{})
	if got := refOf(t, Snapshot{Text: strings.Join(lineAfter(after.Text, `heading "Beta"`), "\n")}, `button "Delete"`); got != f.Ref {
		t.Errorf("found %s, the button under Beta is %s\n%s", f.Ref, got, after.Text)
	}
}

// lineAfter is the lines of text after the first that has mark.
func lineAfter(text, mark string) []string {
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		if strings.Contains(l, mark) {
			return lines[i+1:]
		}
	}
	return nil
}

// Every element with a ref on a recorded page of the fixture site is found by its locator on the same tree read anew: no locator the package makes is one it cannot decide.
func TestLocatorsOfRecordedPages(t *testing.T) {
	total := 0
	for _, pg := range fixture.Pages {
		tree, err := loadTree(pg.Path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		p := &Page{refs: map[refKey]int{}, nodes: map[int]node{}}
		items := p.items(tree)
		all, _ := place(items)
		var locs []Locator
		for _, e := range all {
			l, _ := locatorOf(items, e.it.ref)
			locs = append(locs, l)
		}
		again := (&Page{refs: map[refKey]int{}, nodes: map[int]node{}}).items(tree)
		for i, l := range locs {
			total++
			f := locate(again, l)
			if want := all[i].ref(); f.Ref != want {
				t.Errorf("%s: %s found %q, want %s\n%s", pg.Path, l, f.Ref, want, f.Text())
			}
		}
	}
	if total == 0 {
		t.Fatal("no recorded page had an element with a ref")
	}
	t.Logf("%d elements found by their locators", total)
}
