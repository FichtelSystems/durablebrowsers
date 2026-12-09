package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

const (
	// The state is read and the sockets send at most this often.
	stateInterval = 100 * time.Millisecond
	firstPage     = 50
	// stateVersion is the version of the socket's messages: a page refuses a message of another.
	stateVersion = 1
	// A page of the sessions routes holds this many unless asked for fewer.
	sessionsLimit    = 50
	sessionsLimitMax = 200
)

type world struct {
	serial uint64 // which read it is, counted per daemon
	gen    uint64 // the count of changes it has seen

	limits     limitsJSON
	workspaces []workspaceJSON
	sessions   []*worldSession
	keys       []keyJSON
	needs      needsYouJSON
	appLive    map[string]int // live browsers by app key id
	line       []waitingJSON  // every call that waits for a browser, in its order
}

type worldSession struct {
	id, workspace, state string
	lastUsedAt           int64
	memory               uint64
	full                 json.RawMessage // the Session, with its last event
	bare                 json.RawMessage // the same with lastEvent null: what tells a change of the session from a new event
	event                json.RawMessage // its last event, null for none
}

type limitsJSON struct {
	MaxLive      int    `json:"maxLive"`
	Live         int    `json:"live"`
	Memory       uint64 `json:"memory"`
	MemoryBudget uint64 `json:"memoryBudget"`
	// Line is the calls that wait for a browser (line.go).
	Line []waitingJSON `json:"line"`
}

type countsJSON struct {
	Sessions   int                   `json:"sessions"`
	Starting   int                   `json:"starting"`
	Live       int                   `json:"live"`
	Hibernated int                   `json:"hibernated"`
	Failed     int                   `json:"failed"`
	Workspaces map[string]countsOfWs `json:"workspaces"`
}

type countsOfWs struct {
	Sessions int `json:"sessions"`
	Failed   int `json:"failed"`
}

type stateJSON struct {
	Version    string            `json:"version"`
	Workspaces []workspaceJSON   `json:"workspaces"`
	Sessions   []json.RawMessage `json:"sessions"`
	FirstPage  int               `json:"firstPage"`
	Counts     countsJSON        `json:"counts"`
	Keys       []keyJSON         `json:"keys"`
	Limits     limitsJSON        `json:"limits"`
	NeedsYou   needsYouJSON      `json:"needsYou"`
}

// sessionAfter orders sessions as the state and the sessions routes do: newest use first, then by id.
func sessionAfter(aUsed int64, aID string, bUsed int64, bID string) bool {
	if aUsed != bUsed {
		return aUsed < bUsed
	}
	return aID > bID
}

