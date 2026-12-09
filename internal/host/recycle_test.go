package host_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
	"github.com/FichtelSystems/durablebrowsers/internal/chrome"
	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/page"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

const noIdle = `{"recycleAfter":"1h","retention":{"idleHibernate":"never"}}`

// versioned is a fake browser that says which version it runs, as a chrome.Process does.
type versioned struct {
	*browser
	v string
}

func (v versioned) Version() string { return v.v }

type versions struct {
	mu                 sync.Mutex
	running, installed string
	pending            bool
	// mod is the binary's time: a swap renames a new one into place, staging puts it beside.
	mod time.Time
}

// stage is an update the installer could not swap in: new_chrome.exe beside chrome.exe.
func (v *versions) stage(installed string) {
	v.mu.Lock()
	v.installed, v.pending = installed, true
	v.mu.Unlock()
}

func (v *versions) set(running, installed string) {
	v.mu.Lock()
	v.running, v.installed, v.pending = running, installed, false
	v.mod = v.mod.Add(time.Second)
	v.mu.Unlock()
}

func (v *versions) tune(c *host.Config) {
	launch := c.Launch
	c.Launch = func(dir string) (host.Browser, error) {
		hb, err := launch(dir)
		if err != nil {
			return nil, err
		}
		v.mu.Lock()
		defer v.mu.Unlock()
		return versioned{hb.(*browser), v.running}, nil
	}
	c.Installed = func(string) chrome.Install {
		v.mu.Lock()
		defer v.mu.Unlock()
		return chrome.Install{Version: v.installed, Pending: v.pending, Mod: v.mod}
	}
}

func (b *bench) count() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.browsers)
}

func (b *bench) browser(i int) *browser {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.browsers[i]
}

func (b *bench) hasEvent(id, prefix string) bool {
	b.t.Helper()
	events, err := b.st.Events(id, 50)
	if err != nil {
		b.t.Fatal(err)
	}
	for _, e := range events {
		if strings.HasPrefix(e.Text, prefix) {
			return true
		}
	}
	return false
}

func contexts(fb *browser) int {
	n := 0
	for _, c := range fb.Calls() {
		if c == "Target.createBrowserContext" {
			n++
		}
	}
	return n
}

func asked(fb *browser) bool {
	select {
	case <-fb.Exited():
		return true
	default:
		return false
	}
}

func TestOldRuntimeIsReplacedBetweenCalls(t *testing.T) {
	b := setup(t, 4)
	b.set(noIdle)
	x := b.open("a", "gitlab")
	b.navigate(x.ID, "https://a.test/inbox")
	first := b.last()
	first.Edit("T0", func(tab *cdptest.Tab) { tab.ScrollY, tab.Storage = 300, token })

	entered, release := make(chan struct{}), make(chan struct{})
	called := make(chan error, 1)
	go func() {
		called <- b.h.Do(context.Background(), host.Everywhere(), x.ID, "browser_wait", func(ctx context.Context, p *page.Page, woke bool) error {
			close(entered)
			<-release
			if woke {
				t.Error("the running call says it woke")
			}
			_, _, err := p.Info(ctx)
			return err
		})
	}()
	<-entered
	b.later(2 * time.Hour)
	close(release)
	if err := within(t, "the call that ran", called); err != nil {
		t.Fatalf("the call that ran while the runtime grew old: %v", err)
	}
	if b.count() != 1 || asked(first) {
		t.Fatalf("the runtime was replaced during the call: %d browsers, the first ended %v", b.count(), asked(first))
	}

	seen := b.call(x.ID)
	if !seen.Woke || seen.Slept != 0 {
		t.Errorf("the call after the recycle saw %+v", seen)
	}
	if b.count() != 2 || !asked(first) {
		t.Fatalf("not recycled: %d browsers, the first ended %v", b.count(), asked(first))
	}
	select {
	case c := <-first.asked:
		if c.err != nil || !c.deadline {
			t.Errorf("the old browser was asked to quit on a context that is %v, with a deadline: %v", c.err, c.deadline)
		}
	default:
		t.Error("the old browser was killed, not asked to quit")
	}
	if tab, ok := b.last().TabAt("https://a.test/inbox"); !ok || tab.ScrollY != 300 || !slices.Equal(tab.Storage, token) {
		t.Errorf("the new runtime is at %+v (found %v)", tab, ok)
	}
	if got := b.session(x.ID); got.State != store.StateLive || got.Reason != "" || got.URL != "https://a.test/inbox" {
		t.Errorf("after the recycle: %+v", got)
	}
	if b.saved(x.ID) != nil {
		t.Error("the tab is still saved after the recycle loaded it")
	}
	if !b.hasEvent(x.ID, "recycled: the browser ran for its 1h") || !b.hasEvent(x.ID, "woke in a new browser") {
		t.Errorf("no event of the recycle")
	}

	if seen := b.call(x.ID); seen.Woke || b.count() != 2 {
		t.Errorf("a young runtime was recycled: %+v, %d browsers", seen, b.count())
	}
}

