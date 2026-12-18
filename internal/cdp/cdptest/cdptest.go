// Package cdptest is a fake browser.
package cdptest

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"maps"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp"
)

const (
	NodeField  = 11
	NodeButton = 12
	NodeLink   = 13
	NodeFrame  = 14
	// NodeBanner is a dialog "Cookies" that a test puts in the way of an action with Browser.Blocker.
	NodeBanner      = 15
	NodeMedia       = 16
	NodeFrameField  = 21
	NodeFrameButton = 22
)

type FrameKind int

const (
	NoFrame FrameKind = iota
	LocalFrame
	RemoteFrame
)

const (
	FrameLeft = 1000
	FrameTop  = 500
)

var JPEG = func() []byte {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewGray(image.Rect(0, 0, 8, 8)), nil); err != nil {
		panic(err)
	}
	return buf.Bytes()
}()

type Animation struct {
	ID, Name, Type string
	Duration       float64
	Delay          float64
	Iterations     float64
	Easing         string
	Node           int
	Props          []string
}

type Media struct {
	Time, Duration float64 // seconds; a Duration below 0 is not known
	Paused, Ended  bool
	Rate           float64 // 1 when 0
	Step           float64
	Plays          int
	Rates          []float64
}

func (m *Media) read(args []any) map[string]any {
	if m.Rate == 0 {
		m.Rate = 1
	}
	if len(args) > 1 {
		if r, ok := args[1].(float64); ok && r > 0 {
			m.Rate = r
			m.Rates = append(m.Rates, r)
		}
	}
	if len(args) > 0 {
		if play, _ := args[0].(bool); play && m.Paused {
			m.Paused, m.Ended = false, false
			m.Plays++
		}
	}
	if !m.Paused {
		m.Time += m.Step * m.Rate
		if m.Duration > 0 && m.Time >= m.Duration {
			m.Time, m.Paused, m.Ended = m.Duration, true, true
		}
	}
	d := m.Duration
	if d <= 0 {
		d = -1
	}
	return map[string]any{"t": m.Time, "d": d, "paused": m.Paused, "ended": m.Ended, "rate": m.Rate, "kind": "video"}
}

type Tab struct {
	ID           string
	Context      string
	URL          string
	Title        string
	Field        string // what was typed into the field
	Transcript   string
	Clicks       []int // the nodes that were clicked, in order
	FrameField   string
	FrameClicks  []int
	NestedClicks []int
	focus        string // "field", "frame" or nothing
	loader       int
	casting      bool
	frameSess    string // the session of the frame in another process
	nestSess     string // the session of the frame in that frame
	frameDoc     int    // times the frame went to another document
	unsettled    int    // reads of the frame's box that still see it move
	crashed      bool   // its renderer crashed: its sessions answer nothing but errors
	silent       bool   // its sessions answer nothing (see SilenceTab, SilentNewTabs)

	ViewWidth, ViewHeight int
	ViewScale             float64
	ViewMobile, ViewTouch bool
	UserAgent             string

	ScrollX, ScrollY float64
	Storage          [][2]string
	Local            map[string][][2]string
	IDB              map[string]json.RawMessage
	Scripts          map[string]string

	Mouse         []string
	Points        []string // each mouse event as "type x,y"
	WheelTaken    bool     // the page cancels the browser's own scroll of a wheel
	Dropped       string   // what a drag's drop did: "drop", "changed" or "" for nothing
	Keys          []string
	Selected      []string
	Files         []string
	ReducedMotion bool
	Animations    []Animation
	Media         *Media
	Shots         [][]byte
	AnimRate      float64
	AnimOn        bool
	Sought        []string
	Clock         []string
	animFired     bool
	enabled       map[string]bool
	x             tabExtra
}

func (t *Tab) FrameID() string { return "F" + t.ID }

func (t *Tab) NestID() string { return "G" + t.ID }

type Browser struct {
	conn *cdp.Conn
	in   chan []byte
	out  chan []byte
	done chan struct{}
	once sync.Once

	mu       sync.Mutex
	next     int
	contexts map[string]bool
	tabs     map[string]*Tab // by target id
	sessions map[string]*Tab // by session id
	frames   map[string]*Tab // the sessions of frames in other processes
	calls    []string
	sent     []string // each call as "method params"
	Fail     map[string]string
	// Silent names methods that never get an answer, as a page that waits for a server answers nothing.
	Silent       map[string]bool
	Frame        FrameKind
	Tree         []map[string]any
	FrameSilent  bool
	LateAttach   bool
	Nested       bool
	FrameSettles int
	Ready        map[int][]string
	Blocker      int
	// OwnControl is the node the page says is the own control of an element that is covered, 0 for none.
	OwnControl int
	Kinds      map[int]string
	HTMLDrag   bool
	moving     map[int]bool
	covering   bool

	patterns    []fetchPattern
	paused      map[string]paused
	pausedCount int
	stopped     []string

	discover  bool
	cookies   map[string][]Cookie
	local     map[string]map[string][][2]string
	idb       map[string]map[string]json.RawMessage
	Fulfilled []string
	log       string

	Script  map[string]Script
	scripts map[string]Script
	// Resources are the bytes Page.getResourceContent gives, by address.
	Resources     map[string][]byte
	Evaluated     []string
	EvalArgs      []string
	SilentNewTabs bool
	Activated     []string
	Terminated    int
	Processes     func() []ProcessInfo
	Burned        int
	netClock      float64
	// FrameOrigin is the origin the frame's document reports to a fill of a secret, "" for the tab's own.
	FrameOrigin, SecretFocus, SecretOrigin string
	// SecretType, when set, is the type the field has by the time the typing runs.
	SecretType     string
	SecretFails    bool
	SwapToPassword bool
	probes         int
	ext            browserExtra
}

// Hang makes it never answer.
type Script struct {
	Value     any
	JSON      string
	Throw     string
	Hang      bool
	Undefined bool
	Length    int
}

type paused struct {
	url     string
	tab     *Tab
	frame   string // the frame the request says it is of, the tab's id when empty
	session string
	nav     bool
	reply   *request
}

type deferred struct{}

const (
	NestLeft = 100
	NestTop  = 200
)

const (
	inTab = iota
	inFrame
	inNest
)

func New() *Browser {
	b := &Browser{
		in:       make(chan []byte, 256),
		out:      make(chan []byte, 256),
		done:     make(chan struct{}),
		contexts: map[string]bool{},
		cookies:  map[string][]Cookie{},
		tabs:     map[string]*Tab{},
		sessions: map[string]*Tab{},
		frames:   map[string]*Tab{},
		Fail:     map[string]string{},
		Silent:   map[string]bool{},
		paused:   map[string]paused{},
		Ready:    map[int][]string{},
		Kinds:    map[int]string{},
		moving:   map[int]bool{},
		Script:   map[string]Script{},
		scripts:  map[string]Script{},
	}
	b.tabs["T0"] = &Tab{ID: "T0", URL: "about:blank"}
	b.conn = cdp.NewConn(&link{b: b})
	go b.serve()
	return b
}

// Change runs fn with the browser's lock held.
func (b *Browser) Change(fn func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	fn()
}

func (b *Browser) CDP() *cdp.Conn { return b.conn }

func (b *Browser) Close(context.Context) error {
	b.once.Do(func() { close(b.done) })
	return nil
}

func (b *Browser) Exited() <-chan struct{} { return b.done }

func (b *Browser) Crash() { _ = b.Close(context.Background()) }

