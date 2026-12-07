package page

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
)

// fakePage is a tab of the fake browser, attached and at an address.
func fakePage(t *testing.T, frame cdptest.FrameKind, setup ...func(*cdptest.Browser)) (context.Context, *cdptest.Browser, *Page) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	b := cdptest.New()
	b.Frame = frame
	for _, f := range setup {
		f(b)
	}
	t.Cleanup(func() { b.Close(context.Background()) })
	p, err := Attach(ctx, b.CDP(), "T0")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Navigate(ctx, "https://shop.test/start"); err != nil {
		t.Fatal(err)
	}
	return ctx, b, p
}

func snap(t *testing.T, ctx context.Context, p *Page, o SnapshotOptions) Snapshot {
	t.Helper()
	s, err := p.Snapshot(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSnapshotModes(t *testing.T) {
	ctx, _, p := fakePage(t, cdptest.NoFrame)
	full := snap(t, ctx, p, SnapshotOptions{})
	want := "- heading \"Fake page at shop.test\" [level=1]\n" +
		"- textbox \"Search\" [ref=e1]\n" +
		"- button \"Go\" [ref=e2]\n" +
		"- link \"Next page\" [ref=e3]\n"
	if full.Text != want {
		t.Errorf("full:\n%s\nwant:\n%s", full.Text, want)
	}
	if again := snap(t, ctx, p, SnapshotOptions{Mode: ModeFull}); again.Text != want {
		t.Errorf("full by name:\n%s", again.Text)
	}
	inter := snap(t, ctx, p, SnapshotOptions{Mode: ModeInteractive})
	if inter.Text != want {
		t.Errorf("a page of only controls and a heading reads the same in both modes:\n%s", inter.Text)
	}
	if _, err := p.Snapshot(ctx, SnapshotOptions{Mode: "short"}); err == nil || !strings.Contains(err.Error(), "interactive") {
		t.Errorf("an unknown mode: %v", err)
	}
}

// The interactive mode keeps what can be operated, headings and the landmarks that hold them, and drops text and wrappers.
func TestInteractive(t *testing.T) {
	text := func(s string) *item { return &item{text: true, name: s} }
	items := []*item{
		{role: "banner", kids: []*item{{role: "link", name: "Home", ref: 1}}},
		{role: "main", kids: []*item{
			{role: "heading", name: "News", attrs: []string{"level=1"}, kids: []*item{text("News")}},
			{role: "paragraph", kids: []*item{text("Long text"), {role: "link", name: "more", ref: 2}}},
			{role: "list", kids: []*item{{role: "listitem", kids: []*item{text("an item")}}}},
		}},
		{role: "contentinfo", kids: []*item{text("© nobody")}},
		{role: "navigation", name: "Empty"},
	}
	got := strings.Join(render(interactive(items)), "\n")
	want := strings.Join([]string{
		`- banner`,
		`  - link "Home" [ref=e1]`,
		`- main`,
		`  - heading "News" [level=1]`,
		`  - link "more" [ref=e2]`,
	}, "\n")
	if got != want {
		t.Errorf("interactive:\n%s\nwant:\n%s", got, want)
	}
	if full := strings.Join(render(items), "\n"); !strings.Contains(full, "Long text") || !strings.Contains(full, "© nobody") {
		t.Errorf("the items were changed by the filter:\n%s", full)
	}
}

func TestSnapshotRef(t *testing.T) {
	ctx, _, p := fakePage(t, cdptest.NoFrame)
	if _, err := p.Snapshot(ctx, SnapshotOptions{Ref: "e2"}); err == nil || !strings.Contains(err.Error(), "new snapshot") {
		t.Errorf("a ref before any snapshot: %v", err)
	}
	snap(t, ctx, p, SnapshotOptions{})
	part := snap(t, ctx, p, SnapshotOptions{Ref: "e2"})
	if part.Text != "- button \"Go\" [ref=e2]\n" {
		t.Errorf("the part of e2:\n%s", part.Text)
	}
	if _, err := p.Snapshot(ctx, SnapshotOptions{Ref: "button"}); err == nil || !strings.Contains(err.Error(), "not a ref") {
		t.Errorf("not a ref: %v", err)
	}
	if _, err := p.Snapshot(ctx, SnapshotOptions{Ref: "e99"}); err == nil {
		t.Error("a ref that was never given answered")
	}
}

// A part of a snapshot is paged like the whole, and it does not count as the last snapshot that Changes compares with.
func TestSnapshotPaging(t *testing.T) {
	ctx, _, p := fakePage(t, cdptest.NoFrame)
	first := snap(t, ctx, p, SnapshotOptions{MaxChars: 50})
	if first.Text != "- heading \"Fake page at shop.test\" [level=1]\n" || first.Next != 1 || first.More != 3 {
		t.Errorf("first part: %q, next %d, more %d", first.Text, first.Next, first.More)
	}
	rest := snap(t, ctx, p, SnapshotOptions{Offset: first.Next, Mode: ModeInteractive})
	if !strings.HasPrefix(rest.Text, "- textbox") || rest.More != 0 {
		t.Errorf("the rest: %q, more %d", rest.Text, rest.More)
	}
	snap(t, ctx, p, SnapshotOptions{Ref: "e1"})
	if changes, err := p.Changes(ctx); err != nil || changes.Text != "nothing changed on the page\n" {
		t.Errorf("after a part, Changes: %q, %v", changes.Text, err)
	}
}

// frameSnapshot is the fake page with its frame: the frame's form sits under the frame's element, with refs of its own.
const frameSnapshot = "- heading \"Fake page at shop.test\" [level=1]\n" +
	"- textbox \"Search\" [ref=e1]\n" +
	"- button \"Go\" [ref=e2]\n" +
	"- link \"Next page\" [ref=e3]\n" +
	"- iframe \"Contact form\" [ref=e4]\n" +
	"  - heading \"Contact us\" [level=2]\n" +
	"  - textbox \"Message\" [ref=e5]\n" +
	"  - button \"Send\" [ref=e6]\n"

func TestFrames(t *testing.T) {
	for _, tc := range []struct {
		name          string
		kind          cdptest.FrameKind
		field, button int
	}{
		{"same process", cdptest.LocalFrame, cdptest.NodeFrameField, cdptest.NodeFrameButton},
		// The frame's ids are the page's: a ref must still reach the frame.
		{"another process", cdptest.RemoteFrame, cdptest.NodeField, cdptest.NodeButton},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, b, p := fakePage(t, tc.kind)
			s := snap(t, ctx, p, SnapshotOptions{})
			if s.Text != frameSnapshot {
				t.Fatalf("snapshot:\n%s\nwant:\n%s", s.Text, frameSnapshot)
			}
			if _, _, err := p.Type(ctx, "e5", "hello", false, false); err != nil {
				t.Fatal(err)
			}
			desc, _, err := p.Click(ctx, "e6")
			if err != nil || desc != `button "Send"` {
				t.Fatalf("click: %q, %v", desc, err)
			}
			if _, _, err := p.Click(ctx, "e2"); err != nil {
				t.Fatal(err)
			}
			tab, _ := b.TabAt("https://shop.test/start")
			if tab.FrameField != "hello" || tab.Field != "" {
				t.Errorf("typed into the frame %q and the page %q", tab.FrameField, tab.Field)
			}
			if !slices.Equal(tab.FrameClicks, []int{tc.button}) || !slices.Equal(tab.Clicks, []int{cdptest.NodeButton}) {
				t.Errorf("clicks in the frame %v, on the page %v", tab.FrameClicks, tab.Clicks)
			}
			again := snap(t, ctx, p, SnapshotOptions{})
			if !strings.Contains(again.Text, `textbox "Message" [ref=e5]: hello`) || !strings.Contains(again.Text, `button "Send" [ref=e6]`) {
				t.Errorf("the refs did not hold:\n%s", again.Text)
			}
			part := snap(t, ctx, p, SnapshotOptions{Ref: "e4", Mode: ModeInteractive})
			want := "- iframe \"Contact form\" [ref=e4]\n  - heading \"Contact us\" [level=2]\n  - textbox \"Message\" [ref=e5]: hello\n  - button \"Send\" [ref=e6]\n"
			if part.Text != want {
				t.Errorf("the frame alone:\n%s", part.Text)
			}
		})
	}
}

