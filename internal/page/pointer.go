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

// Drag presses the mouse on one element, moves it onto another and lets go, both once they are ready, within one action's time.
func (p *Page) Drag(ctx context.Context, from, to string) (fromDesc, toDesc string, navigated bool, err error) {
	actx, a, done := p.begin(ctx)
	defer done()
	nt, err := p.node(to)
	if err != nil {
		return "", "", false, err
	}
	// The target is made ready first: making the source ready then scrolls only if it must, and both are in view after.
	a.silent = true
	_, err = a.ready(actx, to, nt, need{Stable: true})
	a.silent = false
	if err != nil {
		return "", "", false, err
	}
	nf, r, err := a.at(actx, from, hover)
	if err != nil {
		return "", "", false, err
	}
	a.announce(actx, to, nt)
	x1, y1 := r.x, r.y
	x2, y2, err := p.point(actx, to, nt)
	if err != nil {
		return "", "", false, err
	}
	if v := p.Viewport(); x2 < 0 || y2 < 0 || x2 >= float64(v.Width) || y2 >= float64(v.Height) {
		return "", "", false, fmt.Errorf("%s (%s) and %s (%s) are not in view together: scroll so that both are, or resize the page", from, nf.desc, to, nt.desc)
	}
	// What a drag of the page hands over is kept until it is dropped; an old one is gone.
	select {
	case <-p.drags:
	default:
	}
	if err := p.s.Call(actx, "Input.setInterceptDrags", map[string]any{"enabled": true}, nil); err != nil {
		return "", "", false, err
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
	steps := []struct {
		typ     string
		x, y    float64
		buttons int
	}{
		{"mouseMoved", x1, y1, 0},
		{"mousePressed", x1, y1, 1},
		// A drag begins once the pointer moved a few pixels.
		{"mouseMoved", x1 + 6, y1 + 6, 1},
		{"mouseMoved", (x1 + x2) / 2, (y1 + y2) / 2, 1},
		{"mouseMoved", x2, y2, 1},
	}
	for _, s := range steps {
		if err := mouse(s.typ, s.x, s.y, s.buttons); err != nil {
			return "", "", false, err
		}
	}
	var data json.RawMessage
	select {
	case data = <-p.drags:
	case <-time.After(dragWait):
	case <-actx.Done():
		return "", "", false, actx.Err()
	}
	if data != nil {
		for _, typ := range []string{"dragEnter", "dragOver", "drop"} {
			if err := p.s.Call(actx, "Input.dispatchDragEvent", map[string]any{"type": typ, "x": x2, "y": y2, "data": data}, nil); err != nil {
				return "", "", false, err
			}
		}
	}
	if err := mouse("mouseReleased", x2, y2, 0); err != nil {
		return "", "", false, err
	}
	return nf.desc, nt.desc, p.settle(ctx, starts), nil
}
