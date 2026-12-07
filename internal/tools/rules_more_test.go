package tools

import "testing"

// Rules that cannot be read refuse; they never fall back to the defaults, which are the loosest.
func TestRulesThatCannotBeReadRefuse(t *testing.T) {
	g := newRig(t)
	if got := g.r.Refused("ws_deleted", "https://example.com/"); got != whyUnreadable {
		t.Errorf("a workspace that is gone: %q", got)
	}
	if got := g.r.Refused(g.c.WorkspaceID, "https://example.com/"); got != "" {
		t.Errorf("a workspace that is there: %q", got)
	}
	g.r.store.Close()
	if got := g.r.Refused(g.c.WorkspaceID, "https://example.com/"); got != whyUnreadable {
		t.Errorf("a store that fails: %q", got)
	}
}

// More of what is never a public name or address.
func TestMetadataAndPrivateNames(t *testing.T) {
	g := newRig(t)
	ws := g.c.WorkspaceID
	for _, u := range []string{
		"http://169.254.170.2/v2/credentials", "http://100.100.100.200/latest/meta-data/",
		"http://metadata.google.internal/computeMetadata/v1/", "http://metadata/", "http://METADATA.google.internal./x",
		"http://[::ffff:169.254.170.2]/",
	} {
		if got := g.r.Refused(ws, u); got != whyMetadata {
			t.Errorf("%s: %q", u, got)
		}
	}
	g.setSettings(`{"addresses":{"allowPrivate":false}}`)
	for _, u := range []string{"http://intranet/", "http://printer.local/", "http://db.internal:5432/", "http://nas.lan/", "http://x.home.arpa/"} {
		if got := g.r.Refused(ws, u); got != whyPrivate {
			t.Errorf("%s with the switch off: %q", u, got)
		}
	}
	for _, u := range []string{"https://example.com/", "https://internal.example.com/", "https://locality.test/"} {
		if got := g.r.Refused(ws, u); got != "" {
			t.Errorf("%s: %q", u, got)
		}
	}
	// A call opens http and https; a page's web sockets are the guard's.
	for _, u := range []string{"ws://example.com/s", "wss://example.com/s", "ws:foo"} {
		if res := g.call("browser_navigate", `{"url": "`+u+`"}`); !res.IsError {
			t.Errorf("a call to %s was not refused: %+v", u, res)
		}
	}
	if got := g.r.Refused(ws, "wss://example.com/s"); got != "" {
		t.Errorf("the guard on a web socket: %q", got)
	}
	if got := g.r.Refused(ws, "ws:foo"); got == "" {
		t.Error("a web socket address without a host passed")
	}
}