// CrashTab crashes one tab's renderer while the browser lives, as chrome://crash does.
func (b *Browser) CrashTab(targetID string) bool {
	b.mu.Lock()
	t := b.tabs[targetID]
	var events []map[string]any
	if t != nil {
		t.crashed = true
		events = b.tabEvents(t, "Inspector.targetCrashed", func(string) any { return map[string]any{} })
		if b.discover {
			events = append(events, event("", "Target.targetCrashed", map[string]any{"targetId": t.ID, "status": "crashed", "errorCode": 11}))
		}
	}
	b.mu.Unlock()
	b.sendAll(events)
	return t != nil
}

func (b *Browser) CloseTab(targetID string) bool {
	b.mu.Lock()
	t := b.tabs[targetID]
	var events []map[string]any
	if t != nil {
		events = b.closeTab(t)
	}
	b.mu.Unlock()
	b.sendAll(events)
	return t != nil
}

func (b *Browser) closeTab(t *Tab) []map[string]any {
	var events []map[string]any
	delete(b.tabs, t.ID)
	for sid, st := range b.sessions {
		if st == t {
			delete(b.sessions, sid)
			events = append(events, event("", "Target.detachedFromTarget", map[string]any{"sessionId": sid, "targetId": t.ID}))
		}
	}
	if b.discover {
		events = append(events, event("", "Target.targetDestroyed", map[string]any{"targetId": t.ID}))
	}
	return events
}

func (b *Browser) created(t *Tab) []map[string]any {
	if !b.discover {
		return nil
	}
	return []map[string]any{event("", "Target.targetCreated", map[string]any{"targetInfo": map[string]any{
		"targetId": t.ID, "type": "page", "url": t.URL, "title": t.Title, "browserContextId": t.Context}})}
}

func (b *Browser) SilenceTab(targetID string, silent bool) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	t := b.tabs[targetID]
	if t == nil {
		return false
	}
	t.silent = silent
	return true
}

func (b *Browser) OpenPrerender(openerID, address string) bool {
	b.mu.Lock()
	o := b.tabs[openerID]
	if o == nil {
		b.mu.Unlock()
		return false
	}
	b.next++
	id := fmt.Sprintf("T%d", b.next)
	var events []map[string]any
	if b.discover {
		events = []map[string]any{event("", "Target.targetCreated", map[string]any{"targetInfo": map[string]any{
			"targetId": id, "type": "page", "subtype": "prerender", "url": address, "browserContextId": o.Context}})}
	}
	b.mu.Unlock()
	b.sendAll(events)
	return true
}

func (b *Browser) OpenPopup(openerID, address string) (string, bool) {
	b.mu.Lock()
	o := b.tabs[openerID]
	if o == nil {
		b.mu.Unlock()
		return "", false
	}
	b.next++
	t := &Tab{ID: fmt.Sprintf("T%d", b.next), Context: o.Context, URL: address, Title: "Fake page", silent: b.SilentNewTabs}
	if address == "" {
		t.URL = "about:blank"
	}
	b.tabs[t.ID] = t
	events := b.created(t)
	b.mu.Unlock()
	b.sendAll(events)
	return t.ID, true
}

func (b *Browser) SetLog(text string) {
	b.mu.Lock()
	b.log = text
	b.mu.Unlock()
}

// LogTail is the last lines of the browser's own log, as chrome.Process keeps them.
func (b *Browser) LogTail() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.log
}

func (b *Browser) Calls() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.calls...)
}

func (b *Browser) Sent() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.sent...)
}

func (b *Browser) Tabs() []Tab {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []Tab
	for _, t := range b.tabs {
		c := *t
		c.Storage = append([][2]string(nil), t.Storage...)
		c.Scripts = maps.Clone(t.Scripts)
		out = append(out, c)
	}
	return out
}

// SetTree replaces the accessibility tree of every tab's main document, as a page that changed would.
func (b *Browser) SetTree(nodes []map[string]any) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.Tree = nodes
}

// Edit changes a tab as its page would.
func (b *Browser) Edit(targetID string, fn func(t *Tab)) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	t := b.tabs[targetID]
	if t == nil {
		return false
	}
	fn(t)
	return true
}

// Cookie is a cookie of the fake browser, with the fields Storage.setCookies needs to put it back.
type Cookie struct {
	Name     string  `json:"name"`
	Value    string  `json:"value"`
	Domain   string  `json:"domain"`
	Path     string  `json:"path"`
	Expires  float64 `json:"expires,omitempty"`
	HTTPOnly bool    `json:"httpOnly,omitempty"`
	Secure   bool    `json:"secure,omitempty"`
	SameSite string  `json:"sameSite,omitempty"`
	// PartitionKey is a partitioned cookie's key.
	PartitionKey string `json:"partitionKey,omitempty"`
}

func (b *Browser) setCookie(contextID string, c Cookie) {
	jar := b.cookies[contextID]
	for i, o := range jar {
		if o.Name == c.Name && o.Domain == c.Domain && o.Path == c.Path && o.PartitionKey == c.PartitionKey {
			jar[i] = c
			return
		}
	}
	b.cookies[contextID] = append(jar, c)
}

// SetCookie puts a cookie in a browser context's jar, as a site's answer would.
func (b *Browser) SetCookie(contextID string, c Cookie) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.setCookie(contextID, c)
}

// Cookies are the cookies of a browser context, "" for the default one.
func (b *Browser) Cookies(contextID string) []Cookie {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]Cookie(nil), b.cookies[contextID]...)
}

func (b *Browser) TabAt(address string) (Tab, bool) {
	for _, t := range b.Tabs() {
		if t.URL == address {
			return t, true
		}
	}
	return Tab{}, false
}

type link struct{ b *Browser }

func (l *link) Read() ([]byte, error) {
	select {
	case m := <-l.b.out:
		return m, nil
	case <-l.b.done:
		return nil, fmt.Errorf("the fake browser ended")
	}
}

func (l *link) Write(m []byte) error {
	select {
	case l.b.in <- append([]byte(nil), m...):
		return nil
	case <-l.b.done:
		return fmt.Errorf("the fake browser ended")
	}
}

func (l *link) Close() error { return l.b.Close(context.Background()) }

type request struct {
	ID        int64           `json:"id"`
	SessionID string          `json:"sessionId"`
	Method    string          `json:"method"`
	Params    json.RawMessage `json:"params"`
}

func (b *Browser) serve() {
	for {
		select {
		case m := <-b.in:
			var r request
			if json.Unmarshal(m, &r) != nil {
				continue
			}
			b.mu.Lock()
			b.sent = append(b.sent, r.Method+" "+string(r.Params))
			silent := b.Silent[r.Method] || b.sessions[r.SessionID] != nil && b.sessions[r.SessionID].silent || b.FrameSilent && (b.frames[r.SessionID] != nil ||
				r.Method == "Accessibility.getFullAXTree" && strings.Contains(string(r.Params), "frameId"))
			if silent {
				b.calls = append(b.calls, r.Method)
			}
			b.mu.Unlock()
			if silent {
				continue
			}
			result, events, err := b.handle(r)
			if _, later := result.(deferred); later {
				for _, e := range events {
					b.send(e)
				}
				continue
			}
			reply := map[string]any{"id": r.ID}
			if r.SessionID != "" {
				reply["sessionId"] = r.SessionID
			}
			if err != "" {
				reply["error"] = map[string]any{"code": -32000, "message": err}
			} else {
				reply["result"] = result
			}
			b.send(reply)
			for _, e := range events {
				b.send(e)
			}
			b.replayBlocked()
			if r.Method == "Browser.close" {
				_ = b.Close(context.Background())
			}
		case <-b.done:
			return
		}
	}
}

func (b *Browser) send(v any) {
	data, _ := json.Marshal(v)
	select {
	case b.out <- data:
	case <-b.done:
	}
}

func event(session, method string, params any) map[string]any {
	return map[string]any{"sessionId": session, "method": method, "params": params}
}

