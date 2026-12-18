package page

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp"
)

// scrollPos runs in the daemon's isolated world on an element (or the document's root) and says where the box that scrolls it in a direction is: the element's nearest ancestor that scrolls that way, else the page.
const scrollPos = `function(dir) {
	const doc = this.ownerDocument || document, root = doc.scrollingElement || doc.documentElement
	const v = dir === 'up' || dir === 'down'
	let n = this.nodeType === 1 ? this : root
	for (; n && n !== root; n = n.parentElement) {
		const s = getComputedStyle(n), o = v ? s.overflowY : s.overflowX
		if (/(auto|scroll|overlay)/.test(o) && (v ? n.scrollHeight > n.clientHeight : n.scrollWidth > n.clientWidth)) break
	}
	if (!n) n = root
	return v ? {at: Math.round(n.scrollTop), max: Math.round(n.scrollHeight - n.clientHeight), page: n === root}
		: {at: Math.round(n.scrollLeft), max: Math.round(n.scrollWidth - n.clientWidth), page: n === root}
}`

// scrolled is where a scrolling box is, in CSS pixels.
type scrolled struct {
	At   int  `json:"at"`
	Max  int  `json:"max"`
	Page bool `json:"page"`
}

func (s scrolled) String() string {
	what := "a scrolling box"
	if s.Page {
		what = "the page"
	}
	end := ""
	switch {
	case s.Max <= 0:
		end = " (it does not scroll this way)"
	case s.At <= 0:
		end = " (the start)"
	case s.At >= s.Max:
		end = " (the end)"
	}
	return fmt.Sprintf("%s is at %d of %d px%s", what, s.At, max(s.Max, 0), end)
}

// How long a scroll by the wheel is given to arrive: Chrome scrolls on its own thread.
var (
	scrollWait  = time.Second
	scrollPause = 30 * time.Millisecond
)

// Scroll scrolls the page, or the box under an element.
func (p *Page) Scroll(ctx context.Context, ref, direction string, pixels int) (desc, where string, err error) {
	actx, a, done := p.begin(ctx)
	defer done()
	var n node
	if ref != "" {
		if n, err = p.node(ref); err != nil {
			return "", "", err
		}
		desc = n.desc
	}
	if direction == "" {
		if ref == "" {
			return "", "", fmt.Errorf("give a direction (up, down, left, right), a ref to scroll into view, or both")
		}
		if _, err := a.ready(actx, ref, n, need{}); err != nil {
			return "", "", err
		}
		return desc, "", nil
	}
	v := p.Viewport()
	var dx, dy float64
	switch direction {
	case "up", "down":
		dy = float64(pixels)
		if pixels <= 0 {
			dy = float64(v.Height) * 0.8
		}
		if direction == "up" {
			dy = -dy
		}
	case "left", "right":
		dx = float64(pixels)
		if pixels <= 0 {
			dx = float64(v.Width) * 0.8
		}
		if direction == "left" {
			dx = -dx
		}
	default:
		return "", "", fmt.Errorf("direction %q is not known: it is up, down, left or right", direction)
	}
	x, y := float64(v.Width)/2, float64(v.Height)/2
	var obj string
	if ref != "" {
		var r readyAt
		if n, r, err = a.at(actx, ref, need{}); err != nil {
			return "", "", err
		}
		x, y, obj = r.x, r.y, r.obj
	}
	read := func() (scrolled, error) {
		var s scrolled
		if ref == "" {
			err := a.evaluate(actx, fmt.Sprintf("(%s).call(document.elementFromPoint(%g, %g) || document.documentElement, %q)", scrollPos, x, y, direction), &s)
			return s, err
		}
		return s, callOn(actx, n.session(p), obj, scrollPos, &s, direction)
	}
	before, err := read()
	if err != nil {
		return "", "", err
	}
	wheel := map[string]any{"type": "mouseWheel", "x": x, "y": y, "deltaX": dx, "deltaY": dy}
	if err := p.s.Call(actx, "Input.dispatchMouseEvent", wheel, nil); err != nil {
		return "", "", err
	}
	// Until it moved and holds still, or the wait is over.
	now := before
	deadline := time.Now().Add(scrollWait)
	for time.Now().Before(deadline) {
		select {
		case <-time.After(scrollPause):
		case <-actx.Done():
			return desc, now.String(), nil
		}
		next, err := read()
		if err != nil {
			return "", "", err
		}
		if next == now && now != before {
			break
		}
		now = next
	}
	return desc, now.String(), nil
}

