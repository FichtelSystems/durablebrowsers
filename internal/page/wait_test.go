package page

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
)

func quickWait(t *testing.T) {
	t.Helper()
	old := waitPause
	waitPause = 5 * time.Millisecond
	t.Cleanup(func() { waitPause = old })
}

func waitPage(lines ...string) []map[string]any {
	var kids []dn
	for _, l := range lines {
		kids = append(kids, dtext(l))
	}
	return dnodes(dnode("RootWebArea", "Page", dnode("paragraph", "", kids...)))
}

func TestWaitTextAppearsWhenItDoes(t *testing.T) {
	quickWait(t)
	ctx, b, p := fakePage(t, cdptest.NoFrame)
	b.SetTree(waitPage("Loading"))
	go func() {
		time.Sleep(150 * time.Millisecond)
		b.SetTree(waitPage("Loading", "Order Placed"))
	}()
	r, err := p.Wait(ctx, WaitFor{Text: "order placed"}, 5*time.Second)
	if err != nil || !r.Met {
		t.Fatalf("%+v, %v", r, err)
	}
	if r.Waited < 140*time.Millisecond || r.Waited > 2*time.Second {
		t.Errorf("waited %v", r.Waited)
	}
}

func TestWaitTextGone(t *testing.T) {
	quickWait(t)
	ctx, b, p := fakePage(t, cdptest.NoFrame)
	b.SetTree(waitPage("Loading"))
	go func() {
		time.Sleep(100 * time.Millisecond)
		b.SetTree(waitPage("Done"))
	}()
	r, err := p.Wait(ctx, WaitFor{Gone: "Loading"}, 5*time.Second)
	if err != nil || !r.Met || r.Waited < 90*time.Millisecond {
		t.Fatalf("%+v, %v", r, err)
	}
	// A text that is not there is gone at once.
	if r, err = p.Wait(ctx, WaitFor{Gone: "never was"}, 5*time.Second); err != nil || !r.Met || r.Waited > time.Second {
		t.Fatalf("%+v, %v", r, err)
	}
}

func TestWaitTimesOutWithoutAnError(t *testing.T) {
	quickWait(t)
	ctx, b, p := fakePage(t, cdptest.NoFrame)
	b.SetTree(waitPage("Loading"))
	r, err := p.Wait(ctx, WaitFor{Text: "never"}, 120*time.Millisecond)
	if err != nil || r.Met || r.Waited < 100*time.Millisecond || r.Waited > 2*time.Second {
		t.Fatalf("%+v, %v", r, err)
	}
}

func TestWaitAddress(t *testing.T) {
	quickWait(t)
	ctx, b, p := fakePage(t, cdptest.NoFrame)
	// The wait can be met before the navigation returns: the test waits for the navigation too, so that it never reports after the test ended.
	navigated := make(chan error, 1)
	go func() {
		time.Sleep(80 * time.Millisecond)
		_, err := p.Navigate(ctx, "https://shop.test/checkout/done?x=1")
		navigated <- err
	}()
	_ = b
	r, err := p.Wait(ctx, WaitFor{URL: "*/checkout/*"}, 5*time.Second)
	if err != nil || !r.Met {
		t.Fatalf("%+v, %v", r, err)
	}
	if err := <-navigated; err != nil {
		t.Error(err)
	}
}

func TestAddressMatches(t *testing.T) {
	for _, c := range []struct {
		pattern, addr string
		want          bool
	}{
		{"checkout", "https://shop.test/Checkout/1", true},
		{"/cart", "https://shop.test/checkout", false},
		{"https://shop.test/*", "https://shop.test/a/b?c", true},
		{"*/done", "https://shop.test/a/done", true},
		{"*/done", "https://shop.test/a/done/more", false},
		{"https://*.test/*/done*", "https://shop.test/a/done?x", true},
		{"a*b*c", "abxc", true},
		{"a*b*c", "acb", false},
		{"*", "", true},
		{"**x", "x", true},
	} {
		if got := AddressMatches(c.pattern, c.addr); got != c.want {
			t.Errorf("%q on %q: %v", c.pattern, c.addr, got)
		}
	}
	// A pattern full of stars is not a way to make the daemon work long.
	start := time.Now()
	AddressMatches("*a*a*a*a*a*a*a*a*a*a*b", string(make([]byte, 5000)))
	if time.Since(start) > time.Second {
		t.Error("the match took long")
	}
}

