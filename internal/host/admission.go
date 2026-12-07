package host

// A call in line holds its own session's turn, so a close of its session ends its wait at once and
// never waits for a session that is being put to sleep.

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/settings"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

const DefaultMaxSessions = 500

const (
	// The wait and the call's own work must stay under a client's request timeout, often 60 s.
	DefaultWait   = 20 * time.Second
	MaxWait       = 45 * time.Second
	MaxLine       = 128
	MaxLinePerApp = 32
)

const roomReason = "put to sleep to make room for another session after %s unused"

type waitKey struct{}

func WithWait(ctx context.Context, d time.Duration) context.Context {
	return context.WithValue(ctx, waitKey{}, d)
}

func WaitOf(ctx context.Context) time.Duration {
	d, _ := ctx.Value(waitKey{}).(time.Duration)
	return max(d, 0)
}

type BusyError struct {
	Limit   error
	Place   int
	Waiting int
	Waited  time.Duration
	Full    bool
}

func (e *BusyError) Error() string {
	switch {
	case e.Full:
		return fmt.Sprintf("%v; the line is full (%d calls wait): try again later", e.Limit, e.Waiting)
	case e.Waited > 0:
		return fmt.Sprintf("%v; waited %s, place %d of %d in line: call again, with a longer wait", e.Limit, e.Waited.Round(time.Second), e.Place, e.Waiting)
	}
	return fmt.Sprintf("%v; place %d in line: pass a wait to wait for a browser", e.Limit, e.Place)
}

func (e *BusyError) Unwrap() error { return e.Limit }

type placement struct{ app, workspace string }

type caps struct {
	workspace, wsName string
	wsMax             int
	app               *app
}

func (c caps) group() string {
	if c.app != nil {
		return "app:" + c.app.id
	}
	return "ws:" + c.workspace
}

func (h *Host) capsOf(workspaceID string) (caps, error) {
	c := caps{workspace: workspaceID}
	a, err := h.appOf(workspaceID)
	if err != nil {
		return c, err
	}
	c.app = a
	if ws, err := h.cfg.Store.Workspace(workspaceID); err == nil {
		c.wsName = ws.Name
		if w, err := settings.Effective(ws.Settings); err == nil {
			c.wsMax = w.Limits.MaxLive
		}
	}
	return c, nil
}

type full struct {
	daemon, app, ws bool
	err             error
}

func (h *Host) fullLocked(c caps) full {
	var f full
	inApp, inWs := 0, 0
	for _, p := range h.placed {
		if c.app != nil && p.app == c.app.id {
			inApp++
		}
		if p.workspace == c.workspace {
			inWs++
		}
	}
	if len(h.live)+h.starting >= h.cfg.MaxLive {
		f.daemon, f.err = true, ErrBusy
	}
	if c.app != nil && c.app.limits.MaxLive > 0 && inApp >= c.app.limits.MaxLive {
		f.app, f.err = true, &LimitError{App: c.app.name, Setting: "maxLive", Used: inApp, Limit: c.app.limits.MaxLive}
	}
	if c.wsMax > 0 && inWs >= c.wsMax {
		f.ws, f.err = true, &LimitError{Workspace: c.wsName, Setting: "maxLive", Used: inWs, Limit: c.wsMax}
	}
	return f
}

func (h *Host) reserveLocked(id string, c caps) {
	if h.placed == nil {
		h.placed = map[string]placement{}
	}
	h.placed[id] = placement{app: appID(c.app), workspace: c.workspace}
	h.starting++
	h.starts.Add(1)
}

func (h *Host) keepPlaceLocked(id string) {
	if h.line.kept == nil {
		h.line.kept = map[string]bool{}
	}
	if !h.line.kept[id] {
		h.line.kept[id] = true
		h.starting++
	}
}