// WheelOptions is one turn of the wheel at a point.
type WheelOptions struct {
	Ref            string // the element it turns over; the middle of the view without one
	At             *Point // a point in Ref's box instead of its middle
	DeltaX, DeltaY float64
	Modifiers      []string // keys held: Control makes many maps and boards zoom
}

// wheelWatch runs in the isolated world on an element or a document and notes the next wheel event that reaches its
// window and whether the page cancelled the browser's own scroll or zoom; wheelRead reads that.
const (
	wheelWatch = `function() { // durablebrowsers wheel watch
	const win = (this.ownerDocument || this).defaultView, w = {seen: false, taken: false}
	win.__durablebrowsersWheel = w
	win.addEventListener('wheel', e => { w.seen = true; w.taken = e.defaultPrevented }, {once: true})
}`
	wheelRead = `function() { // durablebrowsers wheel read
	const w = (this.ownerDocument || this).defaultView.__durablebrowsersWheel
	return w ? {seen: w.seen, taken: w.taken} : null
}`
)

// Wheel turns the wheel once at an element (its middle or a point in it) or the middle of the view, and says whether the page took it.
func (p *Page) Wheel(ctx context.Context, o WheelOptions) (desc, took string, err error) {
	if o.DeltaX == 0 && o.DeltaY == 0 {
		return "", "", fmt.Errorf("give deltaX or deltaY")
	}
	if o.At != nil && o.Ref == "" {
		return "", "", fmt.Errorf("x and y are a point in ref's box: give ref")
	}
	mods, err := modifierBits(o.Modifiers)
	if err != nil {
		return "", "", err
	}
	actx, a, done := p.begin(ctx)
	defer done()
	v := p.Viewport()
	x, y := float64(v.Width)/2, float64(v.Height)/2
	call := func(fn string, out any) error {
		return a.evaluate(actx, "("+fn+").call(document)", out)
	}
	if o.Ref != "" {
		nd := hover
		nd.at = o.At
		n, r, err := a.at(actx, o.Ref, nd)
		if err != nil {
			return "", "", err
		}
		x, y, desc = r.x, r.y, n.desc
		call = func(fn string, out any) error { return callOn(actx, n.session(p), r.obj, fn, out) }
	}
	watched := call(wheelWatch, nil) == nil
	wheel := map[string]any{"type": "mouseWheel", "x": x, "y": y, "deltaX": o.DeltaX, "deltaY": o.DeltaY, "modifiers": mods}
	if err := p.s.Call(actx, "Input.dispatchMouseEvent", wheel, nil); err != nil {
		return "", "", err
	}
	if !watched {
		return desc, "", nil
	}
	deadline := time.Now().Add(scrollWait)
	for {
		var w *struct{ Seen, Taken bool }
		if call(wheelRead, &w) != nil || w == nil {
			return desc, "", nil
		}
		switch {
		case w.Taken:
			return desc, "the page took it", nil
		case w.Seen:
			return desc, "the page let the browser scroll or zoom", nil
		case !time.Now().Before(deadline):
			return desc, "no wheel event reached the page", nil
		}
		if sleep(actx, scrollPause) != nil {
			return desc, "", nil
		}
	}
}

// evaluate runs an expression in the tab's main frame, in the page's own world, and reads its value.
func (p *Page) evaluate(ctx context.Context, expr string, out any) error {
	var res callResult
	if err := p.s.Call(ctx, "Runtime.evaluate", map[string]any{"expression": expr, "returnByValue": true}, &res); err != nil {
		return err
	}
	return res.read(out)
}

// dragWait is how long a drag waits for Chrome to say that the page began one of its own (HTML drag and drop).
var dragWait = 300 * time.Millisecond

// dragData is what a drop carries of an intercepted drag: its items and the operations it allows, nothing else of what Chrome handed over.
type dragData struct {
	Items              json.RawMessage `json:"items"`
	DragOperationsMask int             `json:"dragOperationsMask"`
}

