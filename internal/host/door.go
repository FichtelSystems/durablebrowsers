package host

// A navigation it asks for (Page.navigate, Target.createTarget) must be an http or https address the
// session's rule allows, or about:blank: a navigation the browser starts to chrome: or file: is never
// a request the guard sees. The door is not package page's: it sends no call of its own on a tab but
// Target ones, and forwards the client's.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp"
	"github.com/FichtelSystems/durablebrowsers/internal/page"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

var ErrDoorOpen = errors.New("its CDP door is open: the program on the door drives it until the door closes")

// ErrDoorSecret is a door asked of a session that was given a secret.
var ErrDoorSecret = errors.New("a secret was filled in this session: its CDP door opens again once the session sleeps or closes, since a program reads what the page holds")

const (
	DoorClientClosed = "the client closed it"
	DoorSessionEnded = "the session was closed or put to sleep"
	DoorBrowserEnded = "its browser or tab ended"
	DoorStopping     = "the daemon is stopping"
	DoorSlowClient   = "the client did not read its messages"
)

type DoorPeer interface {
	Read(ctx context.Context) ([]byte, error)
	Write(ctx context.Context, msg []byte) error
}

type DoorStats struct {
	Calls, Refused int
	Why            string
}

var doorWait = 10 * time.Second

const doorMaxQueued = 64 << 20

type doorScope struct {
	conn      *cdp.Conn
	ctxID     string
	createCtx string
	main      string
	refused   func(url string) string
	ownerHas  func() bool
	onControl func(fn func(mode string)) (off func())
	gone      []<-chan struct{}
}

// It holds the session's turn while it runs and wakes a session that sleeps, as a call does. opened
// runs once the door is ready, before the first message is read: the HTTP face upgrades its request
// there, so that a door that cannot open is answered with a status; an error from it keeps the door
// shut and is returned.
func (h *Host) Door(ctx context.Context, scope Scope, sessionID string, by store.Actor, peer DoorPeer, opened func() error) (DoorStats, error) {
	var st DoorStats
	if err := h.reach(scope, sessionID); err != nil {
		return st, err
	}
	err := h.call(ctx, sessionID, "cdp_door", by, true, func(ctx context.Context, rt *runtime, p *page.Page, _ Seen) error {
		// A session that was given a secret opens no door until it sleeps or closes, as it runs no
		// browser_evaluate: a program reads a field, a picture or the next document as easily as a script.
		if p.SecretFilled() {
			return ErrDoorSecret
		}
		p.MarkScripted()
		sc, err := h.doorScope(ctx, rt, p)
		if err != nil {
			return err
		}
		if opened != nil {
			if err := opened(); err != nil {
				return err
			}
		}
		st = runDoor(ctx, sc, peer)
		return nil
	})
	if err != nil && st.Why == "" {
		return st, err
	}
	return st, nil
}

func (h *Host) doorOpen(id string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	t := h.turns[id]
	return t != nil && t.door
}

func (h *Host) DoorOpen(id string) bool { return h.doorOpen(id) }

// Whoever waits for the turn in lock gives up the moment it is marked.
func (h *Host) markDoor(id string, on bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	t := h.turns[id]
	if t == nil || t.door == on {
		return
	}
	t.door = on
	if on {
		close(t.doorAt)
	} else {
		t.doorAt = make(chan struct{})
	}
}