// readWorld reads everything a state may hold, once.
func (s *Server) readWorld() (*world, error) {
	w := &world{needs: needsYouJSON{Handoffs: []handoffJSON{}, Approvals: []approvalJSON{}, Quotas: []quotaJSON{}, Webhooks: []pausedJSON{}}}
	w.limits.Live, w.limits.MaxLive = s.Host.LiveCount()
	w.appLive = s.Host.LiveByApp()
	w.limits.Memory = s.Host.Memory().Total
	w.limits.MemoryBudget = s.Host.MemoryBudget()
	w.line = lineOf(s.Host.Line())
	w.needs.Quotas = s.quotas()
	for _, hd := range s.Host.Handoffs() {
		w.needs.Handoffs = append(w.needs.Handoffs, handoffJSON{ID: hd.ID, WorkspaceID: hd.WorkspaceID, SessionID: hd.SessionID, Client: hd.Client,
			Ask: hd.Ask, CreatedAt: hd.CreatedAt, WaitEndsAt: hd.WaitEndsAt})
	}
	for _, a := range s.Host.Approvals() {
		w.needs.Approvals = append(w.needs.Approvals, approvalOut(a))
	}
	paused, err := s.Store.PausedWebhooks()
	if err != nil {
		return nil, err
	}
	for _, h := range paused {
		w.needs.Webhooks = append(w.needs.Webhooks, pausedOut(h))
	}
	all, err := s.Store.Workspaces()
	if err != nil {
		return nil, err
	}
	listed := map[string]bool{}
	managers := map[string]*managerJSON{}
	for _, ws := range all {
		w.workspaces = append(w.workspaces, s.workspaceOf(ws, managers))
		listed[ws.ID] = true
	}
	open, err := s.Store.OpenSessions("")
	if err != nil {
		return nil, err
	}
	open = slices.DeleteFunc(open, func(x store.Session) bool { return !listed[x.WorkspaceID] })
	cache := newNames()
	ids := make([]string, len(open))
	for i, x := range open {
		ids[i] = x.ID
	}
	if cache.last, err = s.Store.LastEvents(ids); err != nil {
		return nil, err
	}
	cache.loaded = true
	for _, x := range open {
		w.sessions = append(w.sessions, encodeSession(s.sessionOut(x, cache)))
	}
	slices.SortStableFunc(w.sessions, func(a, b *worldSession) int {
		switch {
		case sessionAfter(a.lastUsedAt, a.id, b.lastUsedAt, b.id):
			return 1
		case sessionAfter(b.lastUsedAt, b.id, a.lastUsedAt, a.id):
			return -1
		}
		return 0
	})
	ks, err := s.Store.Keys()
	if err != nil {
		return nil, err
	}
	for _, k := range ks {
		w.keys = append(w.keys, keyOut(k))
	}
	return w, nil
}

func encodeSession(x sessionJSON) *worldSession {
	out := &worldSession{id: x.ID, workspace: x.WorkspaceID, state: x.State, lastUsedAt: x.LastUsedAt, memory: x.Memory}
	out.full, _ = json.Marshal(x)
	out.event, _ = json.Marshal(x.LastEvent)
	x.LastEvent = nil
	out.bare, _ = json.Marshal(x)
	return out
}

type hub struct {
	mu      sync.Mutex
	gen     uint64 // changes so far
	serial  uint64 // reads so far
	cur     *world
	err     error // of the last read
	subs    map[*stateSub]struct{}
	running bool
	wake    chan struct{}

	readMu sync.Mutex // one read at a time
	reads  atomic.Int64
}

type stateSub struct{ poked chan struct{} }

func (x *stateSub) poke() {
	select {
	case x.poked <- struct{}{}:
	default:
	}
}

func (h *hub) signal() {
	select {
	case h.wake <- struct{}{}:
	default:
	}
}

func (s *Server) Changed() {
	// A new event comes with a change: the streams and the webhooks look.
	s.news.fire()
	h := &s.hub
	h.mu.Lock()
	defer h.mu.Unlock()
	h.gen++
	if h.running {
		h.signal()
	}
}

func (s *Server) freshWorld() (*world, error) {
	h := &s.hub
	h.readMu.Lock()
	defer h.readMu.Unlock()
	h.mu.Lock()
	if h.cur != nil && h.cur.gen == h.gen {
		w := h.cur
		h.mu.Unlock()
		return w, nil
	}
	gen := h.gen
	h.mu.Unlock()

	h.reads.Add(1)
	w, err := s.readWorld()
	h.mu.Lock()
	defer h.mu.Unlock()
	if err != nil {
		s.logError("read the state", err)
		if h.cur != nil {
			return h.cur, nil
		}
		h.err = err
		for sub := range h.subs {
			sub.poke()
		}
		return nil, err
	}
	h.err = nil
	h.serial++
	w.serial, w.gen = h.serial, gen
	h.cur = w
	for sub := range h.subs {
		sub.poke()
	}
	return w, nil
}

func (h *hub) current() (*world, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.cur, h.err
}

func (s *Server) join(sub *stateSub) {
	h := &s.hub
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.subs == nil {
		h.subs = map[*stateSub]struct{}{}
	}
	if h.wake == nil {
		h.wake = make(chan struct{}, 1)
	}
	h.subs[sub] = struct{}{}
	if h.cur != nil {
		sub.poke()
	}
	if h.cur == nil || h.cur.gen != h.gen {
		h.signal()
	}
	if !h.running {
		h.running = true
		go s.runHub()
	}
}

