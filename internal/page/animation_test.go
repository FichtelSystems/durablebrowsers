package page

import (
	"bytes"
	"image/jpeg"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
)

// Two animations an action starts: a transition of the banner and an animation with keyframes that has no element.
var fakeAnimations = []cdptest.Animation{
	{ID: "a1", Name: "opacity", Type: "CSSTransition", Duration: 300, Easing: "ease-out", Node: cdptest.NodeBanner},
	{ID: "a2", Name: "grow", Type: "CSSAnimation", Duration: 200, Delay: 100, Easing: "linear", Props: []string{"opacity", "backgroundColor", "bad prop;"}},
}

func animated(t *testing.T) (*cdptest.Browser, *Page, func(o AnimateOptions) Animated) {
	t.Helper()
	ctx, b, p := fakePage(t, cdptest.NoFrame)
	b.Edit("T0", func(tb *cdptest.Tab) { tb.Animations = fakeAnimations })
	snap(t, ctx, p, SnapshotOptions{})
	return b, p, func(o AnimateOptions) Animated {
		t.Helper()
		res, err := p.Animate(ctx, o)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
}

// Every animation is sought to every position, in its own time, with a picture at each; the answer lists them with their element; the timeline and the domain are put back.
func TestAnimateSeeksEachPosition(t *testing.T) {
	b, _, animate := animated(t)
	res := animate(AnimateOptions{Ref: "e2"})
	want := []string{
		`transition opacity 300 ms ease-out on dialog "Cookies" [ref=e4]`,
		`animation grow (opacity, background-color) 200 ms after 100 ms linear`,
	}
	var got []string
	for _, a := range res.Animations {
		got = append(got, a.String())
	}
	if !slices.Equal(got, want) {
		t.Errorf("animations:\n%q\nwant\n%q", got, want)
	}
	if res.Acted != `button "Go"` {
		t.Errorf("acted on %q", res.Acted)
	}
	wantLabels := []string{"0% 0 ms", "25% 75 ms", "50% 150 ms", "75% 225 ms", "100% 300 ms"}
	if !slices.Equal(res.Labels, wantLabels) {
		t.Errorf("labels %q", res.Labels)
	}
	// a1 spans 300 ms, a2 100+200; both are read at their end first.
	wantSeeks := []string{"a1@300", "a2@300", "a1@0", "a2@0", "a1@75", "a2@75", "a1@150", "a2@150", "a1@225", "a2@225", "a1@300", "a2@300"}
	tb := tab(t, b)
	if !slices.Equal(tb.Sought, wantSeeks) {
		t.Errorf("seeks %v\nwant %v", tb.Sought, wantSeeks)
	}
	if tb.AnimRate != 1 || tb.AnimOn {
		t.Errorf("the timeline is at rate %g, domain on %v: both must be put back", tb.AnimRate, tb.AnimOn)
	}
	if len(tb.Clock) != 0 {
		t.Errorf("exact motion touched the clock: %v", tb.Clock)
	}
	pic, err := jpeg.Decode(bytes.NewReader(res.Strip))
	if err != nil || len(res.Frames) != 0 {
		t.Fatalf("one strip: %v, %d frames", err, len(res.Frames))
	}
	if pic.Bounds().Dx() > sheetMaxWidth || pic.Bounds().Dy() > sheetMaxHeight {
		t.Errorf("the strip is %v", pic.Bounds())
	}
}

// Positions are the caller's; a hover acts with the pointer only; the frames come one by one when asked.
func TestAnimateOptions(t *testing.T) {
	b, _, animate := animated(t)
	res := animate(AnimateOptions{Ref: "e2", Do: "hover", Positions: []float64{0.5, 1}, Separate: true})
	if !slices.Equal(res.Labels, []string{"50% 150 ms", "100% 300 ms"}) || len(res.Frames) != 2 || res.Strip != nil {
		t.Errorf("labels %q, %d frames, strip %d bytes", res.Labels, len(res.Frames), len(res.Strip))
	}
	if got := tab(t, b).Clicks; len(got) != 0 {
		t.Errorf("a hover clicked: %v", got)
	}
	for _, f := range res.Frames {
		if _, err := jpeg.Decode(bytes.NewReader(f)); err != nil {
			t.Error(err)
		}
	}
}

func TestAnimateRefusesWhatItCannotDo(t *testing.T) {
	_, p, _ := animated(t)
	ctx := t.Context()
	for name, o := range map[string]AnimateOptions{
		"do without ref":     {Do: "click"},
		"unknown do":         {Ref: "e2", Do: "poke"},
		"too many positions": {Ref: "e2", Positions: make([]float64, MaxAnimFrames+1)},
		"position past one":  {Ref: "e2", Positions: []float64{1.5}},
		"both ways":          {Ref: "e2", Positions: []float64{0}, Every: 50 * time.Millisecond},
		"too many frames":    {Ref: "e2", Frames: MaxAnimFrames + 1},
		"an hour a step":     {Ref: "e2", Every: time.Hour, Frames: 2},
	} {
		if _, err := p.Animate(ctx, o); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

// Nothing started: no pictures, and the page is as it was.
func TestAnimateWithoutAnimations(t *testing.T) {
	ctx, b, p := fakePage(t, cdptest.NoFrame)
	snap(t, ctx, p, SnapshotOptions{})
	res, err := p.Animate(ctx, AnimateOptions{Ref: "e2"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Animations) != 0 || res.Strip != nil || res.Acted != `button "Go"` {
		t.Errorf("%+v", res)
	}
	if tb := tab(t, b); tb.AnimRate != 1 || tb.AnimOn || !slices.Equal(tb.Clicks, []int{cdptest.NodeButton}) {
		t.Errorf("rate %g, on %v, clicks %v", tb.AnimRate, tb.AnimOn, tb.Clicks)
	}
}

// Stepped motion lets exactly `every` of the page's clock pass between two pictures, and the clock is given back; the timeline's animations are sought to the same time, kept to their own end.
func TestAnimateSteppedHoldsTheClock(t *testing.T) {
	b, _, animate := animated(t)
	res := animate(AnimateOptions{Ref: "e2", Every: 150 * time.Millisecond, Frames: 3})
	if !slices.Equal(res.Labels, []string{"0 ms", "150 ms", "300 ms"}) || !res.Stepped {
		t.Errorf("labels %q", res.Labels)
	}
	tb := tab(t, b)
	if want := []string{"install", "advance 150", "advance 150", "stop"}; !slices.Equal(tb.Clock, want) {
		t.Errorf("clock %v, want %v", tb.Clock, want)
	}
	if want := []string{"a1@300", "a2@300", "a1@0", "a2@0", "a1@150", "a2@150", "a1@300", "a2@300"}; !slices.Equal(tb.Sought, want) {
		t.Errorf("seeks %v want %v", tb.Sought, want)
	}
	if res.Strip == nil {
		t.Error("no strip")
	}
}

// Stepped motion looks at a page whose animations the timeline does not know.
func TestAnimateSteppedWithoutAnimations(t *testing.T) {
	ctx, b, p := fakePage(t, cdptest.NoFrame)
	snap(t, ctx, p, SnapshotOptions{})
	res, err := p.Animate(ctx, AnimateOptions{Ref: "e2", Frames: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Labels) != 2 || res.Strip == nil {
		t.Errorf("%+v", res.Labels)
	}
	if want := []string{"install", "advance 50", "stop"}; !slices.Equal(tab(t, b).Clock, want) {
		t.Errorf("clock %v", tab(t, b).Clock)
	}
}

// A call that fails half way still gives the page its clock and its timeline back.
func TestAnimateSteppedFailureGivesBackTheClock(t *testing.T) {
	ctx, b, p := fakePage(t, cdptest.NoFrame)
	b.Edit("T0", func(tb *cdptest.Tab) { tb.Animations = fakeAnimations })
	snap(t, ctx, p, SnapshotOptions{})
	b.Fail["Animation.seekAnimations"] = "no"
	if _, err := p.Animate(ctx, AnimateOptions{Ref: "e2", Frames: 2}); err == nil || !strings.Contains(err.Error(), "seek") {
		t.Fatalf("got %v", err)
	}
	tb := tab(t, b)
	if tb.AnimRate != 1 || tb.AnimOn {
		t.Errorf("the timeline was left at rate %g, on %v", tb.AnimRate, tb.AnimOn)
	}
	if want := []string{"install", "stop"}; !slices.Equal(tb.Clock, want) {
		t.Errorf("clock %v, want %v", tb.Clock, want)
	}
}

// Motion "off" ends animations at once, so the call runs with it lifted (the page keeps being told that reduced motion is preferred) and puts it back.
func TestAnimateLiftsMotionOff(t *testing.T) {
	ctx, b, p := fakePage(t, cdptest.NoFrame)
	b.Edit("T0", func(tb *cdptest.Tab) { tb.Animations = fakeAnimations })
	snap(t, ctx, p, SnapshotOptions{})
	if err := p.SetMotion(ctx, MotionOff); err != nil {
		t.Fatal(err)
	}
	res, err := p.Animate(ctx, AnimateOptions{Ref: "e2"})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Lifted || len(res.Animations) != 2 {
		t.Errorf("lifted %v, %d animations", res.Lifted, len(res.Animations))
	}
	if p.Motion() != MotionOff {
		t.Errorf("motion is %q afterwards", p.Motion())
	}
	tb := tab(t, b)
	if !tb.ReducedMotion || len(tb.Scripts) != 1 {
		t.Errorf("reduced %v, %d scripts: off is not back", tb.ReducedMotion, len(tb.Scripts))
	}
	removed := false
	for _, c := range b.Calls() {
		removed = removed || c == "Page.removeScriptToEvaluateOnNewDocument"
	}
	if !removed {
		t.Error("the stylesheet of off was not taken away for the call")
	}
	// Not off: nothing is lifted.
	if err := p.SetMotion(ctx, MotionPage); err != nil {
		t.Fatal(err)
	}
	if res, err = p.Animate(ctx, AnimateOptions{Ref: "e2"}); err != nil || res.Lifted {
		t.Errorf("lifted %v, %v", res.Lifted, err)
	}
}
