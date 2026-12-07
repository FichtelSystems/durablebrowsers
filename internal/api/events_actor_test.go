package api_test

import (
	"strings"
	"testing"
)

func TestAStepCarriesWhoCausedIt(t *testing.T) {
	d := start(t, t.TempDir(), false)
	key := d.key("claude")
	first := d.agent(key, "worker-1")
	id := sessionOf(t, tool(t, first, false, "browser_open", map[string]any{"profile": "gitlab", "url": "https://git.test/"}))

	// The owner puts it to sleep.
	if code := d.call("DELETE", "/api/v1/sessions/"+id+"?keep=1", d.owner.Token(), nil, nil); code != 204 {
		t.Fatalf("close: %d", code)
	}
	// Another client of the key wakes it with a call, then closes it.
	second := d.agent(key, "worker-2")
	tool(t, second, false, "browser_open", map[string]any{"profile": "gitlab", "session": id})
	tool(t, second, false, "browser_close", nil)

	all, _ := d.pages("/api/v1/sessions/"+id+"/events", d.owner.Token(), 100)
	seen := map[string]bool{}
	for _, e := range all.Events {
		if e.Kind != "lifecycle" {
			continue
		}
		switch {
		case strings.HasSuffix(e.Text, "closed by owner") && strings.HasPrefix(e.Text, "hibernated"):
			seen["owner's close"] = true
			if e.KeyID != "" || e.Client != "owner" {
				t.Errorf("the owner's close is filed under %q %q", e.KeyID, e.Client)
			}
		case e.Text == "woke" || strings.HasPrefix(e.Text, "woke after "):
			seen["wake"] = true
			if e.KeyID == "" || e.Client != "worker-2" {
				t.Errorf("the wake is filed under %q %q", e.KeyID, e.Client)
			}
		case strings.HasPrefix(e.Text, "opened by"):
			seen["open"] = true
			if e.KeyID == "" || e.Client != "worker-1" {
				t.Errorf("the open is filed under %q %q", e.KeyID, e.Client)
			}
		case strings.HasPrefix(e.Text, "closed: closed by") || strings.HasPrefix(e.Text, "hibernated: closed by k_"):
			seen["key's close"] = true
			if e.KeyID == "" || e.Client != "worker-2" {
				t.Errorf("the key's close is filed under %q %q", e.KeyID, e.Client)
			}
		}
	}
	for _, want := range []string{"owner's close", "wake", "open", "key's close"} {
		if !seen[want] {
			t.Errorf("no %s in %+v", want, all.Events)
		}
	}
}