func (h *Host) takeKeptLocked(id string, c caps) bool {
	if !h.line.kept[id] {
		return false
	}
	delete(h.line.kept, id)
	h.starting--
	h.reserveLocked(id, c) // the same entry of placed: one place, never two
	return true
}

// releaseKeptLocked gives back a kept place that no start took, through unplace, so that the line is
// served.
func (h *Host) releaseKeptLocked(id string) {
	if !h.line.kept[id] {
		return
	}
	delete(h.line.kept, id)
	h.starting--
	h.unplace(id)
}

func (h *Host) giveBackLocked(id string) {
	h.starting--
	h.starts.Done()
	h.unplace(id)
}

func (h *Host) unplace(id string) {
	if _, ok := h.placed[id]; !ok {
		return
	}
	delete(h.placed, id)
	h.serveLocked()
}

func (h *Host) admitSession(workspaceID string) error {
	st := h.cfg.Store
	a, err := h.appOf(workspaceID)
	if err != nil {
		return err
	}
	if a != nil && a.limits.MaxSessions > 0 {
		n, err := st.AppOpenSessions(a.id)
		if err != nil {
			return err
		}
		if n >= a.limits.MaxSessions {
			return &LimitError{App: a.name, Setting: "maxSessions", Used: n, Limit: a.limits.MaxSessions}
		}
	}
	if ws, err := st.Workspace(workspaceID); err == nil {
		if w, err := settings.Effective(ws.Settings); err == nil && w.Limits.MaxSessions > 0 {
			open, err := st.OpenSessions(workspaceID)
			if err != nil {
				return err
			}
			if len(open) >= w.Limits.MaxSessions {
				return &LimitError{Workspace: ws.Name, Setting: "maxSessions", Used: len(open), Limit: w.Limits.MaxSessions}
			}
		}
	}
	all, err := st.OpenSessions("")
	if err != nil {
		return err
	}
	if len(all) >= h.cfg.MaxSessions {
		return &LimitError{Setting: "maxSessions", Used: len(all), Limit: h.cfg.MaxSessions}
	}
	return nil
}

// The caller has the session's turn; it never waits for another session's, nor for a session that is
// being put to sleep.
func (h *Host) admit(ctx context.Context, x *store.Session, by store.Actor) error {
	if err := ctx.Err(); err != nil {
		return context.Cause(ctx)
	}
	c, err := h.capsOf(x.WorkspaceID)
	if err != nil {
		return err
	}
	h.mu.Lock()
	if h.stopped {
		h.mu.Unlock()
		return errStopping
	}
	if h.takeKeptLocked(x.ID, c) {
		h.mu.Unlock()
		return nil
	}
	if h.fullLocked(c).err == nil {
		h.reserveLocked(x.ID, c)
		h.mu.Unlock()
		return nil
	}
	h.mu.Unlock()
	return h.queue(ctx, x, by, c, WaitOf(ctx))
}

type line struct {
	waiting []*waiter
	seq     uint64
	turns   uint64
	served  map[string]uint64

	kick    chan struct{}
	running bool
	timer   Timer

	kept map[string]bool
}

type waiter struct {
	session string
	by      store.Actor
	caps    caps
	since   int64
	until   int64
	seq     uint64
	granted bool
	passed  bool
	poke    chan struct{}
}

func (w *waiter) wake() {
	select {
	case w.poke <- struct{}{}:
	default:
	}
}

func (h *Host) pokeLineLocked() {
	for _, w := range h.line.waiting {
		w.wake()
	}
}

func (h *Host) waitingLocked() bool {
	for _, w := range h.line.waiting {
		if !w.granted {
			return true
		}
	}
	return false
}

func (h *Host) kickLocked() {
	if h.stopped {
		return
	}
	if h.line.kick == nil {
		h.line.kick = make(chan struct{}, 1)
	}
	select {
	case h.line.kick <- struct{}{}:
	default:
	}
	if !h.line.running {
		h.line.running = true
		go h.roomLoop()
	}
}

