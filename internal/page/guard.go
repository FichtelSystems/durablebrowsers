package page

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp"
)

// A browser's requests are seen where the browser makes them.

// guardWait is how long a stopped request waits for the rule.
var guardWait = 5 * time.Second

// Rule is what a browser's guard asks about a request.
type Rule struct {
	// Patterns are the addresses the browser stops to ask about, as Fetch writes them: * stands for any text, ? for one character.
	Patterns []string
	// Refused says why a request of a frame may not go, "" when it may. It runs for each stopped request on a goroutine of its own, and tells the page the request belongs to (Stopped) itself, before it answers: the request waits for it.
	Refused func(ctx context.Context, frameID, url string) string
	// Light, when it is set, is asked about the requests Refused let go, as Refused is, with the resource type Chrome gives the request (Image, Media, Font, Script …): a light page's requests (settings.Light).
	Light func(ctx context.Context, frameID, url, resourceType string) string
}

// Pattern is what a browser stops to ask about: an address as Fetch writes it, of every resource type or of one only (Image, Media, Font …).
type Pattern struct {
	URL, Type string
}

// Intercept replaces the patterns of the browser's guard (Guard has set it up and answers for them). The patterns that Rule.Patterns gave must be among them: the list is the whole.
func Intercept(ctx context.Context, conn *cdp.Conn, patterns []Pattern) error {
	root := conn.Browser()
	patterns = append(slices.Clone(patterns), blankPattern, renderPattern)
	list := make([]map[string]any, 0, len(patterns))
	for _, p := range patterns {
		m := map[string]any{"urlPattern": p.URL}
		if p.Type != "" {
			m["resourceType"] = p.Type
		}
		list = append(list, m)
	}
	if err := root.Call(ctx, "Fetch.enable", map[string]any{"patterns": list}, nil); err != nil {
		return fmt.Errorf("page: the address rule: %w", err)
	}
	return nil
}

// Guard asks rule about every request of the browser that matches one of its patterns, for as long as the connection lasts.
func Guard(ctx context.Context, conn *cdp.Conn, rule Rule) error {
	root := conn.Browser()
	// The handler first: an event without one is dropped.
	root.On("Fetch.requestPaused", func(e cdp.Event) {
		var ev struct {
			RequestID string `json:"requestId"`
			FrameID   string `json:"frameId"`
			Type      string `json:"resourceType"`
			Request   struct {
				URL    string `json:"url"`
				Method string `json:"method"`
			} `json:"request"`
		}
		if json.Unmarshal(e.Params, &ev) != nil || ev.RequestID == "" {
			return
		}
		// The dispatcher of the browser's session brings every other event of the browser: the answer is given on a goroutine of its own.
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), guardWait)
			defer cancel()
			// A render's origin is answered here and never asks the address rules: only its own session's tabs get its files.
			if r, ok := renderOf(ev.Request.URL); ok {
				serveRender(ctx, root, r, ev.RequestID, ev.FrameID, ev.Request.Method, ev.Request.URL)
				return
			}
			// A rule that is slower than guardWait (a store that does not answer) fails the request: it is never left paused, which would hang the page, and never let through unasked.
			answered := make(chan string, 1)
			go func() {
				why := rule.Refused(ctx, ev.FrameID, ev.Request.URL)
				if why == "" && rule.Light != nil {
					why = rule.Light(ctx, ev.FrameID, ev.Request.URL, ev.Type)
				}
				answered <- why
			}()
			var why string
			select {
			case why = <-answered:
			case <-ctx.Done():
				why = "the rule did not answer in time"
			}
			if why == "" && ctx.Err() != nil {
				why = "the rule did not answer in time" // an answer that came too late
			}
			// The answer has a time of its own: ctx may be spent.
			actx, acancel := context.WithTimeout(context.Background(), guardWait)
			defer acancel()
			if why != "" {
				_ = root.Call(actx, "Fetch.failRequest", map[string]any{"requestId": ev.RequestID, "errorReason": "BlockedByClient"}, nil)
				return
			}
			if ev.Type == "Document" && IsBlank(ev.Request.URL) && restoring(ev.FrameID) {
				// A restore's empty document (site.go), in the main frame of the restore's own tab (a main frame's id is its target's): the rule let its origin through, and no server is asked.
				_ = root.Call(actx, "Fetch.fulfillRequest", map[string]any{
					"requestId": ev.RequestID, "responseCode": 200,
					"responseHeaders": []map[string]string{
						{"name": "Content-Type", "value": "text/html; charset=utf-8"},
						{"name": "Cache-Control", "value": "no-store"},
						{"name": "Content-Security-Policy", "value": "default-src 'none'"},
					},
					"body": base64.StdEncoding.EncodeToString([]byte(blankDocument)),
				}, nil)
				return
			}
			_ = root.Call(actx, "Fetch.continueRequest", map[string]any{"requestId": ev.RequestID}, nil)
		}()
	})
	patterns := make([]Pattern, 0, len(rule.Patterns))
	for _, p := range rule.Patterns {
		patterns = append(patterns, Pattern{URL: p})
	}
	return Intercept(ctx, conn, patterns)
}

