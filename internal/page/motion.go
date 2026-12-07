package page

import (
	"context"
	"fmt"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp"
)

// The motion of a page: as the site made it, reduced (the page is told that reduced motion is preferred), or off (reduced, and CSS animations and transitions end at once, so a page has settled when a call returns).
const (
	MotionPage    = "page"
	MotionReduced = "reduced"
	MotionOff     = "off"
)

// stillCSS ends every CSS animation and transition at once: an animation runs for no time, from its end state; a transition for a hundredth of a millisecond, so that transitionend still fires; a smooth scroll jumps.
const stillCSS = `*, *::before, *::after { animation-duration: 0s !important; animation-delay: 0s !important; animation-iteration-count: 1 !important; transition-duration: 0.01ms !important; transition-delay: 0s !important; scroll-behavior: auto !important }`

// motionWorld is the isolated world the stylesheet is added from: its mark on the document is the daemon's, which the page's scripts do not see.
const motionWorld = "durablebrowsers-motion"

// stillOn adds stillCSS to the document it runs in, once; stillOff takes it away.
const (
	stillOn = `(() => {
	if (window.__still) return
	const s = new CSSStyleSheet()
	s.replaceSync(` + "`" + stillCSS + "`" + `)
	document.adoptedStyleSheets = [...document.adoptedStyleSheets, s]
	window.__still = s
})()`
	stillOff = `(() => {
	const s = window.__still
	if (!s) return
	document.adoptedStyleSheets = document.adoptedStyleSheets.filter(x => x !== s)
	window.__still = null
})()`
)

// CheckMotion says what is wrong with a motion setting, or nil.
func CheckMotion(m string) error {
	switch m {
	case MotionPage, MotionReduced, MotionOff:
		return nil
	}
	return fmt.Errorf("motion %q is not known: it is %q, %q or %q", m, MotionPage, MotionReduced, MotionOff)
}

// Motion is the motion the page was last given; MotionPage before any.
func (p *Page) Motion() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.motion == "" {
		return MotionPage
	}
	return p.motion
}

// SetMotion gives the page a motion setting, in every frame: the tab's and those of other processes (each a target of its own), the documents shown and those to come. reduced tells the page that reduced motion is preferred (Emulation.setEmulatedMedia); off also adds a stylesheet that ends CSS animations and transitions at once.
func (p *Page) SetMotion(ctx context.Context, m string) error {
	if err := CheckMotion(m); err != nil {
		return err
	}
	if m == p.Motion() {
		return nil
	}
	// The tab first: the page has the motion once the tab has it, and one that failed is asked again by the next call.
	if err := p.moveIn(ctx, p.s, m); err != nil {
		return err
	}
	p.mu.Lock()
	p.motion = m
	var frames []*cdp.Session
	for _, t := range p.targets {
		frames = append(frames, t.s)
	}
	p.mu.Unlock()
	for _, s := range frames {
		_ = p.moveIn(ctx, s, m) // a frame that does not answer gets it with its next document
	}
	return nil
}

// moveIn gives one target the motion: the emulated media, the script for its documents to come, and the stylesheet in each of its frames that is shown.
func (p *Page) moveIn(ctx context.Context, s *cdp.Session, m string) error {
	value := ""
	if m != MotionPage {
		value = "reduce"
	}
	params := map[string]any{"features": []map[string]any{{"name": "prefers-reduced-motion", "value": value}}}
	if err := s.Call(ctx, "Emulation.setEmulatedMedia", params, nil); err != nil {
		return fmt.Errorf("page: motion: %w", err)
	}
	p.mu.Lock()
	script := p.stillScripts[s.ID()]
	p.mu.Unlock()
	expr := stillOff
	switch {
	case m == MotionOff && script == "":
		var res struct {
			Identifier string `json:"identifier"`
		}
		if err := s.Call(ctx, "Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": stillOn, "worldName": motionWorld}, &res); err != nil {
			return fmt.Errorf("page: motion: %w", err)
		}
		p.mu.Lock()
		p.stillScripts[s.ID()] = res.Identifier
		p.mu.Unlock()
		expr = stillOn
	case m == MotionOff:
		expr = stillOn
	case script != "":
		if err := s.Call(ctx, "Page.removeScriptToEvaluateOnNewDocument", map[string]any{"identifier": script}, nil); err != nil {
			return fmt.Errorf("page: motion: %w", err)
		}
		p.mu.Lock()
		delete(p.stillScripts, s.ID())
		p.mu.Unlock()
	default:
		return nil // no stylesheet to take away
	}
	// The documents that are shown began before the script was added, in every frame of this target.
	for _, id := range frameIDs(ctx, s) {
		var w struct {
			ExecutionContextID int `json:"executionContextId"`
		}
		if s.Call(ctx, "Page.createIsolatedWorld", map[string]any{"frameId": id, "worldName": motionWorld}, &w) == nil {
			_ = s.Call(ctx, "Runtime.evaluate", map[string]any{"expression": expr, "contextId": w.ExecutionContextID}, nil)
		}
	}
	return nil
}

// frameIDs are the frames of a target: its main frame and those of its process inside it.
func frameIDs(ctx context.Context, s *cdp.Session) []string {
	type frameTree struct {
		Frame struct {
			ID string `json:"id"`
		} `json:"frame"`
		ChildFrames []frameTree `json:"childFrames"`
	}
	var res struct {
		FrameTree frameTree `json:"frameTree"`
	}
	if s.Call(ctx, "Page.getFrameTree", nil, &res) != nil {
		return nil
	}
	var ids []string
	var walk func(t frameTree)
	walk = func(t frameTree) {
		if t.Frame.ID != "" {
			ids = append(ids, t.Frame.ID)
		}
		for _, c := range t.ChildFrames {
			walk(c)
		}
	}
	walk(res.FrameTree)
	return ids
}

// motionInFrame gives a frame of another process the page's motion, as it is attached.
func (p *Page) motionInFrame(s *cdp.Session) {
	m := p.Motion()
	if m == MotionPage {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = p.moveIn(ctx, s, m)
}
