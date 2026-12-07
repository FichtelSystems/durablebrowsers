package page

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp"
	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
)

// short sets a package variable for one test.
func short[T any](t *testing.T, v *T, to T) {
	old := *v
	*v = to
	t.Cleanup(func() { *v = old })
}

// A frame that answers nothing is left out within the frames' time and marked, and the session goes on: the snapshot does not hang, nor the next call.
func TestFrameSilent(t *testing.T) {
	short(t, &frameEach, 100*time.Millisecond)
	short(t, &frameBudget, 300*time.Millisecond)
	for _, kind := range []cdptest.FrameKind{cdptest.LocalFrame, cdptest.RemoteFrame} {
		began := time.Now()
		ctx, _, p := fakePage(t, kind, func(b *cdptest.Browser) { b.FrameSilent = true })
		if d := time.Since(began); d > 2*time.Second {
			t.Errorf("kind %d: opening the page took %v: the frame's setup held the tab", kind, d)
		}
		began = time.Now()
		s := snap(t, ctx, p, SnapshotOptions{})
		if d := time.Since(began); d > 2*time.Second {
			t.Errorf("kind %d: the snapshot took %v", kind, d)
		}
		if !strings.Contains(s.Text, `- iframe "Contact form" [ref=e4] (not read: it did not answer)`) || strings.Contains(s.Text, "Message") {
			t.Errorf("kind %d: the silent frame:\n%s", kind, s.Text)
		}
		if _, _, err := p.Click(ctx, "e2"); err != nil {
			t.Errorf("kind %d: a call after the silent frame: %v", kind, err)
		}
	}
}

// A frame in another process whose session comes while the snapshot waits is read; one whose session does not come in its time is marked.
func TestFrameLateAttach(t *testing.T) {
	short(t, &frameEach, 100*time.Millisecond)
	ctx, b, p := fakePage(t, cdptest.RemoteFrame, func(b *cdptest.Browser) { b.LateAttach = true })
	if s := snap(t, ctx, p, SnapshotOptions{}); !strings.Contains(s.Text, `[ref=e4] (not read: it did not answer)`) {
		t.Errorf("before its session came:\n%s", s.Text)
	}
	short(t, &frameEach, 5*time.Second)
	time.AfterFunc(50*time.Millisecond, func() { b.AttachFrame("T0") })
	s := snap(t, ctx, p, SnapshotOptions{})
	if !strings.Contains(s.Text, `textbox "Message" [ref=e5]`) || strings.Contains(s.Text, "not read") {
		t.Errorf("with its session on the way:\n%s", s.Text)
	}
}

// A frame in another process that goes to another document in the same session takes its refs along: the new document has a button with the id the old one's "Send" had.
func TestFrameNavigated(t *testing.T) {
	ctx, b, p := fakePage(t, cdptest.RemoteFrame)
	snap(t, ctx, p, SnapshotOptions{})
	b.NavigateFrame("T0")
	if !p.until(ctx, 5*time.Second, func() bool { _, ok := p.nodes[6]; return !ok }) {
		t.Fatal("the frame's refs stayed after it went to another document")
	}
	if _, _, err := p.Click(ctx, "e6"); err == nil || !strings.Contains(err.Error(), "new snapshot") {
		t.Errorf("a ref of the frame's old document: %v", err)
	}
	if _, _, err := p.Click(ctx, "e2"); err != nil {
		t.Errorf("a ref of the page: %v", err)
	}
	if s := snap(t, ctx, p, SnapshotOptions{}); !strings.Contains(s.Text, `button "Back" [ref=e7]`) {
		t.Errorf("the frame's new document:\n%s", s.Text)
	}
}

