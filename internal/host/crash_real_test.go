package host_test

import (
	"context"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp"
	"github.com/FichtelSystems/durablebrowsers/internal/chrome"
	"github.com/FichtelSystems/durablebrowsers/internal/fixture"
	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

type realChrome struct{ *chrome.Process }

func (b realChrome) CDP() *cdp.Conn { return b.Process.Conn }

// chrome://crash in one session of the shared browser, sent by the test on a DevTools session of its
// own and not by a tool, puts that session to rest and leaves the other one live; the crashed one
// wakes on its page at its next call, in the same browser.
func TestRealCrashedTabInTheSharedBrowser(t *testing.T) {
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
	x := b.open("a", "")
	y := b.open("b", "")
	b.navigate(x.ID, site.URL+"/list/1")
	b.navigate(y.ID, site.URL+"/list/2")
	mu.Lock()
	if len(procs) != 1 {
		mu.Unlock()
		t.Fatalf("%d browsers for two sessions without a profile", len(procs))
	}
	conn := procs[0].Conn
	mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var at struct {
		SessionID string `json:"sessionId"`
	}
	if err := conn.Browser().Call(ctx, "Target.attachToTarget", map[string]any{"targetId": b.targetOf(x.ID), "flatten": true}, &at); err != nil {
		t.Fatal(err)
	}
	defer conn.Forget(at.SessionID)
	nctx, ncancel := context.WithTimeout(ctx, 3*time.Second)
	_ = conn.Session(at.SessionID).Call(nctx, "Page.navigate", map[string]any{"url": "chrome://crash"}, nil)
	ncancel()

	if got := b.waitState(x.ID, store.StateHibernated); got.Reason != "its tab crashed" {
		t.Errorf("the crashed session: %+v", got)
	}
	if got := b.session(y.ID); got.State != store.StateLive {
		t.Errorf("the other session: %+v", got)
	}
	if woke, url := b.wake(y.ID); woke || url != site.URL+"/list/2" {
		t.Errorf("the other session's call: woke %v at %q", woke, url)
	}
	if woke, url := b.wake(x.ID); !woke || url != site.URL+"/list/1" {
		t.Errorf("the crashed session's next call: woke %v at %q", woke, url)
	}
	mu.Lock()
	n := len(procs)
	mu.Unlock()
	if n != 1 {
		t.Errorf("%d browsers: the crash of a tab started another", n)
	}
}
