package page

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"sync"
	"sync/atomic"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp"
)

// A small picture is a tile in an overview: a few frames a second are enough, so a frame is not acknowledged sooner than smallInterval after it came, however fast its viewer took it.
const (
	smallWidth    = 640
	smallInterval = 200 * time.Millisecond
)

// ackDeadline is how long a frame may wait for a viewer to take it before it is acknowledged anyway: a viewer that hangs must not stop the screencast of the session for everybody else.
var ackDeadline = 2 * time.Second

type watcher struct {
	width int
	fn    func(jpeg []byte, taken func())
}

// Watch sends the tab's picture to fn whenever the page changed, starting with the current one, until stop is called.
func (p *Page) Watch(width int, fn func(jpeg []byte)) (stop func()) {
	return p.WatchFrames(width, func(jpeg []byte, taken func()) {
		fn(jpeg)
		taken()
	})
}

// WatchFrames is Watch for a viewer that sets the pace: Chrome sends the next frame only after the last one was acknowledged, and the daemon acknowledges it when a viewer calls taken, that is when the frame is on its way to that viewer (written to its socket).
func (p *Page) WatchFrames(width int, fn func(jpeg []byte, taken func())) (stop func()) {
	p.mu.Lock()
	p.nextWatch++
	id := p.nextWatch
	p.watchers[id] = &watcher{width: width, fn: fn}
	last := p.lastFrame
	p.mu.Unlock()
	if last != nil {
		fn(last, func() {})
	}
	go p.syncCast()
	return func() {
		p.mu.Lock()
		delete(p.watchers, id)
		p.mu.Unlock()
		go p.syncCast()
	}
}

// syncCast starts, stops or resizes the screencast to fit the watchers.
func (p *Page) syncCast() {
	p.castMu.Lock()
	defer p.castMu.Unlock()
	p.mu.Lock()
	want := 0
	for _, w := range p.watchers {
		if w.width > want {
			want = w.width
		}
	}
	have := p.castWidth
	p.mu.Unlock()
	if want == have {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if have != 0 {
		_ = p.s.Call(ctx, "Page.stopScreencast", nil, nil)
	}
	if want != 0 {
		// The width decides the size; the height only must not.
		err := p.s.Call(ctx, "Page.startScreencast", map[string]any{"format": "jpeg", "quality": 70, "maxWidth": want, "maxHeight": want * 4}, nil)
		if err != nil {
			want = 0
		}
	}
	p.mu.Lock()
	p.castWidth = want
	if want == 0 {
		p.lastFrame = nil
	}
	p.mu.Unlock()
}

func (p *Page) onFrame(e cdp.Event) {
	var f struct {
		Data      string `json:"data"`
		SessionID int    `json:"sessionId"`
	}
	if json.Unmarshal(e.Params, &f) != nil {
		return
	}
	var once sync.Once
	var deadman atomic.Pointer[time.Timer]
	came := time.Now()
	p.mu.Lock()
	floor := time.Duration(0)
	if p.castWidth <= smallWidth {
		floor = smallInterval
	}
	p.mu.Unlock()
	send := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = p.s.Call(ctx, "Page.screencastFrameAck", map[string]any{"sessionId": f.SessionID}, nil)
	}
	ack := func() {
		once.Do(func() {
			if d := deadman.Load(); d != nil {
				d.Stop()
			}
			if wait := floor - time.Since(came); wait > 0 {
				time.AfterFunc(wait, send)
				return
			}
			go send()
		})
	}
	jpeg, err := base64.StdEncoding.DecodeString(f.Data)
	var fns []func([]byte, func())
	p.mu.Lock()
	// While a secret may be on screen no frame is shown or kept; Chrome still gets its acknowledgement and sends the next.
	if err == nil && !p.secretHold {
		p.lastFrame = jpeg
		for _, w := range p.watchers {
			fns = append(fns, w.fn)
		}
	}
	p.mu.Unlock()
	if len(fns) == 0 {
		ack()
		return
	}

	deadman.Store(time.AfterFunc(ackDeadline, ack))
	for _, fn := range fns {
		fn(jpeg, ack)
	}
}
