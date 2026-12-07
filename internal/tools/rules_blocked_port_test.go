package tools

import (
	"slices"
	"testing"
	"time"
)

// A host:port (or a range of ports) of addresses.blockedHosts is refused for every request a page makes to
// it, not only for a navigation.
func TestBlockedHostPortIsRefusedForRedirectsAndForms(t *testing.T) {
	g := newRig(t)
	g.r.Self = []string{"127.0.0.1:4331"}
	for _, p := range []string{"http://*", "https://*", "ws://*", "wss://*"} {
		if !slices.Contains(g.r.Patterns(), p) {
			t.Errorf("the patterns lack %q: a blocked host:port would not be stopped when a page reaches it by a redirect or a form: %q", p, g.r.Patterns())
		}
	}
	g.setSettings(`{"addresses":{"allowedHosts":["shop.test","127.0.0.1:5000-5300"],"blockedHosts":["127.0.0.1:5173-5199","localhost:4300"]}}`)
	g.call("browser_navigate", `{"url": "https://shop.test/"}`)
	b := g.browser()
	tab := g.tab()
	stopped := func(u string) bool {
		t.Helper()
		before := len(b.Stopped())
		b.Request(tab.ID, u)
		deadline := time.Now().Add(5 * time.Second)
		for b.Waiting() != 0 && time.Now().Before(deadline) {
			time.Sleep(5 * time.Millisecond)
		}
		return len(b.Stopped()) > before
	}
	for _, u := range []string{
		"http://127.0.0.1:5173/admin", "http://127.0.0.1:5199/post", "http://127.0.0.1:5180/", "http://[::ffff:7f00:1]:5180/",
		"http://localhost:4300/", "http://LOCALHOST:4300/x",
	} {
		if !stopped(u) {
			t.Errorf("a request to %s was not refused", u)
		}
	}
	for _, u := range []string{"http://127.0.0.1:5172/", "http://127.0.0.1:5200/", "http://127.0.0.1:5250/"} {
		if stopped(u) {
			t.Errorf("a request to %s, allowed and outside the blocked range, was refused", u)
		}
	}
	if !stopped("http://localhost:4301/") {
		t.Error("a request to a host that is not allowed was not refused")
	}
	if got := g.r.Refused(g.c.WorkspaceID, "http://127.0.0.1:5180/"); got != whyBlocked {
		t.Errorf("the reason: %q", got)
	}
}
