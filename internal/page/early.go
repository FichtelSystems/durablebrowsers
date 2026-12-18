package page

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"
)

// What a page shows before its scripts ran (a skeleton, a flash of the wrong theme) is pictured at times after
// its navigation began: Page.frameStartedLoading starts the clock, and each picture is asked for at its time.

const (
	MaxFrames    = 8
	MaxFrameTime = 10 * time.Second
	// earlyWait is the most one picture may take: while a server has not answered, Chrome draws nothing new.
	earlyWait = 2 * time.Second
	// startWait is how long the clock waits for Chrome to say the navigation began, before it starts at the call.
	startWait = time.Second
)

const (
	markStarted = iota
	markCommitted
	markLoaded
)

// loadClock is when a navigation began, showed its new document and loaded; zero for what was not seen. Its
// times are written under the page's lock.
type loadClock struct {
	started, committed, loaded time.Time
	began                      chan struct{}
	once                       sync.Once
}

func (c *loadClock) mark(what int) {
	if c == nil {
		return
	}
	now := time.Now()
	switch {
	case what == markStarted && c.started.IsZero():
		c.started = now
		c.once.Do(func() { close(c.began) })
	case what == markCommitted && c.committed.IsZero():
		c.committed = now
	case what == markLoaded && c.loaded.IsZero():
		c.loaded = now
	}
}

// EarlyFrame is a picture of a page while it loads.
type EarlyFrame struct {
	// At is the time it was asked for and Taken when it was, after the navigation began.
	At, Taken time.Duration
	JPEG      []byte
	Err       error
}

// Timeline is when the new document was shown and loaded after the navigation began, -1 when it was not seen.
type Timeline struct {
	Committed, Loaded time.Duration
}

func since(t, start time.Time) time.Duration {
	if t.IsZero() {
		return -1
	}
	return max(t.Sub(start), 0)
}

// CheckFrames holds the times of the frames to their limits and puts them in order.
func CheckFrames(at []time.Duration) ([]time.Duration, error) {
	if len(at) == 0 || len(at) > MaxFrames {
		return nil, fmt.Errorf("frames takes 1 to %d times in ms", MaxFrames)
	}
	at = slices.Clone(at)
	slices.Sort(at)
	at = slices.Compact(at)
	if at[0] < 0 || at[len(at)-1] > MaxFrameTime {
		return nil, fmt.Errorf("a frame's time is 0 to %d ms", MaxFrameTime.Milliseconds())
	}
	return at, nil
}

// NavigateFrames is Navigate with pictures of the view at times after the navigation began. It waits for the
// last of them, also when the page loaded before.
func (p *Page) NavigateFrames(ctx context.Context, url string, at []time.Duration) (note string, frames []EarlyFrame, tl Timeline, err error) {
	if at, err = CheckFrames(at); err != nil {
		return "", nil, tl, err
	}
	clock := &loadClock{began: make(chan struct{})}
	p.mu.Lock()
	p.clock = clock
	p.mu.Unlock()
	sent := time.Now()
	done := make(chan []EarlyFrame, 1)
	fctx, stop := context.WithCancel(ctx)
	defer stop()
	go func() { done <- p.takeFrames(fctx, clock, sent, at) }()
	note, err = p.Navigate(ctx, url)
	if err != nil {
		stop()
	}
	frames = <-done
	p.mu.Lock()
	p.clock = nil
	start := clock.started
	if start.IsZero() {
		start = sent
	}
	tl = Timeline{Committed: since(clock.committed, start), Loaded: since(clock.loaded, start)}
	p.mu.Unlock()
	return note, frames, tl, err
}

func (p *Page) takeFrames(ctx context.Context, clock *loadClock, sent time.Time, at []time.Duration) []EarlyFrame {
	start := sent
	select {
	case <-clock.began:
		p.mu.Lock()
		start = clock.started
		p.mu.Unlock()
	case <-time.After(startWait):
	case <-ctx.Done():
	}
	// Each frame is asked for at its own time: one Chrome holds back (before the first paint) delays no other.
	frames := make([]EarlyFrame, len(at))
	var wg sync.WaitGroup
	for i, d := range at {
		frames[i].At = d
		wg.Add(1)
		go func(f *EarlyFrame) {
			defer wg.Done()
			if wait := time.Until(start.Add(f.At)); wait > 0 {
				select {
				case <-time.After(wait):
				case <-ctx.Done():
				}
			}
			if ctx.Err() != nil {
				f.Err = errors.New("the navigation failed first")
				return
			}
			f.Taken = time.Since(start)
			f.JPEG, f.Err = p.earlyShot(ctx)
		}(&frames[i])
	}
	wg.Wait()
	return frames
}

func (p *Page) earlyShot(ctx context.Context) ([]byte, error) {
	if p.SecretShown() {
		return nil, ErrSecretShown
	}
	ctx, cancel := context.WithTimeout(ctx, earlyWait)
	defer cancel()
	var res struct {
		Data string `json:"data"`
	}
	if err := p.s.Call(ctx, "Page.captureScreenshot", map[string]any{"format": "jpeg", "quality": 70, "optimizeForSpeed": true}, &res); err != nil {
		if ctx.Err() != nil {
			return nil, errors.New("the browser drew nothing in time")
		}
		return nil, err
	}
	return base64.StdEncoding.DecodeString(res.Data)
}