func (b *Browser) handle(r request) (result any, events []map[string]any, fail string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.calls = append(b.calls, r.Method)
	if msg, ok := b.Fail[r.Method]; ok {
		return nil, nil, msg
	}
	var p map[string]any
	_ = json.Unmarshal(r.Params, &p)
	str := func(k string) string { s, _ := p[k].(string); return s }
	num := func(k string) int { f, _ := p[k].(float64); return int(f) }
	tab := b.sessions[r.SessionID]
	where := inTab
	if tab == nil {
		if t := b.frames[r.SessionID]; t != nil {
			switch r.SessionID {
			case t.frameSess:
				tab, where = t, inFrame
			case t.nestSess:
				tab, where = t, inNest
			}
		}
	}
	if tab != nil {
		b.shareStorage(tab)
	}
	none := map[string]any{}
	if res, events, fail, ok := b.browserLevel(r, p); ok {
		return res, events, fail
	}

	switch r.Method {
	case "Browser.getVersion":
		return map[string]any{"product": "Chrome/fake"}, nil, ""
	case "Browser.close":
		return none, nil, ""
	case "Target.createBrowserContext":
		b.next++
		id := fmt.Sprintf("C%d", b.next)
		b.contexts[id] = true
		return map[string]any{"browserContextId": id}, nil, ""
	case "Target.disposeBrowserContext":
		id := str("browserContextId")
		if !b.contexts[id] {
			return nil, nil, "Failed to find context with id " + id
		}
		delete(b.contexts, id)
		delete(b.cookies, id)
		for tid, t := range b.tabs {
			if t.Context == id {
				delete(b.tabs, tid)
			}
		}
		return none, nil, ""
	case "Storage.getCookies":
		id := str("browserContextId")
		if id != "" && !b.contexts[id] {
			return nil, nil, "Failed to find browser context with id " + id
		}
		return map[string]any{"cookies": append([]Cookie{}, b.cookies[id]...)}, nil, ""
	case "Storage.clearCookies":
		id := str("browserContextId")
		if id != "" && !b.contexts[id] {
			return nil, nil, "Failed to find browser context with id " + id
		}
		delete(b.cookies, id)
		return none, nil, ""
	case "Network.deleteCookies":
		if tab == nil {
			return nil, nil, "Network.deleteCookies needs a tab's session"
		}
		var kept []Cookie
		for _, c := range b.cookies[tab.Context] {
			if c.Name != str("name") || c.Domain != str("domain") || c.Path != str("path") || c.PartitionKey != str("partitionKey") {
				kept = append(kept, c)
			}
		}
		b.cookies[tab.Context] = kept
		return none, nil, ""
	case "Storage.setCookies":
		id := str("browserContextId")
		if id != "" && !b.contexts[id] {
			return nil, nil, "Failed to find browser context with id " + id
		}
		var in struct {
			Cookies []Cookie `json:"cookies"`
		}
		if err := json.Unmarshal(r.Params, &in); err != nil {
			return nil, nil, "Invalid parameters"
		}
		for _, c := range in.Cookies {
			b.setCookie(id, c)
		}
		return none, nil, ""
	case "Target.createTarget":
		if c := str("browserContextId"); c != "" && !b.contexts[c] {
			return nil, nil, "Failed to find browser context with id " + c
		}
		b.next++
		t := &Tab{ID: fmt.Sprintf("T%d", b.next), Context: str("browserContextId"), URL: str("url"), silent: b.SilentNewTabs}
		b.tabs[t.ID] = t
		return map[string]any{"targetId": t.ID}, b.created(t), ""
	case "SystemInfo.getProcessInfo":
		if b.Processes == nil || r.SessionID != "" {
			return nil, nil, "'SystemInfo.getProcessInfo' wasn't found"
		}
		infos := []map[string]any{}
		for _, p := range b.Processes() {
			infos = append(infos, map[string]any{"type": p.Type, "id": p.ID, "cpuTime": p.CPUTime})
		}
		return map[string]any{"processInfo": infos}, nil, ""
	case "Target.getTargets":
		var infos []map[string]any
		for _, t := range b.tabs {
			infos = append(infos, map[string]any{"targetId": t.ID, "type": "page", "url": t.URL, "title": t.Title, "browserContextId": t.Context})
		}
		return map[string]any{"targetInfos": infos}, nil, ""
	case "Target.getTargetInfo":
		t := b.tabs[str("targetId")]
		if t == nil {
			return nil, nil, "No target with given id found"
		}
		return map[string]any{"targetInfo": map[string]any{"targetId": t.ID, "type": "page", "url": t.URL, "title": t.Title, "browserContextId": t.Context}}, nil, ""
	case "Target.attachToTarget":
		t := b.tabs[str("targetId")]
		if t == nil {
			return nil, nil, "No target with given id found"
		}
		b.next++
		sid := fmt.Sprintf("S%d", b.next)
		b.sessions[sid] = t
		return map[string]any{"sessionId": sid}, nil, ""
	case "Target.detachFromTarget":
		sid := str("sessionId")
		t := b.sessions[sid]
		if t == nil {
			return nil, nil, "No session with given id"
		}
		delete(b.sessions, sid)
		return none, []map[string]any{event("", "Target.detachedFromTarget", map[string]any{"sessionId": sid, "targetId": t.ID})}, ""
	case "Target.closeTarget":
		t := b.tabs[str("targetId")]
		if t == nil {
			return nil, nil, "No target with given id found"
		}
		return map[string]any{"success": true}, b.closeTab(t), ""
	case "Target.activateTarget":
		if b.tabs[str("targetId")] == nil {
			return nil, nil, "No target with given id found"
		}
		b.Activated = append(b.Activated, str("targetId"))
		return none, nil, ""
	case "Target.setDiscoverTargets":
		if r.SessionID == "" {
			b.discover, _ = p["discover"].(bool)
		}
		return none, nil, ""
	case "Fetch.disable":
		if r.SessionID == "" {
			b.patterns = nil
		}
		return none, nil, ""
	case "Fetch.enable":
		if r.SessionID != "" {
			return nil, nil, "the fake browser stops requests on its own session only"
		}
		var params struct {
			Patterns []struct {
				URLPattern   string `json:"urlPattern"`
				ResourceType string `json:"resourceType"`
			} `json:"patterns"`
		}
		_ = json.Unmarshal(r.Params, &params)
		b.patterns = nil
		for _, p := range params.Patterns {
			b.patterns = append(b.patterns, fetchPattern{p.URLPattern, p.ResourceType})
		}
		return none, nil, ""
	case "Fetch.failRequest", "Fetch.continueRequest", "Fetch.fulfillRequest":
		pr, ok := b.paused[str("requestId")]
		if !ok {
			return nil, nil, "Invalid InterceptionId."
		}
		delete(b.paused, str("requestId"))
		var events []map[string]any
		reply := func(result any) {
			if pr.reply != nil {
				m := map[string]any{"id": pr.reply.ID, "result": result}
				if pr.reply.SessionID != "" {
					m["sessionId"] = pr.reply.SessionID
				}
				events = append(events, m)
			}
		}
		switch {
		case r.Method == "Fetch.failRequest":
			b.stopped = append(b.stopped, pr.url)
			reply(map[string]any{"frameId": pr.tab.ID, "errorText": "net::ERR_BLOCKED_BY_CLIENT"})
		case pr.nav:
			if r.Method == "Fetch.fulfillRequest" {
				b.Fulfilled = append(b.Fulfilled, pr.url)
			}
			result, evs, _ := b.navigate(pr.session, pr.tab, pr.url)
			reply(result)
			events = append(events, evs...)
		}
		return none, events, ""
	}

	if tab == nil {
		return nil, nil, "Session with given id not found."
	}
	if _, open := b.tabs[tab.ID]; !open {
		return nil, nil, "Session with given id not found."
	}
	if tab.crashed {
		return nil, nil, "Target crashed"
	}
	if res, events, fail, ok := b.tabLevel(r, tab, p); ok {
		return res, events, fail
	}
	switch r.Method {
	case "Inspector.enable":
		return none, nil, ""
	case "Runtime.enable", "Network.enable":
		if where == inTab {
			if tab.enabled == nil {
				tab.enabled = map[string]bool{}
			}
			tab.enabled[strings.Split(r.Method, ".")[0]] = true
		}
		return none, nil, ""
	case "Runtime.terminateExecution":
		b.Terminated++
		return none, nil, ""
	case "Page.enable", "Page.setLifecycleEventsEnabled", "Page.stopScreencast", "Page.screencastFrameAck", "Page.stopLoading",
		"DOM.scrollIntoViewIfNeeded", "Input.setInterceptDrags", "Runtime.releaseObjectGroup":
		if r.Method == "Page.stopScreencast" {
			tab.casting = false
		}
		if r.Method == "DOM.scrollIntoViewIfNeeded" && where == inTab && num("backendNodeId") == NodeFrame {
			tab.unsettled = b.FrameSettles // the frame moves for a while, as a scroll across processes does
		}
		return none, nil, ""
	case "Runtime.callFunctionOn":
		return b.callFunction(tab, where, p)
	case "Input.dispatchKeyEvent":
		tab.Keys = append(tab.Keys, fmt.Sprintf("%s %s %d", str("type"), str("key"), num("modifiers")))
		return none, nil, ""
	case "Input.dispatchDragEvent":
		tab.Mouse = append(tab.Mouse, "drag "+str("type"))
		return none, nil, ""
	case "DOM.setFileInputFiles":
		tab.Files = nil
		files, _ := p["files"].([]any)
		for _, f := range files {
			s, _ := f.(string)
			tab.Files = append(tab.Files, s)
		}
		return none, nil, ""
	case "Emulation.setEmulatedMedia":
		var params struct {
			Features []struct{ Name, Value string } `json:"features"`
		}
		_ = json.Unmarshal(r.Params, &params)
		for _, f := range params.Features {
			if f.Name == "prefers-reduced-motion" {
				tab.ReducedMotion = f.Value == "reduce"
			}
		}
		return none, nil, ""
	case "Accessibility.getPartialAXTree":
		if num("backendNodeId") != NodeBanner {
			return map[string]any{"nodes": []any{}}, nil, ""
		}
		banner := ax("b2", "dialog", "Cookies", NodeBanner, "b3")
		banner["parentId"] = "b1"
		text := ax("b3", "StaticText", "We use cookies", 0)
		text["parentId"] = "b2"
		return map[string]any{"nodes": []any{ax("b1", "RootWebArea", tab.Title, 1, "b2"), banner, text}}, nil, ""
	case "Target.setAutoAttach":
		switch {
		case where == inTab && b.Frame == RemoteFrame && tab.frameSess == "" && !b.LateAttach:
			return none, []map[string]any{b.attachFrame(r.SessionID, tab)}, ""
		case where == inFrame && b.Nested && tab.nestSess == "":
			b.next++
			tab.nestSess = fmt.Sprintf("S%d", b.next)
			b.frames[tab.nestSess] = tab
			info := map[string]any{"targetId": tab.NestID(), "type": "iframe", "url": "https://ads.test/", "attached": true}
			return none, []map[string]any{event(r.SessionID, "Target.attachedToTarget", map[string]any{"sessionId": tab.nestSess, "targetInfo": info, "waitingForDebugger": false})}, ""
		}
		return none, nil, ""
	case "DOM.describeNode":
		id := num("backendNodeId")
		if obj := str("objectId"); obj != "" {
			fmt.Sscanf(obj, "O%d", &id)
		}
		n := map[string]any{"backendNodeId": id, "nodeName": "DIV"}
		if id == NodeFrame {
			switch {
			case where == inTab && b.Frame != NoFrame:
				n["nodeName"], n["frameId"] = "IFRAME", tab.FrameID()
			case where == inFrame && b.Nested:
				n["nodeName"], n["frameId"] = "IFRAME", tab.NestID()
			}
		}
		return map[string]any{"node": n}, nil, ""
	case "DOM.getBoxModel":
		var l, t float64
		switch {
		case where == inTab && b.Frame != NoFrame && num("backendNodeId") == NodeFrame:
			l, t = FrameLeft, FrameTop
			if tab.unsettled > 0 {
				l += float64(300 * tab.unsettled) // still moving
				tab.unsettled--
			}
		case where == inFrame && b.Nested && num("backendNodeId") == NodeFrame:
			l, t = NestLeft, NestTop
		default:
			return nil, nil, "Could not compute box model."
		}
		return map[string]any{"model": map[string]any{"content": []float64{l, t, l + 600, t, l + 600, t + 300, l, t + 300}}}, nil, ""
	case "Page.getFrameTree":
		return map[string]any{"frameTree": map[string]any{"frame": map[string]any{"id": tab.ID, "url": tab.URL, "loaderId": fmt.Sprintf("L%s-%d", tab.ID, tab.loader)}}}, nil, ""
	case "Page.getResourceContent":
		data, ok := b.Resources[str("url")]
		if !ok {
			return nil, nil, "No resource with given URL found"
		}
		return map[string]any{"content": base64.StdEncoding.EncodeToString(data), "base64Encoded": true}, nil, ""
	case "Page.navigate":
		if b.stops(str("url"), "Document") {
			return deferred{}, []map[string]any{b.pause(paused{url: str("url"), tab: tab, session: r.SessionID, nav: true, reply: &r}, "Document")}, ""
		}
		return b.navigate(r.SessionID, tab, str("url"))
	case "Page.getNavigationHistory":
		return map[string]any{"currentIndex": 0, "entries": []map[string]any{{"id": 1, "url": tab.URL, "title": tab.Title}}}, nil, ""
	case "Accessibility.getFullAXTree":
		switch id := str("frameId"); {
		case where == inTab && id == "" && b.Tree != nil:
			return map[string]any{"nodes": b.Tree}, nil, ""
		case where == inNest && id == "":
			return map[string]any{"nodes": nestTree()}, nil, ""
		case where == inFrame && id == "":
			return map[string]any{"nodes": frameTree(tab, true, b.Nested)}, nil, ""
		case where == inTab && id == "":
			return map[string]any{"nodes": tree(tab, b.Frame)}, nil, ""
		case where == inTab && id == tab.FrameID() && b.Frame == LocalFrame:
			return map[string]any{"nodes": frameTree(tab, false, false)}, nil, ""
		}
		return nil, nil, "Frame with the given frameId is not found."
	case "Page.createIsolatedWorld":
		return map[string]any{"executionContextId": 7}, nil, ""
	case "DOM.getFrameOwner":
		return map[string]any{"backendNodeId": NodeFrame, "nodeId": 0}, nil, ""
	case "DOM.getNodeForLocation":
		// As Chrome, it takes the document's coordinates.
		x, y := num("x")-int(tab.ScrollX), num("y")-int(tab.ScrollY)
		if x < 0 || y < 0 {
			return nil, nil, "No node found at given location"
		}
		frame := tab.ID
		switch where {
		case inFrame:
			frame = tab.FrameID()
		case inNest:
			frame = tab.NestID()
		}
		n := x / 10
		switch {
		case b.covering:
			b.covering = false
			n = b.Blocker
			if n == 0 {
				n = 99
			}
		case where == inTab && b.Frame == LocalFrame && y >= FrameTop:
			n, frame = (x-FrameLeft)/10, tab.FrameID()
		case where == inTab && b.Frame == RemoteFrame && y >= FrameTop:
			n = NodeFrame
		case where == inFrame && b.Nested && y >= NestTop:
			n = NodeFrame
		}
		return map[string]any{"backendNodeId": n, "frameId": frame}, nil, ""
	case "DOM.getContentQuads":
		n := num("backendNodeId")
		x, y := float64(n*10), 0.0
		if where == inTab && (n == NodeFrameField || n == NodeFrameButton) {
			x, y = float64(FrameLeft+n*10), FrameTop
		}
		if b.moving[n] {
			delete(b.moving, n)
			x += 7
		}
		return map[string]any{"quads": [][]float64{{x, y, x + 8, y, x + 8, y + 8, x, y + 8}}}, nil, ""
	case "DOM.focus":
		switch n := num("backendNodeId"); {
		case where == inTab && n == NodeField:
			tab.focus = "field"
		case where == inFrame && n == NodeField, where == inTab && b.Frame == LocalFrame && n == NodeFrameField:
			tab.focus = "frame"
		default:
			return nil, nil, "Element is not focusable"
		}
		return none, nil, ""
	case "DOM.resolveNode":
		return map[string]any{"object": map[string]any{"objectId": fmt.Sprintf("O%d", num("backendNodeId"))}}, nil, ""
	case "Input.insertText":
		switch tab.focus {
		case "field":
			tab.Field += str("text")
		case "frame":
			tab.FrameField += str("text")
		}
		return none, nil, ""
	case "Input.dispatchMouseEvent":
		tab.Mouse = append(tab.Mouse, fmt.Sprintf("%s %s %d %d", str("type"), str("button"), num("clickCount"), num("modifiers")))
		px, _ := p["x"].(float64)
		py, _ := p["y"].(float64)
		tab.Points = append(tab.Points, fmt.Sprintf("%s %g,%g", str("type"), px, py))
		if str("type") == "mouseWheel" {
			dy, _ := p["deltaY"].(float64)
			tab.ScrollY = min(max(tab.ScrollY+dy, 0), float64(2000-tab.ViewHeight))
			return none, nil, ""
		}
		if str("type") == "mouseMoved" && num("buttons") == 1 && b.HTMLDrag {
			return none, []map[string]any{event(r.SessionID, "Input.dragIntercepted", map[string]any{"data": map[string]any{"items": []any{}, "dragOperationsMask": 1}})}, ""
		}
		if str("type") == "mouseMoved" && tab.AnimOn && !tab.animFired && len(tab.Animations) > 0 {
			tab.animFired = true
			var events []map[string]any
			for _, a := range tab.Animations {
				events = append(events, event(r.SessionID, "Animation.animationStarted", map[string]any{"animation": a.wire()}))
			}
			return none, events, ""
		}
		if str("type") != "mouseReleased" {
			return none, nil, ""
		}
		x, _ := p["x"].(float64)
		y, _ := p["y"].(float64)
		if b.Nested && y >= FrameTop+NestTop {
			tab.NestedClicks = append(tab.NestedClicks, (int(x)-FrameLeft-NestLeft)/10)
			return none, nil, ""
		}
		if b.Frame != NoFrame && y >= FrameTop {
			tab.FrameClicks = append(tab.FrameClicks, (int(x)-FrameLeft)/10)
			return none, nil, ""
		}
		n := int(x) / 10
		tab.Clicks = append(tab.Clicks, n)
		if n == NodeLink {
			next := join(tab.URL, "/next")
			if b.stops(next, "Document") {
				return none, []map[string]any{b.pause(paused{url: next, tab: tab, session: r.SessionID, nav: true}, "Document")}, ""
			}
			_, events, _ := b.navigate(r.SessionID, tab, next)
			return none, events, ""
		}
		return none, nil, ""
	case "Page.captureScreenshot":
		pic := JPEG
		if len(tab.Shots) > 0 {
			pic = tab.Shots[0]
			if len(tab.Shots) > 1 {
				tab.Shots = tab.Shots[1:]
			}
		}
		return map[string]any{"data": base64.StdEncoding.EncodeToString(pic)}, nil, ""
	case "Emulation.setDeviceMetricsOverride":
		f, _ := p["deviceScaleFactor"].(float64)
		mobile, _ := p["mobile"].(bool)
		tab.ViewWidth, tab.ViewHeight, tab.ViewScale, tab.ViewMobile = num("width"), num("height"), f, mobile
		return none, nil, ""
	case "Emulation.setTouchEmulationEnabled":
		tab.ViewTouch, _ = p["enabled"].(bool)
		return none, nil, ""
	case "Emulation.setUserAgentOverride":
		tab.UserAgent = str("userAgent")
		return none, nil, ""
	case "Page.getLayoutMetrics":
		return map[string]any{
			"cssContentSize":    map[string]any{"width": 1280, "height": 2000},
			"cssVisualViewport": map[string]any{"clientWidth": tab.ViewWidth, "clientHeight": tab.ViewHeight},
			"cssLayoutViewport": map[string]any{"pageX": tab.ScrollX, "pageY": tab.ScrollY},
		}, nil, ""
	case "Runtime.evaluate":
		expr := str("expression")
		if sc, ok := b.Script[expr]; ok {
			b.Evaluated = append(b.Evaluated, expr)
			switch {
			case sc.Hang:
				return deferred{}, nil, ""
			case sc.Throw != "":
				return map[string]any{
					"result":           map[string]any{"type": "object", "subtype": "error"},
					"exceptionDetails": map[string]any{"text": "Uncaught", "exception": map[string]any{"description": sc.Throw}},
				}, nil, ""
			case sc.Undefined:
				return map[string]any{"result": map[string]any{"type": "undefined"}}, nil, ""
			case sc.JSON != "":
				b.next++
				id := fmt.Sprintf("X%d", b.next)
				b.scripts[id] = sc
				return map[string]any{"result": map[string]any{"type": "object", "objectId": id}}, nil, ""
			}
			kind := "number"
			switch sc.Value.(type) {
			case string:
				kind = "string"
			case bool:
				kind = "boolean"
			}
			return map[string]any{"result": map[string]any{"type": kind, "value": sc.Value}}, nil, ""
		}
		switch {
		case strings.Contains(expr, "durablebrowsers media find"): // the page's first video or audio
			if tab.Media == nil {
				return map[string]any{"result": map[string]any{"type": "object", "subtype": "null", "value": nil}}, nil, ""
			}
			return map[string]any{"result": map[string]any{"type": "object", "objectId": fmt.Sprintf("O%d", NodeMedia)}}, nil, ""
		case strings.Contains(expr, "durablebrowsers active"): // the element with the focus
			return b.active(tab), nil, ""
		case strings.Contains(expr, "durablebrowsers transcript"): // the media text tracks
			v := tab.Transcript
			if v == "" {
				v = `{"tracks":[]}`
			}
			return map[string]any{"result": map[string]any{"type": "object", "value": json.RawMessage(v)}}, nil, ""
		case strings.Contains(expr, "durablebrowsers burn"): // the daemon spends a little CPU
			b.Burned++
			return map[string]any{"result": map[string]any{"type": "undefined"}}, nil, ""
		case strings.Contains(expr, "durablebrowsers clock"): // the daemon's clock goes in
			tab.Clock = append(tab.Clock, "install")
			return map[string]any{"result": map[string]any{"type": "object", "objectId": "K" + tab.ID}}, nil, ""
		case strings.Contains(expr, "durablebrowsers wheel read"):
			return map[string]any{"result": map[string]any{"type": "object", "value": map[string]any{"seen": true, "taken": tab.WheelTaken}}}, nil, ""
		case strings.Contains(expr, "durablebrowsers wheel watch"):
			return map[string]any{"result": map[string]any{"type": "undefined"}}, nil, ""
		case strings.Contains(expr, "requestAnimationFrame"): // two frames were drawn
			return map[string]any{"result": map[string]any{"type": "number", "value": 1}}, nil, ""
		case strings.Contains(expr, "innerWidth"):
			return map[string]any{"result": map[string]any{"type": "object", "value": map[string]any{"w": tab.ViewWidth, "h": tab.ViewHeight}}}, nil, ""
		case strings.Contains(expr, "durablebrowsers site read"):
			o := origin(tab.URL)
			if o == "null" {
				return map[string]any{"result": map[string]any{"type": "object", "subtype": "null", "value": nil}}, nil, ""
			}
			items := []map[string]string{}
			for _, kv := range tab.Local[o] {
				items = append(items, map[string]string{"name": kv[0], "value": kv[1]})
			}
			dbs := tab.IDB[o]
			if dbs == nil {
				dbs = json.RawMessage(`[]`)
			}
			return map[string]any{"result": map[string]any{"type": "object", "value": map[string]any{"origin": o, "localStorage": items, "indexedDB": dbs}}}, nil, ""
		case strings.Contains(expr, "durablebrowsers site write"):
			wrote := runSiteScript(tab, expr)
			return map[string]any{"result": map[string]any{"type": "boolean", "value": wrote}}, nil, ""
		case strings.Contains(expr, "localStorage.setItem"):
			wrote := runLocalScript(tab, expr)
			return map[string]any{"result": map[string]any{"type": "boolean", "value": wrote}}, nil, ""
		case strings.Contains(expr, "localStorage.key("):
			o := origin(tab.URL)
			if o == "null" {
				return map[string]any{"result": map[string]any{"type": "object", "subtype": "null", "value": nil}}, nil, ""
			}
			items := []map[string]string{}
			for _, kv := range tab.Local[o] {
				items = append(items, map[string]string{"name": kv[0], "value": kv[1]})
			}
			return map[string]any{"result": map[string]any{"type": "object", "value": map[string]any{"origin": o, "localStorage": items}}}, nil, ""
		case strings.Contains(expr, "sessionStorage"):
			items := tab.Storage
			if items == nil {
				items = [][2]string{}
			}
			v := map[string]any{"x": tab.ScrollX, "y": tab.ScrollY, "origin": origin(tab.URL), "items": items}
			return map[string]any{"result": map[string]any{"type": "object", "value": v}}, nil, ""
		case strings.Contains(expr, "scrollHeight"):
			return b.scrollPos(tab), nil, ""
		case strings.HasPrefix(expr, "scrollTo("):
			if _, err := fmt.Sscanf(expr, "scrollTo(%g, %g)", &tab.ScrollX, &tab.ScrollY); err != nil {
				return nil, nil, "the fake browser cannot read " + expr
			}
			return map[string]any{"result": map[string]any{"type": "undefined"}}, nil, ""
		}
		return nil, nil, "the fake browser evaluates no other expression"
	case "Page.addScriptToEvaluateOnNewDocument":
		b.next++
		id := fmt.Sprintf("%d", b.next)
		if tab.Scripts == nil {
			tab.Scripts = map[string]string{}
		}
		tab.Scripts[id] = str("source")
		return map[string]any{"identifier": id}, nil, ""
	case "Page.removeScriptToEvaluateOnNewDocument":
		delete(tab.Scripts, str("identifier"))
		return none, nil, ""
	case "Animation.enable", "Animation.disable":
		tab.AnimOn = r.Method == "Animation.enable"
		tab.animFired = false
		return none, nil, ""
	case "Animation.setPlaybackRate":
		tab.AnimRate, _ = p["playbackRate"].(float64)
		return none, nil, ""
	case "Animation.seekAnimations":
		ids, _ := p["animations"].([]any)
		t, _ := p["currentTime"].(float64)
		for _, id := range ids {
			tab.Sought = append(tab.Sought, fmt.Sprintf("%v@%g", id, t))
		}
		return none, nil, ""
	case "Animation.resolveAnimation":
		return map[string]any{"remoteObject": map[string]any{"type": "object", "objectId": "A" + str("animationId")}}, nil, ""
	case "Runtime.releaseObject":
		return none, nil, ""
	case "Page.startScreencast":
		tab.casting = true
		frame := map[string]any{"data": base64.StdEncoding.EncodeToString(JPEG), "sessionId": 1, "metadata": map[string]any{}}
		return none, []map[string]any{event(r.SessionID, "Page.screencastFrame", frame)}, ""
	}
	return nil, nil, fmt.Sprintf("'%s' wasn't found", r.Method)
}