// besideDoor runs an owner's call while a door holds the session's turn, as the owner's hands do: on
// the running browser as it is, which it never starts, wakes or replaces (a session that is not live
// is ErrNotLive), and recorded as a call is.
func (h *Host) besideDoor(ctx context.Context, sessionID, action string, by store.Actor, fn func(ctx context.Context, rt *runtime, p *page.Page, seen Seen) error) error {
	h.mu.Lock()
	t := h.hold(sessionID)
	h.mu.Unlock()
	defer h.drop(sessionID, t)
	select {
	case t.beside <- struct{}{}:
	case <-ctx.Done():
		return context.Cause(ctx)
	}
	defer func() { <-t.beside }()
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	h.mu.Lock()
	t.besideStop = stop
	rt := h.live[sessionID]
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		t.besideStop = nil
		h.mu.Unlock()
	}()
	if rt == nil {
		return ErrNotLive
	}
	select {
	case <-rt.browser.Exited():
		return ErrNotLive
	case <-rt.gone:
		return ErrNotLive
	default:
	}
	cur := rt.tabs.Selected()
	err := fn(ctx, rt, cur, Seen{})
	if ended(ctx) {
		return context.Cause(ctx)
	}
	select {
	case <-rt.done:
		return ErrInterrupted
	default:
	}
	ictx, cancel := context.WithTimeout(context.WithoutCancel(ctx), infoWait)
	defer cancel()
	if url, title, ierr := rt.tabs.Selected().Info(ictx); ierr == nil {
		if serr := h.cfg.Store.SetPage(sessionID, url, title); serr != nil {
			h.cfg.Log.Error("save session", "session", sessionID, "err", serr)
		}
	}
	now := h.now()
	h.mu.Lock()
	rt.lastUse = now
	h.mu.Unlock()
	if serr := h.cfg.Store.Touch(sessionID, now, action, by); serr != nil {
		h.cfg.Log.Error("save session", "session", sessionID, "err", serr)
	}
	h.cfg.OnChange()
	return err
}

func (h *Host) doorScope(ctx context.Context, rt *runtime, p *page.Page) (doorScope, error) {
	a := h.rule()
	if a == nil {
		return doorScope{}, errNoRule
	}
	conn := rt.browser.CDP()
	sc := doorScope{conn: conn, ctxID: rt.contextID, createCtx: rt.contextID, main: p.TargetID(),
		refused:   func(url string) string { return a.Refused(rt.workspaceID, url) },
		ownerHas:  func() bool { return h.Control(rt.sessionID) == ControlYou },
		onControl: func(fn func(string)) func() { return h.onControl(rt.sessionID, fn) },
		gone:      []<-chan struct{}{rt.done, rt.gone, rt.browser.Exited(), conn.Done()}}
	if rt.own {
		cctx, cancel := context.WithTimeout(ctx, doorWait)
		defer cancel()
		var res struct {
			TargetInfo struct {
				BrowserContextID string `json:"browserContextId"`
			} `json:"targetInfo"`
		}
		if err := conn.Browser().Call(cctx, "Target.getTargetInfo", map[string]any{"targetId": p.TargetID()}, &res); err != nil {
			return doorScope{}, fmt.Errorf("the session's browser context: %w", err)
		}
		sc.ctxID, sc.createCtx = res.TargetInfo.BrowserContextID, ""
	}
	return sc, nil
}

func doorDoneOf(ctx context.Context) string {
	cause := context.Cause(ctx)
	switch {
	case errors.Is(cause, ErrInterrupted):
		return DoorSessionEnded
	case errors.Is(cause, errStopping):
		return DoorStopping
	case cause != nil && !errors.Is(cause, context.Canceled) && !errors.Is(cause, context.DeadlineExceeded):
		return cause.Error()
	}
	return DoorClientClosed
}

type root struct {
	autoAttach, discover bool
	attached             map[string]chan struct{}
}

type door struct {
	sc   doorScope
	peer DoorPeer
	out  doorQueue

	mu        sync.Mutex
	roots     map[string]*root
	sessions  map[string]string
	via       map[string]string
	targetOf  map[string]string
	known     map[string]bool
	pending   map[int64]func()
	nextP     int64
	nextB     int
	standIn   map[string]string
	debugging map[string]bool
	owner     bool
	shut      bool

	calls, refused int
}

type targetInfo struct {
	TargetID         string `json:"targetId"`
	Type             string `json:"type"`
	URL              string `json:"url"`
	BrowserContextID string `json:"browserContextId"`
}

