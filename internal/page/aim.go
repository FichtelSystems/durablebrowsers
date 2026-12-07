package page

import (
	"context"
	"math"
	"strconv"
	"time"
)

// The agent's cursor and live selections.

// Aim is one announcement.
type Aim struct {
	Tab  string     // the tab the element is in
	Ref  string     // as the agent names it
	Box  [4]float64 // x, y, width, height: fractions of the viewport
	At   [2]float64 // the point the step acts on: fractions
	Tool string     // browser_click
	// Client is the label of the key that calls: only a label, never a secret.
	Client string
}

// RefBox is the box of one ref of the last snapshot, as fractions.
type RefBox struct {
	Ref string
	Box [4]float64
}

// MaxRefBoxes is the most boxes the "show refs" switch sends: a few hundred outlines are all a person can read.
const MaxRefBoxes = 300

// refBoxWait is the time reading the boxes of the refs may take.
const refBoxWait = 3 * time.Second

// aimWait is the most reading one element's box for an announcement may delay the act: a page that does not answer is the act's to report.
const aimWait = 500 * time.Millisecond

type causeKey struct{}

type cause struct{ tool, client string }

// WithCause says which tool and which client a call is for, so that what it does to a page can be announced.
func WithCause(ctx context.Context, tool, client string) context.Context {
	return context.WithValue(ctx, causeKey{}, cause{tool, client})
}

// WatchAims calls fn for every announcement of the session's tabs until stop is called. fn must not block.
func (t *Tabs) WatchAims(fn func(Aim)) (stop func()) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.aims == nil {
		t.aims = map[int]func(Aim){}
	}
	t.nextW++
	id := t.nextW
	t.aims[id] = fn
	return func() {
		t.mu.Lock()
		delete(t.aims, id)
		t.mu.Unlock()
	}
}

// WatchRefs calls fn with a tab's page after each snapshot of it, until stop is called. fn must not block; it reads the boxes with RefBoxes.
func (t *Tabs) WatchRefs(fn func(*Page)) (stop func()) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.refers == nil {
		t.refers = map[int]func(*Page){}
	}
	t.nextW++
	id := t.nextW
	t.refers[id] = fn
	return func() {
		t.mu.Lock()
		delete(t.refers, id)
		t.mu.Unlock()
	}
}

func (t *Tabs) aiming() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.aims) > 0
}

func (t *Tabs) announce(a Aim) {
	t.mu.Lock()
	fns := make([]func(Aim), 0, len(t.aims))
	for _, fn := range t.aims {
		fns = append(fns, fn)
	}
	t.mu.Unlock()
	for _, fn := range fns {
		fn(a)
	}
}

func (t *Tabs) snapshotted(p *Page) {
	t.mu.Lock()
	fns := make([]func(*Page), 0, len(t.refers))
	for _, fn := range t.refers {
		fns = append(fns, fn)
	}
	t.mu.Unlock()
	for _, fn := range fns {
		fn(p)
	}
}

// Fractions turns a box in viewport pixels into fractions of the viewport, cut to the viewport; ok is false when nothing of it is in view or the viewport has no size.
func Fractions(x, y, w, h float64, v Viewport) (box [4]float64, ok bool) {
	if v.Width <= 0 || v.Height <= 0 {
		return box, false
	}
	vw, vh := float64(v.Width), float64(v.Height)
	x0, y0 := math.Max(x, 0), math.Max(y, 0)
	x1, y1 := math.Min(x+w, vw), math.Min(y+h, vh)
	if x1 <= x0 || y1 <= y0 {
		return box, false
	}
	return [4]float64{x0 / vw, y0 / vh, (x1 - x0) / vw, (y1 - y0) / vh}, true
}

// boxOf is the box of an element in the tab's viewport pixels (the first of its quads with an area) and the middle of that.
func (p *Page) boxOf(ctx context.Context, n node) (x, y, w, h, cx, cy float64, ok bool) {
	q, err := quads(ctx, n.session(p), n.backend)
	if err != nil {
		return
	}
	cx, cy, ok = center(q)
	if !ok {
		return
	}
	var first []float64
	for _, c := range q {
		if len(c) == 8 {
			first = c
			break
		}
	}
	if first == nil {
		return 0, 0, 0, 0, 0, 0, false
	}
	minX, maxX := math.Min(math.Min(first[0], first[2]), math.Min(first[4], first[6])), math.Max(math.Max(first[0], first[2]), math.Max(first[4], first[6]))
	minY, maxY := math.Min(math.Min(first[1], first[3]), math.Min(first[5], first[7])), math.Max(math.Max(first[1], first[3]), math.Max(first[5], first[7]))
	dx, dy, err := p.settledOffset(ctx, n.fr)
	if err != nil {
		return 0, 0, 0, 0, 0, 0, false
	}
	return minX + dx, minY + dy, maxX - minX, maxY - minY, cx + dx, cy + dy, true
}

// announce tells the watchers of the session's tabs where a step acts, when a call named its tool and there are watchers. It reads the element's box, which changes nothing in the page, and never waits for a watcher.
func (a *act) announce(ctx context.Context, ref string, n node) {
	if a.silent {
		return
	}
	c, ok := ctx.Value(causeKey{}).(cause)
	if !ok {
		return
	}
	p := a.p
	ts := p.Tabs()
	if ts == nil || !ts.aiming() {
		return
	}
	actx, cancel := context.WithTimeout(ctx, aimWait)
	defer cancel()
	x, y, w, h, cx, cy, ok := p.boxOf(actx, n)
	if !ok {
		return
	}
	v := p.Viewport()
	box, ok := Fractions(x, y, w, h, v)
	if !ok {
		return
	}
	at := [2]float64{math.Min(math.Max(cx/float64(v.Width), 0), 1), math.Min(math.Max(cy/float64(v.Height), 0), 1)}
	ts.announce(Aim{Tab: p.TabID(), Ref: ref, Box: box, At: at, Tool: c.tool, Client: c.client})
}

// RefBoxes reads where the refs of the last snapshot are in view, at most MaxRefBoxes, in the order of the snapshot.
func (p *Page) RefBoxes(ctx context.Context) []RefBox {
	p.mu.Lock()
	var nodes []node
	var walk func(items []*item)
	walk = func(items []*item) {
		for _, it := range items {
			if n, ok := p.nodes[it.ref]; ok && it.ref != 0 {
				nodes = append(nodes, n)
			}
			walk(it.kids)
		}
	}
	walk(p.last)
	pre := p.refPrefixLocked()
	p.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, refBoxWait)
	defer cancel()
	v := p.Viewport()
	var out []RefBox
	for _, n := range nodes {
		if len(out) >= MaxRefBoxes || ctx.Err() != nil {
			break
		}
		x, y, w, h, _, _, ok := p.boxOf(ctx, n)
		if !ok {
			continue
		}
		if box, ok := Fractions(x, y, w, h, v); ok {
			out = append(out, RefBox{Ref: pre + "e" + strconv.Itoa(n.ref), Box: box})
		}
	}
	return out
}