// blocked is what Chrome says of a request its guard failed.
const blocked = "net::ERR_BLOCKED_BY_CLIENT"

// Stopped tells the page that its browser stopped one of its requests, and why, in the rule's own words.
func (p *Page) Stopped(why string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.stopLocked(why)
}

func (p *Page) stopLocked(why string) {
	if p.stops == nil {
		p.stops = map[string]int{}
	}
	p.stops[why]++
}

// pendingFor is how long a stop of a frame that is not known yet is kept, and pendingMax how many frames' stops are kept at most.
const (
	pendingFor = 10 * time.Second
	pendingMax = 64
)

// pendingStop is a stop of a frame that was not known when its request was stopped.
type pendingStop struct {
	why string
	at  time.Time
}

// StoppedFrame tells the page of a stopped request of a frame, if the frame is the tab's. A frame that never does, as one of another tab, is never told, and its stop is forgotten.
func (p *Page) StoppedFrame(frameID, why string) {
	if frameID == "" {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.holdsLocked(frameID) {
		p.stopLocked(why)
		return
	}
	now := time.Now()
	for id, list := range p.pending {
		if now.Sub(list[len(list)-1].at) > pendingFor {
			delete(p.pending, id)
		}
	}
	if p.pending == nil {
		p.pending = map[string][]pendingStop{}
	}
	if len(p.pending) >= pendingMax && p.pending[frameID] == nil {
		return
	}
	p.pending[frameID] = append(p.pending[frameID], pendingStop{why, now})
}

func (p *Page) holdsLocked(frameID string) bool {
	return frameID != "" && (frameID == p.frame || p.targets[frameID] != nil || p.frames[frameID])
}

// TakeStops says what the browser stopped since the last time it was asked, one part for each reason with its count, and forgets it.
func (p *Page) TakeStops() string {
	p.mu.Lock()
	stops := p.stops
	p.stops = nil
	p.mu.Unlock()
	if len(stops) == 0 {
		return ""
	}
	whys := make([]string, 0, len(stops))
	for why := range stops {
		whys = append(whys, why)
	}
	sort.Strings(whys)
	parts := make([]string, 0, len(whys))
	for _, why := range whys {
		n := stops[why]
		word := "request"
		if n > 1 {
			word = "requests"
		}
		parts = append(parts, fmt.Sprintf("stopped %d %s: %s", n, word, why))
	}
	return strings.Join(parts, "; ")
}

// Holds reports whether a frame is in the tab: its main frame, a frame of its process, or a frame of another process in it.
func (p *Page) Holds(frameID string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.holdsLocked(frameID)
}

// followFrames keeps the ids of the frames a session's documents hold, so that a request of a frame is known to be the tab's. The handlers come before the session's Page.enable.
func (p *Page) followFrames(s *cdp.Session) {
	s.On("Page.frameAttached", func(e cdp.Event) {
		var ev struct {
			FrameID  string `json:"frameId"`
			ParentID string `json:"parentFrameId"`
		}
		if json.Unmarshal(e.Params, &ev) == nil && ev.FrameID != "" {
			p.mu.Lock()
			p.frames[ev.FrameID] = true
			// Stops of this frame that came before it was known are the tab's only when its parent is.
			if list := p.pending[ev.FrameID]; list != nil {
				delete(p.pending, ev.FrameID)
				if p.holdsLocked(ev.ParentID) {
					for _, st := range list {
						if time.Since(st.at) <= pendingFor {
							p.stopLocked(st.why)
						}
					}
				}
			}
			p.mu.Unlock()
		}
	})
	s.On("Page.frameDetached", func(e cdp.Event) {
		var ev struct {
			FrameID string `json:"frameId"`
			Reason  string `json:"reason"`
		}
		// A frame that moves to another process keeps its id: it is swapped, not removed.
		if json.Unmarshal(e.Params, &ev) == nil && ev.Reason != "swap" {
			p.mu.Lock()
			delete(p.frames, ev.FrameID)
			p.mu.Unlock()
		}
	})
}