func runDoor(ctx context.Context, sc doorScope, peer DoorPeer) DoorStats {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	d := &door{sc: sc, peer: peer, roots: map[string]*root{"": {attached: map[string]chan struct{}{}}},
		sessions: map[string]string{}, via: map[string]string{}, targetOf: map[string]string{},
		known: map[string]bool{}, pending: map[int64]func(){}, standIn: map[string]string{}, debugging: map[string]bool{}}
	d.out.wake = make(chan struct{}, 1)
	off := sc.conn.Tap(d.onEvent)
	defer d.close(off)
	if sc.onControl != nil {
		d.owner = sc.ownerHas()
		defer sc.onControl(d.controlChanged)()
	}

	if raws, err := d.targetRaws(ctx); err == nil {
		d.mu.Lock()
		for _, r := range raws {
			var t targetInfo
			if json.Unmarshal(r, &t) == nil {
				d.known[t.TargetID] = true
			}
		}
		d.mu.Unlock()
	}

	ended := make(chan string, 3)
	go func() {
		for {
			msg, err := peer.Read(ctx)
			if err != nil {
				ended <- DoorClientClosed
				return
			}
			d.handle(ctx, msg)
		}
	}()
	go func() { ended <- d.write(ctx) }()
	gone := make(chan struct{})
	var goneOnce sync.Once
	for _, ch := range sc.gone {
		go func() {
			select {
			case <-ch:
				goneOnce.Do(func() { close(gone) })
			case <-ctx.Done():
			}
		}()
	}
	var why string
	select {
	case why = <-ended:
		if ctx.Err() != nil {
			why = doorDoneOf(ctx)
		}
	case <-ctx.Done():
		why = doorDoneOf(ctx)
	case <-gone:
		why = DoorBrowserEnded
	}
	d.mu.Lock()
	st := DoorStats{Calls: d.calls, Refused: d.refused, Why: why}
	d.mu.Unlock()
	return st
}

// When the owner takes it, a breakpoint the client set must not freeze the page under the owner's
// hands: the client's Debugger sessions skip every pause and go on; when the owner gives control back,
// pauses count again.
func (d *door) controlChanged(mode string) {
	you := mode == ControlYou
	d.mu.Lock()
	was := d.owner
	d.owner = you
	var sids []string
	for sid := range d.debugging {
		sids = append(sids, sid)
	}
	shut := d.shut
	d.mu.Unlock()
	if shut || was == you {
		return
	}
	ignore := func(json.RawMessage, error) {}
	for _, sid := range sids {
		if you {
			_, _ = d.sc.conn.Send(sid, "Debugger.setSkipAllPauses", json.RawMessage(`{"skip":true}`), ignore)
			_, _ = d.sc.conn.Send(sid, "Debugger.resume", json.RawMessage(`{}`), ignore)
		} else {
			_, _ = d.sc.conn.Send(sid, "Debugger.setSkipAllPauses", json.RawMessage(`{"skip":false}`), ignore)
		}
	}
}

// close stops the events, gives up the answers the browser still owes, drops what waits for the
// client, and detaches every session the door attached, which takes away what the client set on them
// (overrides, scripts, bindings) and lets a target it held at a breakpoint go on.
func (d *door) close(off func()) {
	off()
	d.mu.Lock()
	d.shut = true
	var mine []string
	for sid, parent := range d.sessions {
		if parent == "" {
			mine = append(mine, sid)
		}
	}
	pending := d.pending
	d.sessions, d.pending = map[string]string{}, map[int64]func(){}
	d.mu.Unlock()
	for _, forget := range pending {
		if forget != nil {
			forget()
		}
	}
	d.out.mu.Lock()
	d.out.items, d.out.size, d.out.over = nil, 0, true
	d.out.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), doorWait)
	defer cancel()
	for _, sid := range mine {
		_ = d.sc.conn.Browser().Call(ctx, "Target.detachFromTarget", map[string]any{"sessionId": sid}, nil)
	}
}

// A browser's events never wait for a client: one that does not read loses its door when doorMaxQueued
// bytes wait.
type doorQueue struct {
	mu    sync.Mutex
	items [][]byte
	size  int
	over  bool
	wake  chan struct{}
}