// A frame of a third process inside the frame of another one is read, and its button, whose id is the page's button's, is clicked at its place.
func TestNestedFrames(t *testing.T) {
	ctx, b, p := fakePage(t, cdptest.RemoteFrame, func(b *cdptest.Browser) { b.Nested = true })
	s := snap(t, ctx, p, SnapshotOptions{})
	want := frameSnapshot + "  - iframe \"Ad\" [ref=e7]\n    - button \"Buy\" [ref=e8]\n"
	if s.Text != want {
		t.Fatalf("snapshot:\n%s\nwant:\n%s", s.Text, want)
	}
	if _, _, err := p.Click(ctx, "e8"); err != nil {
		t.Fatal(err)
	}
	tab, _ := b.TabAt("https://shop.test/start")
	if !slices.Equal(tab.NestedClicks, []int{cdptest.NodeButton}) || len(tab.FrameClicks) != 0 || len(tab.Clicks) != 0 {
		t.Errorf("clicks nested %v, in the frame %v, on the page %v", tab.NestedClicks, tab.FrameClicks, tab.Clicks)
	}
	b.DetachFrame("T0")
	if !p.until(ctx, 5*time.Second, func() bool { return len(p.targets) == 0 }) {
		t.Errorf("sessions left after the middle frame went: %d", len(p.targets))
	}
	if _, _, err := p.Click(ctx, "e8"); err == nil || !strings.Contains(err.Error(), "new snapshot") {
		t.Errorf("a ref into the nested frame that went: %v", err)
	}
}

// A frame beyond the bounds is not read and says so.
func TestFrameBounds(t *testing.T) {
	short(t, &maxFrameDepth, 1)
	ctx, _, p := fakePage(t, cdptest.RemoteFrame, func(b *cdptest.Browser) { b.Nested = true })
	if s := snap(t, ctx, p, SnapshotOptions{}); !strings.Contains(s.Text, `iframe "Ad" [ref=e7] (not read: nested more than 1 deep)`) || strings.Contains(s.Text, "Buy") {
		t.Errorf("too deep:\n%s", s.Text)
	}
	short(t, &maxFrameDepth, 4)
	short(t, &maxFrames, 1)
	if s := snap(t, ctx, p, SnapshotOptions{}); !strings.Contains(s.Text, `iframe "Ad" [ref=e7] (not read: the page has more than 1 frames)`) || !strings.Contains(s.Text, "Message") {
		t.Errorf("too many:\n%s", s.Text)
	}
}

// A click in a frame of another process waits for the frame to stop moving after its element was scrolled into view.
func TestFrameClickSettles(t *testing.T) {
	short(t, &offsetPause, 5*time.Millisecond)
	ctx, b, p := fakePage(t, cdptest.RemoteFrame, func(b *cdptest.Browser) { b.FrameSettles = 3 })
	snap(t, ctx, p, SnapshotOptions{})
	if _, _, err := p.Click(ctx, "e6"); err != nil {
		t.Fatal(err)
	}
	tab, _ := b.TabAt("https://shop.test/start")
	if !slices.Equal(tab.FrameClicks, []int{cdptest.NodeButton}) {
		t.Errorf("the click landed at %v in the frame, not on its button", tab.FrameClicks)
	}
}

// A frame that attaches after Detach is not taken: nothing would forget it.
func TestAttachAfterDetach(t *testing.T) {
	_, _, p := fakePage(t, cdptest.NoFrame)
	p.Detach()
	params, _ := json.Marshal(map[string]any{"sessionId": "S99", "targetInfo": map[string]any{"targetId": "F9", "type": "iframe"}})
	p.onAttached(p.s.ID(), cdp.Event{Method: "Target.attachedToTarget", Params: params})
	if len(p.targets) != 0 {
		t.Errorf("a frame was taken after Detach: %d", len(p.targets))
	}
}

// A frame element whose child ids name nodes that are not in the tree is still read: it holds no document yet.
func TestFrameWithStrayChildIDs(t *testing.T) {
	ids := map[string]bool{"1": true}
	if holds(&axNode{ChildIDs: []string{"77"}}, ids) {
		t.Error("an id that is not in the tree counts as a child")
	}
	if !holds(&axNode{ChildIDs: []string{"77", "1"}}, ids) {
		t.Error("a child in the tree does not count")
	}
}
