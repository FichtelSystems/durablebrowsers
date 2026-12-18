package page

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/fixture"
)

// at opens a page of the fixture site on a real browser and reads it.
func at(t *testing.T, path string) (context.Context, *Page, *fixture.Site, Snapshot) {
	t.Helper()
	site := fixture.Start(t)
	ctx, p := realPage(t)
	if _, err := p.Navigate(ctx, site.URL+path); err != nil {
		t.Fatal(err)
	}
	snap, err := p.Snapshot(ctx, SnapshotOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return ctx, p, site, snap
}

// js evaluates an expression in the page and answers with its value as text.
func js(t *testing.T, ctx context.Context, p *Page, expr string) string {
	t.Helper()
	var v any
	if err := p.evaluate(ctx, expr, &v); err != nil {
		t.Fatalf("%s: %v", expr, err)
	}
	s, ok := v.(string)
	if !ok {
		t.Fatalf("%s is %#v, not text", expr, v)
	}
	return s
}

func status(t *testing.T, ctx context.Context, p *Page, id string) string {
	t.Helper()
	return js(t, ctx, p, `document.getElementById("`+id+`").textContent`)
}

// A button under a cookie banner is not clicked: the error names the banner with a ref, which the next snapshot shows, and once it is closed the button is clicked.
func TestRealCookieBanner(t *testing.T) {
	was := actWait
	actWait = time.Second
	t.Cleanup(func() { actWait = was })
	ctx, p, _, snap := at(t, "/cookies")
	buy := refOf(t, snap, `button "Buy"`)
	_, _, err := p.Click(ctx, buy)
	if err == nil || !strings.Contains(err.Error(), `is covered by dialog "Cookies" [ref=`) || !strings.HasSuffix(err.Error(), ": close it first") {
		t.Fatalf("a covered button: %v", err)
	}
	banner := err.Error()[strings.Index(err.Error(), "[ref=")+5:]
	banner = banner[:strings.Index(banner, "]")]
	again, err := p.Snapshot(ctx, SnapshotOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(again.Text, `dialog "Cookies" [ref=`+banner+`]`) {
		t.Errorf("the snapshot does not show the banner's ref %s:\n%s", banner, again.Text)
	}
	if got := status(t, ctx, p, "status"); got != "Nothing bought." {
		t.Errorf("the covered button was clicked: %q", got)
	}
	if _, _, err := p.Click(ctx, refOf(t, again, `button "Accept"`)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := p.Click(ctx, buy); err != nil {
		t.Fatal(err)
	}
	if got := status(t, ctx, p, "status"); got != "Bought." {
		t.Errorf("after the banner: %q", got)
	}
}

// A button that slides in is clicked where it ends up, once it is at rest.
func TestRealSlidingButton(t *testing.T) {
	ctx, p, _, snap := at(t, "/slide")
	if _, _, err := p.Click(ctx, refOf(t, snap, `button "Catch me"`)); err != nil {
		t.Fatal(err)
	}
	if got := status(t, ctx, p, "status"); got != "Caught at rest." {
		t.Errorf("the sliding button: %q", got)
	}
}

// With motion off the menu is open when the click returns; with the page's own motion it is still on its way.
func TestRealMotionOff(t *testing.T) {
	site := fixture.Start(t)
	ctx, p := realPage(t)
	open := func() (opacity, running string) {
		t.Helper()
		if _, err := p.Navigate(ctx, site.URL+"/motion"); err != nil {
			t.Fatal(err)
		}
		snap, err := p.Snapshot(ctx, SnapshotOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := p.Click(ctx, refOf(t, snap, `button "Open menu"`)); err != nil {
			t.Fatal(err)
		}
		items := `document.getElementById("items")`
		return js(t, ctx, p, `getComputedStyle(`+items+`).opacity`), js(t, ctx, p, `String(`+items+`.getAnimations().length)`)
	}
	if opacity, running := open(); opacity == "1" || running == "0" {
		t.Errorf("with the page's motion the menu is open at once (opacity %s, %s animations): the test proves nothing", opacity, running)
	}
	if err := p.SetMotion(ctx, MotionOff); err != nil {
		t.Fatal(err)
	}
	if opacity, running := open(); opacity != "1" || running != "0" {
		t.Errorf("with motion off: opacity %s, %s animations running", opacity, running)
	}
	if got := js(t, ctx, p, `String(matchMedia("(prefers-reduced-motion: reduce)").matches)`); got != "true" {
		t.Errorf("motion off does not prefer reduced motion: %s", got)
	}
	// The setting goes away again, from the document that is shown too.
	if err := p.SetMotion(ctx, MotionPage); err != nil {
		t.Fatal(err)
	}
	if got := js(t, ctx, p, `String(document.adoptedStyleSheets.length)`); got != "0" {
		t.Errorf("the stylesheet stayed: %s", got)
	}
	if opacity, _ := open(); opacity == "1" {
		t.Errorf("motion page after off: the menu is open at once")
	}
}

func TestRealClickOptions(t *testing.T) {
	ctx, p, _, snap := at(t, "/keys")
	ref := refOf(t, snap, `button "Click me"`)
	for _, tc := range []struct {
		o    ClickOptions
		want string
	}{
		{ClickOptions{}, "Clicked click left"},
		{ClickOptions{Double: true, Modifiers: []string{"Control"}}, "Clicked dblclick left Control"},
		{ClickOptions{Button: "right"}, " right"},
		{ClickOptions{Button: "middle", Modifiers: []string{"Shift"}}, "Clicked auxclick middle Shift"},
	} {
		if _, _, err := p.ClickWith(ctx, ref, tc.o); err != nil {
			t.Fatal(err)
		}
		if got := status(t, ctx, p, "out"); !strings.Contains(got, tc.want) {
			t.Errorf("%+v: %q, want %q", tc.o, got, tc.want)
		}
	}
}

func TestRealPress(t *testing.T) {
	ctx, p, _, snap := at(t, "/keys")
	field := refOf(t, snap, `textbox "Type here"`)
	if _, desc, _, err := p.Press(ctx, field, "a"); err != nil || desc != `textbox "Type here"` {
		t.Fatalf("a: %q %v", desc, err)
	}
	// In this order: ArrowLeft moves the caret, so it comes last.
	for _, tc := range []struct{ key, want string }{
		{"Shift+b", "Pressed Shift+B"},
		{"Control+Shift+K", "Pressed Control+Shift+K"},
		{"Enter", "Pressed Enter"},
		{"ArrowLeft", "Pressed ArrowLeft"},
	} {
		if _, _, _, err := p.Press(ctx, "", tc.key); err != nil {
			t.Fatal(err)
		}
		if got := status(t, ctx, p, "out"); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.key, got, tc.want)
		}
	}
	if got := js(t, ctx, p, `document.getElementById("field").value`); got != "aB" {
		t.Errorf("the field holds %q, want what a and Shift+b type", got)
	}
	// Control+a selects all of the field, as the keyboard does.
	if _, _, _, err := p.Press(ctx, field, "Control+a"); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := p.Press(ctx, "", "Backspace"); err != nil {
		t.Fatal(err)
	}
	if got := js(t, ctx, p, `document.getElementById("field").value`); got != "" {
		t.Errorf("after Control+a and Backspace the field holds %q", got)
	}
}

func TestRealSelect(t *testing.T) {
	ctx, p, _, snap := at(t, "/form")
	desc, chosen, err := p.Select(ctx, refOf(t, snap, `combobox "Country"`), []string{"France"})
	if err != nil || desc != `combobox "Country"` || len(chosen) != 1 || chosen[0] != "France" {
		t.Fatalf("by label: %q %v %v", desc, chosen, err)
	}
	colours := refOf(t, snap, `listbox "Colours"`)
	if _, chosen, err = p.Select(ctx, colours, []string{"red", "Blue"}); err != nil || len(chosen) != 2 {
		t.Fatalf("several: %v %v", chosen, err)
	}
	got := js(t, ctx, p, `document.querySelector("[name=country]").value + " " + [...document.querySelector("[name=colours]").selectedOptions].map(o => o.value).join(",")`)
	if got != "fr red,blue" {
		t.Errorf("the page has %q", got)
	}
	if _, _, err := p.Select(ctx, colours, []string{"purple"}); err == nil || !strings.Contains(err.Error(), `"Red", "Green", "Blue"`) {
		t.Errorf("an option that is not there: %v", err)
	}
	if _, _, err := p.Select(ctx, refOf(t, snap, `combobox "Country"`), []string{"de", "fr"}); err == nil || !strings.Contains(err.Error(), "one option") {
		t.Errorf("two options of a single select: %v", err)
	}
}

func TestRealFill(t *testing.T) {
	ctx, p, _, snap := at(t, "/form")
	ref := func(s string) string { return refOf(t, snap, s) }
	filled, err := p.Fill(ctx, []Field{
		{ref(`textbox "Name"`), "Dana"},
		{ref(`textbox "Email"`), "dana@example.test"},
		{ref(`textbox "Message"`), "Two, please."},
		{ref(`checkbox "Subscribe"`), "true"},
		{ref(`combobox "Country"`), "Italy"},
		{ref(`textbox "Arrival"`), "2026-12-24"},
	})
	if err != nil || len(filled) != 6 {
		t.Fatalf("fill: %v %v", filled, err)
	}
	// A field filled again holds the new value only.
	if _, err := p.Fill(ctx, []Field{{ref(`textbox "Name"`), "Dana B."}}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := p.Click(ctx, ref(`button "Send"`)); err != nil {
		t.Fatal(err)
	}
	want := "Sent: name=Dana B.; email=dana@example.test; message=Two, please.; subscribe=on; country=it; colours=; arrival=2026-12-24"
	if got := status(t, ctx, p, "out"); got != want {
		t.Errorf("sent:\n%s\nwant\n%s", got, want)
	}
	if _, err := p.Fill(ctx, []Field{{ref(`textbox "Coupon"`), "FREE"}}); err == nil || !strings.Contains(err.Error(), "is disabled") {
		t.Errorf("a disabled field: %v", err)
	}
}

func TestRealHover(t *testing.T) {
	ctx, p, _, snap := at(t, "/drag")
	if strings.Contains(snap.Text, "Opens the manual") {
		t.Fatalf("the tooltip shows before the hover:\n%s", snap.Text)
	}
	if _, err := p.Hover(ctx, refOf(t, snap, `button "Help"`)); err != nil {
		t.Fatal(err)
	}
	changes, err := p.Changes(ctx)
	if err != nil || !strings.Contains(changes.Text, "Opens the manual") {
		t.Errorf("after the hover: %v\n%s", err, changes.Text)
	}
}

func TestRealScroll(t *testing.T) {
	ctx, p, site, snap := at(t, "/drag")
	desc, where, err := p.Scroll(ctx, refOf(t, snap, `region "Log"`), "down", 200)
	if err != nil || desc != `region "Log"` || !strings.HasPrefix(where, "a scrolling box is at 200 of ") {
		t.Fatalf("the log: %q %q %v", desc, where, err)
	}
	if _, err := p.Navigate(ctx, site.URL+"/list"); err != nil {
		t.Fatal(err)
	}
	if _, where, err = p.Scroll(ctx, "", "down", 0); err != nil || !strings.HasPrefix(where, "the page is at 720 of ") {
		t.Errorf("the page: %q %v", where, err)
	}
	if _, where, err = p.Scroll(ctx, "", "up", 5000); err != nil || !strings.HasSuffix(where, "(the start)") {
		t.Errorf("back up: %q %v", where, err)
	}
	list, err := p.Snapshot(ctx, SnapshotOptions{Offset: 1000, MaxChars: 200})
	if err != nil {
		t.Fatal(err)
	}
	item := refOf(t, list, "link")
	if _, _, err := p.Scroll(ctx, item, "", 0); err != nil {
		t.Fatal(err)
	}
	if got := js(t, ctx, p, `String(scrollY > 1000)`); got != "true" {
		t.Errorf("an item far down was not scrolled into view: scrollY %s", js(t, ctx, p, `String(scrollY)`))
	}
}

// The card is dragged by HTML drag and drop, which Chrome hands to the daemon.
func TestRealDrag(t *testing.T) {
	ctx, p, _, snap := at(t, "/drag")
	d, err := p.Drag(ctx, DragOptions{From: refOf(t, snap, `button "Card"`), To: refOf(t, snap, `button "Done"`)})
	if err != nil || d.From != `button "Card"` || d.To != `button "Done"` || d.Took != "the page took the drop" {
		t.Fatalf("drag: %+v %v", d, err)
	}
	if got := status(t, ctx, p, "out"); got != "Card dropped on Done." {
		t.Errorf("after the drag: %q", got)
	}
}

// A click at a point of a canvas hits what is drawn there, which no element of its own stands for.
func TestRealClickAtAPointOfACanvas(t *testing.T) {
	ctx, p, _, snap := at(t, "/pointer")
	board := refOf(t, snap, `canvas "Board"`)
	if _, _, err := p.ClickWith(ctx, board, ClickOptions{At: &Point{X: 230, Y: 150}}); err != nil {
		t.Fatal(err)
	}
	if got := status(t, ctx, p, "hit"); got != "Hit red at 230,150. Zoom 1.00" {
		t.Errorf("inside the square: %q", got)
	}
	if _, _, err := p.Click(ctx, board); err != nil {
		t.Fatal(err)
	}
	if got := status(t, ctx, p, "hit"); got != "Missed. Zoom 1.00" {
		t.Errorf("the middle: %q", got)
	}
	if _, _, err := p.ClickWith(ctx, board, ClickOptions{At: &Point{X: 400, Y: 10}}); err == nil || !strings.Contains(err.Error(), "is outside") {
		t.Errorf("a point outside the canvas: %v", err)
	}
}

// A list that sorts on pointer moves follows a drag in steps, and the answer says the page changed.
func TestRealSteppedDragSortsAList(t *testing.T) {
	ctx, p, _, snap := at(t, "/pointer")
	alpha := refOf(t, snap, "Alpha")
	gamma := refOf(t, snap, "Gamma")
	d, err := p.Drag(ctx, DragOptions{From: alpha, To: gamma, At: &Point{X: 10, Y: 30}, Pause: 100 * time.Millisecond})
	if err != nil || d.Took != "the page's elements changed" {
		t.Fatalf("drag: %+v %v", d, err)
	}
	if got := status(t, ctx, p, "sorted"); got != "Sorted: Beta, Gamma, Alpha." {
		t.Errorf("after the drag: %q", got)
	}
	// Moved back by an offset.
	snap, err = p.Snapshot(ctx, SnapshotOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Drag(ctx, DragOptions{From: refOf(t, snap, "Alpha"), By: &Point{Y: -90}}); err != nil {
		t.Fatal(err)
	}
	if got := status(t, ctx, p, "sorted"); got != "Sorted: Alpha, Beta, Gamma." {
		t.Errorf("after the drag by an offset: %q", got)
	}
}

// Control and the wheel over a canvas zoom it, and the answer says the page took the wheel.
func TestRealControlWheelZooms(t *testing.T) {
	ctx, p, _, snap := at(t, "/pointer")
	board := refOf(t, snap, `canvas "Board"`)
	_, took, err := p.Wheel(ctx, WheelOptions{Ref: board, At: &Point{X: 50, Y: 50}, DeltaY: -120, Modifiers: []string{"Control"}})
	if err != nil || took != "the page took it" {
		t.Fatalf("%q %v", took, err)
	}
	if got := status(t, ctx, p, "hit"); got != "Zoomed. Zoom 1.25" {
		t.Errorf("after the wheel: %q", got)
	}
	if _, took, err = p.Wheel(ctx, WheelOptions{Ref: board, DeltaY: 120}); err != nil || took != "the page let the browser scroll or zoom" {
		t.Errorf("without Control: %q %v", took, err)
	}
}

// A checkbox hidden under its own switch is clicked through the switch, and the answer says so.
func TestRealHiddenInputSwitch(t *testing.T) {
	ctx, p, _, snap := at(t, "/pointer")
	desc, _, err := p.Click(ctx, refOf(t, snap, `checkbox "Dark mode"`))
	if err != nil || !strings.HasPrefix(desc, `checkbox "Dark mode" through switch "Dark mode switch" [ref=`) {
		t.Fatalf("%q %v", desc, err)
	}
	if got := status(t, ctx, p, "mode"); got != "Dark." {
		t.Errorf("after the click: %q", got)
	}
}

func TestRealUpload(t *testing.T) {
	ctx, p, site, snap := at(t, "/upload")
	t.Logf("snapshot:\n%s", snap.Text)
	input := refOf(t, snap, `"File"`)
	p.SetUploads(t.TempDir())
	_, names, err := p.Upload(ctx, input, []File{{Name: "notes.txt", Data: []byte("hello from the daemon")}})
	if err != nil || len(names) != 1 || names[0] != "notes.txt" {
		t.Fatalf("upload: %v %v", names, err)
	}
	if _, navigated, err := p.Click(ctx, refOf(t, snap, `button "Upload"`)); err != nil || !navigated {
		t.Fatalf("send: %v %v", navigated, err)
	}
	ups := site.Uploads()
	if len(ups) != 1 || ups[0].Name != "notes.txt" || ups[0].Data != "hello from the daemon" {
		t.Errorf("the site received %+v", ups)
	}
}

// A page that stops its clocks and lies about what is where neither hangs an action nor fools it: the covered button is not clicked, within the bound, and the free one is.
func TestRealHostilePage(t *testing.T) {
	was := actWait
	actWait = 2 * time.Second
	t.Cleanup(func() { actWait = was })
	ctx, p, _, snap := at(t, "/hostile")
	start := time.Now()
	_, _, err := p.Click(ctx, refOf(t, snap, `button "Pay"`))
	if err == nil || !strings.Contains(err.Error(), `covered by dialog "Overlay"`) {
		t.Errorf("the covered button: %v", err)
	}
	if d := time.Since(start); d > actWait+3*time.Second {
		t.Errorf("the click took %v, over its bound of %v", d, actWait)
	}
	if _, _, err := p.Click(ctx, refOf(t, snap, `button "Free"`)); err != nil {
		t.Fatal(err)
	}
	if got := status(t, ctx, p, "out"); got != "Free clicked." {
		t.Errorf("after the clicks: %q", got)
	}
}

// An element in a frame of another process is covered when its parent covers the frame: the parent is asked about the iframe at that point.
func TestRealCoveredFrame(t *testing.T) {
	was := actWait
	actWait = time.Second
	t.Cleanup(func() { actWait = was })
	ctx, p, _, snap := at(t, "/frame/covered")
	send := refOf(t, snap, `button "Send"`)
	if _, _, err := p.Click(ctx, send); err == nil || !strings.Contains(err.Error(), `covered by dialog "Notice"`) {
		t.Fatalf("a button of a frame under its parent's notice: %v", err)
	}
	if _, _, err := p.Click(ctx, refOf(t, snap, `button "Hide notice"`)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := p.Click(ctx, send); err != nil {
		t.Errorf("once the notice is gone: %v", err)
	}
}

// A button in a closed shadow root is hit where it is.
func TestRealClosedShadow(t *testing.T) {
	ctx, p, _, snap := at(t, "/shadow")
	if _, _, err := p.Click(ctx, refOf(t, snap, `button "Inside"`)); err != nil {
		t.Fatal(err)
	}
	if got := status(t, ctx, p, "out"); got != "Clicked inside." {
		t.Errorf("after the click: %q", got)
	}
}

// Motion off reaches a frame of another process that was attached before it was set, in its document that is shown.
func TestRealMotionInFrames(t *testing.T) {
	ctx, p, _, snap := at(t, "/frame/cross")
	if !strings.Contains(snap.Text, `button "Send"`) {
		t.Fatalf("the frame was not read:\n%s", snap.Text)
	}
	if err := p.SetMotion(ctx, MotionOff); err != nil {
		t.Fatal(err)
	}
	p.mu.Lock()
	var frames []*target
	for _, tg := range p.targets {
		frames = append(frames, tg)
	}
	p.mu.Unlock()
	if len(frames) != 1 {
		t.Fatalf("%d frames of other processes", len(frames))
	}
	var got struct {
		Result struct {
			Value string `json:"value"`
		} `json:"result"`
	}
	expr := `matchMedia("(prefers-reduced-motion: reduce)").matches + " " + getComputedStyle(document.body).transitionDuration + " " + typeof window.__still`
	if err := frames[0].s.Call(ctx, "Runtime.evaluate", map[string]any{"expression": expr, "returnByValue": true}, &got); err != nil {
		t.Fatal(err)
	}
	if got.Result.Value == "" || !strings.HasPrefix(got.Result.Value, "true ") || strings.Contains(got.Result.Value, " 0s ") || !strings.HasSuffix(got.Result.Value, " undefined") {
		t.Errorf("the frame: %q, want reduced motion, a transition that ends at once, and no mark the page sees", got.Result.Value)
	}
}
