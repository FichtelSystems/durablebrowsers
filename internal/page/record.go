package page

import (
	"context"
	"encoding/base64"
	"fmt"
	"math"
	"strings"
)

// Both are read for a recording only and change nothing of the page or of what Changes compares with.

// Element is an element a step acted on, as the snapshot named it.
type Element struct {
	// Ref is the ref the caller gave.
	Ref string `json:"ref"`
	// Line is the element's line of the snapshot without its value: what a field holds is never kept, so that nothing typed is.
	Line string `json:"line,omitempty"`
	// Locator finds it again on another document; nil when the element was not on the page any more.
	Locator *Locator `json:"locator,omitempty"`
	// Box is where it was on the page, in CSS pixels of the view; nil for an element without a box (hidden, gone).
	Box      *Box `json:"box,omitempty"`
	Password bool `json:"password,omitempty"`
}

// TypedPassword reports whether the agent typed a password into the field a ref names, on the document the tab shows now.
func (p *Page) TypedPassword(ref string) bool {
	n, err := p.node(ref)
	if err != nil {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.typedFields[fieldKey(n)]
}

// Box is a rectangle of the view, in CSS pixels from its top left corner.
type Box struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

// Element reads the element a ref names: its line and locator from the snapshot the caller acted from, which costs no call, or from the page as it is when that snapshot does not have it; and its box, one call.
func (p *Page) Element(ctx context.Context, ref string) (Element, error) {
	e := Element{Ref: ref}
	nd, err := p.node(ref)
	if err != nil {
		return e, err
	}
	p.mu.Lock()
	items := p.last
	p.mu.Unlock()
	line, l, ok := stepLine(items, nd.ref)
	if !ok {
		if items, err = p.fresh(ctx); err != nil {
			return e, err
		}
		if line, l, ok = stepLine(items, nd.ref); !ok {
			return e, fmt.Errorf("%s (%s) is not on the page any more", ref, nd.desc)
		}
	}
	// A name is the page's text: scrubbed of the session's secrets as every answer is.
	l.Name = p.scrubText(l.Name)
	if l.Near != nil {
		near := *l.Near
		near.Name = p.scrubText(near.Name)
		l.Near = &near
	}
	e.Line, e.Locator = p.scrubText(line), &l
	e.Box, err = p.stepBox(ctx, nd)
	return e, err
}

// stepLine is the line and the locator of the element with a ref among items.
func stepLine(items []*item, ref int) (string, Locator, bool) {
	all, counts := place(items)
	for _, e := range all {
		if e.it.ref != ref {
			continue
		}
		var b strings.Builder
		b.WriteString(e.it.role)
		if e.it.name != "" {
			b.WriteString(" " + quoted(e.it.name))
		}
		for _, a := range e.it.attrs {
			b.WriteString(" [" + a + "]")
		}
		b.WriteString(" [ref=" + e.ref() + "]")
		return b.String(), Locator{
			V: LocatorVersion, Role: e.it.role, Name: e.it.name,
			Nth: e.nth, Of: counts[e.key], Near: e.near, Frames: e.frames,
		}, true
	}
	return "", Locator{}, false
}

// stepBox is where a node's first box is in the view, for a step.
func (p *Page) stepBox(ctx context.Context, n node) (*Box, error) {
	q, err := quads(ctx, n.session(p), n.backend)
	if err != nil || len(q) == 0 || len(q[0]) < 8 {
		return nil, err
	}
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	for i := 0; i+1 < 8; i += 2 {
		minX, maxX = math.Min(minX, q[0][i]), math.Max(maxX, q[0][i])
		minY, maxY = math.Min(minY, q[0][i+1]), math.Max(maxY, q[0][i+1])
	}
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
			return nil, err
		}
		minX, maxX = minX+m.Model.Content[0], maxX+m.Model.Content[0]
		minY, maxY = minY+m.Model.Content[1], maxY+m.Model.Content[1]
	}
	return &Box{X: round1(minX), Y: round1(minY), Width: round1(maxX - minX), Height: round1(maxY - minY)}, nil
}

func round1(f float64) float64 { return math.Round(f*10) / 10 }

// Still is a JPEG of what the tab shows, at most width pixels wide, as a screencast's frame of that width would be: the picture of a step where no screencast runs.
func (p *Page) Still(ctx context.Context, width int) ([]byte, error) {
	if p.SecretShown() {
		return nil, ErrSecretShown
	}
	params := map[string]any{"format": "jpeg", "quality": 70, "optimizeForSpeed": true}
	if v := p.Viewport(); width > 0 && v.Width > width {
		// A clip is in the document's pixels: the view starts at the scroll.
		var m struct {
			CSSVisualViewport struct {
				PageX        float64 `json:"pageX"`
				PageY        float64 `json:"pageY"`
				ClientWidth  float64 `json:"clientWidth"`
				ClientHeight float64 `json:"clientHeight"`
			} `json:"cssVisualViewport"`
		}
		if err := p.s.Call(ctx, "Page.getLayoutMetrics", nil, &m); err != nil {
			return nil, err
		}
		vv := m.CSSVisualViewport
		if vv.ClientWidth > 0 && vv.ClientHeight > 0 {
			params["clip"] = map[string]any{"x": vv.PageX, "y": vv.PageY, "width": vv.ClientWidth, "height": vv.ClientHeight,
				"scale": float64(width) / vv.ClientWidth}
		}
	}
	var res struct {
		Data string `json:"data"`
	}
	if err := p.s.Call(ctx, "Page.captureScreenshot", params, &res); err != nil {
		return nil, err
	}
	return base64.StdEncoding.DecodeString(res.Data)
}

// Casting reports whether the tab's screencast runs, at what width.
func (p *Page) Casting() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.castWidth
}
