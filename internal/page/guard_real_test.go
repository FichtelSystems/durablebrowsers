package page

import (
	"context"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/chrome"
	"github.com/FichtelSystems/durablebrowsers/internal/fixture"
)

// guardedPage starts a real browser with a guard of rule (none when rule has no patterns) and one tab attached, and ends the browser with the test.
func guardedPage(t *testing.T, rule Rule) (context.Context, *Page) {
	t.Helper()
	if os.Getenv("DURABLEBROWSERS_REAL_CHROME") == "" {
		t.Skip("set DURABLEBROWSERS_REAL_CHROME=1 to start a real browser")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	b, err := chrome.Launch(chrome.Options{UserDataDir: t.TempDir(), Args: []string{"--host-resolver-rules=MAP rebind.test 127.0.0.1"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close(context.Background()) })
	if err := Guard(ctx, b.Conn, rule); err != nil {
		t.Fatal(err)
	}
	var tg struct {
		TargetID string `json:"targetId"`
	}
	if err := b.Conn.Browser().Call(ctx, "Target.createTarget", map[string]any{"url": "about:blank"}, &tg); err != nil {
		t.Fatal(err)
	}
	p, err := Attach(ctx, b.Conn, tg.TargetID)
	if err != nil {
		t.Fatal(err)
	}
	return ctx, p
}

// What the guard costs a page: one of many pictures, loaded with no guard, with a guard whose patterns it does not match (what every session pays), and with one that stops and lets go every picture (what a page pays that asks the daemon's port of another machine for everything).
func TestRealGuardCost(t *testing.T) {
	if os.Getenv("DURABLEBROWSERS_REAL_CHROME") == "" {
		t.Skip("set DURABLEBROWSERS_REAL_CHROME=1 to start a real browser")
	}
	site := fixture.Start(t)
	u, _ := url.Parse(site.URL)
	var asked atomic.Int64
	pass := func(context.Context, string, string) string { asked.Add(1); return "" }
	load := func(name string, rule Rule) time.Duration {
		var d time.Duration
		t.Run(name, func(t *testing.T) {
			ctx, p := guardedPage(t, rule)
			if _, err := p.Navigate(ctx, site.URL+"/rules/images"); err != nil { // warm
				t.Fatal(err)
			}
			var times []time.Duration
			for range 15 {
				start := time.Now()
				if _, err := p.Navigate(ctx, site.URL+"/rules/images?again="+time.Now().String()); err != nil {
					t.Fatal(err)
				}
				times = append(times, time.Since(start))
			}
			sort.Slice(times, func(i, j int) bool { return times[i] < times[j] })
			d = times[len(times)/2]
			t.Logf("%s: %d pictures in %v (median of 15)", name, fixture.Images, d)
		})
		return d
	}
	none := load("no guard", Rule{})
	other := load("a guard of another port", Rule{Patterns: []string{"*:1/*", "file:*", "chrome:*", "devtools:*"}, Refused: pass})
	// The guard against a regression without a time: a guard whose patterns match nothing on the page stops none of its requests.
	if n := asked.Load(); n != 0 {
		t.Errorf("a guard of another port stopped %d requests", n)
	}
	every := load("a guard that stops every picture", Rule{Patterns: []string{"*:" + u.Port() + "/*"}, Refused: pass})
	t.Logf("per picture: %v with a guard of another port, %v when each is stopped and let go",
		(other-none)/fixture.Images, (every-none)/fixture.Images)
	if asked.Load() < fixture.Images {
		t.Errorf("the guard of every picture was asked %d times", asked.Load())
	}
}

// A page's link, script and frame to a refused address are stopped and the page is told; the call that clicked does not wait for it.
func TestRealGuardStopsAndTells(t *testing.T) {
	site := fixture.Start(t)
	var p *Page
	refused := func(_ context.Context, frameID, address string) string {
		if u, err := url.Parse(address); err != nil || u.Hostname() != "rebind.test" {
			return ""
		}
		if p != nil {
			p.StoppedFrame(frameID, "to rebind.test")
		}
		return "to rebind.test"
	}
	ctx, page := guardedPage(t, Rule{Patterns: []string{"*://rebind.test*"}, Refused: refused})
	p = page
	to := url.QueryEscape("http://rebind.test:1/x")

	if _, err := p.Navigate(ctx, site.URL+"/rules/redirect?to="+to); err == nil || !strings.Contains(err.Error(), "stopped 1 request: to rebind.test") {
		t.Errorf("a redirect: %v", err)
	}
	if _, err := p.Navigate(ctx, site.URL+"/rules/link?to="+to); err != nil {
		t.Fatal(err)
	}
	snap, err := p.Snapshot(ctx, SnapshotOptions{})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if _, _, err := p.Click(ctx, refOf(t, snap, `link "Go there"`)); err != nil {
		t.Fatal(err)
	}
	clicked := time.Since(start)
	start = time.Now()
	_, _, ierr := p.Info(ctx)
	t.Logf("the click took %v, reading the page after it %v (%v)", clicked, time.Since(start), ierr)
	if got := p.TakeStops(); got != "stopped 1 request: to rebind.test" {
		t.Errorf("after the link: %q", got)
	}
	if _, err := p.Navigate(ctx, site.URL+"/rules/frame?to="+to); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	got := ""
	for got == "" && time.Now().Before(deadline) {
		got = p.TakeStops()
		time.Sleep(20 * time.Millisecond)
	}
	if got != "stopped 1 request: to rebind.test" {
		t.Errorf("after the frame: %q", got)
	}
}