// A frame in another process that goes away takes its refs with it.
func TestFrameDetached(t *testing.T) {
	defer func(d time.Duration) { frameEach = d }(frameEach)
	frameEach = 50 * time.Millisecond
	ctx, b, p := fakePage(t, cdptest.RemoteFrame)
	snap(t, ctx, p, SnapshotOptions{})
	b.DetachFrame("T0")
	if !p.until(ctx, 5*time.Second, func() bool { return len(p.targets) == 0 }) {
		t.Fatal("the frame's session was not forgotten")
	}
	if _, _, err := p.Click(ctx, "e6"); err == nil || !strings.Contains(err.Error(), "new snapshot") {
		t.Errorf("a ref into the frame that went: %v", err)
	}
	s := snap(t, ctx, p, SnapshotOptions{})
	if !strings.Contains(s.Text, `iframe "Contact form" [ref=e4]`) || strings.Contains(s.Text, "Message") {
		t.Errorf("the frame without its session:\n%s", s.Text)
	}
	if _, _, err := p.Click(ctx, "e2"); err != nil {
		t.Errorf("a ref of the page after its frame went: %v", err)
	}
}

// A new document gives new refs, from e1 again.
func TestRefsPerDocument(t *testing.T) {
	ctx, _, p := fakePage(t, cdptest.RemoteFrame)
	snap(t, ctx, p, SnapshotOptions{})
	if _, err := p.Navigate(ctx, "https://shop.test/other"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := p.Click(ctx, "e6"); err == nil {
		t.Error("a ref of the document before answered")
	}
	if s := snap(t, ctx, p, SnapshotOptions{}); !strings.Contains(s.Text, `textbox "Search" [ref=e1]`) {
		t.Errorf("the new document:\n%s", s.Text)
	}
}