func (q *doorQueue) push(msg []byte) {
	q.mu.Lock()
	if !q.over {
		q.items = append(q.items, msg)
		q.size += len(msg)
		q.over = q.size > doorMaxQueued
	}
	q.mu.Unlock()
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

// write sends what waits to the client, in order, until ctx ends or the client does not take it, and
// says why it stopped.
func (d *door) write(ctx context.Context) string {
	for {
		d.out.mu.Lock()
		items, over := d.out.items, d.out.over
		d.out.items, d.out.size = nil, 0
		d.out.mu.Unlock()
		if over {
			return DoorSlowClient
		}
		for _, msg := range items {
			if err := d.peer.Write(ctx, msg); err != nil {
				return DoorClientClosed
			}
		}
		select {
		case <-d.out.wake:
		case <-ctx.Done():
			return DoorClientClosed
		}
	}
}

func quoted(s string) []byte {
	b, _ := json.Marshal(s)
	return b
}

func withSession(b []byte, sessionID string) []byte {
	if sessionID != "" {
		b = append(b, `,"sessionId":`...)
		b = append(b, quoted(sessionID)...)
	}
	return b
}

func (d *door) eventRaw(sessionID, method string, params json.RawMessage) {
	if len(params) == 0 {
		params = json.RawMessage(`{}`)
	}
	b := make([]byte, 0, len(params)+len(method)+len(sessionID)+40)
	b = append(b, `{"method":`...)
	b = append(b, quoted(method)...)
	b = withSession(b, sessionID)
	b = append(b, `,"params":`...)
	b = append(b, params...)
	b = append(b, '}')
	d.out.push(b)
}

func (d *door) event(sessionID, method string, params any) {
	raw, err := json.Marshal(params)
	if err == nil {
		d.eventRaw(sessionID, method, raw)
	}
}

func (d *door) answer(id int64, sessionID string, result json.RawMessage) {
	if len(result) == 0 {
		result = json.RawMessage(`{}`)
	}
	b := make([]byte, 0, len(result)+len(sessionID)+40)
	b = append(b, `{"id":`...)
	b = strconv.AppendInt(b, id, 10)
	b = withSession(b, sessionID)
	b = append(b, `,"result":`...)
	b = append(b, result...)
	b = append(b, '}')
	d.out.push(b)
}

func (d *door) fail(id int64, sessionID string, err error) {
	e := &cdp.Error{Code: -32000, Message: err.Error()}
	var ce *cdp.Error
	if errors.As(err, &ce) {
		e = ce
	} else if errors.Is(err, cdp.ErrClosed) {
		e.Message = "the browser ended"
	}
	raw, _ := json.Marshal(e)
	b := []byte(`{"id":`)
	b = strconv.AppendInt(b, id, 10)
	b = withSession(b, sessionID)
	b = append(b, `,"error":`...)
	b = append(b, raw...)
	b = append(b, '}')
	d.out.push(b)
}

func (d *door) refuse(id int64, sessionID, method, why string) {
	d.mu.Lock()
	d.refused++
	d.mu.Unlock()
	d.fail(id, sessionID, &cdp.Error{Code: -32000, Message: "durablebrowsers: " + method + " is not allowed through the CDP door: " + why})
}

// noTarget is what the browser says of a target it does not have; the door says it of one of another
// session too, so that nothing tells them apart.
var noTarget = &cdp.Error{Code: -32602, Message: "No target with given id found"}

var noSession = &cdp.Error{Code: -32001, Message: "Session with given id not found."}

// onEvent is the tap on the browser's connection: it runs on the reader's goroutine and must not wait.
func (d *door) onEvent(e cdp.Event) {
	if e.SessionID == "" {
		d.onBrowserEvent(e)
		return
	}
	d.mu.Lock()
	_, mine := d.sessions[e.SessionID]
	shut := d.shut
	d.mu.Unlock()
	if !mine || shut {
		return
	}
	switch e.Method {
	case "Target.attachedToTarget":
		var ev struct {
			SessionID  string     `json:"sessionId"`
			TargetInfo targetInfo `json:"targetInfo"`
		}
		if json.Unmarshal(e.Params, &ev) != nil || ev.SessionID == "" {
			return
		}
		if c := ev.TargetInfo.BrowserContextID; (c != "" && c != d.sc.ctxID) || !webAddress(ev.TargetInfo.URL) {
			// Never one of another context or of an extension; were it, it is let go unseen.
			go d.detach(ev.SessionID)
			return
		}
		d.mu.Lock()
		d.sessions[ev.SessionID] = e.SessionID
		d.targetOf[ev.SessionID] = ev.TargetInfo.TargetID
		d.mu.Unlock()
	case "Target.detachedFromTarget":
		var ev struct {
			SessionID string `json:"sessionId"`
		}
		if json.Unmarshal(e.Params, &ev) == nil {
			d.forget(ev.SessionID)
		}
	case "Fetch.requestPaused", "Fetch.authRequired", "Network.requestIntercepted":
		return // the guard's; a door never has Fetch
	}
	d.eventRaw(e.SessionID, e.Method, e.Params)
}

func (d *door) forget(sid string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	drop := []string{sid}
	for len(drop) > 0 {
		s := drop[0]
		drop = drop[1:]
		delete(d.sessions, s)
		delete(d.targetOf, s)
		delete(d.via, s)
		delete(d.debugging, s)
		for child, parent := range d.sessions {
			if parent == s {
				drop = append(drop, child)
			}
		}
	}
}

func (d *door) detach(sid string) {
	ctx, cancel := context.WithTimeout(context.Background(), doorWait)
	defer cancel()
	_ = d.sc.conn.Browser().Call(ctx, "Target.detachFromTarget", map[string]any{"sessionId": sid}, nil)
}

var doorKinds = map[string]bool{"page": true, "iframe": true, "worker": true, "shared_worker": true, "service_worker": true}

func webAddress(u string) bool {
	scheme := u
	for i := 0; i < len(u); i++ {
		if u[i] == ':' {
			scheme = u[:i]
			break
		}
	}
	if scheme == u {
		return u == ""
	}
	switch scheme {
	case "http", "https", "about", "data", "blob", "file", "chrome-error":
		return true
	}
	return false
}

func (d *door) inScope(t targetInfo) bool {
	return t.TargetID != "" && t.BrowserContextID == d.sc.ctxID && doorKinds[t.Type] && webAddress(t.URL)
}

func attachable(kind string) bool { return kind == "page" || kind == "service_worker" }

func (d *door) rootsWhere(want func(r *root) bool) []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []string
	for id, r := range d.roots {
		if want(r) {
			out = append(out, id)
		}
	}
	return out
}