func (b *Browser) callFunction(tab *Tab, where int, p map[string]any) (any, []map[string]any, string) {
	fn, _ := p["functionDeclaration"].(string)
	obj, _ := p["objectId"].(string)
	if strings.Contains(fn, "this.advance(") || strings.Contains(fn, "this.stop()") { // the daemon's clock
		if strings.Contains(fn, "this.stop()") {
			tab.Clock = append(tab.Clock, "stop")
		} else if list, ok := p["arguments"].([]any); ok && len(list) == 1 {
			m, _ := list[0].(map[string]any)
			ms, _ := m["value"].(float64)
			tab.Clock = append(tab.Clock, fmt.Sprintf("advance %d", int(ms)))
		}
		return map[string]any{"result": map[string]any{"type": "undefined"}}, nil, ""
	}
	if strings.Contains(fn, "getKeyframes") { // the properties of an animation
		for _, a := range tab.Animations {
			if "A"+a.ID == obj {
				return map[string]any{"result": map[string]any{"type": "object", "value": append([]string{}, a.Props...)}}, nil, ""
			}
		}
		return map[string]any{"result": map[string]any{"type": "object", "value": []string{}}}, nil, ""
	}
	node := 0
	fmt.Sscanf(obj, "O%d", &node)
	var args []any
	if list, ok := p["arguments"].([]any); ok {
		for _, a := range list {
			if m, ok := a.(map[string]any); ok {
				if o, ok := m["objectId"]; ok {
					args = append(args, o)
				} else {
					args = append(args, m["value"])
				}
			}
		}
	}
	value := func(v any) (any, []map[string]any, string) {
		return map[string]any{"result": map[string]any{"type": "object", "value": v}}, nil, ""
	}
	object := func(n int) (any, []map[string]any, string) {
		return map[string]any{"result": map[string]any{"type": "object", "objectId": fmt.Sprintf("O%d", n)}}, nil, ""
	}
	if strings.Contains(fn, "durablebrowsers secret") {
		return b.secret(tab, where, node, fn, args)
	}
	if strings.Contains(fn, "durablebrowsers media") {
		if node != NodeMedia || tab.Media == nil {
			return value(map[string]any{"no": true})
		}
		return value(tab.Media.read(args))
	}
	if strings.Contains(fn, "durablebrowsers password probe") {
		b.probes++
		_, typ, auto := b.input(node)
		pass := typ == "password" || strings.Contains(" "+auto+" ", " current-password ") || strings.Contains(" "+auto+" ", " new-password ")
		return value(pass || (b.SwapToPassword && b.probes >= 2))
	}
	if strings.Contains(fn, "durablebrowsers evaluate") {
		arg := ""
		if len(args) > 0 {
			arg, _ = args[0].(string)
		}
		b.EvalArgs = append(b.EvalArgs, arg)
		sc := b.scripts[obj]
		return value(map[string]any{"s": sc.JSON, "n": max(sc.Length, len(sc.JSON))})
	}
	switch {
	case strings.Contains(fn, "checkVisibility"): // ready for an action?
		states := b.Ready[node]
		if len(states) == 0 {
			return value("ok")
		}
		state := states[0]
		if strings.HasSuffix(state, "!") {
			state = strings.TrimSuffix(state, "!")
		} else {
			b.Ready[node] = states[1:]
		}
		switch state {
		case "moving":
			b.moving[node] = true
			return value("ok")
		case "covered":
			b.covering = true
			return value("ok")
		}
		return value(state)
	case strings.Contains(fn, "n.parentNode || n.host"): // is the hit one this?
		return value(len(args) == 1 && args[0] == obj)
	case strings.Contains(fn, "durablebrowsers own control"):
		if b.OwnControl == 0 {
			return value(nil)
		}
		return object(b.OwnControl)
	case strings.Contains(fn, "durablebrowsers wheel watch"), strings.Contains(fn, "durablebrowsers drop watch"):
		return value(nil)
	case strings.Contains(fn, "durablebrowsers wheel read"):
		return value(map[string]any{"seen": true, "taken": tab.WheelTaken})
	case strings.Contains(fn, "durablebrowsers drop read"):
		return value(map[string]any{"dropped": tab.Dropped == "drop", "changed": tab.Dropped != ""})
	case strings.Contains(fn, "closest('dialog"): // what is in the way: itself
		return object(node)
	case strings.Contains(fn, "getSelection"): // select what a field holds
		if tab.focus == "frame" {
			tab.FrameField = ""
		} else {
			tab.Field = ""
		}
		return value(nil)
	case strings.Contains(fn, "input[type=file]"):
		if b.Kinds[node] != "file" {
			return value("none")
		}
		return object(node)
	case strings.Contains(fn, "isContentEditable"): // how a fill fills it
		if k := b.Kinds[node]; strings.HasPrefix(k, "input:") {
			return value("text") // an input of a type that takes typing
		} else if k != "" {
			return value(k)
		}
		return value("text")
	case strings.Contains(fn, "el.options"): // choose options
		if b.Kinds[node] != "select" {
			return value(map[string]any{"err": "not a select"})
		}
		tab.Selected = nil
		if want, ok := args[0].([]any); ok {
			for _, w := range want {
				s, _ := w.(string)
				tab.Selected = append(tab.Selected, s)
			}
		}
		return value(map[string]any{"chosen": tab.Selected})
	case strings.Contains(fn, "scrollHeight"):
		return b.scrollPos(tab), nil, ""
	}
	return value(nil)
}