func (s *Server) leave(sub *stateSub) {
	h := &s.hub
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.subs, sub)
	if len(h.subs) == 0 {
		h.signal()
	}
}

func (s *Server) runHub() {
	h := &s.hub
	for {
		<-h.wake
		h.mu.Lock()
		if len(h.subs) == 0 {
			h.running = false
			h.mu.Unlock()
			return
		}
		h.mu.Unlock()
		_, _ = s.freshWorld() // it logs a read that failed
		time.Sleep(stateInterval)
	}
}

func inScope(id who, workspaceID, managedBy string) bool {
	switch {
	case id.owner:
		return true
	case id.app():
		return managedBy != "" && managedBy == id.key.ID
	default:
		return workspaceID == id.key.WorkspaceID
	}
}

type scope struct {
	id  who
	all bool
	in  map[string]bool
}

func (w *world) cutFor(id who) scope {
	if id.owner {
		return scope{id: id, all: true}
	}
	c := scope{id: id, in: map[string]bool{}}
	for _, ws := range w.workspaces {
		managedBy := ""
		if ws.ManagedBy != nil {
			managedBy = ws.ManagedBy.ID
		}
		if inScope(id, ws.ID, managedBy) {
			c.in[ws.ID] = true
		}
	}
	return c
}

func (c scope) sees(workspaceID string) bool { return c.all || c.in[workspaceID] }

func (w *world) visible(c scope) []*worldSession {
	if c.all {
		return w.sessions
	}
	var out []*worldSession
	for _, x := range w.sessions {
		if c.in[x.workspace] {
			out = append(out, x)
		}
	}
	return out
}

func (w *world) workspacesFor(c scope) []workspaceJSON {
	out := []workspaceJSON{}
	for _, ws := range w.workspaces {
		if c.sees(ws.ID) {
			out = append(out, ws)
		}
	}
	return out
}

func (w *world) keysFor(c scope) []keyJSON {
	if c.all {
		return append([]keyJSON{}, w.keys...)
	}
	out := []keyJSON{}
	if !c.id.app() {
		return out
	}
	for _, k := range w.keys {
		if k.Kind == store.KeyWorkspace && c.in[k.WorkspaceID] {
			out = append(out, k)
		}
	}
	return out
}

func (w *world) needsFor(c scope) needsYouJSON {
	out := needsYouJSON{Handoffs: []handoffJSON{}, Approvals: []approvalJSON{}, Quotas: []quotaJSON{}, Webhooks: []pausedJSON{}}
	for _, x := range w.needs.Webhooks {
		if c.sees(x.WorkspaceID) {
			out.Webhooks = append(out.Webhooks, x)
		}
	}
	for _, x := range w.needs.Handoffs {
		if c.sees(x.WorkspaceID) {
			out.Handoffs = append(out.Handoffs, x)
		}
	}
	for _, x := range w.needs.Approvals {
		if c.sees(x.WorkspaceID) {
			out.Approvals = append(out.Approvals, x)
		}
	}
	for _, x := range w.needs.Quotas {
		if c.sees(x.WorkspaceID) {
			out.Quotas = append(out.Quotas, x)
		}
	}
	return out
}

func (w *world) limitsFor(c scope) limitsJSON {
	out := w.limits
	out.Line = w.lineFor(c)
	if !c.all {
		// The browsers hold more than its sessions do, and show none of the rest.
		out.Memory = 0
		for _, x := range w.sessions {
			if c.sees(x.workspace) {
				out.Memory += x.memory
			}
		}
	}
	if !c.id.app() {
		return out
	}
	out.Live = w.appLive[c.id.key.ID]
	for _, k := range w.keys {
		if k.ID == c.id.key.ID && k.Limits != nil && k.Limits.MaxLive > 0 {
			out.MaxLive = k.Limits.MaxLive
		}
	}
	return out
}

