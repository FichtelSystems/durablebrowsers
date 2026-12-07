package page

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// Viewport is the size of a page and what makes it a device's: its width and height in CSS pixels, its pixel ratio, whether it is touched and laid out as a phone's is, and the user agent it says.
type Viewport struct {
	Width     int     `json:"width"`
	Height    int     `json:"height"`
	Scale     float64 `json:"scale"`
	Touch     bool    `json:"touch,omitempty"`
	Mobile    bool    `json:"mobile,omitempty"`
	UserAgent string  `json:"userAgent,omitempty"` // empty: the browser's own
}

// maxPixels is the most device pixels a side of a page may have: Chrome draws no picture larger than its texture limit.
const maxPixels = 16384

// DefaultViewport is the page of a session that was given no other size.
var DefaultViewport = Viewport{Width: ViewWidth, Height: ViewHeight, Scale: 1}

// settleWait is how long a page gets to lay itself out again after a resize.
var settleWait = 300 * time.Millisecond

// Check says what is wrong with a size, or nil.
func (v Viewport) Check() error {
	switch {
	case v.Width < 100 || v.Width > 8000 || v.Height < 100 || v.Height > 8000:
		return errors.New("width and height are 100 to 8000 pixels")
	case v.Scale < 0.5 || v.Scale > 5:
		return errors.New("scale is 0.5 to 5")
	case float64(v.Width)*v.Scale > maxPixels || float64(v.Height)*v.Scale > maxPixels:
		return fmt.Errorf("width and height times scale are at most %d pixels", maxPixels)
	}
	return nil
}

// SetViewport makes the page this size.
func (p *Page) SetViewport(ctx context.Context, v Viewport) error {
	if v.Scale == 0 {
		v.Scale = 1
	}
	if err := v.Check(); err != nil {
		return err
	}
	if err := p.apply(ctx, v); err != nil {
		return err
	}
	p.mu.Lock()
	p.view = v
	p.mu.Unlock()
	return nil
}

// apply sends a size to the page without making it the page's own: Looks shows the page at other sizes for a moment, and what it puts back is what the session keeps whatever happens meanwhile.
func (p *Page) apply(ctx context.Context, v Viewport) error {
	metrics := map[string]any{"width": v.Width, "height": v.Height, "deviceScaleFactor": v.Scale, "mobile": v.Mobile}
	if err := p.s.Call(ctx, "Emulation.setDeviceMetricsOverride", metrics, nil); err != nil {
		return fmt.Errorf("page: view size: %w", err)
	}
	touch := map[string]any{"enabled": v.Touch}
	if v.Touch {
		touch["maxTouchPoints"] = 5
	}
	if err := p.s.Call(ctx, "Emulation.setTouchEmulationEnabled", touch, nil); err != nil {
		return fmt.Errorf("page: touch: %w", err)
	}
	// An empty user agent takes the override away.
	if err := p.s.Call(ctx, "Emulation.setUserAgentOverride", map[string]any{"userAgent": v.UserAgent}, nil); err != nil {
		return fmt.Errorf("page: user agent: %w", err)
	}
	return nil
}

// Viewport is the size the page was last given.
func (p *Page) Viewport() Viewport {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.view
}

// Size is what the page itself reports: its window's inner width and height in CSS pixels, a scrollbar included.
func (p *Page) Size(ctx context.Context) (width, height int, err error) {
	var res struct {
		Result struct {
			Value struct {
				W float64 `json:"w"`
				H float64 `json:"h"`
			} `json:"value"`
		} `json:"result"`
	}
	params := map[string]any{"expression": "({w: innerWidth, h: innerHeight})", "returnByValue": true}
	if err := p.s.Call(ctx, "Runtime.evaluate", params, &res); err != nil {
		return 0, 0, err
	}
	return int(res.Result.Value.W + 0.5), int(res.Result.Value.H + 0.5), nil
}

// Look is a size to take a picture at, under a label.
type Look struct {
	Label string
	View  Viewport
}

// Looks takes one picture of the page at each size and puts them in one sheet.
func (p *Page) Looks(ctx context.Context, looks []Look, full bool) ([]byte, error) {
	if len(looks) == 0 {
		return nil, errors.New("page: no sizes to look at")
	}
	if p.SecretShown() {
		return nil, ErrSecretShown
	}
	was := p.Viewport()
	defer func() {
		// On the caller's time: a cancelled call must not leave the page at the last device's size. The page's own size never changed meanwhile.
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		_ = p.apply(rctx, was)
	}()
	frames := make([]Frame, 0, len(looks))
	for _, l := range looks {
		if l.View.Scale == 0 {
			l.View.Scale = 1
		}
		if err := l.View.Check(); err != nil {
			return nil, fmt.Errorf("%s: %w", l.Label, err)
		}
		if err := p.apply(ctx, l.View); err != nil {
			return nil, fmt.Errorf("%s: %w", l.Label, err)
		}
		select {
		case <-time.After(settleWait):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		jpeg, err := p.shot(ctx, full, l.View.Scale)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", l.Label, err)
		}
		frames = append(frames, Frame{Label: l.Label, Width: l.View.Width, JPEG: jpeg})
	}
	return Sheet(frames)
}
