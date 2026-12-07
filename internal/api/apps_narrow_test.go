package api_test

import (
	"encoding/json"
	"strings"
	"testing"
)

// An app narrows the address rules of its workspace to one host and may not widen them; the guard of a
// session reads the rule that results, and the owner's later change composes with the app's narrowing.
func TestAppNarrowsAddressRules(t *testing.T) {
	d := start(t, t.TempDir(), false)
	app := d.appKey("softpipe", nil)
	ws := d.workspace(app.Secret, "shop")
	path := "/api/v1/workspaces/" + ws.ID
	patch := func(auth, body string) (int, string) {
		t.Helper()
		var out struct{ Error struct{ Message string } }
		code := d.call("PATCH", path, auth, json.RawMessage(body), &out)
		return code, out.Error.Message
	}
	type detail struct {
		Settings struct {
			Addresses struct{ AllowedHosts, BlockedHosts []string }
		}
		Set struct {
			Addresses *struct{ AllowedHosts []string }
		}
	}
	read := func() detail {
		t.Helper()
		var got detail
		d.call("GET", path, app.Secret, nil, &got)
		return got
	}

	// The owner allows any host, so the app may set one.
	if code, msg := patch(app.Secret, `{"settings": {"addresses": {"allowedHosts": ["shop.test"]}}}`); code != 200 {
		t.Fatalf("the app narrows: %d %s", code, msg)
	}
	if got := read(); len(got.Settings.Addresses.AllowedHosts) != 1 || got.Set.Addresses != nil {
		t.Errorf("the effective rule is the app's, the owner's set is untouched: %+v", got)
	}
	// A session of that workspace reaches the one host and refuses another.
	key := d.makeKey(app.Secret, ws.ID, map[string]any{"name": "agent"}, 201).Secret
	cs := d.agent(key, "worker-1")
	if got := tool(t, cs, true, "browser_navigate", map[string]any{"url": "https://other.test/"}); !strings.Contains(got, "allowed list") {
		t.Errorf("another host was not refused: %s", got)
	}
	if got := tool(t, cs, false, "browser_navigate", map[string]any{"url": "https://shop.test/"}); strings.Contains(got, "allowed list") {
		t.Errorf("the host was refused: %s", got)
	}

	// The owner's rule is a pattern now: widening is 403 and names the member.
	owner := d.owner.Token()
	if code, msg := patch(owner, `{"settings": {"addresses": {"allowedHosts": ["*.shop.test"], "allowPrivate": false}}}`); code != 200 {
		t.Fatalf("the owner sets its rule: %d %s", code, msg)
	}
	for body, member := range map[string]string{
		`{"settings": {"addresses": {"allowedHosts": ["other.test"]}}}`:                            "settings.addresses.allowedHosts",
		`{"settings": {"addresses": {"allowedHosts": ["*.test"]}}}`:                                "settings.addresses.allowedHosts",
		`{"settings": {"addresses": {"allowPrivate": true}}}`:                                      "settings.addresses.allowPrivate",
		`{"settings": {"addresses": null}}`:                                                        "settings.addresses",
		`{"settings": null}`:                                                                       "settings.addresses",
		`{"settings": {"addresses": {"allowedHosts": ["a.shop.test"]}, "allowSchemes": ["file"]}}`: "settings.allowSchemes",
	} {
		if code, msg := patch(app.Secret, body); code != 403 || !strings.Contains(msg, member) {
			t.Errorf("the app widens with %s: %d %q, want 403 naming %s", body, code, msg, member)
		}
	}
	// A narrowing inside the owner's rule is fine.
	if code, msg := patch(app.Secret, `{"settings": {"addresses": {"allowedHosts": ["a.shop.test"], "blockedHosts": ["ads.test"]}}}`); code != 200 {
		t.Errorf("the app narrows under the owner's rule: %d %s", code, msg)
	}
	// A workspace key never changes settings.
	if code, _ := patch(key, `{"settings": {"addresses": {"allowedHosts": ["a.shop.test"]}}}`); code == 200 {
		t.Error("a workspace key narrowed the rules")
	}

	// The owner widens its layer later: the app's narrowing is not undone.
	if code, msg := patch(owner, `{"settings": {"addresses": {"allowedHosts": []}}}`); code != 200 {
		t.Fatalf("the owner widens: %d %s", code, msg)
	}
	got := read()
	if len(got.Settings.Addresses.AllowedHosts) != 1 || got.Settings.Addresses.AllowedHosts[0] != "a.shop.test" {
		t.Errorf("after the owner's widening the app's narrowing holds: %+v", got.Settings.Addresses)
	}
	if got := tool(t, cs, true, "browser_navigate", map[string]any{"url": "https://other.test/"}); !strings.Contains(got, "allowed list") {
		t.Errorf("another host after the owner's widening: %s", got)
	}
	// The owner clears its word for the member and so the app's.
	if code, msg := patch(owner, `{"settings": {"addresses": {"allowedHosts": null}}}`); code != 200 {
		t.Fatalf("the owner resets: %d %s", code, msg)
	}
	if got := read(); len(got.Settings.Addresses.AllowedHosts) != 0 {
		t.Errorf("the owner's null: %+v", got.Settings.Addresses)
	}
}
