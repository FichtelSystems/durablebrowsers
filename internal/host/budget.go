package host

// The use after each sleep is the reading minus the session's own figure: a session with a profile has
// a browser of its own, so that is what its end frees. - A session may sleep for the budget when it
// may sleep for room (admission.go: it has a profile, so that it can wake, the owner does not hold it,
// nobody watches it, it is idle for evictAfterIdle), and also is not under a hand-off, not in owner
// control "you", not kept and not held by an open CDP door or a hook (HoldFromBudget).

import (
	"cmp"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/FichtelSystems/durablebrowsers/internal/settings"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

const (
	budgetLow        = 9
	budgetRecycleGap = 60_000
	memoryWhy        = "memory: "
)

type budgetState struct {
	mu       sync.Mutex
	hold     func(sessionID string) bool
	recycled map[string]int64
	// over is the scopes that were above their budget with nothing left to sleep, so that the log says it
	// once per time and not at each reading.
	over map[string]bool
	pass sync.Mutex
	size atomic.Uint64
}

func (h *Host) MemoryBudget() uint64 { return h.budget.size.Load() }

func (h *Host) SetMemoryBudget(n uint64) { h.budget.size.Store(n) }

// HoldFromBudget has f asked, for each session that would sleep for the budget, whether it must be
// left alone.
func (h *Host) HoldFromBudget(f func(sessionID string) bool) {
	h.budget.mu.Lock()
	h.budget.hold = f
	h.budget.mu.Unlock()
}

func (h *Host) memoryLimits(workspaceID string) (budget, perSession uint64) {
	if ws, err := h.cfg.Store.Workspace(workspaceID); err == nil {
		if w, err := settings.Effective(ws.Settings); err == nil {
			return uint64(max(w.Limits.MemoryBudget, 0)), uint64(max(w.Limits.MaxSessionMemory, 0))
		}
	}
	return 0, 0
}

func (h *Host) memoryOver(sessionID, workspaceID string) string {
	if sessionID == "" {
		return ""
	}
	_, limit := h.memoryLimits(workspaceID)
	if limit == 0 {
		return ""
	}
	m := h.Memory()
	used := m.Sessions[sessionID]
	if used <= limit {
		return ""
	}
	h.budget.mu.Lock()
	last, ok := h.budget.recycled[sessionID]
	h.budget.mu.Unlock()
	if ok && (m.At <= last || h.now()-last < budgetRecycleGap) {
		return ""
	}
	return fmt.Sprintf("%sit held %s, over its limit of %s", memoryWhy, SizeText(int64(used)), SizeText(int64(limit)))
}

func (h *Host) recycledForMemory(sessionID string) {
	h.budget.mu.Lock()
	defer h.budget.mu.Unlock()
	if h.budget.recycled == nil {
		h.budget.recycled = map[string]int64{}
	}
	h.budget.recycled[sessionID] = h.now()
}

// budgetScope is one budget and what is held against it.
type budgetScope struct {
	key, name string
	budget    uint64
	use       uint64
	workspace string
}

type budgetCandidate struct {
	id, workspace string
	rt            *runtime
	lastUse       int64
	held          uint64
}

func (h *Host) ApplyBudget() int {
	h.budget.pass.Lock()
	defer h.budget.pass.Unlock()
	m := h.Memory()
	if m.At == 0 {
		return 0
	}
	if b := h.MemoryBudget(); b > 0 && m.Total > b {
		keep := 0
		if h.warm.on.Load() {
			keep = 1
		}
		if h.endSpare(keep, whyBudgetSpare) > 0 {
			h.ReadMemory()
			m = h.Memory()
		}
		if keep > 0 && m.Total > b && h.endSpare(0, whyBudgetSpare) > 0 {
			before := m.Total
			h.ReadMemory()
			m = h.Memory()
			h.warm.cost.Store(before - min(before, m.Total))
		}
	}
	byWs := map[string]uint64{}
	for id, n := range m.Sessions {
		if x, err := h.cfg.Store.Session(id); err == nil {
			byWs[x.WorkspaceID] += n
		}
	}
	var scopes []*budgetScope
	if wss, err := h.cfg.Store.Workspaces(); err == nil {
		for _, ws := range wss {
			if b, _ := h.memoryLimits(ws.ID); b > 0 {
				scopes = append(scopes, &budgetScope{key: "ws:" + ws.ID, name: fmt.Sprintf("workspace %q", ws.Name), budget: b, use: byWs[ws.ID], workspace: ws.ID})
			}
		}
	}
	if b := h.MemoryBudget(); b > 0 {
		scopes = append(scopes, &budgetScope{key: "daemon", name: "the daemon", budget: b, use: m.Total})
	}
	var over []*budgetScope
	for _, s := range scopes {
		if s.use > s.budget {
			over = append(over, s)
			continue
		}
		h.budget.mu.Lock()
		delete(h.budget.over, s.key)
		h.budget.mu.Unlock()
	}
	if len(over) == 0 {
		return 0
	}
	cands := h.budgetCandidates(m)
	slept := 0
	for _, s := range over {
		slept += h.relieve(s, scopes, &cands)
	}
	if slept > 0 {
		h.cfg.OnChange()
	}
	return slept
}

func (h *Host) budgetCandidates(m Memory) []budgetCandidate {
	h.budget.mu.Lock()
	hold := h.budget.hold
	h.budget.mu.Unlock()
	var out []budgetCandidate
	h.mu.Lock()
	for id, rt := range h.live {
		held, ok := m.Sessions[id]
		if !ok || !rt.own || rt.viewers > 0 || h.handoffOpenLocked(id) {
			continue
		}
		if c := h.control[id]; c != nil && c.mode == ControlYou {
			continue
		}
		out = append(out, budgetCandidate{id: id, workspace: rt.workspaceID, rt: rt, lastUse: rt.lastUse, held: held})
	}
	h.mu.Unlock()
	out = slices.DeleteFunc(out, func(c budgetCandidate) bool { return h.doorOpen(c.id) })
	if hold != nil {
		out = slices.DeleteFunc(out, func(c budgetCandidate) bool { return hold(c.id) })
	}
	slices.SortFunc(out, func(a, b budgetCandidate) int {
		if a.lastUse != b.lastUse {
			return cmp.Compare(a.lastUse, b.lastUse)
		}
		return cmp.Compare(a.id, b.id)
	})
	return out
}

// What a session held is taken off every scope it counts in.
func (h *Host) relieve(s *budgetScope, all []*budgetScope, cands *[]budgetCandidate) int {
	target := s.budget / 10 * budgetLow
	slept := 0
	for i := 0; i < len(*cands) && s.use > target; i++ {
		cd := (*cands)[i]
		if s.workspace != "" && cd.workspace != s.workspace {
			continue
		}
		before := s.use
		if !h.sleepForBudget(cd, s, before) {
			continue
		}
		slept++
		*cands = slices.Delete(*cands, i, i+1)
		i--
		for _, o := range all {
			if o.workspace == "" || o.workspace == cd.workspace {
				o.use -= min(o.use, cd.held)
			}
		}
	}
	h.budget.mu.Lock()
	defer h.budget.mu.Unlock()
	if s.use > s.budget {
		if !h.budget.over[s.key] {
			if h.budget.over == nil {
				h.budget.over = map[string]bool{}
			}
			h.budget.over[s.key] = true
			h.cfg.Log.Warn("memory over its budget and no session may sleep", "scope", s.name, "use", s.use, "budget", s.budget)
		}
	} else {
		delete(h.budget.over, s.key)
	}
	return slept
}

func (h *Host) sleepForBudget(cd budgetCandidate, s *budgetScope, before uint64) bool {
	ev := h.evictFor(cd.workspace)
	if ev == 0 {
		return false
	}
	done, ok := h.joinClose()
	if !ok {
		return false
	}
	defer done()
	unlock, ok := h.tryLock(cd.id)
	if !ok {
		return false
	}
	defer unlock()
	h.budget.mu.Lock()
	hold := h.budget.hold
	h.budget.mu.Unlock()
	h.mu.Lock()
	c := h.control[cd.id]
	still := h.live[cd.id] == cd.rt && cd.rt.viewers == 0 && !h.handoffOpenLocked(cd.id) && (c == nil || c.mode != ControlYou) &&
		h.now()-cd.rt.lastUse >= ev.Milliseconds()
	h.mu.Unlock()
	if !still || h.doorOpen(cd.id) || (hold != nil && hold(cd.id)) {
		return false
	}
	x, err := h.cfg.Store.Session(cd.id)
	if err != nil || !sleepable(x) || x.Keep {
		return false
	}
	after := before - min(before, cd.held)
	reason := fmt.Sprintf("put to sleep for memory: %s held %s of a budget of %s", s.name, SizeText(int64(before)), SizeText(int64(s.budget)))
	switch err := h.closeAs(cd.id, true, reason, store.Actor{}, true, true); {
	case err == errNotIdle:
		return false
	case err != nil:
		h.cfg.Log.Error("put a session to sleep for memory", "session", cd.id, "err", err)
		return false
	}
	x.State, x.Reason = store.StateHibernated, reason
	h.event(x, x.State+": "+fmt.Sprintf("memory over the budget of %s (%s): used %s before, about %s after; this session held %s",
		s.name, SizeText(int64(s.budget)), SizeText(int64(before)), SizeText(int64(after)), SizeText(int64(cd.held))))
	return true
}