func (a Animation) wire() map[string]any {
	var iterations any = a.Iterations
	if a.Iterations == 0 {
		iterations = 1
	} else if a.Iterations < 0 {
		iterations = nil
	}
	src := map[string]any{"delay": a.Delay, "endDelay": 0, "duration": a.Duration, "iterations": iterations, "easing": a.Easing}
	if a.Node != 0 {
		src["backendNodeId"] = a.Node
	}
	return map[string]any{"id": a.ID, "name": a.Name, "type": a.Type, "source": src}
}

func (b *Browser) scrollPos(tab *Tab) map[string]any {
	return map[string]any{"result": map[string]any{"type": "object", "value": map[string]any{"at": tab.ScrollY, "max": 2000 - tab.ViewHeight, "page": true}}}
}

type fetchPattern struct{ url, resourceType string }

func (b *Browser) stops(address, resourceType string) bool {
	for _, p := range b.patterns {
		if wildcard(p.url, address) && (p.resourceType == "" || p.resourceType == resourceType) {
			return true
		}
	}
	return false
}

func (b *Browser) pause(pr paused, resourceType string) map[string]any {
	b.next++
	b.pausedCount++
	id := fmt.Sprintf("R%d", b.next)
	b.paused[id] = pr
	frame := pr.frame
	if frame == "" {
		frame = pr.tab.ID
	}
	return event("", "Fetch.requestPaused", map[string]any{
		"requestId": id, "frameId": frame, "resourceType": resourceType,
		"request": map[string]any{"url": pr.url, "method": "GET"},
	})
}