func (d *door) onBrowserEvent(e cdp.Event) {
	switch e.Method {
	case "Target.targetCreated", "Target.targetInfoChanged":
		var ev struct {
			TargetInfo json.RawMessage `json:"targetInfo"`
		}
		var t targetInfo
		if json.Unmarshal(e.Params, &ev) != nil || json.Unmarshal(ev.TargetInfo, &t) != nil || !d.inScope(t) {
			return
		}
		d.mu.Lock()
		if d.shut {
			d.mu.Unlock()
			return
		}
		d.known[t.TargetID] = true
		d.mu.Unlock()
		for _, id := range d.rootsWhere(func(r *root) bool { return r.discover }) {
			d.eventRaw(id, e.Method, e.Params)
		}
		if e.Method == "Target.targetCreated" && attachable(t.Type) {
			for _, id := range d.rootsWhere(func(r *root) bool { return r.autoAttach }) {
				go d.autoAttachTo(context.Background(), id, t.TargetID, ev.TargetInfo)
			}
		}
	case "Target.targetDestroyed", "Target.targetCrashed":
		var ev struct {
			TargetID string `json:"targetId"`
		}
		if json.Unmarshal(e.Params, &ev) != nil {
			return
		}
		d.mu.Lock()
		known := d.known[ev.TargetID] && !d.shut
		if e.Method == "Target.targetDestroyed" {
			delete(d.known, ev.TargetID)
			for _, r := range d.roots {
				delete(r.attached, ev.TargetID)
			}
		}
		d.mu.Unlock()
		if known {
			for _, id := range d.rootsWhere(func(r *root) bool { return r.discover }) {
				d.eventRaw(id, e.Method, e.Params)
			}
		}
	case "Target.detachedFromTarget":
		var ev struct {
			SessionID string `json:"sessionId"`
		}
		if json.Unmarshal(e.Params, &ev) != nil {
			return
		}
		d.mu.Lock()
		parent, mine := d.sessions[ev.SessionID]
		via := d.via[ev.SessionID]
		shut := d.shut
		d.mu.Unlock()
		if mine && parent == "" && !shut {
			d.forget(ev.SessionID)
			d.eventRaw(via, e.Method, e.Params)
		}
	}
}