// onDrag keeps what Chrome hands over when a page begins a drag while drags are intercepted.
func (p *Page) onDrag(e cdp.Event) {
	var ev struct {
		Data dragData `json:"data"`
	}
	if json.Unmarshal(e.Params, &ev) != nil {
		return
	}
	if ev.Data.Items == nil {
		ev.Data.Items = json.RawMessage("[]")
	}
	data, _ := json.Marshal(ev.Data)
	select {
	case p.drags <- data:
	default:
	}
}

// DragOptions is a drag from an element: onto another, onto a point in another, or by an offset.
type DragOptions struct {
	From string
	To   string // the element it ends on
	At   *Point // a point in To's box instead of its middle
	By   *Point // instead of To: where it ends, counted from where it starts
	// Steps is how many moves the pointer makes on its way, dragSteps for 0, and Pause how long it rests at the end before it lets go.
	Steps int
	Pause time.Duration
}

// Dragged is what a drag did.
type Dragged struct {
	From, To  string // as a snapshot names them; To is "" for a drag by an offset
	Navigated bool
	// Took says in a few words whether the page took the drop, "" when that could not be read.
	Took string
}

const (
	dragSteps    = 10
	MaxDragSteps = 50
	MaxDragPause = 2 * time.Second
)

// dragStepPause is the time between two moves of a drag: about a frame, so that a page that follows the pointer on its frames sees each.
var dragStepPause = 16 * time.Millisecond

// dropWait is the most a drag waits after it let go for the page to show that it took the drop.
var dropWait = 500 * time.Millisecond

// dropWatch runs in the isolated world on the dragged element before the drag: it sums the document's elements and text
// (their order too) and notes a drop event, which a page gets for HTML drag and drop only when it accepted the drag.
const dropWatch = `function() { // durablebrowsers drop watch
	const doc = this.ownerDocument, win = doc.defaultView
	const sum = () => {
		let h = 0, n = 0
		const w = doc.createTreeWalker(doc.documentElement, NodeFilter.SHOW_ELEMENT | NodeFilter.SHOW_TEXT)
		for (let x = w.currentNode; x && n < 200000; x = w.nextNode(), n++) {
			const s = x.nodeType === 3 ? x.data : x.nodeName
			for (let i = 0; i < s.length; i++) h = (Math.imul(h, 31) + s.charCodeAt(i)) | 0
			h = (Math.imul(h, 31) + 7) | 0
		}
		return h
	}
	const d = {before: sum(), dropped: false, sum}
	win.__durablebrowsersDrop = d
	win.addEventListener('drop', () => { d.dropped = true }, {capture: true, once: true})
}`

const dropRead = `function() { // durablebrowsers drop read
	const d = this.ownerDocument.defaultView.__durablebrowsersDrop
	return d ? {dropped: d.dropped, changed: d.sum() !== d.before} : null
}`