func TestWaitTime(t *testing.T) {
	quickWait(t)
	ctx, _, p := fakePage(t, cdptest.NoFrame)
	r, err := p.Wait(ctx, WaitFor{After: 150 * time.Millisecond}, 5*time.Second)
	if err != nil || !r.Met || r.Waited < 150*time.Millisecond || r.Waited > 2*time.Second {
		t.Fatalf("%+v, %v", r, err)
	}
}

func TestWaitQuietNetwork(t *testing.T) {
	quickWait(t)
	ctx, b, p := fakePage(t, cdptest.NoFrame)
	// A request in flight holds the quiet off, for as long as it lasts.
	started := make(chan struct{})
	go func() {
		<-started
		b.NetStart("T0", "1", "GET", "https://shop.test/slow", "XHR")
		time.Sleep(200 * time.Millisecond)
		b.NetFinished("T0", "1", 10)
	}()
	// The first check enables the domain: a request begun after it is seen.
	go func() {
		for i := 0; i < 500 && !b.Enabled("T0", "Network"); i++ {
			time.Sleep(2 * time.Millisecond)
		}
		close(started)
	}()
	r, err := p.Wait(ctx, WaitFor{Quiet: 100 * time.Millisecond}, 5*time.Second)
	if err != nil || !r.Met {
		t.Fatalf("%+v, %v", r, err)
	}
	if r.Waited < 280*time.Millisecond {
		t.Errorf("answered after %v: the request ended after 200 ms, and 100 ms of quiet follow", r.Waited)
	}
	if n := countCalls(b, "Network.enable"); n != 1 {
		t.Errorf("Network.enable sent %d times", n)
	}
	// Used again, or after browser_network, the domain is not enabled twice.
	if _, err := p.Network(ctx, NetworkQuery{}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Wait(ctx, WaitFor{Quiet: MinQuiet}, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	if n := countCalls(b, "Network.enable"); n != 1 {
		t.Errorf("Network.enable sent %d times", n)
	}
}

func TestWaitQuietTimesOutWhileARequestHangs(t *testing.T) {
	quickWait(t)
	ctx, b, p := fakePage(t, cdptest.NoFrame)
	go func() {
		for i := 0; i < 500 && !b.Enabled("T0", "Network"); i++ {
			time.Sleep(2 * time.Millisecond)
		}
		b.NetStart("T0", "1", "GET", "https://shop.test/stream", "Fetch")
	}()
	r, err := p.Wait(ctx, WaitFor{Quiet: MinQuiet}, 400*time.Millisecond)
	if err != nil || r.Met || r.Pending != 1 {
		t.Fatalf("%+v, %v", r, err)
	}
}

func TestWaitEndsWithItsContext(t *testing.T) {
	quickWait(t)
	ctx, _, p := fakePage(t, cdptest.NoFrame)
	cctx, cancel := context.WithCancelCause(ctx)
	errClosed := errors.New("closed")
	go func() {
		time.Sleep(60 * time.Millisecond)
		cancel(errClosed)
	}()
	start := time.Now()
	_, err := p.Wait(cctx, WaitFor{Text: "never"}, 10*time.Second)
	if !errors.Is(err, errClosed) || time.Since(start) > 2*time.Second {
		t.Fatalf("%v after %v", err, time.Since(start))
	}
}

func TestWaitDoesNotTouchWhatChangesCompareWith(t *testing.T) {
	quickWait(t)
	ctx, b, p := fakePage(t, cdptest.NoFrame)
	b.SetTree(waitPage("one"))
	snap(t, ctx, p, SnapshotOptions{})
	b.SetTree(waitPage("one", "two"))
	if r, err := p.Wait(ctx, WaitFor{Text: "two"}, 5*time.Second); err != nil || !r.Met {
		t.Fatalf("%+v, %v", r, err)
	}
	c, err := p.Changes(ctx)
	if err != nil || !contains(c.Text, "one two") {
		t.Errorf("%q, %v", c.Text, err)
	}
}

func TestWaitCheck(t *testing.T) {
	for _, w := range []WaitFor{{}, {Text: "a", Gone: "b"}, {URL: "x", After: time.Second}} {
		if w.Check() == nil {
			t.Errorf("%+v is more or less than one condition", w)
		}
	}
	if (WaitFor{Quiet: time.Second}).Check() != nil {
		t.Error("one condition")
	}
}

func countCalls(b *cdptest.Browser, method string) int {
	n := 0
	for _, c := range b.Calls() {
		if c == method {
			n++
		}
	}
	return n
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
