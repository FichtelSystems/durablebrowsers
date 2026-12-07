package host_test

import (
	"context"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/chrome"
	"github.com/FichtelSystems/durablebrowsers/internal/fixture"
	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/page"
)

// A session on a profile whose browser is recycled (recycleAfter 1m, the host's clock turned past it)
// answers its next call in a new browser, on the same page and still signed in: the old browser quit
// and wrote its cookies before the new one started on the folder.
func TestRealRecycleKeepsTheLogin(t *testing.T) {
	if os.Getenv("DURABLEBROWSERS_REAL_CHROME") == "" {
		t.Skip("set DURABLEBROWSERS_REAL_CHROME=1 to start a real browser")
	}
	site := fixture.Start(t)
	var mu sync.Mutex
	var procs []*chrome.Process
	b := setupWith(t, 4, t.TempDir(), func(c *host.Config) {
		c.Launch = func(dir string) (host.Browser, error) {
			p, err := chrome.Launch(chrome.Options{UserDataDir: dir})
			if err != nil {
				return nil, err
			}
			mu.Lock()
			procs = append(procs, p)
			mu.Unlock()
			return realChrome{p}, nil
		}
	})
	b.set(`{"recycleAfter":"1m","retention":{"idleHibernate":"never"}}`)
	x := b.open("a", "mail")
	b.navigate(x.ID, site.URL+"/login/submit?user=dw")
	account := site.URL + "/account"
	if woke, url := b.wake(x.ID); woke || url != account {
		t.Fatalf("after the login: woke %v at %q", woke, url)
	}

	b.later(2 * time.Minute)
	var text, url string
	err := b.h.Call(context.Background(), host.Everywhere(), x.ID, "browser_snapshot", b.session(x.ID).By, func(ctx context.Context, p *page.Page, seen host.Seen) error {
		if !seen.Woke {
			t.Error("the call after the recycle does not say the page was loaded again")
		}
		url, _, _ = p.Info(ctx)
		snap, err := p.Snapshot(ctx, page.SnapshotOptions{})
		text = snap.Text
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	n := len(procs)
	first := procs[0]
	mu.Unlock()
	if n != 2 {
		t.Fatalf("%d browsers: the runtime was not recycled", n)
	}
	select {
	case <-first.Exited():
	default:
		t.Error("the old browser still runs")
	}
	if url != account || !strings.Contains(text, "Signed in as dw") {
		t.Errorf("after the recycle at %q:\n%s", url, text)
	}
	if !b.hasEvent(x.ID, "recycled: the browser ran for its 1m") {
		t.Error("no event of the recycle")
	}
	if v := first.Version(); v == "" {
		t.Error("the browser did not say its version")
	}
}

// A session without a profile signed in by a cookie stays signed in when its context in the shared
// browser is recycled: the cookies are carried into the new context.
func TestRealRecycleKeepsTheCookies(t *testing.T) {
	if os.Getenv("DURABLEBROWSERS_REAL_CHROME") == "" {
		t.Skip("set DURABLEBROWSERS_REAL_CHROME=1 to start a real browser")
	}
	site := fixture.Start(t)
	var mu sync.Mutex
	var procs []*chrome.Process
	b := setupWith(t, 4, t.TempDir(), func(c *host.Config) {
		c.Launch = func(dir string) (host.Browser, error) {
			p, err := chrome.Launch(chrome.Options{UserDataDir: dir})
			if err != nil {
				return nil, err
			}
			mu.Lock()
			procs = append(procs, p)
			mu.Unlock()
			return realChrome{p}, nil
		}
	})
	b.set(`{"recycleAfter":"1m","retention":{"idleHibernate":"never"}}`)
	x := b.open("a", "")
	b.navigate(x.ID, site.URL+"/login/submit?user=dw")

	b.later(2 * time.Minute)
	var text, url string
	var seen host.Seen
	err := b.h.Call(context.Background(), host.Everywhere(), x.ID, "browser_snapshot", b.session(x.ID).By, func(ctx context.Context, p *page.Page, s host.Seen) error {
		seen = s
		url, _, _ = p.Info(ctx)
		snap, err := p.Snapshot(ctx, page.SnapshotOptions{})
		text = snap.Text
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	n := len(procs)
	mu.Unlock()
	if n != 2 || !seen.Woke || !strings.Contains(seen.Recycled, "its cookies were kept") {
		t.Fatalf("%d browsers; the call saw %+v", n, seen)
	}
	if url != site.URL+"/account" || !strings.Contains(text, "Signed in as dw") {
		t.Errorf("after the recycle at %q:\n%s", url, text)
	}
}