func countsOf(workspaces []workspaceJSON, sessions []*worldSession) countsJSON {
	out := countsJSON{Workspaces: map[string]countsOfWs{}}
	for _, ws := range workspaces {
		out.Workspaces[ws.ID] = countsOfWs{}
	}
	for _, x := range sessions {
		out.Sessions++
		c := out.Workspaces[x.workspace]
		c.Sessions++
		switch x.state {
		case store.StateStarting:
			out.Starting++
		case store.StateLive:
			out.Live++
		case store.StateHibernated:
			out.Hibernated++
		case store.StateFailed:
			out.Failed++
			c.Failed++
		}
		out.Workspaces[x.workspace] = c
	}
	return out
}

func marshal(v any) []byte {
	data, _ := json.Marshal(v)
	return data
}

type view struct {
	serial                                  uint64
	seq                                     int64
	sessions                                map[string]sentSession // every session it may see, as it was
	page                                    map[string]bool        // the sessions of its first page
	workspaces, keys, limits, needs, counts []byte
}

type sentSession struct {
	workspace   string
	bare, event json.RawMessage
}

func (v *view) whole(w *world, id who) stateJSON {
	c := w.cutFor(id)
	vis := w.visible(c)
	out := stateJSON{
		Workspaces: w.workspacesFor(c), Sessions: []json.RawMessage{}, FirstPage: firstPage,
		Keys: w.keysFor(c), Limits: w.limitsFor(c), NeedsYou: w.needsFor(c),
	}
	out.Counts = countsOf(out.Workspaces, vis)
	v.serial = w.serial
	v.sessions = make(map[string]sentSession, len(vis))
	v.page = map[string]bool{}
	for i, x := range vis {
		v.sessions[x.id] = sentSession{x.workspace, x.bare, x.event}
		if i < firstPage {
			out.Sessions = append(out.Sessions, x.full)
			v.page[x.id] = true
		}
	}
	v.workspaces, v.keys, v.limits = marshal(out.Workspaces), marshal(out.Keys), marshal(out.Limits)
	v.needs, v.counts = marshal(out.NeedsYou), marshal(out.Counts)
	return out
}

type (
	sessionChange struct {
		Kind    string          `json:"kind"` // "session"
		Session json.RawMessage `json:"session"`
	}
	goneChange struct {
		Kind        string `json:"kind"` // "sessionGone"
		ID          string `json:"id"`
		WorkspaceID string `json:"workspaceId"`
	}
	eventChange struct {
		Kind    string          `json:"kind"` // "lastEvent"
		Session string          `json:"session"`
		Event   json.RawMessage `json:"event"`
	}
)

// changes is what changed for a caller between the world the view saw last and this one, in the order a page
// applies it: workspaces, sessions gone, sessions added or changed, last events, counts, keys, limits, needs.
func (v *view) changes(w *world, id who) []json.RawMessage {
	var out []json.RawMessage
	add := func(c any) { out = append(out, marshal(c)) }
	v.serial = w.serial

	c := w.cutFor(id)
	wss := w.workspacesFor(c)
	if b := marshal(wss); !bytes.Equal(b, v.workspaces) {
		v.workspaces = b
		add(map[string]any{"kind": "workspaces", "workspaces": wss})
	}

	vis := w.visible(c)
	now := make(map[string]*worldSession, len(vis))
	for _, x := range vis {
		now[x.id] = x
	}
	var gone []goneChange
	for sid := range v.sessions {
		if now[sid] == nil {
			gone = append(gone, goneChange{Kind: "sessionGone", ID: sid, WorkspaceID: v.sessions[sid].workspace})
		}
	}
	slices.SortFunc(gone, func(a, b goneChange) int { return strings.Compare(a.ID, b.ID) })
	var events []eventChange
	page := map[string]bool{}
	sessions := make(map[string]sentSession, len(vis))
	var upserts []json.RawMessage
	for i, x := range vis {
		old, known := v.sessions[x.id]
		inPage := i < firstPage
		if inPage {
			page[x.id] = true
		}
		sessions[x.id] = sentSession{x.workspace, x.bare, x.event}
		switch {
		case !known || !bytes.Equal(old.bare, x.bare) || (inPage && !v.page[x.id]):
			upserts = append(upserts, marshal(sessionChange{Kind: "session", Session: x.full}))
		case !bytes.Equal(old.event, x.event):
			events = append(events, eventChange{Kind: "lastEvent", Session: x.id, Event: x.event})
		}
	}
	for _, g := range gone {
		add(g)
	}
	out = append(out, upserts...)
	for _, e := range events {
		add(e)
	}
	v.sessions, v.page = sessions, page

	counts := countsOf(wss, vis)
	if b := marshal(counts); !bytes.Equal(b, v.counts) {
		v.counts = b
		add(map[string]any{"kind": "counts", "counts": counts})
	}
	keys := w.keysFor(c)
	if b := marshal(keys); !bytes.Equal(b, v.keys) {
		v.keys = b
		add(map[string]any{"kind": "keys", "keys": keys})
	}
	if limits := w.limitsFor(c); !bytes.Equal(marshal(limits), v.limits) {
		v.limits = marshal(limits)
		add(map[string]any{"kind": "limits", "limits": limits})
	}
	needs := w.needsFor(c)
	if b := marshal(needs); !bytes.Equal(b, v.needs) {
		v.needs = b
		add(map[string]any{"kind": "needsYou", "needsYou": needs})
	}
	return out
}