// sleep waits d or until ctx ends.
func sleep(ctx context.Context, d time.Duration) error {
	select {
	case <-time.After(d):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (o DragOptions) check() error {
	switch {
	case o.To == "" && o.By == nil:
		return fmt.Errorf("give to (a ref), or dx and dy")
	case o.To != "" && o.By != nil:
		return fmt.Errorf("give to or dx and dy, not both")
	case o.At != nil && o.To == "":
		return fmt.Errorf("x and y are a point in to's box: give to")
	case o.Steps < 0 || o.Steps > MaxDragSteps:
		return fmt.Errorf("steps is 1 to %d", MaxDragSteps)
	case o.Pause < 0 || o.Pause > MaxDragPause:
		return fmt.Errorf("pause is at most %d ms", MaxDragPause.Milliseconds())
	}
	return nil
}

// Drag presses the mouse on one element, moves it in steps onto another (or by an offset) and lets go, both once they are ready, within one action's time.
func (p *Page) Drag(ctx context.Context, o DragOptions) (Dragged, error) {
	var d Dragged
	if err := o.check(); err != nil {
		return d, err
	}
	steps := o.Steps
	if steps == 0 {
		steps = dragSteps
	}
	actx, a, done := p.begin(ctx)
	defer done()
	var nt node
	var err error
	if o.To != "" {
		if nt, err = p.node(o.To); err != nil {
			return d, err
		}
		// The target is made ready first: making the source ready then scrolls only if it must, and both are in view after.
		a.silent = true
		_, err = a.ready(actx, o.To, nt, need{Stable: true})
		a.silent = false
		if err != nil {
			return d, err
		}
	}
	nf, r, err := a.at(actx, o.From, hover)
	if err != nil {
		return d, err
	}
	x1, y1 := r.x, r.y
	var x2, y2 float64
	v := p.Viewport()
	if o.To != "" {
		a.announce(actx, o.To, nt, o.At)
		if x2, y2, err = p.pointIn(actx, o.To, nt, o.At); err != nil {
			return d, err
		}
		if x2 < 0 || y2 < 0 || x2 >= float64(v.Width) || y2 >= float64(v.Height) {
			return d, fmt.Errorf("%s (%s) and %s (%s) are not in view together: scroll so that both are, or resize the page", o.From, nf.desc, o.To, nt.desc)
		}
	} else {
		x2, y2 = x1+o.By.X, y1+o.By.Y
		if x2 < 0 || y2 < 0 || x2 >= float64(v.Width) || y2 >= float64(v.Height) {
			return d, fmt.Errorf("dx, dy %s from the middle of %s (%s) ends outside the view (%d x %d px)", o.By, o.From, nf.desc, v.Width, v.Height)
		}
	}
	// What the page does with the drop is read against what it was before; a page that does not let it be read only loses the word on it.
	fs := nf.session(p)
	watched := callOn(actx, fs, r.obj, dropWatch, nil) == nil
	// What a drag of the page hands over is kept until it is dropped; an old one is gone.
	select {
	case <-p.drags:
	default:
	}
	if err := p.s.Call(actx, "Input.setInterceptDrags", map[string]any{"enabled": true}, nil); err != nil {
		return d, err
	}
	defer func() {
		ictx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = p.s.Call(ictx, "Input.setInterceptDrags", map[string]any{"enabled": false}, nil)
	}()
	starts := p.startCount()
	mouse := func(typ string, x, y float64, buttons int) error {
		ev := map[string]any{"type": typ, "x": x, "y": y, "button": "left", "buttons": buttons}
		if typ == "mousePressed" || typ == "mouseReleased" {
			ev["clickCount"] = 1
		}
		return p.s.Call(actx, "Input.dispatchMouseEvent", ev, nil)
	}
	if err := mouse("mouseMoved", x1, y1, 0); err != nil {
		return d, err
	}
	if err := mouse("mousePressed", x1, y1, 1); err != nil {
		return d, err
	}
	// A drag begins once the pointer moved a few pixels; then it goes the way in steps, a frame apart.
	if err := mouse("mouseMoved", x1+6, y1+6, 1); err != nil {
		return d, err
	}
	for i := 1; i <= steps; i++ {
		if err := sleep(actx, dragStepPause); err != nil {
			return d, err
		}
		f := float64(i) / float64(steps)
		if err := mouse("mouseMoved", x1+(x2-x1)*f, y1+(y2-y1)*f, 1); err != nil {
			return d, err
		}
	}
	if err := sleep(actx, o.Pause); err != nil {
		return d, err
	}
	var data json.RawMessage
	select {
	case data = <-p.drags:
	case <-time.After(dragWait):
	case <-actx.Done():
		return d, actx.Err()
	}
	if data != nil {
		for _, typ := range []string{"dragEnter", "dragOver", "drop"} {
			if err := p.s.Call(actx, "Input.dispatchDragEvent", map[string]any{"type": typ, "x": x2, "y": y2, "data": data}, nil); err != nil {
				return d, err
			}
		}
	}
	if err := mouse("mouseReleased", x2, y2, 0); err != nil {
		return d, err
	}
	if watched {
		d.Took = took(actx, fs, r.obj)
	}
	d.From, d.To, d.Navigated = nf.desc, nt.desc, p.settle(ctx, starts)
	return d, nil
}

// took reads after a drop whether the page took it, until it shows that it did or dropWait is over.
func took(ctx context.Context, s *cdp.Session, obj string) string {
	deadline := time.Now().Add(dropWait)
	for {
		var res *struct{ Dropped, Changed bool }
		if callOn(ctx, s, obj, dropRead, &res) != nil || res == nil {
			return ""
		}
		switch {
		case res.Dropped:
			return "the page took the drop"
		case res.Changed:
			return "the page's elements changed"
		case !time.Now().Before(deadline):
			return "no drop event and no element changed"
		}
		if sleep(ctx, actPause) != nil {
			return ""
		}
	}
}
