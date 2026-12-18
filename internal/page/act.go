package page

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp"
)

// Acting safely.

// actWait is the time one action has, every element it waits for included.
var actWait = 5 * time.Second

// actPause is the time between two checks that did not pass, and stillWait the time between the two reads of a box that tell whether it moves.
var (
	actPause  = 50 * time.Millisecond
	stillWait = 50 * time.Millisecond
)

// twoFrames waits for the page to draw two frames; frameWait is the most it is waited for.
const twoFrames = `new Promise(r => requestAnimationFrame(() => requestAnimationFrame(() => r(1))))`

var frameWait = 250 * time.Millisecond

// The name of the daemon's isolated world in a page, and the group of the remote objects one action resolves: released when it ends.
const (
	worldName   = "durablebrowsers"
	objectGroup = "durablebrowsers-act"
)

// need says what an action needs of its element besides being visible.
type need struct {
	// Stable and Hit: at the same place twice, and the element the pointer hits at its middle.
	Stable bool `json:"stable"`
	Hit    bool `json:"hit"`
	// Enabled: not disabled, by its own attribute, a fieldset's, or ARIA.
	Enabled bool `json:"enabled"`
	// Editable: an input or a textarea that is not read-only.
	Editable bool `json:"editable"`
	// at is a point in the element's box to act on instead of its middle.
	at *Point
}

// Point is a point in an element's box, from its top-left corner, in CSS pixels.
type Point struct{ X, Y float64 }

func (pt *Point) String() string { return fmt.Sprintf("%g, %g", pt.X, pt.Y) }

var (
	pointer = need{Stable: true, Hit: true, Enabled: true}
	hover   = need{Stable: true, Hit: true}
	field   = need{Enabled: true, Editable: true}
	control = need{Enabled: true}
)

// checkState runs in the daemon's isolated world on an element and says whether it is there, visible, enabled and editable as asked: "ok", or what is not.
const checkState = `function(o) {
	const el = this
	if (!el.isConnected) return 'gone'
	let box = false
	for (const r of el.getClientRects()) if (r.width * r.height >= 1) { box = true; break }
	if (!box || (el.checkVisibility && !el.checkVisibility({visibilityProperty: true}))) return 'hidden'
	if (o.enabled && ((el.matches && el.matches(':disabled')) || (el.closest && el.closest('[aria-disabled="true"]')))) return 'disabled'
	if (o.editable && (el.tagName === 'INPUT' || el.tagName === 'TEXTAREA') && el.readOnly) return 'readonly'
	return 'ok'
}`

// holdsHit runs in the isolated world on an element and says whether a node the pointer hits is it, inside it (across shadow roots, closed ones too), or inside the label of it.
const holdsHit = `function(h) {
	for (let n = h; n; n = n.parentNode || n.host) if (n === this) return true
	const e = h.nodeType === 1 ? h : h.parentElement
	const l = e && e.closest('label')
	return !!(l && l.control === this)
}`

// ownControl runs in the isolated world on an element the pointer does not hit and returns what it hits instead when that is the
// element's own control: in one of its labels, in what names it, a control that names it, or, for an element hidden to the eye,
// the one control beside it.
const ownControl = `function(h) { // durablebrowsers own control
	const el = this, doc = el.ownerDocument, t = h.nodeType === 1 ? h : h.parentElement
	if (!t) return null
	const sel = 'button,label,input,select,textarea,a[href],[role=switch],[role=checkbox],[role=radio],[role=button],[role=option],[role=tab],[role=menuitemcheckbox],[role=menuitemradio]'
	const ctl = t.closest(sel) || t
	const ids = a => (a || '').split(/\s+/).filter(Boolean)
	if (Array.from(el.labels || []).some(l => l.contains(t))) return ctl
	if (ids(el.getAttribute('aria-labelledby')).some(id => { const n = doc.getElementById(id); return n && n.contains(t) })) return ctl
	if (el.id && ['aria-labelledby', 'aria-controls', 'for'].some(a => ids(ctl.getAttribute(a)).includes(el.id))) return ctl
	const l = el.closest('label')
	if (l && l.contains(t)) return ctl
	const s = getComputedStyle(el), r = el.getBoundingClientRect()
	const hidden = +s.opacity === 0 || r.width <= 2 || r.height <= 2 || /rect\(0/.test(s.clip) || s.clipPath === 'inset(50%)'
	const p = el.parentElement
	if (!hidden || !p || ctl === p || !p.contains(ctl) || ctl.contains(el)) return null
	const others = Array.from(p.querySelectorAll(sel)).filter(c => c !== el && c !== ctl && !ctl.contains(c))
	return others.length ? null : ctl
}`

