package page

import (
	"math"
	"sync"
	"testing"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
)

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestFractions(t *testing.T) {
	v := Viewport{Width: 200, Height: 100}
	box, ok := Fractions(20, 10, 40, 20, v)
	if !ok || !near(box[0], 0.1) || !near(box[1], 0.1) || !near(box[2], 0.2) || !near(box[3], 0.2) {
		t.Errorf("inside: %v %v", box, ok)
	}
	// Cut to the viewport.
	box, ok = Fractions(180, 90, 40, 40, v)
	if !ok || !near(box[0], 0.9) || !near(box[2], 0.1) || !near(box[3], 0.1) {
		t.Errorf("cut: %v %v", box, ok)
	}
	if _, ok := Fractions(250, 0, 10, 10, v); ok {
		t.Error("a box outside the view was taken")
	}
	if _, ok := Fractions(0, 0, 10, 10, Viewport{}); ok {
		t.Error("a box in no viewport was taken")
	}
}

// An action tells its watchers where it acts before it acts, with the tool and the client of the call; a call that names none, and a session nobody watches, say nothing.
func TestClickIsAnnouncedBeforeItActs(t *testing.T) {
	ctx, b, tabs := fakeTabs(t)
	p := tabs.Selected()
	if err := p.SetViewport(ctx, Viewport{Width: 200, Height: 100}); err != nil {
		t.Fatal(err)
	}
	snap(t, ctx, p, SnapshotOptions{})
	var mu sync.Mutex
	var got []Aim
	var clicksThen [][]int
	stop := tabs.WatchAims(func(a Aim) {
		mu.Lock()
		defer mu.Unlock()
		got = append(got, a)
		clicksThen = append(clicksThen, tab(t, b).Clicks)
	})
	cctx := WithCause(ctx, "browser_click", "claude-code")
	if _, _, err := p.Click(cctx, "e2"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := p.Click(ctx, "e2"); err != nil { // no cause: nothing to announce
		t.Fatal(err)
	}
	mu.Lock()
	if len(got) != 1 {
		t.Fatalf("%d announcements, want 1: %+v", len(got), got)
	}
	a := got[0]
	if len(clicksThen[0]) != 0 {
		t.Errorf("the announcement came after the click: %v", clicksThen[0])
	}
	mu.Unlock()
	if a.Ref != "e2" || a.Tool != "browser_click" || a.Client != "claude-code" || a.Tab != "t1" {
		t.Errorf("announcement %+v", a)
	}
	// The fake's button is a box of 8 by 8 at x = node * 10.
	x := float64(cdptest.NodeButton * 10)
	if !near(a.Box[0], x/200) || !near(a.Box[1], 0) || !near(a.Box[2], 0.04) || !near(a.Box[3], 8.0/100) {
		t.Errorf("box %v", a.Box)
	}
	if !near(a.At[0], (x+4)/200) || !near(a.At[1], 4.0/100) {
		t.Errorf("point %v", a.At)
	}
	stop()
	if _, _, err := p.Click(cctx, "e2"); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 1 {
		t.Errorf("an announcement after stop: %d", len(got))
	}
}

// A hover and a type are announced too; moving the view (a scroll) is not.
func TestOtherStepsAreAnnounced(t *testing.T) {
	ctx, _, tabs := fakeTabs(t)
	p := tabs.Selected()
	if err := p.SetViewport(ctx, Viewport{Width: 200, Height: 100}); err != nil {
		t.Fatal(err)
	}
	snap(t, ctx, p, SnapshotOptions{})
	var mu sync.Mutex
	var refs []string
	tabs.WatchAims(func(a Aim) {
		mu.Lock()
		refs = append(refs, a.Ref)
		mu.Unlock()
	})
	cctx := WithCause(ctx, "browser_x", "c")
	if _, err := p.Hover(cctx, "e2"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := p.Type(cctx, "e1", "hi", false, false); err != nil {
		t.Fatal(err)
	}
	if _, _, err := p.Scroll(cctx, "e2", "", 0); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(refs) != 2 || refs[0] != "e2" || refs[1] != "e1" {
		t.Errorf("announced %v, want [e2 e1]", refs)
	}
}

// The boxes of the last snapshot's refs, in fractions, are read from the page and the page is told of each snapshot.
func TestRefBoxesAndSnapshotWatch(t *testing.T) {
	ctx, _, tabs := fakeTabs(t)
	p := tabs.Selected()
	if err := p.SetViewport(ctx, Viewport{Width: 200, Height: 100}); err != nil {
		t.Fatal(err)
	}
	seen := make(chan *Page, 4)
	stop := tabs.WatchRefs(func(p *Page) { seen <- p })
	defer stop()
	if got := p.RefBoxes(ctx); len(got) != 0 {
		t.Errorf("boxes before any snapshot: %v", got)
	}
	snap(t, ctx, p, SnapshotOptions{})
	if <-seen != p {
		t.Error("told of another page")
	}
	boxes := p.RefBoxes(ctx)
	if len(boxes) < 3 {
		t.Fatalf("boxes %+v", boxes)
	}
	for _, b := range boxes {
		if b.Ref == "" || b.Box[2] <= 0 || b.Box[3] <= 0 {
			t.Errorf("box %+v", b)
		}
	}
	if boxes[0].Ref != "e1" || !near(boxes[0].Box[0], float64(cdptest.NodeField*10)/200) {
		t.Errorf("the first box %+v", boxes[0])
	}
}