func (h *Host) mayFreeLocked(rt *runtime) {
	if rt.own && h.waitingLocked() {
		h.kickLocked()
	}
}

func (h *Host) LimitsChanged() {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.waitingLocked() {
		h.kickLocked()
	}
}

func (h *Host) forgetTurns(workspaceID string) {
	h.mu.Lock()
	delete(h.line.served, caps{workspace: workspaceID}.group())
	h.mu.Unlock()
}

func (h *Host) roomLoop() {
	for {
		h.mu.Lock()
		select {
		case <-h.line.kick:
		default:
			h.line.running = false
			h.mu.Unlock()
			return
		}
		h.mu.Unlock()
		h.roomPass()
	}
}

type candidate struct {
	id      string
	place   placement
	rt      *runtime
	lastUse int64
}

type need struct {
	w *waiter
	f full
}

// roomPass reads the caps of the calls in line again, gives them the places that are free, and puts
// sessions to sleep for them, one at a time, in the line's order, until none can sleep.
func (h *Host) roomPass() {
	for {
		h.mu.Lock()
		if h.stopped || !h.waitingLocked() {
			h.stopRoomTimerLocked()
			h.mu.Unlock()
			return
		}
		wss := map[string]bool{}
		for _, w := range h.line.waiting {
			wss[w.caps.workspace] = true
		}
		h.mu.Unlock()
		fresh := map[string]caps{}
		for ws := range wss {
			if c, err := h.capsOf(ws); err == nil {
				fresh[ws] = c
			}
		}

		h.mu.Lock()
		for _, w := range h.line.waiting {
			if c, ok := fresh[w.caps.workspace]; ok {
				w.caps = c
			}
		}
		h.serveLocked()
		order := h.orderLocked()
		var needs []need
		for _, w := range order {
			if f := h.fullLocked(w.caps); f.err != nil {
				needs = append(needs, need{w, f})
			}
		}
		var cands []candidate
		for id, rt := range h.live {
			if rt.own && rt.viewers == 0 && !h.handoffOpenLocked(id) {
				cands = append(cands, candidate{id: id, place: h.placed[id], rt: rt, lastUse: rt.lastUse})
			}
		}
		h.mu.Unlock()

		evicted, next := h.sleepOne(needs, cands)
		if evicted {
			continue
		}
		h.mu.Lock()
		for _, n := range needs {
			n.w.passed = true
			n.w.wake()
		}
		h.stopRoomTimerLocked()
		if h.waitingLocked() && !h.stopped {
			if next <= 0 {
				next = idleRecheck
			}
			h.line.timer = h.cfg.Clock.AfterFunc(next, func() {
				h.mu.Lock()
				defer h.mu.Unlock()
				h.kickLocked()
			})
		}
		h.mu.Unlock()
		return
	}
}

func (h *Host) stopRoomTimerLocked() {
	if h.line.timer != nil {
		h.line.timer.Stop()
		h.line.timer = nil
	}
}

// An ephemeral session is never closed for room.
func (h *Host) sleepOne(needs []need, cands []candidate) (evicted bool, next time.Duration) {
	slices.SortFunc(cands, func(a, b candidate) int {
		if a.lastUse != b.lastUse {
			return cmp.Compare(a.lastUse, b.lastUse)
		}
		return cmp.Compare(a.id, b.id)
	})
	now := h.now()
	evicts := map[string]time.Duration{}
	ok := map[string]bool{}
	read := map[string]bool{}
	for _, n := range needs {
		for _, cd := range cands {
			if (n.f.ws && cd.place.workspace != n.w.caps.workspace) || (n.f.app && cd.place.app != appID(n.w.caps.app)) {
				continue
			}
			ev, known := evicts[cd.place.workspace]
			if !known {
				ev = h.evictFor(cd.place.workspace)
				evicts[cd.place.workspace] = ev
			}
			if ev == 0 {
				continue
			}
			if left := time.Duration(cd.lastUse+ev.Milliseconds()-now) * time.Millisecond; left > 0 {
				if next == 0 || left < next {
					next = left
				}
				continue
			}
			if !read[cd.id] {
				read[cd.id] = true
				x, err := h.cfg.Store.Session(cd.id)
				ok[cd.id] = err == nil && sleepable(x)
			}
			if ok[cd.id] && h.evict(cd, ev) {
				return true, 0
			}
		}
	}
	return false, next
}

