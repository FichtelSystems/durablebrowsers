package tools

import "testing"

// The guard reads the owner's rule narrowed by the app's: a workspace the app narrowed to one host refuses
// the other, on a call and on a stopped request, and the owner's later widening leaves it narrowed.
func TestAddressRulesAreTheNarrowedOnes(t *testing.T) {
	g := newRig(t)
	ws := g.c.WorkspaceID
	layers := func(owner, narrowing string) {
		t.Helper()
		_, err := g.r.store.UpdateWorkspaceLayers(ws, "", func(string, string) (string, string, error) { return owner, narrowing, nil })
		if err != nil {
			t.Fatal(err)
		}
	}
	layers(`{}`, `{"allowedHosts":["shop.test"],"blockedHosts":["ads.shop.test"]}`)
	for url, want := range map[string]string{
		"https://shop.test/":     "",
		"https://other.test/":    whyNotAllowed,
		"https://ads.shop.test/": whyBlocked,
	} {
		if got := g.r.Refused(ws, url); got != want {
			t.Errorf("%s: %q, want %q", url, got, want)
		}
	}
	if res := g.call("browser_navigate", `{"url": "https://other.test/"}`); !res.IsError {
		t.Errorf("a call to the other host was not refused: %+v", res)
	}
	layers(`{"addresses":{"allowedHosts":["shop.test","other.test"]}}`, `{"allowedHosts":["shop.test"]}`)
	if got := g.r.Refused(ws, "https://other.test/"); got != whyNotAllowed {
		t.Errorf("the owner widened, the app's narrowing still holds: %q", got)
	}
	layers(`{}`, `{"allowPrivate":false}`)
	if got := g.r.Refused(ws, "http://localhost:3000/"); got != whyPrivate {
		t.Errorf("private, narrowed off by the app: %q", got)
	}
}