func (b *Browser) Request(tabID, address string) {
	b.RequestOfType(tabID, address, "Fetch")
}

// RequestOfType is Request for a request of a resource type as Chrome names it.
func (b *Browser) RequestOfType(tabID, address, resourceType string) {
	b.mu.Lock()
	tab := b.tabs[tabID]
	if tab == nil || !b.stops(address, resourceType) {
		b.mu.Unlock()
		return
	}
	e := b.pause(paused{url: address, tab: tab}, resourceType)
	b.mu.Unlock()
	b.send(e)
}

func (b *Browser) RequestInFrame(tabID, frameID, address string) {
	b.mu.Lock()
	tab := b.tabs[tabID]
	if tab == nil || !b.stops(address, "Fetch") {
		b.mu.Unlock()
		return
	}
	e := b.pause(paused{url: address, tab: tab, frame: frameID}, "Fetch")
	b.mu.Unlock()
	b.send(e)
}

// FrameAttached tells a tab's own session that a frame attached under a parent, as Chrome does with Page.frameAttached.
func (b *Browser) FrameAttached(tabID, frameID, parentID string) {
	b.mu.Lock()
	var events []map[string]any
	if t := b.tabs[tabID]; t != nil {
		events = b.tabEvents(t, "Page.frameAttached", func(string) any {
			return map[string]any{"frameId": frameID, "parentFrameId": parentID}
		})
	}
	b.mu.Unlock()
	b.sendAll(events)
}

