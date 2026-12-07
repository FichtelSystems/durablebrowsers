package api_test

import (
	"strings"
	"testing"
	"time"
)

func TestHibernateAll(t *testing.T) {
	d := start(t, t.TempDir(), false)
	key := d.key("claude")
	cs := d.agent(key, "worker-1")
	id := sessionOf(t, tool(t, cs, false, "browser_open", map[string]any{"profile": "gitlab", "url": "https://git.test/"}))
	scratch := sessionOf(t, tool(t, d.agent(key, "worker-2"), false, "browser_navigate", map[string]any{"url": "https://scratch.test/"}))

	if code := d.call("POST", "/api/v1/hibernate", key, nil, nil); code != 403 {
		t.Errorf("a key pauses: %d", code)
	}
	if code := d.call("POST", "/api/v1/hibernate", "", nil, nil); code != 401 {
		t.Errorf("nobody pauses: %d", code)
	}
	var out struct{ Hibernated, Left int }
	if code := d.call("POST", "/api/v1/hibernate", d.owner.Token(), nil, &out); code != 200 || out.Hibernated != 1 || out.Left != 1 {
		t.Fatalf("pause: %d %+v", code, out)
	}
	states := map[string]string{}
	for _, x := range d.state(d.owner.Token()).Sessions {
		states[x.ID] = x.State + " " + x.Reason
	}
	if !strings.HasPrefix(states[id], "hibernated") || !strings.Contains(states[id], "paused") || !strings.HasPrefix(states[scratch], "live") {
		t.Fatalf("after the pause: %v", states)
	}
	// Nothing left to pause: the same answer with nothing done.
	if code := d.call("POST", "/api/v1/hibernate", d.owner.Token(), nil, &out); code != 200 || out.Hibernated != 0 || out.Left != 1 {
		t.Errorf("a second pause: %d %+v", code, out)
	}
	woke := tool(t, cs, false, "browser_snapshot", nil)
	if sessionOf(t, woke) != id || !strings.Contains(woke, "woke") {
		t.Errorf("the next call after the pause:\n%s", woke)
	}
}

func (d *daemon) stateOf(id string) (state, reason string) {
	d.t.Helper()
	for _, x := range d.state(d.owner.Token()).Sessions {
		if x.ID == id {
			return x.State, x.Reason
		}
	}
	d.t.Fatalf("session %s is not in the state", id)
	return "", ""
}

func TestIdleSleepAndWake(t *testing.T) {
	d := start(t, t.TempDir(), false)
	key := d.key("claude")
	cs := d.agent(key, "worker-1")
	id := sessionOf(t, tool(t, cs, false, "browser_open", map[string]any{"profile": "gitlab", "url": "https://git.test/"}))
	d.later(25 * time.Minute)
	if state, reason := d.stateOf(id); state != "hibernated" || reason != "nobody used it for 10m" {
		t.Fatalf("after 25 min without a call: %s (%s)", state, reason)
	}
	woke := tool(t, cs, false, "browser_snapshot", nil)
	if sessionOf(t, woke) != id || !strings.Contains(firstLine(woke), "woke after 15 min asleep; the page was loaded again") || !strings.Contains(firstLine(woke), "https://git.test/") {
		t.Errorf("the call after the sleep:\n%s", woke)
	}
}