func (s *Server) snapshot(id who) (stateJSON, error) {
	w, err := s.freshWorld()
	if err != nil {
		return stateJSON{}, err
	}
	out := (&view{}).whole(w, id)
	out.Version = s.Version
	return out, nil
}

func (s *Server) state(w http.ResponseWriter, r *http.Request) {
	out, err := s.snapshot(caller(r))
	if err != nil {
		failWith(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

type stateMessage struct {
	V     int       `json:"v"`
	Type  string    `json:"type"` // "state"
	Seq   int64     `json:"seq"`
	State stateJSON `json:"state"`
}

type changesMessage struct {
	V       int               `json:"v"`
	Type    string            `json:"type"` // "changes"
	Seq     int64             `json:"seq"`
	Changes []json.RawMessage `json:"changes"`
}

func (s *Server) stateSocket(w http.ResponseWriter, r *http.Request) {
	id := caller(r)
	ended, release, err := s.hold(id)
	if err != nil {
		failHold(w, err)
		return
	}
	defer release()
	challenge, ok := socketChallenge(w, r)
	if !ok {
		return
	}
	// The guard has checked the origin.
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(4096)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	if !s.proveOnSocket(ctx, conn, r, challenge) {
		return
	}

	want := make(chan struct{}, 1)
	go func() {
		defer cancel()
		for {
			_, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			var m struct {
				Type string `json:"type"`
			}
			if json.Unmarshal(data, &m) == nil && m.Type == "resync" {
				select {
				case want <- struct{}{}:
				default:
				}
			}
		}
	}()

	sub := &stateSub{poked: make(chan struct{}, 1)}
	s.join(sub)
	defer s.leave(sub)
	v := &view{}
	whole := true
	for {
		cur, err := s.hub.current()
		if err != nil {
			conn.Close(websocket.StatusInternalError, "state")
			return
		}
		if cur != nil && (whole || cur.serial != v.serial) {
			var data []byte
			if whole {
				st := v.whole(cur, id)
				st.Version = s.Version
				v.seq++
				data = marshal(stateMessage{V: stateVersion, Type: "state", Seq: v.seq, State: st})
				whole = false
			} else if changes := v.changes(cur, id); len(changes) > 0 {
				v.seq++
				data = marshal(changesMessage{V: stateVersion, Type: "changes", Seq: v.seq, Changes: changes})
			}
			if data != nil {
				wctx, wcancel := context.WithTimeout(ctx, 10*time.Second)
				err := conn.Write(wctx, websocket.MessageText, data)
				wcancel()
				if err != nil {
					return
				}
				select {
				case <-ctx.Done():
					return
				case <-ended:
					conn.Close(closeSignedOut, "signed out")
					return
				case <-time.After(stateInterval):
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ended:
			conn.Close(closeSignedOut, "signed out")
			return
		case <-sub.poked:
		case <-want:
			whole = true
		}
	}
}

func (s *Server) listSessions(w http.ResponseWriter, r *http.Request) {
	s.sessionsPage(w, r, "")
}

// workspaceSessions is the same for one workspace.
func (s *Server) workspaceSessions(w http.ResponseWriter, r *http.Request) {
	if ws, ok := s.workspace(w, r); ok {
		s.sessionsPage(w, r, ws.ID)
	}
}

type sessionPageJSON struct {
	Sessions []sessionJSON `json:"sessions"`
	Next     string        `json:"next" doc:"the cursor of the page after this one, \"\" on the last"`
}

func (s *Server) sessionsPage(w http.ResponseWriter, r *http.Request, workspace string) {
	id := caller(r)
	q := r.URL.Query()
	limit := sessionsLimit
	if l := q.Get("limit"); l != "" {
		n, err := strconv.Atoi(l)
		if err != nil || n <= 0 {
			fail(w, http.StatusBadRequest, "bad_request", "limit is a whole number above 0")
			return
		}
		limit = min(n, sessionsLimitMax)
	}
	var afterUsed int64
	afterID := ""
	if c := q.Get("cursor"); c != "" {
		used, sid, ok := strings.Cut(c, ".")
		n, err := strconv.ParseInt(used, 10, 64)
		if !ok || err != nil || n < 0 || sid == "" {
			fail(w, http.StatusBadRequest, "bad_request", "cursor is the next of a page before")
			return
		}
		afterUsed, afterID = n, sid
	}
	state := q.Get("state")
	switch state {
	case "", store.StateStarting, store.StateLive, store.StateHibernated, store.StateFailed:
	default:
		fail(w, http.StatusBadRequest, "bad_request", "state is starting, live, hibernated or failed")
		return
	}
	client, keyID := q.Get("client"), q.Get("key")
	if workspace == "" && !id.owner && !id.app() {
		workspace = id.key.WorkspaceID
	}
	all, err := s.Store.Workspaces()
	if err != nil {
		failWith(w, err)
		return
	}
	listed := map[string]bool{}
	for _, ws := range all {
		if inScope(id, ws.ID, ws.ManagedBy) {
			listed[ws.ID] = true
		}
	}
	open, err := s.Store.OpenSessions(workspace)
	if err != nil {
		failWith(w, err)
		return
	}
	slices.SortStableFunc(open, func(a, b store.Session) int {
		switch {
		case sessionAfter(a.LastUsedAt, a.ID, b.LastUsedAt, b.ID):
			return 1
		case sessionAfter(b.LastUsedAt, b.ID, a.LastUsedAt, a.ID):
			return -1
		}
		return 0
	})
	var rows []store.Session
	more := false
	for _, x := range open {
		if !listed[x.WorkspaceID] || (state != "" && x.State != state) ||
			(client != "" && x.Client != client) || (keyID != "" && x.KeyID != keyID) {
			continue
		}
		if afterID != "" && !sessionAfter(x.LastUsedAt, x.ID, afterUsed, afterID) {
			continue
		}
		if len(rows) == limit {
			more = true
			break
		}
		rows = append(rows, x)
	}
	cache := newNames()
	ids := make([]string, len(rows))
	for i, x := range rows {
		ids[i] = x.ID
	}
	if cache.last, err = s.Store.LastEvents(ids); err != nil {
		failWith(w, err)
		return
	}
	cache.loaded = true
	out := sessionPageJSON{Sessions: []sessionJSON{}}
	for _, x := range rows {
		out.Sessions = append(out.Sessions, s.sessionOut(x, cache))
	}
	if more {
		last := rows[len(rows)-1]
		out.Next = strconv.FormatInt(last.LastUsedAt, 10) + "." + last.ID
	}
	writeJSON(w, http.StatusOK, out)
}