// inTheWay runs in the isolated world on what the pointer hits instead of an element and returns the dialog, banner or other landmark around it, else the element itself.
const inTheWay = `function() {
	const t = this.nodeType === 1 ? this : this.parentElement
	return t && (t.closest('dialog,[role=dialog],[role=alertdialog],[aria-modal=true],[role=banner],[role=region],[role=navigation],[role=menu],[role=tooltip],header,footer,nav,aside') || t)
}`

// act is one action's dealings with the page: the isolated worlds it made and the sessions whose objects it released at its end.
type act struct {
	p      *Page
	worlds map[string]int // execution context by session and frame
	used   map[*cdp.Session]bool
	// silent holds back the announcement of what is made ready (Drag says its own, in the order the pointer goes).
	silent bool
}

// begin starts an action: its context ends at actWait, and done releases what it resolved in the page.
func (p *Page) begin(ctx context.Context) (context.Context, *act, func()) {
	actx, cancel := context.WithTimeout(ctx, actWait)
	// A dialog that opens ends the action at once: the page does not answer until the dialog is, and the caller is told of the dialog.
	actx, dcancel := p.dialogCancel(actx)
	a := &act{p: p, worlds: map[string]int{}, used: map[*cdp.Session]bool{}}
	return actx, a, func() {
		dcancel()
		cancel()
		// A page stopped in a dialog answers no release: what the call resolved is released by the next call's end, in the same group.
		if _, open := p.Dialog(); open {
			return
		}
		rctx, rcancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer rcancel()
		for s := range a.used {
			_ = s.Call(rctx, "Runtime.releaseObjectGroup", map[string]any{"objectGroup": objectGroup}, nil)
		}
	}
}