func (d *door) targetRaws(ctx context.Context) ([]json.RawMessage, error) {
	cctx, cancel := context.WithTimeout(ctx, doorWait)
	defer cancel()
	var res struct {
		TargetInfos []json.RawMessage `json:"targetInfos"`
	}
	if err := d.sc.conn.Browser().Call(cctx, "Target.getTargets", nil, &res); err != nil {
		return nil, err
	}
	out := []json.RawMessage{}
	for _, r := range res.TargetInfos {
		var t targetInfo
		if json.Unmarshal(r, &t) == nil && d.inScope(t) {
			out = append(out, r)
		}
	}
	return out, nil
}

func (d *door) target(ctx context.Context, id string) (json.RawMessage, targetInfo, error) {
	if id == "" {
		return nil, targetInfo{}, noTarget
	}
	cctx, cancel := context.WithTimeout(ctx, doorWait)
	defer cancel()
	var res struct {
		TargetInfo json.RawMessage `json:"targetInfo"`
	}
	if err := d.sc.conn.Browser().Call(cctx, "Target.getTargetInfo", map[string]any{"targetId": id}, &res); err != nil {
		var ce *cdp.Error
		if errors.As(err, &ce) {
			return nil, targetInfo{}, noTarget
		}
		return nil, targetInfo{}, err
	}
	var t targetInfo
	if json.Unmarshal(res.TargetInfo, &t) != nil || !d.inScope(t) {
		return nil, targetInfo{}, noTarget
	}
	return res.TargetInfo, t, nil
}

var errShut = errors.New("the CDP door closed")

func (d *door) attach(ctx context.Context, via, targetID string, info json.RawMessage) (string, error) {
	cctx, cancel := context.WithTimeout(ctx, doorWait)
	defer cancel()
	var res struct {
		SessionID string `json:"sessionId"`
	}
	if err := d.sc.conn.Browser().Call(cctx, "Target.attachToTarget", map[string]any{"targetId": targetID, "flatten": true}, &res); err != nil {
		return "", err
	}
	d.mu.Lock()
	if d.shut {
		d.mu.Unlock()
		go d.detach(res.SessionID)
		return "", errShut
	}
	d.sessions[res.SessionID] = ""
	d.via[res.SessionID] = via
	d.targetOf[res.SessionID] = targetID
	d.known[targetID] = true
	d.mu.Unlock()
	d.event(via, "Target.attachedToTarget", map[string]any{"sessionId": res.SessionID, "targetInfo": info, "waitingForDebugger": false})
	return res.SessionID, nil
}

func (d *door) autoAttachTo(ctx context.Context, via, targetID string, info json.RawMessage) {
	d.mu.Lock()
	r := d.roots[via]
	if r == nil || d.shut || !r.autoAttach {
		d.mu.Unlock()
		return
	}
	if ch, ok := r.attached[targetID]; ok {
		d.mu.Unlock()
		select {
		case <-ch:
		case <-ctx.Done():
		}
		return
	}
	ch := make(chan struct{})
	r.attached[targetID] = ch
	d.mu.Unlock()
	defer close(ch)
	if _, err := d.attach(ctx, via, targetID, info); err != nil {
		d.mu.Lock()
		if r.attached[targetID] == ch {
			delete(r.attached, targetID)
		}
		d.mu.Unlock()
	}
}
