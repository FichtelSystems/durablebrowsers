package page

import (
	"context"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
)

// guardedFake is a fake page whose browser's guard refuses rebind.test and tells the page the way the host does: by the frame the request says.
func guardedFake(t *testing.T) (*cdptest.Browser, *Page) {
	t.Helper()
	ctx, b, p := fakePage(t, cdptest.NoFrame)
	rule := Rule{Patterns: []string{"*://rebind.test*"}, Refused: func(_ context.Context, frameID, _ string) string {
		p.StoppedFrame(frameID, "to rebind.test")
		return "to rebind.test"
	}}
	if err := Guard(ctx, b.CDP(), rule); err != nil {
		t.Fatal(err)
	}
	return b, p
}

func waitFailed(t *testing.T, b *cdptest.Browser, n int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for len(b.Stopped()) < n && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := b.Stopped(); len(got) != n {
		t.Fatalf("failed %q, want %d requests", got, n)
	}
}

// The pause of a new frame's first request comes on the browser's session before the tab's session has told Page.frameAttached: the stop is kept and told when the frame attaches under the tab's main frame.
func TestStopBeforeItsFrameAttachedIsTold(t *testing.T) {
	b, p := guardedFake(t)
	b.RequestInFrame("T0", "NEW", "http://rebind.test:1/x")
	waitFailed(t, b, 1)
	if got := p.TakeStops(); got != "" {
		t.Fatalf("told before the frame was known: %q", got)
	}
	b.FrameAttached("T0", "NEW", p.frame)
	deadline := time.Now().Add(5 * time.Second)
	got := ""
	for got == "" && time.Now().Before(deadline) {
		got = p.TakeStops()
		time.Sleep(5 * time.Millisecond)
	}
	if got != "stopped 1 request: to rebind.test" {
		t.Errorf("after the frame attached: %q", got)
	}
	// A frame that is known already is told at once.
	b.RequestInFrame("T0", "NEW", "http://rebind.test:1/y")
	waitFailed(t, b, 2)
	deadline = time.Now().Add(5 * time.Second)
	for got = ""; got == "" && time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		got = p.TakeStops()
	}
	if got != "stopped 1 request: to rebind.test" {
		t.Errorf("a known frame: %q", got)
	}
}

// A frame that is not under one of the tab's frames is never told, whether it attaches under a frame of another tab or never.
func TestStopOfAnotherTabsFrameIsNeverTold(t *testing.T) {
	b, p := guardedFake(t)
	b.RequestInFrame("T0", "THEIRS", "http://rebind.test:1/x")
	b.RequestInFrame("T0", "NEVER", "http://rebind.test:1/y")
	waitFailed(t, b, 2)
	b.FrameAttached("T0", "THEIRS", "THEIR-MAIN") // a frame of a tab that is not this one
	// A later frame of the tab itself, to know the events were handled.
	b.FrameAttached("T0", "MINE", p.frame)
	deadline := time.Now().Add(5 * time.Second)
	for !p.Holds("MINE") && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if !p.Holds("MINE") {
		t.Fatal("the tab's own frame was not taken")
	}
	if got := p.TakeStops(); got != "" {
		t.Errorf("told of another tab's frame: %q", got)
	}
}
