package page

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"math"
)

// Clip is a part of the page in CSS pixels: of the view, or of the whole page from its top.
type Clip struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

func (c Clip) check() error {
	switch {
	case c.X < 0 || c.Y < 0:
		return errors.New("clip: x and y are 0 or more")
	case c.Width < 1 || c.Height < 1:
		return errors.New("clip: width and height are 1 or more")
	case c.Width > maxShotHeight || c.Height > maxShotHeight:
		return fmt.Errorf("clip: width and height are at most %d", maxShotHeight)
	}
	return nil
}

// ElementShot is a JPEG of one element's box, scrolled into view first, and the element as a snapshot names it.
func (p *Page) ElementShot(ctx context.Context, ref string) (jpeg []byte, desc string, err error) {
	if p.SecretShown() {
		return nil, "", ErrSecretShown
	}
	n, err := p.node(ref)
	if err != nil {
		return nil, "", err
	}
	actx, a, done := p.begin(ctx)
	defer done()
	if _, err := a.ready(actx, ref, n, need{}); err != nil {
		return nil, n.desc, err
	}
	q, err := quads(actx, n.session(p), n.backend)
	if err != nil {
		return nil, n.desc, gone(ref, n, err)
	}
	// Every box of the element: an inline one that wraps has one a line.
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, c := range q {
		for i := 0; i+1 < len(c); i += 2 {
			x0, x1 = math.Min(x0, c[i]), math.Max(x1, c[i])
			y0, y1 = math.Min(y0, c[i+1]), math.Max(y1, c[i+1])
		}
	}
	if x1-x0 < 1 || y1-y0 < 1 {
		return nil, n.desc, fmt.Errorf("%s (%s) has no box to picture", ref, n.desc)
	}
	dx, dy, err := p.settledOffset(actx, n.fr)
	if err != nil {
		return nil, n.desc, err
	}
	jpeg, err = p.clipShot(actx, Clip{X: x0 + dx, Y: y0 + dy, Width: x1 - x0, Height: y1 - y0}, false)
	return jpeg, n.desc, err
}

// ClipShot is a JPEG of a part of the view, or with full of the whole page.
func (p *Page) ClipShot(ctx context.Context, c Clip, full bool) ([]byte, error) {
	if err := c.check(); err != nil {
		return nil, err
	}
	if p.SecretShown() {
		return nil, ErrSecretShown
	}
	return p.clipShot(ctx, c, full)
}

// clipShot takes a part of the view (or of the page, from its top) at the page's pixel ratio. Chrome reads a clip in
// the document's pixels; what lies beyond the view is drawn only when asked, which lays the page out once more.
func (p *Page) clipShot(ctx context.Context, c Clip, full bool) ([]byte, error) {
	var m struct {
		CSSVisualViewport struct {
			PageX        float64 `json:"pageX"`
			PageY        float64 `json:"pageY"`
			ClientWidth  float64 `json:"clientWidth"`
			ClientHeight float64 `json:"clientHeight"`
		} `json:"cssVisualViewport"`
		CSSContentSize struct {
			Width  float64 `json:"width"`
			Height float64 `json:"height"`
		} `json:"cssContentSize"`
	}
	if err := p.s.Call(ctx, "Page.getLayoutMetrics", nil, &m); err != nil {
		return nil, err
	}
	vv := m.CSSVisualViewport
	if !full {
		// A box may begin above or left of the view: what is in the page is taken.
		c.X, c.Y = c.X+vv.PageX, c.Y+vv.PageY
	}
	if c.X < 0 {
		c.Width, c.X = c.Width+c.X, 0
	}
	if c.Y < 0 {
		c.Height, c.Y = c.Height+c.Y, 0
	}
	if m.CSSContentSize.Width > 0 && m.CSSContentSize.Height > 0 {
		c.Width = math.Min(c.Width, m.CSSContentSize.Width-c.X)
		c.Height = math.Min(c.Height, m.CSSContentSize.Height-c.Y)
	}
	scale := p.Viewport().Scale
	if scale <= 0 {
		scale = 1
	}
	c.Height = math.Min(c.Height, maxShotHeight/scale)
	if c.Width < 1 || c.Height < 1 {
		return nil, errors.New("the clip is outside the page")
	}
	params := map[string]any{"format": "jpeg", "quality": 80, "optimizeForSpeed": true,
		"clip": map[string]any{"x": c.X, "y": c.Y, "width": c.Width, "height": c.Height, "scale": 1}}
	if vv.ClientWidth > 0 && (c.X < vv.PageX || c.Y < vv.PageY || c.X+c.Width > vv.PageX+vv.ClientWidth || c.Y+c.Height > vv.PageY+vv.ClientHeight) {
		params["captureBeyondViewport"] = true
	}
	var res struct {
		Data string `json:"data"`
	}
	if err := p.s.Call(ctx, "Page.captureScreenshot", params, &res); err != nil {
		return nil, err
	}
	return base64.StdEncoding.DecodeString(res.Data)
}
