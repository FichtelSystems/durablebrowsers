package host

// The memory of a session: what the processes of its browser hold, as the private working set of
// Windows (RssAnon on Linux), the figure Task Manager calls "Memory" and the budgets are in. -
// A session with a profile has a browser of its own: it costs all of that browser's processes, found
// by chrome.Holders on the data folder (never by name) as the ones that name the browser's folder. - A
// managed tab shares a browser.

import (
	"slices"
	"sync"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/chrome"
)

const memoryEvery = 5 * time.Second

// A reading is never changed after it is made.
type Memory struct {
	Sessions map[string]uint64
	Total    uint64
	Placed   int
	At       int64
}

type memoryState struct {
	mu       sync.Mutex
	timer    Timer
	stopped  bool
	last     Memory
	notified Memory
	reading  sync.Mutex
}

func (h *Host) Memory() Memory {
	h.mem.mu.Lock()
	defer h.mem.mu.Unlock()
	return h.mem.last
}

// StartMemory has the memory read every memoryEvery, by the host's clock, until Shutdown, and tells
// OnChange when a session's figure moved by more than a tenth (and more than 16 MB), so that a state
// is not sent for every page's breath.
func (h *Host) StartMemory() {
	h.mem.mu.Lock()
	defer h.mem.mu.Unlock()
	if h.mem.timer != nil || h.mem.stopped {
		return
	}
	h.mem.timer = h.cfg.Clock.AfterFunc(memoryEvery, h.memoryTick)
}

func (h *Host) memoryTick() {
	if h.ReadMemory() {
		h.cfg.OnChange()
	}
	h.ApplyBudget()
	h.mem.mu.Lock()
	defer h.mem.mu.Unlock()
	if !h.mem.stopped {
		h.mem.timer = h.cfg.Clock.AfterFunc(memoryEvery, h.memoryTick)
	}
}

func (h *Host) stopMemory() {
	h.mem.mu.Lock()
	defer h.mem.mu.Unlock()
	h.mem.stopped = true
	if h.mem.timer != nil {
		h.mem.timer.Stop()
	}
}

func (h *Host) ReadMemory() bool {
	h.mem.reading.Lock()
	defer h.mem.reading.Unlock()
	m := h.readMemory()
	h.mem.mu.Lock()
	defer h.mem.mu.Unlock()
	h.mem.last = m
	if !memoryMoved(h.mem.notified, m) {
		return false
	}
	h.mem.notified = m
	return true
}

func memoryMoved(was, now Memory) bool {
	if len(was.Sessions) != len(now.Sessions) {
		return true
	}
	for id, n := range now.Sessions {
		w, ok := was.Sessions[id]
		if !ok {
			return true
		}
		d := max(n, w) - min(n, w)
		if d > 16<<20 && d*10 > w {
			return true
		}
	}
	d := max(now.Total, was.Total) - min(now.Total, was.Total)
	return d > 16<<20 && d*10 > was.Total
}

func pidOf(b Browser) int {
	if p, ok := b.(interface{ PID() int }); ok {
		return p.PID()
	}
	return 0
}

func (h *Host) readMemory() Memory {
	type member struct {
		session  string
		renderer int
		rt       *runtime
	}
	type browser struct {
		own     bool
		members []member
	}
	browsers := map[Browser]*browser{}
	var order []Browser
	get := func(b Browser, own bool) *browser {
		if browsers[b] == nil {
			browsers[b] = &browser{own: own}
			order = append(order, b)
		}
		return browsers[b]
	}
	h.mu.Lock()
	for _, rt := range h.live {
		br := get(rt.browser, rt.own)
		br.members = append(br.members, member{rt.sessionID, int(rt.renderer.Load()), rt})
	}
	h.mu.Unlock()
	h.sharedMu.Lock()
	for _, a := range h.pool {
		get(a.browser, false)
	}
	h.sharedMu.Unlock()
	out := Memory{Sessions: map[string]uint64{}, At: h.now()}
	if len(browsers) == 0 {
		return out
	}
	ps, err := h.cfg.Processes()
	if err != nil {
		return out
	}
	byDir := map[string][]chrome.Holder{}
	for _, p := range ps {
		byDir[p.UserDataDir] = append(byDir[p.UserDataDir], p)
	}
	dirOf := map[int]string{}
	for _, p := range ps {
		if p.Type == "browser" {
			dirOf[p.PID] = p.UserDataDir
		}
	}
	var lost []*runtime
	for _, b := range order {
		pid := pidOf(b)
		dir, ok := dirOf[pid]
		if pid == 0 || !ok {
			continue
		}
		br := browsers[b]
		var sum, owned uint64
		renderers := map[int]uint64{}
		for _, p := range byDir[dir] {
			n, ok := h.cfg.ProcessMemory(p)
			if !ok {
				continue
			}
			sum += n
			renderers[p.PID] = n
		}
		out.Total += sum
		if br.own {
			for _, m := range br.members {
				out.Sessions[m.session] += sum
			}
			continue
		}
		slices.SortFunc(br.members, func(a, b member) int {
			switch {
			case a.session < b.session:
				return -1
			case a.session > b.session:
				return 1
			}
			return 0
		})
		own := map[string]uint64{}
		for _, m := range br.members {
			if n, ok := renderers[m.renderer]; ok && m.renderer != 0 {
				own[m.session] = n
				owned += n
				out.Placed++
			} else if m.renderer != 0 || m.rt.attempts.Load() < maxAttempts {
				lost = append(lost, m.rt)
			}
		}
		if len(br.members) == 0 {
			continue
		}
		rest := sum - owned
		each, extra := rest/uint64(len(br.members)), rest%uint64(len(br.members))
		for i, m := range br.members {
			out.Sessions[m.session] += own[m.session] + each
			if uint64(i) < extra {
				out.Sessions[m.session]++
			}
		}
	}
	for _, rt := range lost {
		if pg := rt.tabs.Selected(); pg != nil {
			h.attribute(rt, pg)
		}
	}
	return out
}