func (b *Browser) Stopped() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.stopped...)
}

func (b *Browser) Paused() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.pausedCount
}

func (b *Browser) Waiting() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.paused)
}

func wildcard(pattern, s string) bool {
	if pattern == "" {
		return s == ""
	}
	switch pattern[0] {
	case '*':
		for i := 0; i <= len(s); i++ {
			if wildcard(pattern[1:], s[i:]) {
				return true
			}
		}
		return false
	case '?':
		return s != "" && wildcard(pattern[1:], s[1:])
	}
	return s != "" && s[0] == pattern[0] && wildcard(pattern[1:], s[1:])
}

func join(base, path string) string {
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		return "https://fake.test" + path
	}
	u.Path, u.RawQuery = path, ""
	return u.String()
}

func origin(address string) string {
	u, err := url.Parse(address)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "null"
	}
	return u.Scheme + "://" + u.Host
}

func runStorageScript(tab *Tab, src string) {
	if strings.Contains(src, "durablebrowsers site write") {
		runSiteScript(tab, src)
		return
	}
	if strings.Contains(src, "localStorage.setItem") {
		runLocalScript(tab, src)
		return
	}
	i := strings.LastIndex(src, "})(")
	if i < 0 || !strings.HasSuffix(src, ")") {
		return
	}
	var args []json.RawMessage
	if json.Unmarshal([]byte("["+src[i+3:len(src)-1]+"]"), &args) != nil || len(args) != 3 {
		return
	}
	var o string
	var items [][2]string
	var deadline int64
	if json.Unmarshal(args[0], &o) != nil || json.Unmarshal(args[1], &items) != nil || json.Unmarshal(args[2], &deadline) != nil ||
		o != origin(tab.URL) || time.Now().UnixMilli() > deadline {
		return
	}
	for _, kv := range items {
		found := false
		for j := range tab.Storage {
			if tab.Storage[j][0] == kv[0] {
				tab.Storage[j][1], found = kv[1], true
			}
		}
		if !found {
			tab.Storage = append(tab.Storage, kv)
		}
	}
}