func TestSharedBrowserDrains(t *testing.T) {
	b := setup(t, 6)
	b.set(noIdle)
	x := b.open("a", "")
	y := b.open("b", "")
	b.navigate(x.ID, "https://a.test/x")
	b.navigate(y.ID, "https://a.test/y")
	old := b.last()
	if b.count() != 1 {
		t.Fatalf("%d browsers for two sessions without a profile", b.count())
	}
	old.Edit(b.targetOf(x.ID), func(tab *cdptest.Tab) { tab.ScrollY, tab.Storage = 120, token })

	b.later(2 * time.Hour)
	z := b.open("c", "")
	if b.count() != 2 {
		t.Fatalf("%d browsers: the new session did not get a fresh one", b.count())
	}
	fresh := b.last()
	if asked(old) || b.h.DrainingBrowsers() != 1 {
		t.Fatalf("the old browser ended %v, %d drain", asked(old), b.h.DrainingBrowsers())
	}
	if contexts(old) != 2 || contexts(fresh) != 1 {
		t.Fatalf("contexts: old %d, fresh %d", contexts(old), contexts(fresh))
	}

	if seen := b.call(x.ID); !seen.Woke {
		t.Errorf("the session that moved saw %+v", seen)
	}
	if tab, ok := fresh.TabAt("https://a.test/x"); !ok || tab.ScrollY != 120 || !slices.Equal(tab.Storage, token) {
		t.Errorf("the session that moved is at %+v (found %v)", tab, ok)
	}
	if asked(old) {
		t.Fatal("the old browser ended while a session was still in it")
	}
	if !b.hasEvent(x.ID, "recycled: the browser ran for its 1h") {
		t.Error("no event of the recycle")
	}
	w := b.open("d", "")
	if contexts(old) != 2 || contexts(fresh) != 3 || b.count() != 2 {
		t.Fatalf("contexts: old %d, fresh %d; %d browsers", contexts(old), contexts(fresh), b.count())
	}

	if err := b.h.Close(host.Everywhere(), y.ID, false, "done"); err != nil {
		t.Fatal(err)
	}
	if !asked(old) {
		t.Fatal("the drained browser lives on after its last session closed")
	}
	if b.h.DrainingBrowsers() != 0 {
		t.Errorf("%d browsers drain", b.h.DrainingBrowsers())
	}
	if contexts(old) != 2 {
		t.Errorf("%d contexts were made in the drained browser", contexts(old))
	}
	for _, id := range []string{x.ID, z.ID, w.ID} {
		if seen := b.call(id); seen.Woke {
			t.Errorf("%s woke again in the fresh browser", id)
		}
	}
	if asked(fresh) || b.count() != 2 {
		t.Errorf("the fresh browser ended %v; %d browsers", asked(fresh), b.count())
	}
}