// evictFor is how long a session of the workspace must be idle before it may sleep to make room: its
// evictAfterIdle.
func (h *Host) evictFor(workspaceID string) time.Duration {
	d := settings.Default().Limits.EvictAfterIdle
	if ws, err := h.cfg.Store.Workspace(workspaceID); err == nil {
		if w, err := settings.Effective(ws.Settings); err == nil {
			d = w.Limits.EvictAfterIdle
		}
	}
	if d.Never() {
		return 0
	}
	return time.Duration(d)
}

// sleepable says whether a session may be put to sleep for room: it has a profile, so that it can
// wake, and the owner does not hold it.
func sleepable(x store.Session) bool {
	return x.ProfileID != "" && x.KeyID != "" && x.State == store.StateLive
}

func (h *Host) evict(cd candidate, ev time.Duration) bool {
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
	h.mu.Lock()
	still := h.live[cd.id] == cd.rt && cd.rt.viewers == 0 && h.now()-cd.rt.lastUse >= ev.Milliseconds()
	h.mu.Unlock()
	if !still {
		return false
	}
	if x, err := h.cfg.Store.Session(cd.id); err != nil || !sleepable(x) {
		return false
	}
	switch err := h.closeTurn(cd.id, true, fmt.Sprintf(roomReason, settings.Duration(ev)), store.Actor{}, true); {
	case errors.Is(err, errNotIdle):
		return false
	case err != nil:
		h.cfg.Log.Error("put a session to sleep to make room", "session", cd.id, "err", err)
		return false
	}
	return true
}

// orderLocked is the line in the order places are given: the groups (an app over all its workspaces,
// or a workspace without an app) take turns, one place each, starting with the one that was given a
// place longest ago (of two never given one, the one whose first caller came first), and within a
// group who came first goes first.
func (h *Host) orderLocked() []*waiter {
	byGroup := map[string][]*waiter{}
	var groups []string
	for _, w := range h.line.waiting {
		if w.granted {
			continue
		}
		g := w.caps.group()
		if byGroup[g] == nil {
			groups = append(groups, g)
		}
		byGroup[g] = append(byGroup[g], w)
	}
	for _, g := range groups {
		slices.SortFunc(byGroup[g], func(a, b *waiter) int { return cmp.Compare(a.seq, b.seq) })
	}
	slices.SortFunc(groups, func(a, b string) int {
		if c := cmp.Compare(h.line.served[a], h.line.served[b]); c != 0 {
			return c
		}
		return cmp.Compare(byGroup[a][0].seq, byGroup[b][0].seq)
	})
	var out []*waiter
	for round := 0; ; round++ {
		added := false
		for _, g := range groups {
			if round < len(byGroup[g]) {
				out = append(out, byGroup[g][round])
				added = true
			}
		}
		if !added {
			return out
		}
	}
}

var lineGranted func(session string)

// serveLocked gives the places that are free to the line, in its order: each to the first waiter whose
// caps leave room for it.
func (h *Host) serveLocked() {
	if h.stopped {
		return
	}
	for {
		var next *waiter
		for _, w := range h.orderLocked() {
			if h.fullLocked(w.caps).err == nil {
				next = w
				break
			}
		}
		if next == nil {
			return
		}
		h.reserveLocked(next.session, next.caps)
		next.granted = true
		h.line.turns++
		if h.line.served == nil {
			h.line.served = map[string]uint64{}
		}
		h.line.served[next.caps.group()] = h.line.turns
		if lineGranted != nil {
			lineGranted(next.session)
		}
		next.wake()
	}
}

