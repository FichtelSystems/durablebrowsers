package page

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// browser_wait: until one condition holds or the caller's time is up.

// waitPause is the time between two checks; a test shortens it.
var waitPause = 100 * time.Millisecond

const (
	// DefaultQuiet, MinQuiet and MaxQuiet bound how long the network must be without a request.
	DefaultQuiet = 500 * time.Millisecond
	MinQuiet     = 100 * time.Millisecond
	MaxQuiet     = 10 * time.Second
	maxPattern   = 200
)

// WaitFor is the one condition of a wait: exactly one field is set.
type WaitFor struct {
	Text  string        // appears on the page
	Gone  string        // is not on the page
	URL   string        // the address contains it, or matches it when it has a *
	Quiet time.Duration // no request for this long and none in flight
	After time.Duration // this much time passed
}

// Check says whether w names one condition and a fitting one.
func (w WaitFor) Check() error {
	n := 0
	for _, set := range []bool{w.Text != "", w.Gone != "", w.URL != "", w.Quiet != 0, w.After != 0} {
		if set {
			n++
		}
	}
	if n != 1 {
		return errors.New("give one of text, gone, url, quiet, time")
	}
	if len(w.URL) > maxPattern || len(w.Text) > maxPattern || len(w.Gone) > maxPattern {
		return fmt.Errorf("a text or an address to wait for is at most %d characters", maxPattern)
	}
	return nil
}

type WaitResult struct {
	Met     bool          // false: the time was up first
	Waited  time.Duration // how long the wait took
	Pending int           // requests still in flight (quiet)
}

// Wait waits for w for at most timeout.
func (p *Page) Wait(ctx context.Context, w WaitFor, timeout time.Duration) (WaitResult, error) {
	if err := w.Check(); err != nil {
		return WaitResult{}, err
	}
	start := time.Now()
	wctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if w.Quiet != 0 {
		if _, err := p.startNetwork(wctx); err != nil && wctx.Err() == nil {
			return WaitResult{}, err
		}
	}
	var res WaitResult
	var last error
	tick := time.NewTicker(waitPause)
	defer tick.Stop()
	for {
		met, err := p.waitCheck(wctx, w, start, &res)
		if err == nil && met {
			res.Met, res.Waited = true, time.Since(start)
			return res, nil
		}
		if err != nil && wctx.Err() == nil {
			last = err
		}
		select {
		case <-wctx.Done():
			res.Waited = time.Since(start)
			if ctx.Err() != nil {
				return res, context.Cause(ctx)
			}
			if last != nil {
				return res, fmt.Errorf("page: wait: %w", last)
			}
			return res, nil
		case <-tick.C:
		}
	}
}

func (p *Page) waitCheck(ctx context.Context, w WaitFor, start time.Time, res *WaitResult) (bool, error) {
	switch {
	case w.After != 0:
		return time.Since(start) >= w.After, nil
	case w.Quiet != 0:
		wt := &p.watch
		wt.mu.Lock()
		defer wt.mu.Unlock()
		res.Pending = len(wt.flying)
		since := max(wt.netAt.UnixNano(), start.UnixNano())
		return res.Pending == 0 && time.Since(time.Unix(0, since)) >= w.Quiet, nil
	case w.URL != "":
		url, _, err := p.Info(ctx)
		if err != nil {
			return false, err
		}
		return AddressMatches(w.URL, url), nil
	}
	needle := w.Text
	if w.Gone != "" {
		needle = w.Gone
	}
	t, err := p.fetch(ctx)
	if err != nil {
		return false, err
	}
	// Not read(): this tree is not what the caller last saw, so Changes still compares with the last answer.
	p.mu.Lock()
	items := p.items(t)
	p.mu.Unlock()
	var b strings.Builder
	collectText(&b, items)
	found := strings.Contains(strings.ToLower(clean(b.String(), 1<<30)), strings.ToLower(clean(needle, maxText)))
	return found == (w.Text != ""), nil
}

// collectText joins the names and values of items, one space apart.
func collectText(b *strings.Builder, items []*item) {
	for _, it := range items {
		b.WriteString(it.name + " " + it.value + " ")
		collectText(b, it.kids)
	}
}

// AddressMatches says whether an address holds pattern, or, when pattern has a * (any run of characters, also none), is wholly matched by it.
func AddressMatches(pattern, addr string) bool {
	pattern, addr = strings.ToLower(pattern), strings.ToLower(addr)
	if !strings.Contains(pattern, "*") {
		return strings.Contains(addr, pattern)
	}
	// Greedy, with one place to go back to: time in len(pattern)*len(addr).
	pi, ai, star, mark := 0, 0, -1, 0
	for ai < len(addr) {
		switch {
		case pi < len(pattern) && pattern[pi] == '*':
			star, mark = pi, ai
			pi++
		case pi < len(pattern) && pattern[pi] == addr[ai]:
			pi++
			ai++
		case star >= 0:
			mark++
			ai, pi = mark, star+1
		default:
			return false
		}
	}
	for pi < len(pattern) && pattern[pi] == '*' {
		pi++
	}
	return pi == len(pattern)
}