func TestNewerBinaryRecycles(t *testing.T) {
	var v versions
	v.set("126.0.0.0", "126.0.0.0")
	b := setupWith(t, 4, t.TempDir(), v.tune)
	b.set(`{"retention":{"idleHibernate":"never"}}`)
	x := b.open("a", "gitlab")
	b.navigate(x.ID, "https://a.test/inbox")
	b.last().Edit("T0", func(tab *cdptest.Tab) { tab.Storage = token })

	v.set("127.0.0.0", "127.0.0.0")
	b.later(time.Minute)
	if seen := b.call(x.ID); !seen.Woke || b.count() != 2 {
		t.Fatalf("not recycled for the newer binary: %+v, %d browsers", seen, b.count())
	}
	if !b.hasEvent(x.ID, "recycled: a newer browser is installed (127.0.0.0, it ran 126.0.0.0)") {
		t.Error("no event of the recycle with its reason")
	}
	if tab, ok := b.last().TabAt("https://a.test/inbox"); !ok || !slices.Equal(tab.Storage, token) {
		t.Errorf("the new runtime is at %+v (found %v)", tab, ok)
	}
	b.later(time.Minute)
	if seen := b.call(x.ID); seen.Woke || b.count() != 2 {
		t.Fatalf("a runtime of the installed version was recycled: %d browsers", b.count())
	}

	// 128 is staged, but a browser started now still runs 127 (the update waits for the owner's Chrome to
	// end): one recycle, not one per call.
	v.set("127.0.0.0", "128.0.0.0")
	b.later(time.Minute)
	if seen := b.call(x.ID); !seen.Woke || b.count() != 3 {
		t.Fatalf("not recycled for 128: %d browsers", b.count())
	}
	b.later(time.Minute)
	if seen := b.call(x.ID); seen.Woke || b.count() != 3 {
		t.Errorf("recycled again for an install that did not change: %d browsers", b.count())
	}

	// 129 as Chrome's installer leaves it while a Chrome of the install runs: new_chrome.exe beside the
	// binary. A browser started now runs 128 still, so nothing is replaced until the swap.
	v.set("128.0.0.0", "128.0.0.0")
	b.later(time.Minute)
	if seen := b.call(x.ID); !seen.Woke || b.count() != 4 {
		t.Fatalf("not recycled for 128 once it was swapped in: %d browsers", b.count())
	}
	v.stage("129.0.0.0")
	for range 2 {
		b.later(time.Minute)
		if seen := b.call(x.ID); seen.Woke || b.count() != 4 {
			t.Fatalf("recycled for an update that waits to be swapped in: %d browsers", b.count())
		}
	}
	v.set("129.0.0.0", "129.0.0.0")
	b.later(time.Minute)
	if seen := b.call(x.ID); !seen.Woke || b.count() != 5 {
		t.Fatalf("not recycled once 129 was swapped in: %d browsers", b.count())
	}
	if !b.hasEvent(x.ID, "recycled: a newer browser is installed (129.0.0.0, it ran 128.0.0.0)") {
		t.Error("no event of the recycle for 129")
	}
}

func TestRecycleThatDoesNotStart(t *testing.T) {
	b := setup(t, 4)
	b.set(noIdle)
	x := b.open("a", "")
	b.navigate(x.ID, "https://a.test/x")
	b.last().Edit(b.targetOf(x.ID), func(tab *cdptest.Tab) { tab.Storage = token })
	b.later(2 * time.Hour)

	b.setBefore(func(string) error { return errors.New("no answer on the pipe") })
	err := b.h.Do(context.Background(), host.Everywhere(), x.ID, "", func(context.Context, *page.Page, bool) error { return nil })
	if err == nil {
		t.Fatal("a call whose new browser did not start succeeded")
	}
	if got := b.session(x.ID); got.State == store.StateLive || got.State == store.StateClosed {
		t.Fatalf("after a recycle that did not start: %s (%s)", got.State, got.Reason)
	}
	if b.saved(x.ID) == nil {
		t.Fatal("the recycle that did not start lost the tab")
	}
	b.setBefore(nil)
	if seen := b.call(x.ID); !seen.Woke {
		t.Errorf("the next call saw %+v", seen)
	}
	if tab, ok := b.last().TabAt("https://a.test/x"); !ok || !slices.Equal(tab.Storage, token) {
		t.Errorf("woke at %+v (found %v)", tab, ok)
	}
}

func TestShutdownEndsADrainingBrowser(t *testing.T) {
	b := setup(t, 4)
	b.set(noIdle)
	x := b.open("a", "")
	old := b.last()
	b.later(2 * time.Hour)
	b.open("b", "")
	if b.h.DrainingBrowsers() != 1 || asked(old) {
		t.Fatalf("%d drain, the old ended %v", b.h.DrainingBrowsers(), asked(old))
	}
	b.h.Shutdown()
	if !asked(old) || b.h.DrainingBrowsers() != 0 {
		t.Errorf("after the stop the drained browser ended %v, %d drain", asked(old), b.h.DrainingBrowsers())
	}
	if state, _ := b.state(x.ID); state != store.StateClosed {
		t.Errorf("the session in it after the stop: %s", state)
	}
}