func (h *Host) placeLocked(w *waiter) (place, waiting int) {
	order := h.orderLocked()
	for i, o := range order {
		if o == w {
			return i + 1, len(order)
		}
	}
	return 0, len(order)
}

func (h *Host) leaveLocked(w *waiter) {
	h.line.waiting = slices.DeleteFunc(h.line.waiting, func(o *waiter) bool { return o == w })
}

func (h *Host) queue(ctx context.Context, x *store.Session, by store.Actor, c caps, wait time.Duration) error {
	h.mu.Lock()
	if h.stopped {
		h.mu.Unlock()
		return errStopping
	}
	inGroup := 0
	for _, o := range h.line.waiting {
		if o.caps.group() == c.group() {
			inGroup++
		}
	}
	if len(h.line.waiting) >= MaxLine || inGroup >= MaxLinePerApp {
		n, limit := len(h.line.waiting), h.limitOrBusyLocked(c)
		h.mu.Unlock()
		return &BusyError{Limit: limit, Full: true, Waiting: n}
	}
	now := h.now()
	h.line.seq++
	w := &waiter{session: x.ID, by: by, caps: c, since: now, until: now + wait.Milliseconds(), seq: h.line.seq, poke: make(chan struct{}, 1)}
	h.line.waiting = append(h.line.waiting, w)
	h.kickLocked()
	h.mu.Unlock()
	if wait > 0 {
		h.cfg.OnChange()
		defer h.cfg.OnChange()
	}

	var over chan struct{} // nil: a wait of zero never runs out
	if wait > 0 {
		over = make(chan struct{})
		timer := h.cfg.Clock.AfterFunc(wait, func() { close(over) })
		defer timer.Stop()
	}
	for {
		h.mu.Lock()
		switch {
		case w.granted:
			h.leaveLocked(w)
			if ctx.Err() != nil {
				h.giveBackLocked(x.ID)
				h.mu.Unlock()
				return context.Cause(ctx)
			}
			h.mu.Unlock()
			return nil
		case h.stopped:
			h.leaveLocked(w)
			h.mu.Unlock()
			return errStopping
		case wait <= 0 && w.passed:
			place, n := h.placeLocked(w)
			limit := h.limitOrBusyLocked(w.caps)
			h.leaveLocked(w)
			h.mu.Unlock()
			return &BusyError{Limit: limit, Place: place, Waiting: n}
		}
		h.mu.Unlock()
		select {
		case <-w.poke:
		case <-over:
			h.mu.Lock()
			if w.granted {
				h.mu.Unlock()
				continue
			}
			place, n := h.placeLocked(w)
			limit := h.limitOrBusyLocked(w.caps)
			h.leaveLocked(w)
			h.mu.Unlock()
			return &BusyError{Limit: limit, Place: place, Waiting: n, Waited: wait}
		case <-ctx.Done():
			h.mu.Lock()
			h.leaveLocked(w)
			if w.granted {
				h.giveBackLocked(x.ID)
			}
			h.mu.Unlock()
			return context.Cause(ctx)
		}
	}
}

func (h *Host) limitOrBusyLocked(c caps) error {
	if err := h.fullLocked(c).err; err != nil {
		return err
	}
	return ErrBusy
}

type Waiting struct {
	SessionID   string
	WorkspaceID string
	By          store.Actor
	Since       int64
	Until       int64
	Place       int
}

// Line is the calls that wait for a browser, in the order they get one.
func (h *Host) Line() []Waiting {
	h.mu.Lock()
	defer h.mu.Unlock()
	order := h.orderLocked()
	out := make([]Waiting, len(order))
	for i, w := range order {
		out[i] = Waiting{SessionID: w.session, WorkspaceID: w.caps.workspace, By: w.by, Since: w.since, Until: w.until, Place: i + 1}
	}
	return out
}