// frameOf is the id of the frame a node lives in.
func (p *Page) frameOf(fr *frameCtx) string {
	if fr != nil && fr.frameID != "" {
		return fr.frameID
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.frame
}

// world is the daemon's isolated world in a frame, made once per action.
func (a *act) world(ctx context.Context, s *cdp.Session, frameID string) (int, error) {
	key := s.ID() + "/" + frameID
	if id, ok := a.worlds[key]; ok {
		return id, nil
	}
	var res struct {
		ExecutionContextID int `json:"executionContextId"`
	}
	if err := s.Call(ctx, "Page.createIsolatedWorld", map[string]any{"frameId": frameID, "worldName": worldName}, &res); err != nil {
		return 0, err
	}
	a.worlds[key] = res.ExecutionContextID
	return res.ExecutionContextID, nil
}

// resolve is a node as an object of the daemon's isolated world in its frame.
func (a *act) resolve(ctx context.Context, s *cdp.Session, frameID string, backend int64) (string, error) {
	world, err := a.world(ctx, s, frameID)
	if err != nil {
		return "", err
	}
	a.used[s] = true
	var obj struct {
		Object struct {
			ObjectID string `json:"objectId"`
		} `json:"object"`
	}
	params := map[string]any{"backendNodeId": backend, "executionContextId": world, "objectGroup": objectGroup}
	if err := s.Call(ctx, "DOM.resolveNode", params, &obj); err != nil {
		return "", err
	}
	return obj.Object.ObjectID, nil
}

// object is a ref's element as an object of the isolated world.
func (a *act) object(ctx context.Context, n node) (string, error) {
	return a.resolve(ctx, n.session(a.p), a.p.frameOf(n.fr), n.backend)
}

// evaluate runs an expression in the isolated world of the tab's main frame and reads its value.
func (a *act) evaluate(ctx context.Context, expr string, out any) error {
	world, err := a.world(ctx, a.p.s, a.p.frameOf(nil))
	if err != nil {
		return err
	}
	var res callResult
	if err := a.p.s.Call(ctx, "Runtime.evaluate", map[string]any{"expression": expr, "contextId": world, "returnByValue": true}, &res); err != nil {
		return err
	}
	return res.read(out)
}

type callResult struct {
	Result struct {
		Value json.RawMessage `json:"value"`
	} `json:"result"`
	ExceptionDetails *struct {
		Text string `json:"text"`
	} `json:"exceptionDetails"`
}

func (r callResult) read(out any) error {
	if r.ExceptionDetails != nil {
		return fmt.Errorf("the daemon's script failed in the page: %s", r.ExceptionDetails.Text)
	}
	if out == nil || len(r.Result.Value) == 0 {
		return nil
	}
	return json.Unmarshal(r.Result.Value, out)
}

// callOn calls a function on an object of the isolated world and reads what it returns into out.
func callOn(ctx context.Context, s *cdp.Session, objectID, fn string, out any, args ...any) error {
	params := map[string]any{"objectId": objectID, "functionDeclaration": fn, "returnByValue": true, "objectGroup": objectGroup}
	if len(args) > 0 {
		list := make([]map[string]any, len(args))
		for i, v := range args {
			if o, ok := v.(objectRef); ok {
				list[i] = map[string]any{"objectId": string(o)}
			} else {
				list[i] = map[string]any{"value": v}
			}
		}
		params["arguments"] = list
	}
	var res callResult
	if err := s.Call(ctx, "Runtime.callFunctionOn", params, &res); err != nil {
		return err
	}
	return res.read(out)
}

type objectRef string

// hit is what the pointer hits at a point: a node of a frame in a session.
type hit struct {
	s       *cdp.Session
	fr      *frameCtx
	frameID string
	backend int64
	// via names the element's own control when that is what is hit.
	via string
}

// readyAt is where a ready element is acted on: the middle of its first box or the point asked for, in the coordinates of its session, the tab's after offset.
type readyAt struct {
	obj  string
	x, y float64
	// via names the element's own control that the pointer hits instead of it, when one does.
	via string
}

// ready scrolls an element into view and waits until it can be acted on, until ctx ends.
func (a *act) ready(ctx context.Context, ref string, n node, nd need) (readyAt, error) {
	p, s := a.p, n.session(a.p)
	var r readyAt
	// state is what the last whole round of checks found: a round the deadline cut short says nothing.
	state, scroll, revealed := "", true, false
	var last hit
	for {
		var err error
		round := ""
		var h hit
		if r.obj == "" {
			r.obj, err = a.object(ctx, n)
		}
		if err == nil && scroll {
			// A hidden element cannot be scrolled to; the check says so.
			if !revealed {
				_ = p.reveal(ctx, n.fr)
				revealed = true
			}
			_ = s.Call(ctx, "DOM.scrollIntoViewIfNeeded", map[string]any{"backendNodeId": n.backend}, nil)
			scroll = false
		}
		if err == nil {
			err = callOn(ctx, s, r.obj, checkState, &round, nd)
		}
		if err == nil && round == "ok" && (nd.Stable || nd.Hit) {
			var b box
			round, b, err = a.still(ctx, s, p.frameOf(n.fr), n.backend)
			r.x, r.y = b.cx, b.cy
			if round == "ok" && nd.at != nil {
				if err := outsideBox(ref, n, nd.at, b); err != nil {
					return r, err
				}
				r.x, r.y = b.x+nd.at.X, b.y+nd.at.Y
			}
		}
		if err == nil && round == "ok" && nd.Hit {
			round, h, err = a.hits(ctx, n, r)
		}
		if ctx.Err() != nil {
			return r, a.notReady(ctx, ref, n, state, last)
		}
		if err != nil {
			return r, gone(ref, n, err)
		}
		state, last = round, h
		switch state {
		case "ok":
			r.via = h.via
			// Before the step acts: where, for the owner's cursor.
			if nd != (need{}) {
				a.announce(ctx, ref, n, nd.at)
			}
			return r, nil
		case "gone":
			return r, fmt.Errorf("%s (%s) is gone from the page: take a new snapshot", ref, n.desc)
		case "hidden", "outside":
			scroll = true
		}
		if state != "moving" {
			select {
			case <-time.After(actPause):
			case <-ctx.Done():
				return r, a.notReady(ctx, ref, n, state, last)
			}
		}
	}
}

// quads reads where an element's boxes are, in its session's coordinates.
func quads(ctx context.Context, s *cdp.Session, backend int64) ([][]float64, error) {
	var q struct {
		Quads [][]float64 `json:"quads"`
	}
	err := s.Call(ctx, "DOM.getContentQuads", map[string]any{"backendNodeId": backend}, &q)
	return q.Quads, err
}

// box is an element's first box with an area: its top-left corner, its size and its middle.
type box struct{ x, y, w, h, cx, cy float64 }

// boxIn is the box of the first quad with an area.
func boxIn(quads [][]float64) (b box, ok bool) {
	q := areaQuad(quads)
	if q == nil {
		return b, false
	}
	b.x, b.y = math.Min(math.Min(q[0], q[2]), math.Min(q[4], q[6])), math.Min(math.Min(q[1], q[3]), math.Min(q[5], q[7]))
	b.w = math.Max(math.Max(q[0], q[2]), math.Max(q[4], q[6])) - b.x
	b.h = math.Max(math.Max(q[1], q[3]), math.Max(q[5], q[7])) - b.y
	b.cx, b.cy = (q[0]+q[2]+q[4]+q[6])/4, (q[1]+q[3]+q[5]+q[7])/4
	return b, true
}

// outsideBox refuses a point that is not in an element's box.
func outsideBox(ref string, n node, at *Point, b box) error {
	if at.X >= 0 && at.Y >= 0 && at.X < b.w && at.Y < b.h {
		return nil
	}
	return fmt.Errorf("x, y %s is outside %s (%s), whose box is %.0f x %.0f px: x and y count from its top-left corner", at, ref, n.desc, b.w, b.h)
}

// still reads an element's box twice, stillWait apart: "moving" when it moved by more than a pixel, else "ok" and the box.
func (a *act) still(ctx context.Context, s *cdp.Session, frameID string, backend int64) (state string, b box, err error) {
	q1, err := quads(ctx, s, backend)
	if err != nil {
		return "hidden", b, nil
	}
	select {
	case <-time.After(stillWait):
	case <-ctx.Done():
		return "moving", b, nil
	}
	// A page that is not drawn does not move its animations on: two frames are asked for and waited for, in the isolated world, whose clock the page cannot stop, at most frameWait.
	if world, err := a.world(ctx, s, frameID); err == nil {
		fctx, cancel := context.WithTimeout(ctx, frameWait)
		_ = s.Call(fctx, "Runtime.evaluate", map[string]any{"expression": twoFrames, "contextId": world, "awaitPromise": true}, nil)
		cancel()
	}
	q2, err := quads(ctx, s, backend)
	if err != nil {
		return "hidden", b, nil
	}
	b1, ok1 := boxIn(q1)
	b2, ok2 := boxIn(q2)
	switch {
	case !ok2:
		return "hidden", b, nil
	case !ok1 || math.Abs(b1.cx-b2.cx)+math.Abs(b1.cy-b2.cy) > 1:
		return "moving", b, nil
	}
	return "ok", b2, nil
}

// locate asks Chrome what the pointer hits at a point of a session's view.
func (a *act) locate(ctx context.Context, s *cdp.Session, x, y float64) (frameID string, backend int64, ok bool, err error) {
	// The point is the view's (as DOM.getContentQuads gives it), and DOM.getNodeForLocation takes the document's: the scroll is added.
	var m struct {
		CSSLayoutViewport struct {
			PageX float64 `json:"pageX"`
			PageY float64 `json:"pageY"`
		} `json:"cssLayoutViewport"`
	}
	if err := s.Call(ctx, "Page.getLayoutMetrics", nil, &m); err != nil {
		return "", 0, false, err
	}
	x, y = x+m.CSSLayoutViewport.PageX, y+m.CSSLayoutViewport.PageY
	var res struct {
		BackendNodeID int64  `json:"backendNodeId"`
		FrameID       string `json:"frameId"`
	}
	params := map[string]any{"x": int(math.Floor(x)), "y": int(math.Floor(y)), "includeUserAgentShadowDOM": false, "ignorePointerEventsNone": false}
	if err := s.Call(ctx, "DOM.getNodeForLocation", params, &res); err != nil {
		var ce *cdp.Error
		if errors.As(err, &ce) {
			return "", 0, false, nil // "No node found at given location"
		}
		return "", 0, false, err
	}
	return res.FrameID, res.BackendNodeID, res.BackendNodeID != 0, nil
}

// hits checks that the pointer at an element's middle hits it: in its frame, and in every frame of another process around it, the element that holds that frame.
func (a *act) hits(ctx context.Context, n node, r readyAt) (string, hit, error) {
	s := n.session(a.p)
	frameID := a.p.frameOf(n.fr)
	hf, hb, ok, err := a.locate(ctx, s, r.x, r.y)
	if err != nil || !ok {
		return "outside", hit{}, err
	}
	h := hit{s: s, fr: n.fr, frameID: hf, backend: hb}
	if hb != n.backend {
		in := false
		if hf == frameID {
			other, err := a.resolve(ctx, s, hf, hb)
			if err != nil {
				return "", h, err
			}
			if err := callOn(ctx, s, r.obj, holdsHit, &in, objectRef(other)); err != nil {
				return "", h, err
			}
			if !in {
				// A hidden input under its own styled switch is acted on through that switch, which the pointer hits.
				if ctl, err := callForObject(ctx, s, r.obj, ownControl, objectRef(other)); err == nil && ctl != "" {
					if h.via = a.describe(ctx, s, n.fr, ctl); h.via != "" {
						in = true
					}
				}
			}
		} else {
			// Another frame of this process: the pointer meets the element that holds the target's frame when Chrome does not look into it.
			var owner struct {
				BackendNodeID int64 `json:"backendNodeId"`
			}
			if s.Call(ctx, "DOM.getFrameOwner", map[string]any{"frameId": frameID}, &owner) == nil && owner.BackendNodeID == hb {
				in = true
			}
		}
		if !in {
			return "covered", h, nil
		}
	}
	// Frames of other processes: their owner must be what the parent hits.
	x, y := r.x, r.y
	for f := n.fr; f != nil && f.parent != nil; f = f.parent {
		if !f.remote {
			continue
		}
		var m struct {
			Model struct {
				Content []float64 `json:"content"`
			} `json:"model"`
		}
		if err := f.parent.s.Call(ctx, "DOM.getBoxModel", map[string]any{"backendNodeId": f.owner}, &m); err != nil || len(m.Model.Content) < 2 {
			return "outside", h, nil
		}
		x, y = x+m.Model.Content[0], y+m.Model.Content[1]
		pf, pb, ok, err := a.locate(ctx, f.parent.s, x, y)
		if err != nil || !ok {
			return "outside", h, err
		}
		if pb != f.owner {
			return "covered", hit{s: f.parent.s, fr: f.parent, frameID: pf, backend: pb}, nil
		}
	}
	// Chrome finds what is at a point of the page also outside the view, where no pointer goes.
	if v := a.p.Viewport(); x < 0 || y < 0 || x >= float64(v.Width) || y >= float64(v.Height) {
		return "outside", h, nil
	}
	return "ok", h, nil
}

// notReady is the error of an element that did not get ready in time.
func (a *act) notReady(ctx context.Context, ref string, n node, state string, last hit) error {
	what := fmt.Sprintf("%s (%s)", ref, n.desc)
	switch state {
	case "":
		return fmt.Errorf("%s: the page did not answer in %v", what, actWait)
	case "hidden":
		return fmt.Errorf("%s is not visible after %v: it may be in a closed menu or hidden; take a new snapshot", what, actWait)
	case "moving":
		return fmt.Errorf("%s did not stop moving in %v", what, actWait)
	case "disabled":
		return fmt.Errorf("%s is disabled", what)
	case "readonly":
		return fmt.Errorf("%s is read-only", what)
	case "outside":
		return fmt.Errorf("%s could not be scrolled into view", what)
	case "covered":
		bctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		if by := a.blocker(bctx, last); by != "" {
			return fmt.Errorf("%s is covered by %s: close it first", what, by)
		}
		if tag := a.tag(bctx, last); tag != "" {
			return fmt.Errorf("%s is covered by %s, which has no ref: take a new snapshot to see what is in the way", what, tag)
		}
		return fmt.Errorf("%s is covered by another element: take a new snapshot to see what is in the way", what)
	}
	return fmt.Errorf("%s cannot be acted on: %s", what, state)
}

// Roles that name what stands in the way better than the element that was hit, when the hit one is inside them.
var inTheWayRoles = set("dialog", "alertdialog", "banner", "region", "navigation", "menu", "tooltip", "contentinfo", "complementary")

// blocker names what the pointer hit instead of an element, with a ref: `dialog "Cookies" [ref=e41]`.
func (a *act) blocker(ctx context.Context, h hit) string {
	if h.s == nil {
		return ""
	}
	obj, err := a.resolve(ctx, h.s, h.frameID, h.backend)
	if err != nil {
		return ""
	}
	way, err := callForObject(ctx, h.s, obj, inTheWay)
	if err != nil || way == "" {
		return ""
	}
	return a.describe(ctx, h.s, h.fr, way)
}

// callForObject calls a function on an object of the isolated world and returns the object it returns, "" for none.
func callForObject(ctx context.Context, s *cdp.Session, objectID, fn string, args ...objectRef) (string, error) {
	params := map[string]any{"objectId": objectID, "functionDeclaration": fn, "objectGroup": objectGroup}
	if len(args) > 0 {
		list := make([]map[string]any, len(args))
		for i, o := range args {
			list[i] = map[string]any{"objectId": string(o)}
		}
		params["arguments"] = list
	}
	var res struct {
		Result struct {
			ObjectID string `json:"objectId"`
		} `json:"result"`
	}
	err := s.Call(ctx, "Runtime.callFunctionOn", params, &res)
	return res.Result.ObjectID, err
}

// describe names the element an object of the isolated world is, as nameOf does.
func (a *act) describe(ctx context.Context, s *cdp.Session, fr *frameCtx, objectID string) string {
	var d struct {
		Node struct {
			BackendNodeID int64 `json:"backendNodeId"`
		} `json:"node"`
	}
	if err := s.Call(ctx, "DOM.describeNode", map[string]any{"objectId": objectID}, &d); err != nil || d.Node.BackendNodeID == 0 {
		return ""
	}
	return a.p.nameOf(ctx, s, fr, d.Node.BackendNodeID)
}

// tag shows an element without a name that the pointer hit as its tag with its id and classes, cut short: `<div class="veil">`.
func (a *act) tag(ctx context.Context, h hit) string {
	if h.s == nil {
		return ""
	}
	var d struct {
		Node struct {
			LocalName  string   `json:"localName"`
			NodeName   string   `json:"nodeName"`
			Attributes []string `json:"attributes"`
		} `json:"node"`
	}
	if err := h.s.Call(ctx, "DOM.describeNode", map[string]any{"backendNodeId": h.backend}, &d); err != nil {
		return ""
	}
	name := d.Node.LocalName
	if name == "" {
		name = strings.ToLower(d.Node.NodeName)
	}
	if name == "" || strings.HasPrefix(name, "#") {
		return ""
	}
	out := name
	for i := 0; i+1 < len(d.Node.Attributes); i += 2 {
		if k := d.Node.Attributes[i]; k == "id" || k == "class" {
			out += fmt.Sprintf(" %s=%q", k, clean(d.Node.Attributes[i+1], 40))
		}
	}
	return "<" + out + ">"
}

// nameOf describes an element as a snapshot would, with a ref: `dialog "Cookies" [ref=e41]`.
func (p *Page) nameOf(ctx context.Context, s *cdp.Session, fr *frameCtx, backend int64) string {
	var ax struct {
		Nodes []*axNode `json:"nodes"`
	}
	if err := s.Call(ctx, "Accessibility.getPartialAXTree", map[string]any{"backendNodeId": backend, "fetchRelatives": true}, &ax); err != nil {
		return ""
	}
	byID := map[string]*axNode{}
	var at *axNode
	for _, n := range ax.Nodes {
		byID[n.NodeID] = n
		if n.Backend == backend && at == nil {
			at = n
		}
	}
	for n := at; n != nil; n = byID[n.ParentID] {
		role := n.Role.text()
		if role == "RootWebArea" {
			break
		}
		if n.Ignored || n.Backend == 0 || (transparent[role] && !inTheWayRoles[role]) || role == "StaticText" {
			continue
		}
		desc := role
		if r, ok := renamed[role]; ok {
			desc = r
		}
		if name := clean(n.Name.text(), maxName); name != "" {
			desc += ` "` + name + `"`
		}
		ref := p.refFor(fr, n.Backend, desc)
		return fmt.Sprintf("%s [ref=%se%d]", desc, p.refPrefix(), ref)
	}
	return ""
}

// refFor gives an element of a frame a ref, the one it has if it has one.
func (p *Page) refFor(fr *frameCtx, backend int64, desc string) int {
	key := refKey{backend: backend}
	if fr != nil {
		key.frame = fr.key
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	ref, ok := p.refs[key]
	if !ok {
		p.nextRef++
		ref = p.nextRef
		p.refs[key] = ref
	}
	if _, ok := p.nodes[ref]; !ok {
		p.nodes[ref] = node{ref: ref, backend: backend, desc: desc, fr: fr}
	}
	return ref
}

// at is a ref that is ready for an action and where the pointer acts on it, in the tab's coordinates.
func (a *act) at(ctx context.Context, ref string, nd need) (n node, r readyAt, err error) {
	if n, err = a.p.node(ref); err != nil {
		return node{}, r, err
	}
	if r, err = a.ready(ctx, ref, n, nd); err != nil {
		return node{}, r, err
	}
	if !nd.Stable && !nd.Hit {
		x, y, err := a.p.pointIn(ctx, ref, n, nd.at)
		r.x, r.y = x, y
		return n, r, err
	}
	// The middle the checks saw, counted from the corner of every frame of another process around it once that stopped moving.
	dx, dy, err := a.p.settledOffset(ctx, n.fr)
	if err != nil {
		return node{}, r, gone(ref, n, err)
	}
	r.x, r.y = r.x+dx, r.y+dy
	return n, r, nil
}

// pointIn is the middle of an element's first box, or a point in it, in the tab's coordinates.
func (p *Page) pointIn(ctx context.Context, ref string, n node, at *Point) (x, y float64, err error) {
	q, err := quads(ctx, n.session(p), n.backend)
	if err != nil {
		return 0, 0, gone(ref, n, err)
	}
	b, ok := boxIn(q)
	if !ok {
		return 0, 0, fmt.Errorf("%s (%s) has no visible area to act on", ref, n.desc)
	}
	x, y = b.cx, b.cy
	if at != nil {
		if err := outsideBox(ref, n, at, b); err != nil {
			return 0, 0, err
		}
		x, y = b.x+at.X, b.y+at.Y
	}
	dx, dy, err := p.settledOffset(ctx, n.fr)
	if err != nil {
		return 0, 0, gone(ref, n, err)
	}
	return x + dx, y + dy, nil
}

// The mouse buttons as Input.dispatchMouseEvent names them, and the bit of each in its "buttons".
var mouseButtons = map[string]int{"left": 1, "right": 2, "middle": 4}

type ClickOptions struct {
	Button    string   // "left" (the default), "right" or "middle"
	Double    bool     // two clicks, as a double click
	Modifiers []string // keys held: "Alt", "Control", "Meta", "Shift"
	At        *Point   // a point in the element's box instead of its middle
}

// through is how an element acted on through its own control is described: the element, and the control the pointer hit.
func through(desc, via string) string {
	if via == "" {
		return desc
	}
	return desc + " through " + via + ", which covers it"
}

// Click clicks the middle of an element with the left button.
func (p *Page) Click(ctx context.Context, ref string) (desc string, navigated bool, err error) {
	return p.ClickWith(ctx, ref, ClickOptions{})
}

// ClickWith clicks the middle of an element once it is ready (see ready).
func (p *Page) ClickWith(ctx context.Context, ref string, o ClickOptions) (desc string, navigated bool, err error) {
	actx, a, done := p.begin(ctx)
	defer done()
	starts := p.startCount()
	mark := 0
	if t := p.Tabs(); t != nil {
		mark = t.downloadMark()
	}
	if desc, err = a.click(actx, ref, o); err != nil {
		return "", false, err
	}
	navigated = p.settle(ctx, starts)
	if !navigated && strings.HasPrefix(desc, "link ") {
		p.awaitDownload(ctx, mark)
	}
	return desc, navigated, nil
}

// click is ClickWith within an action's time, without waiting for a page it began to load.
func (a *act) click(ctx context.Context, ref string, o ClickOptions) (string, error) {
	button := o.Button
	if button == "" {
		button = "left"
	}
	bit, ok := mouseButtons[button]
	if !ok {
		return "", fmt.Errorf("button %q is not known: it is left, right or middle", o.Button)
	}
	mods, err := modifierBits(o.Modifiers)
	if err != nil {
		return "", err
	}
	nd := pointer
	nd.at = o.At
	n, r, err := a.at(ctx, ref, nd)
	if err != nil {
		return "", err
	}
	events := []map[string]any{{"type": "mouseMoved", "x": r.x, "y": r.y, "modifiers": mods}}
	clicks := 1
	if o.Double {
		clicks = 2
	}
	for c := 1; c <= clicks; c++ {
		events = append(events,
			map[string]any{"type": "mousePressed", "x": r.x, "y": r.y, "button": button, "buttons": bit, "clickCount": c, "modifiers": mods},
			map[string]any{"type": "mouseReleased", "x": r.x, "y": r.y, "button": button, "buttons": 0, "clickCount": c, "modifiers": mods})
	}
	for _, ev := range events {
		if err := a.p.s.Call(ctx, "Input.dispatchMouseEvent", ev, nil); err != nil {
			return "", err
		}
	}
	return through(n.desc, r.via), nil
}

func (p *Page) startCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.starts
}

// Hover moves the pointer onto the middle of an element once it is visible, at rest and not covered.
func (p *Page) Hover(ctx context.Context, ref string) (desc string, err error) {
	return p.HoverAt(ctx, ref, nil)
}

// HoverAt moves the pointer onto a point in an element's box, its middle when at is nil.
func (p *Page) HoverAt(ctx context.Context, ref string, at *Point) (desc string, err error) {
	actx, a, done := p.begin(ctx)
	defer done()
	nd := hover
	nd.at = at
	n, r, err := a.at(actx, ref, nd)
	if err != nil {
		return "", err
	}
	if err := p.s.Call(actx, "Input.dispatchMouseEvent", map[string]any{"type": "mouseMoved", "x": r.x, "y": r.y}, nil); err != nil {
		return "", err
	}
	return through(n.desc, r.via), nil
}

// notFocusable reports DOM.focus's word for an element that takes no focus.
func notFocusable(err error) bool {
	var ce *cdp.Error
	return errors.As(err, &ce) && strings.Contains(ce.Message, "not focusable")
}
