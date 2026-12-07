package api_test

import (
	"sync"
	"testing"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
	"github.com/FichtelSystems/durablebrowsers/internal/chrome"
	"github.com/FichtelSystems/durablebrowsers/internal/host"
)

type pidded struct {
	*cdptest.Browser
	pid int
}

func (p pidded) PID() int { return p.pid }

func TestStateCarriesMemory(t *testing.T) {
	var mu sync.Mutex
	var browsers []pidded
	tuneHost = func(c *host.Config) {
		inner := c.Launch
		c.Launch = func(dir string) (host.Browser, error) {
			b, err := inner(dir)
			if err != nil {
				return nil, err
			}
			mu.Lock()
			defer mu.Unlock()
			p := pidded{b.(*cdptest.Browser), 1000 * (len(browsers) + 1)}
			browsers = append(browsers, p)
			return p, nil
		}
		c.Processes = func() ([]chrome.Holder, error) {
			mu.Lock()
			defer mu.Unlock()
			var out []chrome.Holder
			for _, b := range browsers {
				out = append(out, chrome.Holder{PID: b.pid, UserDataDir: "dir" + string(rune('a'+b.pid/1000)), Type: "browser"})
			}
			return out, nil
		}
		c.ProcessMemory = func(chrome.Holder) (uint64, bool) { return 100 << 20, true }
		c.MemoryBudget = 3 << 30
	}
	t.Cleanup(func() { tuneHost = nil })
	d := start(t, t.TempDir(), false)
	key := d.key("claude")
	cs := d.agent(key, "worker-1")
	profile := sessionOf(t, tool(t, cs, false, "browser_open", map[string]any{"profile": "gitlab"}))
	tab := sessionOf(t, tool(t, d.agent(key, "worker-2"), false, "browser_open", map[string]any{}))
	if s := d.state(d.owner.Token()); len(s.Sessions) != 2 {
		t.Fatalf("sessions: %+v", s.Sessions)
	}
	type memState struct {
		Limits   struct{ Memory, MemoryBudget uint64 }
		Sessions []struct {
			ID     string
			Memory uint64
		}
	}
	read := func(auth string) memState {
		t.Helper()
		var s memState
		if code := d.call("GET", "/api/v1/state", auth, nil, &s); code != 200 {
			t.Fatalf("state: %d", code)
		}
		return s
	}
	if s := read(d.owner.Token()); s.Limits.Memory != 0 {
		t.Fatalf("before a reading: %+v", s)
	}
	if d.h.ReadMemory() {
		d.srv.Changed()
	}
	for _, auth := range []string{d.owner.Token(), key} {
		s := read(auth)
		if s.Limits.Memory != 200<<20 {
			t.Errorf("total %d, want 200 MB", s.Limits.Memory)
		}
		if s.Limits.MemoryBudget != 3<<30 {
			t.Errorf("budget %d, want the daemon's 3 GB", s.Limits.MemoryBudget)
		}
		got := map[string]uint64{}
		for _, x := range s.Sessions {
			got[x.ID] = x.Memory
		}
		if got[profile] != 100<<20 || got[tab] != 100<<20 {
			t.Errorf("sessions: %v", got)
		}
	}
}
