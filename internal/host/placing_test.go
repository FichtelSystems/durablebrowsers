package host

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

type strictRule struct{}

func (strictRule) Patterns() []string { return []string{"https://*"} }
func (strictRule) Refused(ws, url string) string {
	if ws == "strict" {
		return "refused by strict"
	}
	return ""
}

func placingHost(t *testing.T) (*Host, *cdptest.Browser) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	h, err := New(Config{Store: st, DataDir: dir, Addresses: strictRule{}, Launch: func(string) (Browser, error) { return cdptest.New(), nil }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.Shutdown(); st.Close() })
	return h, cdptest.New()
}

func newTab(t *testing.T, b *cdptest.Browser) (contextID, frameID string) {
	t.Helper()
	root := b.CDP().Browser()
	var c struct {
		ID string `json:"browserContextId"`
	}
	if err := root.Call(context.Background(), "Target.createBrowserContext", nil, &c); err != nil {
		t.Fatal(err)
	}
	var tg struct {
		ID string `json:"targetId"`
	}
	if err := root.Call(context.Background(), "Target.createTarget", map[string]any{"url": "about:blank", "browserContextId": c.ID}, &tg); err != nil {
		t.Fatal(err)
	}
	return c.ID, tg.ID
}

func TestRequestOfASessionBeingWokenIsItsOwn(t *testing.T) {
	h, b := placingHost(t)
	ctxA, frameA := newTab(t, b)
	h.ctxs.add(ctxA, b, "strict", "s_a")
	ctxB, _ := newTab(t, b)
	h.ctxs.add(ctxB, b, "loose", "s_b")
	o := h.sharedOf(b)(context.Background(), frameA)
	if !slices.Equal(o.workspaces, []string{"strict"}) || o.sessionID != "s_a" {
		t.Fatalf("placed as %+v", o)
	}
	if why := o.refused(strictRule{}, "https://x.test/"); why == "" {
		t.Error("the woken session's own rule did not hold")
	}
	h.ctxs.drop(b, ctxA)
	if o := h.sharedOf(b)(context.Background(), frameA); !slices.Equal(o.workspaces, []string{"loose"}) {
		t.Errorf("after the dispose: %+v", o)
	}
}

// A frame that cannot be placed is held to every workspace in the browser, the strictest first, and
// with none in it the request is refused: never the defaults.
func TestUnplacedFrameGetsTheStrictestRule(t *testing.T) {
	h, b := placingHost(t)
	of := h.sharedOf(b)

	nobody := of(context.Background(), "")
	if why := nobody.refused(strictRule{}, "https://x.test/"); why != whyUnplaced {
		t.Errorf("a request in a browser with no session: %q", why)
	}
	if why := of(context.Background(), "UNKNOWN").refused(strictRule{}, "https://x.test/"); why != whyUnplaced {
		t.Errorf("an unknown frame in a browser with no session: %q", why)
	}

	ctxA, _ := newTab(t, b)
	h.ctxs.add(ctxA, b, "strict", "s_a")
	ctxB, _ := newTab(t, b)
	h.ctxs.add(ctxB, b, "loose", "s_b")
	for _, frame := range []string{"", "NOT-ATTACHED-YET", "T-NOT-A-TARGET"} {
		o := of(context.Background(), frame)
		if len(o.workspaces) != 2 {
			t.Fatalf("frame %q is held to %v", frame, o.workspaces)
		}
		if why := o.refused(strictRule{}, "https://x.test/"); why != "refused by strict" {
			t.Errorf("frame %q with a strict and a loose workspace: %q", frame, why)
		}
	}
	h.ctxs.drop(b, ctxA)
	if why := of(context.Background(), "NOT-ATTACHED-YET").refused(strictRule{}, "https://x.test/"); why != "" {
		t.Errorf("an unplaced frame with only the loose workspace: %q", why)
	}
}

// With several shared browsers each guard places by its own contexts: a frame is never held to a
// workspace that has a session only in another browser, and a context of another browser does not
// place a frame.
func TestEachSharedBrowserPlacesByItsOwnContexts(t *testing.T) {
	h, one := placingHost(t)
	two := cdptest.New()
	ctxA, frameA := newTab(t, one)
	h.ctxs.add(ctxA, one, "strict", "s_a")
	ctxB, _ := newTab(t, two)
	h.ctxs.add(ctxB, two, "loose", "s_b")
	if o := h.sharedOf(one)(context.Background(), frameA); o.sessionID != "s_a" {
		t.Fatalf("in its own browser: %+v", o)
	}
	if got := h.ctxs.workspacesOf(two); !slices.Equal(got, []string{"loose"}) {
		t.Fatalf("the second browser's workspaces: %v", got)
	}
	if o := h.sharedOf(two)(context.Background(), "NOT-ATTACHED-YET"); !slices.Equal(o.workspaces, []string{"loose"}) {
		t.Errorf("an unplaced frame of the second browser is held to %v", o.workspaces)
	}
	h.ctxs.dropBrowser(one)
	if _, ok := h.ctxs.find(one, ctxA); ok {
		t.Error("the contexts of an ended browser are still placed")
	}
	if _, ok := h.ctxs.find(two, ctxB); !ok {
		t.Error("the end of one browser forgot the other's contexts")
	}
}