func (b *Browser) navigate(session string, tab *Tab, address string) (any, []map[string]any, string) {
	if strings.Contains(address, "unreachable") {
		return map[string]any{"frameId": tab.ID, "errorText": "net::ERR_NAME_NOT_RESOLVED"}, nil, ""
	}
	tab.loader++
	tab.URL = address
	tab.Title = "Fake page"
	if u, err := url.Parse(address); err == nil && u.Host != "" {
		tab.Title = "Fake page at " + u.Host
	}
	tab.Field, tab.FrameField, tab.focus = "", "", ""
	tab.ScrollX, tab.ScrollY = 0, 0
	for _, src := range tab.Scripts {
		runStorageScript(tab, src)
	}
	loader := fmt.Sprintf("L%s-%d", tab.ID, tab.loader)
	life := func(name string) map[string]any {
		return event(session, "Page.lifecycleEvent", map[string]any{"frameId": tab.ID, "loaderId": loader, "name": name})
	}
	frame := map[string]any{"frameId": tab.ID}
	return map[string]any{"frameId": tab.ID, "loaderId": loader}, []map[string]any{
		event(session, "Page.frameStartedLoading", frame),
		life("init"),
		event(session, "Page.frameNavigated", map[string]any{"frame": map[string]any{"id": tab.ID, "loaderId": loader, "url": address}}),
		life("load"),
		event(session, "Page.frameStoppedLoading", frame),
	}, ""
}

func ax(id, role, name string, backend int, kids ...string) map[string]any {
	n := map[string]any{
		"nodeId": id, "ignored": false, "childIds": kids, "backendDOMNodeId": backend,
		"role": map[string]any{"type": "role", "value": role},
		"name": map[string]any{"type": "computedString", "value": name},
	}
	return n
}

// As in Chrome, the frame's element holds nothing.
func tree(t *Tab, frame FrameKind) []map[string]any {
	kids := []string{"2", "3", "4", "5"}
	if frame != NoFrame {
		kids = append(kids, "6")
	}
	root := ax("1", "RootWebArea", t.Title, 1, kids...)
	field := ax("3", "textbox", "Search", NodeField)
	if t.Field != "" {
		field["value"] = map[string]any{"type": "string", "value": t.Field}
	}
	nodes := []map[string]any{root, ax("2", "heading", t.Title, 2), field, ax("4", "button", "Go", NodeButton), ax("5", "link", "Next page", NodeLink)}
	if frame != NoFrame {
		nodes = append(nodes, ax("6", "Iframe", "Contact form", NodeFrame))
	}
	for _, n := range nodes[1:] {
		n["parentId"] = "1"
	}
	nodes[1]["properties"] = []map[string]any{{"name": "level", "value": map[string]any{"type": "integer", "value": 1}}}
	return nodes
}

func frameTree(t *Tab, remote, nested bool) []map[string]any {
	rootID, headingID, field, button := 20, 23, NodeFrameField, NodeFrameButton
	if remote {
		rootID, headingID, field, button = 1, 2, NodeField, NodeButton
	}
	if t.frameDoc > 0 {
		nodes := []map[string]any{ax("1", "RootWebArea", "Thanks", rootID, "2", "3"), ax("2", "heading", "Thanks", headingID), ax("3", "button", "Back", button)}
		nodes[1]["parentId"], nodes[2]["parentId"] = "1", "1"
		return nodes
	}
	kids := []string{"2", "3", "4"}
	if nested {
		kids = append(kids, "5")
	}
	root := ax("1", "RootWebArea", "Contact", rootID, kids...)
	input := ax("3", "textbox", "Message", field)
	if t.FrameField != "" {
		input["value"] = map[string]any{"type": "string", "value": t.FrameField}
	}
	nodes := []map[string]any{root, ax("2", "heading", "Contact us", headingID), input, ax("4", "button", "Send", button)}
	if nested {
		nodes = append(nodes, ax("5", "Iframe", "Ad", NodeFrame))
	}
	for _, n := range nodes[1:] {
		n["parentId"] = "1"
	}
	nodes[1]["properties"] = []map[string]any{{"name": "level", "value": map[string]any{"type": "integer", "value": 2}}}
	return nodes
}

func nestTree() []map[string]any {
	nodes := []map[string]any{ax("1", "RootWebArea", "Ad", 1, "2"), ax("2", "button", "Buy", NodeButton)}
	nodes[1]["parentId"] = "1"
	return nodes
}

func (b *Browser) attachFrame(session string, t *Tab) map[string]any {
	b.next++
	t.frameSess = fmt.Sprintf("S%d", b.next)
	b.frames[t.frameSess] = t
	info := map[string]any{"targetId": t.FrameID(), "type": "iframe", "url": join(t.URL, "/frame"), "attached": true}
	return event(session, "Target.attachedToTarget", map[string]any{"sessionId": t.frameSess, "targetInfo": info, "waitingForDebugger": false})
}

func (b *Browser) tabEvents(t *Tab, method string, params func(session string) any) []map[string]any {
	var events []map[string]any
	for sid, st := range b.sessions {
		if st == t {
			events = append(events, event(sid, method, params(sid)))
		}
	}
	return events
}

func (b *Browser) sendAll(events []map[string]any) {
	for _, e := range events {
		b.send(e)
	}
}

func (b *Browser) AttachFrame(tabID string) {
	b.mu.Lock()
	var events []map[string]any
	if t := b.tabs[tabID]; t != nil && t.frameSess == "" && b.Frame == RemoteFrame {
		for sid, st := range b.sessions {
			if st == t {
				events = append(events, b.attachFrame(sid, t))
				break
			}
		}
	}
	b.mu.Unlock()
	b.sendAll(events)
}

func (b *Browser) NavigateFrame(tabID string) {
	b.mu.Lock()
	var events []map[string]any
	if t := b.tabs[tabID]; t != nil && t.frameSess != "" {
		t.frameDoc++
		frame := map[string]any{"id": t.FrameID(), "parentId": t.ID, "loaderId": fmt.Sprintf("LF%s-%d", t.ID, t.frameDoc), "url": "https://shop.test/thanks"}
		events = append(events, event(t.frameSess, "Page.frameNavigated", map[string]any{"frame": frame}))
	}
	b.mu.Unlock()
	b.sendAll(events)
}

// DetachFrame ends the session of a tab's frame in another process, as Chrome does when the frame goes to another site or away.
func (b *Browser) DetachFrame(tabID string) {
	b.mu.Lock()
	var events []map[string]any
	if t := b.tabs[tabID]; t != nil && t.frameSess != "" {
		frame := t.frameSess
		events = b.tabEvents(t, "Target.detachedFromTarget", func(string) any {
			return map[string]any{"sessionId": frame, "targetId": t.FrameID()}
		})
		if t.nestSess != "" {
			events = append(events, event(frame, "Target.detachedFromTarget", map[string]any{"sessionId": t.nestSess, "targetId": t.NestID()}))
			delete(b.frames, t.nestSess)
			t.nestSess = ""
		}
		delete(b.frames, frame)
		t.frameSess = ""
	}
	b.mu.Unlock()
	b.sendAll(events)
}

func (b *Browser) Casting(tabID string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	t := b.tabs[tabID]
	return t != nil && t.casting
}

func (b *Browser) Screencast(tabID string) {
	b.mu.Lock()
	var events []map[string]any
	if t := b.tabs[tabID]; t != nil && t.casting {
		for sid, st := range b.sessions {
			if st == t {
				frame := map[string]any{"data": base64.StdEncoding.EncodeToString(JPEG), "sessionId": 1, "metadata": map[string]any{}}
				events = append(events, event(sid, "Page.screencastFrame", frame))
				break
			}
		}
	}
	b.mu.Unlock()
	b.sendAll(events)
}

type ProcessInfo struct {
	Type    string
	ID      int
	CPUTime float64 // seconds
}
