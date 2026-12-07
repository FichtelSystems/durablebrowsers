package page

import (
	"bytes"
	"context"
	"image/jpeg"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/fixture"
)

// animateFresh loads a page again (a new document, new refs), clicks the button of that name and looks at what it starts.
func animateFresh(t *testing.T, ctx context.Context, p *Page, site *fixture.Site, path, button string, o AnimateOptions) Animated {
	t.Helper()
	if _, err := p.Navigate(ctx, site.URL+path); err != nil {
		t.Fatal(err)
	}
	snap, err := p.Snapshot(ctx, SnapshotOptions{})
	if err != nil {
		t.Fatal(err)
	}
	o.Ref = refOf(t, snap, button)
	res, err := p.Animate(ctx, o)
	if err != nil {
		t.Fatalf("animate: %v", err)
	}
	return res
}

// distinct fails unless every picture differs from every other.
func distinct(t *testing.T, pics [][]byte) {
	t.Helper()
	for i := range pics {
		for j := i + 1; j < len(pics); j++ {
			if bytes.Equal(pics[i], pics[j]) {
				t.Errorf("pictures %d and %d are the same", i, j)
			}
		}
	}
}

// The menu of /menu fades in over 300 ms.
func TestRealAnimationMenu(t *testing.T) {
	site := fixture.Start(t)
	ctx, p := realPage(t)
	one := AnimateOptions{Separate: true}
	first := animateFresh(t, ctx, p, site, "/menu", `button "Options"`, one)
	if len(first.Frames) != 5 || len(first.Animations) == 0 {
		t.Fatalf("%d frames, animations %v", len(first.Frames), first.Animations)
	}
	for _, a := range first.Animations {
		t.Log(a)
	}
	distinct(t, first.Frames)
	if first.Lifted {
		t.Error("motion was not off")
	}
	second := animateFresh(t, ctx, p, site, "/menu", `button "Options"`, one)
	for i := range first.Frames {
		if !bytes.Equal(first.Frames[i], second.Frames[i]) {
			t.Errorf("frame %d differs between two runs", i)
		}
	}
	strip := animateFresh(t, ctx, p, site, "/menu", `button "Options"`, AnimateOptions{})
	again := animateFresh(t, ctx, p, site, "/menu", `button "Options"`, AnimateOptions{})
	if _, err := jpeg.Decode(bytes.NewReader(strip.Strip)); err != nil || !bytes.Equal(strip.Strip, again.Strip) {
		t.Errorf("the strip: %v, same bytes %v", err, bytes.Equal(strip.Strip, again.Strip))
	}

	// The first picture is the closed menu and the last the open one: what a plain picture of each, labelled and sized the same way, looks like.
	if _, err := p.Navigate(ctx, site.URL+"/menu"); err != nil {
		t.Fatal(err)
	}
	view := p.Viewport()
	snap, err := p.Snapshot(ctx, SnapshotOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// With the pointer on the button, as it is in every picture of the call.
	if _, err := p.Hover(ctx, refOf(t, snap, `button "Options"`)); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	closed, err := p.Screenshot(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := p.Click(ctx, refOf(t, snap, `button "Options"`)); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Second) // the transition is over
	open, err := p.Screenshot(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	labelled := func(label string, jpeg []byte) []byte {
		b, err := Sheet([]Frame{{Label: label, Width: view.Width, JPEG: jpeg}})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	if !bytes.Equal(first.Frames[0], labelled(first.Labels[0], closed)) {
		t.Error("the first picture is not the closed menu")
	}
	if !bytes.Equal(first.Frames[4], labelled(first.Labels[4], open)) {
		t.Error("the last picture is not the open menu")
	}
}

// Motion "off" ends animations at once; the call runs with it lifted, and it is off again afterwards.
func TestRealAnimationLiftsMotionOff(t *testing.T) {
	site := fixture.Start(t)
	ctx, p := realPage(t)
	if err := p.SetMotion(ctx, MotionOff); err != nil {
		t.Fatal(err)
	}
	res := animateFresh(t, ctx, p, site, "/menu", `button "Options"`, AnimateOptions{Separate: true})
	if !res.Lifted || len(res.Frames) != 5 {
		t.Fatalf("lifted %v, %d frames", res.Lifted, len(res.Frames))
	}
	distinct(t, res.Frames)
	if p.Motion() != MotionOff {
		t.Errorf("motion is %q afterwards", p.Motion())
	}
	if got := js(t, ctx, p, `String(document.adoptedStyleSheets.length)`); got != "1" {
		t.Errorf("the stylesheet of off is not back: %s", got)
	}
}

// A script that moves a box by the page's clock is stepped by the daemon: each picture is 100 ms later, and two runs give the same bytes.
func TestRealAnimationStepped(t *testing.T) {
	site := fixture.Start(t)
	ctx, p := realPage(t)
	o := AnimateOptions{Every: 100 * time.Millisecond, Frames: 6, Separate: true}
	first := animateFresh(t, ctx, p, site, "/raf", `button "Start"`, o)
	if len(first.Frames) != 6 || len(first.Animations) != 0 {
		t.Fatalf("%d frames, animations %v", len(first.Frames), first.Animations)
	}
	distinct(t, first.Frames)
	second := animateFresh(t, ctx, p, site, "/raf", `button "Start"`, o)
	for i := range first.Frames {
		if !bytes.Equal(first.Frames[i], second.Frames[i]) {
			t.Errorf("frame %d differs between two runs", i)
		}
	}
	// The page's clock runs on its own again.
	before := js(t, ctx, p, `String(Math.round(performance.now()))`)
	time.Sleep(300 * time.Millisecond)
	after := js(t, ctx, p, `String(Math.round(performance.now()))`)
	if before == after {
		t.Errorf("the page's clock stands still at %s", before)
	}
}
