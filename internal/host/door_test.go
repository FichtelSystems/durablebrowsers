package host_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/page"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

const daemonAt = "http://127.0.0.1:4330"

type doorRule struct{}

func (doorRule) Patterns() []string { return []string{daemonAt + "/*", "file:*"} }
func (doorRule) Refused(_, url string) string {
	if strings.HasPrefix(url, daemonAt) {
		return "this address is durablebrowsers itself: a session may not open it"
	}
	return ""
}

type peer struct {
	in   chan []byte
	out  chan []byte
	once sync.Once
}

func newPeer() *peer { return &peer{in: make(chan []byte, 64), out: make(chan []byte, 4096)} }

func (p *peer) leave() { p.once.Do(func() { close(p.in) }) }

func (p *peer) Read(ctx context.Context) ([]byte, error) {
	select {
	case m, ok := <-p.in:
		if !ok {
			return nil, errors.New("the client went")
		}
		return m, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (p *peer) Write(ctx context.Context, msg []byte) error {
	select {
	case p.out <- msg:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

type reply struct {
	ID        int64           `json:"id"`
	Method    string          `json:"method"`
	Params    json.RawMessage `json:"params"`
	SessionID string          `json:"sessionId"`
	Result    json.RawMessage `json:"result"`
	Error     *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

type client struct {
	t      *testing.T
	p      *peer
	next   int64
	mu     sync.Mutex
	events []reply
}

func (c *client) call(session, method string, params any) reply {
	c.t.Helper()
	c.next++
	id := c.next
	m := map[string]any{"id": id, "method": method}
	if params != nil {
		m["params"] = params
	}
	if session != "" {
		m["sessionId"] = session
	}
	data, _ := json.Marshal(m)
	c.p.in <- data
	deadline := time.After(5 * time.Second)
	for {
		select {
		case raw := <-c.p.out:
			var r reply
			if err := json.Unmarshal(raw, &r); err != nil {
				c.t.Fatalf("the door sent %s: %v", raw, err)
			}
			if r.Method != "" {
				c.mu.Lock()
				c.events = append(c.events, r)
				c.mu.Unlock()
				continue
			}
			if r.ID != id {
				c.t.Fatalf("an answer to %d while waiting for %d: %s", r.ID, id, raw)
			}
			return r
		case <-deadline:
			c.t.Fatalf("no answer to %s within 5 s", method)
			return reply{}
		}
	}
}

func (c *client) drain(d time.Duration) {
	end := time.After(d)
	for {
		select {
		case raw := <-c.p.out:
			var r reply
			_ = json.Unmarshal(raw, &r)
			c.mu.Lock()
			c.events = append(c.events, r)
			c.mu.Unlock()
		case <-end:
			return
		}
	}
}

func (c *client) takeEvents() []reply {
	c.mu.Lock()
	defer c.mu.Unlock()
	got := c.events
	c.events = nil
	return got
}

func (c *client) ok(r reply, what string) {
	c.t.Helper()
	if r.Error != nil {
		c.t.Fatalf("%s: %d %s", what, r.Error.Code, r.Error.Message)
	}
}

func refused(r reply) bool {
	return r.Error != nil && strings.Contains(r.Error.Message, "not allowed through the CDP door")
}

func openDoor(t *testing.T, b *bench, id string) (*client, <-chan host.DoorStats) {
	t.Helper()
	p := newPeer()
	opened := make(chan struct{})
	done := make(chan host.DoorStats, 1)
	go func() {
		st, err := b.h.Door(context.Background(), host.Everywhere(), id, store.Actor{KeyID: "k_app", Client: "playwright"}, p, func() error { close(opened); return nil })
		if err != nil {
			t.Errorf("the door did not open: %v", err)
			close(opened)
		}
		done <- st
	}()
	select {
	case <-opened:
	case <-time.After(5 * time.Second):
		t.Fatal("the door did not open within 5 s")
	}
	t.Cleanup(func() {
		select {
		case <-done:
		default:
			p.leave()
		}
	})
	return &client{t: t, p: p}, done
}

func setupDoor(t *testing.T) *bench {
	return setupWith(t, 4, t.TempDir(), func(c *host.Config) { c.Addresses = doorRule{} })
}

func TestDoorSeesItsSessionOnly(t *testing.T) {
	b := setupDoor(t)
	a, other := b.open("a", ""), b.open("b", "")
	b.navigate(a.ID, "https://a.test/")
	b.navigate(other.ID, "https://b.test/")
	br := b.last()
	mine, _ := br.TabAt("https://a.test/")
	theirs, _ := br.TabAt("https://b.test/")
	if mine.Context == "" || mine.Context == theirs.Context {
		t.Fatalf("the sessions do not have contexts of their own: %q %q", mine.Context, theirs.Context)
	}
	c, _ := openDoor(t, b, a.ID)

	var list struct {
		TargetInfos []struct {
			TargetID string `json:"targetId"`
		} `json:"targetInfos"`
	}
	r := c.call("", "Target.getTargets", nil)
	c.ok(r, "getTargets")
	_ = json.Unmarshal(r.Result, &list)
	if len(list.TargetInfos) != 1 || list.TargetInfos[0].TargetID != mine.ID {
		t.Errorf("the targets the door lists: %s", r.Result)
	}
	for _, m := range []string{"Target.attachToTarget", "Target.getTargetInfo", "Target.closeTarget", "Target.activateTarget"} {
		r := c.call("", m, map[string]any{"targetId": theirs.ID, "flatten": true})
		if r.Error == nil || r.Error.Message != "No target with given id found" {
			t.Errorf("%s of the other session's tab: %+v", m, r)
		}
	}
	if _, open := br.TabAt("https://b.test/"); !open {
		t.Error("the other session's tab was closed")
	}

	c.ok(c.call("", "Target.setDiscoverTargets", map[string]any{"discover": true}), "discover")
	c.ok(c.call("", "Target.setAutoAttach", map[string]any{"autoAttach": true, "waitForDebuggerOnStart": true, "flatten": true}), "setAutoAttach")
	var sid string
	for _, e := range c.takeEvents() {
		if e.Method == "Target.attachedToTarget" {
			var ev struct {
				SessionID  string `json:"sessionId"`
				TargetInfo struct {
					TargetID string `json:"targetId"`
				} `json:"targetInfo"`
			}
			_ = json.Unmarshal(e.Params, &ev)
			if ev.TargetInfo.TargetID != mine.ID || sid != "" {
				t.Errorf("attached to %s", e.Params)
			}
			sid = ev.SessionID
		}
		if e.Method == "Target.targetCreated" && !strings.Contains(string(e.Params), mine.ID) {
			t.Errorf("told of another target: %s", e.Params)
		}
	}
	if sid == "" {
		t.Fatal("auto-attach brought no session of the door's tab")
	}
	c.ok(c.call(sid, "Page.enable", nil), "Page.enable")
	nav := c.call(sid, "Page.navigate", map[string]any{"url": "https://a.test/next"})
	c.ok(nav, "navigate")
	c.drain(100 * time.Millisecond)
	if _, ok := br.TabAt("https://a.test/next"); !ok {
		t.Error("the door's navigation did not reach its tab")
	}
	sawMine := false
	for _, e := range c.takeEvents() {
		if e.SessionID == sid && e.Method == "Page.frameNavigated" {
			sawMine = true
		}
	}
	if !sawMine {
		t.Error("the events of the door's own session did not come")
	}

	b.navigate(other.ID, "https://b.test/again")
	if _, ok := br.OpenPopup(theirs.ID, "https://b.test/popup"); !ok {
		t.Fatal("no pop-up")
	}
	popup, ok := br.OpenPopup(mine.ID, "https://a.test/popup")
	if !ok {
		t.Fatal("no pop-up")
	}
	c.drain(300 * time.Millisecond)
	var sawPopup, sawPopupAttached bool
	for _, e := range c.takeEvents() {
		switch {
		case strings.Contains(string(e.Params), "b.test"):
			t.Errorf("the other session's event reached the door: %s %s", e.Method, e.Params)
		case e.SessionID != "" && e.SessionID != sid && e.Method != "":
			t.Errorf("an event of a session that is not the door's: %s %s", e.SessionID, e.Method)
		case e.Method == "Target.targetCreated" && strings.Contains(string(e.Params), popup):
			sawPopup = true
		case e.Method == "Target.attachedToTarget" && strings.Contains(string(e.Params), popup):
			sawPopupAttached = true
		}
	}
	if !sawPopup || !sawPopupAttached {
		t.Errorf("the door's own pop-up: created %v, attached %v", sawPopup, sawPopupAttached)
	}

	if r := c.call("S1", "Runtime.evaluate", map[string]any{"expression": "1"}); r.Error == nil || r.Error.Code != -32001 {
		t.Errorf("a session that is not the door's: %+v", r)
	}
}

// The calls that reach beyond the session, or would take the guard over, are refused with a protocol
// error and never reach the browser.
func TestDoorRefusesWhatReachesBeyond(t *testing.T) {
	b := setupDoor(t)
	a, other := b.open("a", ""), b.open("b", "")
	b.navigate(a.ID, "https://a.test/")
	b.navigate(other.ID, "https://b.test/")
	br := b.last()
	theirs, _ := br.TabAt("https://b.test/")
	c, done := openDoor(t, b, a.ID)
	c.ok(c.call("", "Target.setAutoAttach", map[string]any{"autoAttach": true, "flatten": true}), "setAutoAttach")
	var sid string
	for _, e := range c.takeEvents() {
		if e.Method == "Target.attachedToTarget" {
			var ev struct{ SessionID string }
			_ = json.Unmarshal(e.Params, &ev)
			sid = ev.SessionID
		}
	}
	if sid == "" {
		t.Fatal("no session of the door's tab")
	}
	mine, _ := br.TabAt("https://a.test/")
	sentBefore := len(br.Sent())

	cases := []struct {
		session, method string
		params          any
	}{
		{sid, "Input.dispatchDragEvent", map[string]any{"type": "drop", "x": 1, "y": 1, "data": map[string]any{"items": []any{}, "files": []string{"C:/Users/someone/owner.token"}, "dragOperationsMask": 1}}},
		{sid, "Page.navigate", map[string]any{"url": "chrome://inducebrowsercrashforrealz"}},
		{sid, "Page.navigate", map[string]any{"url": "chrome-untrusted://terminal/"}},
		{sid, "Page.navigate", map[string]any{"url": "devtools://devtools/bundled/inspector.html"}},
		{sid, "Page.navigate", map[string]any{"url": "view-source:https://a.test/"}},
		{sid, "Page.navigate", map[string]any{"url": "javascript:alert(1)"}},
		{sid, "Page.navigate", map[string]any{"url": "data:text/html,hi"}},
		{sid, "Page.navigate", map[string]any{"url": "file:///C:/"}},
		{sid, "Page.navigate", map[string]any{"url": " chrome://version"}},
		{sid, "Page.navigate", map[string]any{"url": "https://a.test/\nx"}},
		{sid, "Page.close", nil},
		{"", "Target.closeTarget", map[string]any{"targetId": mine.ID}},
		{"", "Target.createTarget", map[string]any{"url": "chrome://settings"}},
		{"", "Fetch.disable", nil},
		{"", "Fetch.enable", map[string]any{"patterns": []any{map[string]any{"urlPattern": "*"}}}},
		{"", "Fetch.continueRequest", map[string]any{"requestId": "R1"}},
		{sid, "Fetch.enable", map[string]any{"patterns": []any{map[string]any{"urlPattern": "*"}}}},
		{sid, "Fetch.disable", nil},
		{sid, "Network.setRequestInterception", map[string]any{"patterns": []any{map[string]any{"urlPattern": "*"}}}},
		{sid, "Network.loadNetworkResource", map[string]any{"url": daemonAt + "/api/v1/state"}},
		{sid, "Page.navigate", map[string]any{"url": daemonAt + "/"}},
		{sid, "Page.setDownloadBehavior", map[string]any{"behavior": "allow", "downloadPath": "C:/"}},
		{sid, "DOM.setFileInputFiles", map[string]any{"files": []string{"C:/secret.txt"}, "backendNodeId": 11}},
		{sid, "Security.setIgnoreCertificateErrors", map[string]any{"ignore": true}},
		{sid, "SystemInfo.getInfo", nil},
		{"", "Browser.close", nil},
		{"", "Browser.crash", nil},
		{"", "Browser.grantPermissions", map[string]any{"permissions": []string{"geolocation"}}},
		{"", "Browser.setDownloadBehavior", map[string]any{"behavior": "allow", "browserContextId": theirs.Context}},
		{"", "SystemInfo.getInfo", nil},
		{"", "Tracing.start", nil},
		{"", "Target.createBrowserContext", nil},
		{"", "Target.disposeBrowserContext", map[string]any{"browserContextId": theirs.Context}},
		{"", "Target.exposeDevToolsProtocol", map[string]any{"targetId": theirs.ID}},
		{"", "Target.setAutoAttach", map[string]any{"autoAttach": true, "flatten": false}},
		{"", "Target.createTarget", map[string]any{"url": "about:blank", "browserContextId": theirs.Context}},
		{"", "Target.createTarget", map[string]any{"url": daemonAt + "/"}},
		{"", "Storage.getCookies", map[string]any{"browserContextId": theirs.Context}},
		{"", "Storage.clearDataForOrigin", map[string]any{"origin": "https://b.test", "storageTypes": "all"}},
		{"", "Runtime.evaluate", map[string]any{"expression": "1"}},
		{"", "Page.navigate", map[string]any{"url": "https://a.test/"}},
	}
	for _, tc := range cases {
		if r := c.call(tc.session, tc.method, tc.params); !refused(r) {
			t.Errorf("%s on %q was not refused: %+v %s", tc.method, tc.session, r.Error, r.Result)
		}
	}
	for _, s := range br.Sent()[sentBefore:] {
		t.Errorf("a refused call reached the browser: %s", s)
	}

	c.ok(c.call(sid, "Input.dispatchDragEvent", map[string]any{"type": "dragEnter", "x": 1, "y": 1, "data": map[string]any{"items": []any{}, "dragOperationsMask": 1}}), "a plain drag")
	made := c.call("", "Target.createTarget", map[string]any{"url": "about:blank"})
	c.ok(made, "a new tab")
	var mk struct {
		TargetID string `json:"targetId"`
	}
	_ = json.Unmarshal(made.Result, &mk)
	if r := c.call("", "Target.closeTarget", map[string]any{"targetId": mk.TargetID}); r.Error != nil {
		t.Errorf("closing a tab the client made: %+v", r.Error)
	}

	// What it may do on the browser: its own cookies, its version, and downloads answered without being
	// done.
	c.ok(c.call("", "Browser.getVersion", nil), "getVersion")
	c.ok(c.call("", "Storage.getCookies", nil), "its own cookies")
	c.ok(c.call("", "Browser.setDownloadBehavior", map[string]any{"behavior": "allowAndName", "downloadPath": "C:/elsewhere", "eventsEnabled": true}), "download behaviour")
	for _, s := range br.Sent()[sentBefore:] {
		if strings.HasPrefix(s, "Storage.getCookies") && !strings.Contains(s, `"browserContextId"`) {
			t.Errorf("the cookies were read without the session's context: %s", s)
		}
		if strings.HasPrefix(s, "Browser.setDownloadBehavior") {
			t.Errorf("the download behaviour reached the browser: %s", s)
		}
	}

	br.Request(theirs.ID, daemonAt+"/api/v1/state")
	waitFor(t, "the guard to stop the request", func() bool {
		for _, u := range br.Stopped() {
			if strings.HasPrefix(u, daemonAt) {
				return true
			}
		}
		return false
	})

	if err := b.h.Close(host.Everywhere(), a.ID, false, "test"); err != nil {
		t.Fatal(err)
	}
	select {
	case st := <-done:
		if st.Why != host.DoorSessionEnded || st.Refused != len(cases) || st.Calls < st.Refused {
			t.Errorf("the door's stats: %+v", st)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the close did not end the door")
	}
}

func TestDoorTakesTheTurn(t *testing.T) {
	b := setupDoor(t)
	a := b.open("a", "shop")
	b.navigate(a.ID, "https://a.test/")
	c, done := openDoor(t, b, a.ID)
	if !b.h.DoorOpen(a.ID) {
		t.Error("the door is not seen as open")
	}
	err := b.h.Do(context.Background(), host.Everywhere(), a.ID, "browser_snapshot", func(context.Context, *page.Page, bool) error { return nil })
	if !errors.Is(err, host.ErrDoorOpen) {
		t.Errorf("a call while the door is open: %v", err)
	}
	c.ok(c.call("", "Target.setAutoAttach", map[string]any{"autoAttach": true, "flatten": true}), "setAutoAttach")
	var sid string
	for _, e := range c.takeEvents() {
		if e.Method == "Target.attachedToTarget" {
			var ev struct{ SessionID string }
			_ = json.Unmarshal(e.Params, &ev)
			sid = ev.SessionID
		}
	}
	if sid == "" {
		t.Fatal("no session of a browser of its own's tab")
	}
	c.ok(c.call(sid, "Page.enable", nil), "Page.enable")

	b.clock.Advance(24 * time.Hour)
	time.Sleep(50 * time.Millisecond)
	if x := b.session(a.ID); x.State != store.StateLive {
		t.Errorf("the session with an open door went to %s", x.State)
	}

	c.p.leave()
	select {
	case st := <-done:
		if st.Why != host.DoorClientClosed {
			t.Errorf("why the door closed: %q", st.Why)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the door did not close with its client")
	}
	if b.h.DoorOpen(a.ID) {
		t.Error("the door is still seen as open")
	}
	detached := false
	for _, s := range b.last().Sent() {
		if strings.HasPrefix(s, "Target.detachFromTarget") && strings.Contains(s, fmt.Sprintf("%q", sid)) {
			detached = true
		}
	}
	if !detached {
		t.Error("the door's session was not detached")
	}
	if err := b.h.Do(context.Background(), host.Everywhere(), a.ID, "browser_snapshot", func(context.Context, *page.Page, bool) error { return nil }); err != nil {
		t.Errorf("a call after the door closed: %v", err)
	}
}

func TestDoorUnderOwnerControl(t *testing.T) {
	b := setupDoor(t)
	a := b.open("a", "")
	b.navigate(a.ID, "https://a.test/")
	br := b.last()
	mine, _ := br.TabAt("https://a.test/")
	c, _ := openDoor(t, b, a.ID)
	if err := b.h.SetControl(host.Everywhere(), a.ID, host.ControlYou); err != nil {
		t.Fatal(err)
	}
	c.ok(c.call("", "Target.setDiscoverTargets", map[string]any{"discover": true}), "discover")
	c.ok(c.call("", "Target.setAutoAttach", map[string]any{"autoAttach": true, "flatten": true}), "setAutoAttach")
	var sid string
	for _, e := range c.takeEvents() {
		if e.Method == "Target.attachedToTarget" {
			var ev struct{ SessionID string }
			_ = json.Unmarshal(e.Params, &ev)
			sid = ev.SessionID
		}
	}
	if sid == "" {
		t.Fatal("no session of the door's tab")
	}
	c.ok(c.call(sid, "Page.enable", nil), "Page.enable under the owner's control")
	c.ok(c.call(sid, "Page.getFrameTree", nil), "a read of the frame tree under the owner's control")
	for _, tc := range []struct {
		session, method string
		params          any
	}{
		{sid, "Page.navigate", map[string]any{"url": "https://a.test/next"}},
		{sid, "Page.reload", nil},
		{sid, "Input.dispatchKeyEvent", map[string]any{"type": "keyDown", "key": "a"}},
		{sid, "Input.dispatchMouseEvent", map[string]any{"type": "mousePressed", "x": 1, "y": 1}},
		{sid, "Runtime.evaluate", map[string]any{"expression": "1"}},
		{sid, "Runtime.callFunctionOn", map[string]any{"functionDeclaration": "() => 1"}},
		{sid, "DOM.setAttributeValue", map[string]any{"nodeId": 1, "name": "a", "value": "b"}},
		{sid, "Debugger.pause", nil},
		{sid, "Debugger.evaluateOnCallFrame", map[string]any{"callFrameId": "1", "expression": "1"}},
		{sid, "Emulation.setDeviceMetricsOverride", map[string]any{"width": 10, "height": 10, "deviceScaleFactor": 1, "mobile": false}},
		{sid, "Page.stopLoading", nil},
		{sid, "Page.setWebLifecycleState", map[string]any{"state": "frozen"}},
		{sid, "Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": "1"}},
		{sid, "Network.setCookie", map[string]any{"name": "a", "value": "b", "url": "https://a.test/"}},
		{sid, "DOMStorage.setDOMStorageItem", map[string]any{"storageId": map[string]any{"securityOrigin": "https://a.test", "isLocalStorage": true}, "key": "a", "value": "b"}},
		{sid, "CSS.setStyleTexts", map[string]any{"edits": []any{}}},
		{"", "Storage.setCookies", map[string]any{"cookies": []any{}}},
		{"", "Target.createTarget", map[string]any{"url": "about:blank"}},
		{"", "Target.closeTarget", map[string]any{"targetId": mine.ID}},
	} {
		r := c.call(tc.session, tc.method, tc.params)
		if !refused(r) || !strings.Contains(r.Error.Message, "the owner has control of this session") {
			t.Errorf("%s under the owner's control: %+v", tc.method, r.Error)
		}
	}
	if _, ok := br.TabAt("https://a.test/next"); ok {
		t.Error("the door navigated while the owner had control")
	}

	popup, _ := br.OpenPopup(mine.ID, "https://a.test/popup")
	c.drain(200 * time.Millisecond)
	told := false
	for _, e := range c.takeEvents() {
		if e.Method == "Target.targetCreated" && strings.Contains(string(e.Params), popup) {
			told = true
		}
	}
	if !told {
		t.Error("an event did not come while the owner had control")
	}

	hctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := b.h.Hands(hctx, host.Everywhere(), a.ID, "", func(context.Context, *page.Page) error { return nil }); err != nil {
		t.Errorf("the owner's hands with a door open: %v", err)
	}

	for _, mode := range []string{host.ControlAgent, host.ControlBoth} {
		if err := b.h.SetControl(host.Everywhere(), a.ID, mode); err != nil {
			t.Fatal(err)
		}
		c.ok(c.call(sid, "Page.navigate", map[string]any{"url": "https://a.test/" + mode}), "navigate under "+mode)
	}
	if _, ok := br.TabAt("https://a.test/both"); !ok {
		t.Error("the door's navigation under both did not reach its tab")
	}
}

func attachedIn(events []reply, on string) string {
	for _, e := range events {
		if e.Method == "Target.attachedToTarget" && e.SessionID == on {
			var ev struct{ SessionID string }
			_ = json.Unmarshal(e.Params, &ev)
			return ev.SessionID
		}
	}
	return ""
}

func TestDoorRefusesKeysInAnotherCase(t *testing.T) {
	b := setupDoor(t)
	a, other := b.open("a", ""), b.open("b", "")
	b.navigate(a.ID, "https://a.test/")
	b.navigate(other.ID, "https://b.test/")
	br := b.last()
	mine, _ := br.TabAt("https://a.test/")
	theirs, _ := br.TabAt("https://b.test/")
	c, _ := openDoor(t, b, a.ID)
	c.ok(c.call("", "Target.setAutoAttach", map[string]any{"autoAttach": true, "flatten": true}), "setAutoAttach")
	sid := attachedIn(c.takeEvents(), "")
	if sid == "" {
		t.Fatal("no session of the door's tab")
	}
	sentBefore := len(br.Sent())
	raw := func(session, method, params string) reply {
		c.next++
		msg := fmt.Sprintf(`{"id":%d,"method":%q,"params":%s`, c.next, method, params)
		if session != "" {
			msg += fmt.Sprintf(`,"sessionId":%q`, session)
		}
		c.p.in <- []byte(msg + "}")
		for {
			select {
			case m := <-c.p.out:
				var r reply
				_ = json.Unmarshal(m, &r)
				if r.Method == "" && r.ID == c.next {
					return r
				}
			case <-time.After(5 * time.Second):
				t.Fatalf("no answer to %s", method)
			}
		}
	}
	for _, tc := range []struct{ session, method, params string }{
		{sid, "Page.navigate", `{"url":"chrome://inducebrowsercrashforrealz","URL":"https://a.test/"}`},
		{sid, "Page.navigate", `{"URL":"chrome://inducebrowsercrashforrealz"}`},
		{"", "Target.createTarget", `{"url":"chrome://settings","Url":"https://a.test/"}`},
		{"", "Target.createTarget", `{"url":"about:blank","BrowserContextId":"` + theirs.Context + `"}`},
		{"", "Browser.getWindowForTarget", `{"targetId":"` + mine.ID + `","TargetId":"` + theirs.ID + `"}`},
		{"", "Target.getTargetInfo", `{"targetId":"` + mine.ID + `","targetID":"` + theirs.ID + `"}`},
		{"", "Target.attachToTarget", `{"targetId":"` + mine.ID + `","TargetId":"` + theirs.ID + `","flatten":true}`},
		{"", "Target.closeTarget", `{"targetid":"` + theirs.ID + `"}`},
		{"", "Target.setAutoAttach", `{"autoAttach":true,"flatten":false,"Flatten":true}`},
		{"", "Storage.getCookies", `{"browserContextID":"` + theirs.Context + `"}`},
		{sid, "Input.dispatchDragEvent", `{"type":"drop","x":1,"y":1,"data":{"items":[],"Files":["C:/x"],"dragOperationsMask":1}}`},
		{sid, "Input.dispatchDragEvent", `{"type":"drop","x":1,"y":1,"Data":{"items":[],"files":["C:/x"],"dragOperationsMask":1}}`},
		{"", "Target.getTargets", `{"Discover":true,"discover":false}`},
	} {
		r := raw(tc.session, tc.method, tc.params)
		if !refused(r) || !strings.Contains(r.Error.Message, "in another case") && !strings.Contains(r.Error.Message, "in different cases") {
			t.Errorf("%s %s: %+v", tc.method, tc.params, r.Error)
		}
	}
	for _, s := range br.Sent()[sentBefore:] {
		t.Errorf("a call with keys in another case reached the browser: %s", s)
	}

	if r := raw(sid, "Page.navigate", `{"url":"chrome://inducebrowsercrashforrealz","url":"https://a.test/twice"}`); r.Error != nil {
		t.Errorf("a key twice exactly: %+v", r.Error)
	}
	for _, s := range br.Sent()[sentBefore:] {
		if strings.Contains(s, "chrome://") {
			t.Errorf("the browser got a value the door did not check: %s", s)
		}
	}
	if r := raw(sid, "Page.navigate", `{"url":"https://a.test/x","url":"chrome://inducebrowsercrashforrealz"}`); !refused(r) {
		t.Errorf("a refused address written last: %+v", r.Error)
	}
}

func TestDoorBrowserStandIn(t *testing.T) {
	b := setupDoor(t)
	a, other := b.open("a", ""), b.open("b", "")
	b.navigate(a.ID, "https://a.test/")
	b.navigate(other.ID, "https://b.test/")
	br := b.last()
	mine, _ := br.TabAt("https://a.test/")
	theirs, _ := br.TabAt("https://b.test/")
	c, _ := openDoor(t, b, a.ID)
	r := c.call("", "Target.attachToBrowserTarget", nil)
	c.ok(r, "attachToBrowserTarget")
	var at struct {
		SessionID string `json:"sessionId"`
	}
	_ = json.Unmarshal(r.Result, &at)
	if at.SessionID == "" || attachedIn(c.takeEvents(), "") != at.SessionID {
		t.Fatalf("the stand-in: %s", r.Result)
	}
	bs := at.SessionID
	sentBefore := len(br.Sent())
	for _, m := range []struct {
		method string
		params any
	}{
		{"Browser.close", nil},
		{"Fetch.disable", nil},
		{"Fetch.enable", map[string]any{"patterns": []any{map[string]any{"urlPattern": "*"}}}},
		{"Runtime.evaluate", map[string]any{"expression": "1"}},
		{"Target.createBrowserContext", nil},
		{"Target.attachToBrowserTarget", nil},
	} {
		if m.method == "Target.attachToBrowserTarget" {
			continue
		}
		if r := c.call(bs, m.method, m.params); !refused(r) {
			t.Errorf("%s on the stand-in: %+v %s", m.method, r.Error, r.Result)
		}
	}
	for _, s := range br.Sent()[sentBefore:] {
		t.Errorf("a refused call of the stand-in reached the browser: %s", s)
	}
	r = c.call(bs, "Target.getTargets", nil)
	c.ok(r, "getTargets on the stand-in")
	if strings.Contains(string(r.Result), theirs.ID) || !strings.Contains(string(r.Result), mine.ID) {
		t.Errorf("the stand-in's targets: %s", r.Result)
	}
	if r := c.call(bs, "Target.attachToTarget", map[string]any{"targetId": theirs.ID, "flatten": true}); r.Error == nil || r.Error.Message != "No target with given id found" {
		t.Errorf("the other session's tab from the stand-in: %+v", r)
	}
	r = c.call(bs, "Target.attachToTarget", map[string]any{"targetId": mine.ID, "flatten": true})
	c.ok(r, "attach from the stand-in")
	sid := attachedIn(c.takeEvents(), bs)
	if sid == "" || !strings.Contains(string(r.Result), sid) {
		t.Fatalf("the attach of the stand-in was not told on it: %s", r.Result)
	}
	c.ok(c.call(sid, "Page.enable", nil), "the stand-in's page session")
	c.ok(c.call("", "Target.detachFromTarget", map[string]any{"sessionId": bs}), "detach the stand-in")
	if r := c.call(bs, "Target.getTargets", nil); r.Error == nil || r.Error.Code != -32001 {
		t.Errorf("a stand-in that was detached: %+v", r)
	}
	if r := c.call(sid, "Page.enable", nil); r.Error == nil || r.Error.Code != -32001 {
		t.Errorf("a session of a stand-in that was detached: %+v", r)
	}
}

func TestDoorTurnFromItsStart(t *testing.T) {
	b := setupDoor(t)
	a := b.open("a", "shop")
	b.navigate(a.ID, "https://a.test/")
	if err := b.h.Close(host.Everywhere(), a.ID, true, "test"); err != nil {
		t.Fatal(err)
	}
	release := make(chan struct{})
	b.setBefore(func(string) error { <-release; return nil })
	p := newPeer()
	opened := make(chan struct{})
	go func() {
		_, _ = b.h.Door(context.Background(), host.Everywhere(), a.ID, store.Actor{KeyID: "k_app", Client: "playwright"}, p, func() error { close(opened); return nil })
	}()
	t.Cleanup(p.leave)
	waitFor(t, "the door to take the turn", func() bool { return b.h.DoorOpen(a.ID) })
	quick := func(what string, f func() error) error {
		t.Helper()
		got := make(chan error, 1)
		go func() { got <- f() }()
		select {
		case err := <-got:
			return err
		case <-time.After(2 * time.Second):
			t.Fatalf("%s waited for the door's wake", what)
			return nil
		}
	}
	if err := quick("a call", func() error {
		return b.h.Do(context.Background(), host.Everywhere(), a.ID, "browser_snapshot", func(context.Context, *page.Page, bool) error { return nil })
	}); !errors.Is(err, host.ErrDoorOpen) {
		t.Errorf("a call while the door wakes the session: %v", err)
	}
	if err := quick("a second door", func() error {
		_, err := b.h.Door(context.Background(), host.Everywhere(), a.ID, store.Actor{KeyID: "k_app", Client: "other"}, newPeer(), nil)
		return err
	}); !errors.Is(err, host.ErrDoorOpen) {
		t.Errorf("a second door: %v", err)
	}
	_ = quick("the owner's hands", func() error {
		return b.h.Hands(context.Background(), host.Everywhere(), a.ID, "", func(context.Context, *page.Page) error { return nil })
	})
	close(release)
	select {
	case <-opened:
	case <-time.After(5 * time.Second):
		t.Fatal("the door did not open after the wake")
	}
	ran := false
	err := quick("an owner's call", func() error {
		return b.h.Call(context.Background(), host.Everywhere(), a.ID, "browser_snapshot", store.Actor{Client: "owner"}, func(context.Context, *page.Page, host.Seen) error {
			ran = true
			return nil
		})
	})
	if err != nil || !ran {
		t.Errorf("an owner's call beside the door: %v %v", err, ran)
	}
}

func TestDoorDetachKeepsTheTabs(t *testing.T) {
	for _, profile := range []string{"", "shop"} {
		t.Run("profile="+profile, func(t *testing.T) {
			b := setupDoor(t)
			a := b.open("a", profile)
			b.navigate(a.ID, "https://a.test/")
			br := b.last()
			mine, _ := br.TabAt("https://a.test/")
			if _, ok := br.OpenPopup(mine.ID, "https://a.test/popup"); !ok {
				t.Fatal("no second tab")
			}
			waitFor(t, "the second tab to be the session's", func() bool {
				tabs, _ := b.h.ListTabs(context.Background(), host.Everywhere(), a.ID)
				return len(tabs) == 2
			})
			launches := len(b.browsers)
			eventsBefore, _ := b.st.Events(a.ID, 100)

			c, done := openDoor(t, b, a.ID)
			c.ok(c.call("", "Target.setAutoAttach", map[string]any{"autoAttach": true, "flatten": true}), "setAutoAttach")
			var sids []string
			for _, e := range c.takeEvents() {
				if e.Method == "Target.attachedToTarget" {
					var ev struct{ SessionID string }
					_ = json.Unmarshal(e.Params, &ev)
					sids = append(sids, ev.SessionID)
				}
			}
			if len(sids) != 2 {
				t.Fatalf("the door attached %d tabs", len(sids))
			}
			c.ok(c.call("", "Target.detachFromTarget", map[string]any{"sessionId": sids[0]}), "detach")
			c.drain(100 * time.Millisecond)
			c.p.leave()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("the door did not close")
			}
			time.Sleep(100 * time.Millisecond)
			tabs, err := b.h.ListTabs(context.Background(), host.Everywhere(), a.ID)
			if err != nil || len(tabs) != 2 {
				t.Errorf("the session's tabs after the door: %+v %v", tabs, err)
			}
			if x := b.session(a.ID); x.State != store.StateLive {
				t.Errorf("the session after the door: %s %s", x.State, x.Reason)
			}
			if len(b.browsers) != launches {
				t.Error("a browser was started again")
			}
			after, _ := b.st.Events(a.ID, 100)
			for _, e := range after[:len(after)-len(eventsBefore)] {
				if e.Kind == store.EventLifecycle {
					t.Errorf("a lifecycle event after the door: %s", e.Text)
				}
			}
			for _, tab := range br.Tabs() {
				if tab.ID == mine.ID {
					goto found
				}
			}
			t.Error("the session's tab is gone from the browser")
		found:
			if err := b.h.Do(context.Background(), host.Everywhere(), a.ID, "browser_snapshot", func(context.Context, *page.Page, bool) error { return nil }); err != nil {
				t.Errorf("a call after the door: %v", err)
			}
		})
	}
}

func TestDoorDebuggerAndStandInsUnderControl(t *testing.T) {
	b := setupDoor(t)
	a := b.open("a", "")
	b.navigate(a.ID, "https://a.test/")
	br := b.last()
	c, _ := openDoor(t, b, a.ID)
	c.ok(c.call("", "Target.setAutoAttach", map[string]any{"autoAttach": true, "flatten": true}), "setAutoAttach")
	sid := attachedIn(c.takeEvents(), "")
	if sid == "" {
		t.Fatal("no session of the door's tab")
	}
	c.call(sid, "Debugger.enable", nil)
	sentFrom := len(br.Sent())
	if err := b.h.SetControl(host.Everywhere(), a.ID, host.ControlYou); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the pauses to be skipped", func() bool {
		s := strings.Join(br.Sent()[sentFrom:], "\n")
		return strings.Contains(s, `Debugger.setSkipAllPauses {"skip":true}`) && strings.Contains(s, "Debugger.resume")
	})
	if r := c.call(sid, "Debugger.enable", nil); !refused(r) {
		t.Errorf("Debugger.enable under the owner's control: %+v", r.Error)
	}
	if r := c.call(sid, "Debugger.setSkipAllPauses", map[string]any{"skip": false}); !refused(r) {
		t.Errorf("pauses turned back on under the owner's control: %+v", r.Error)
	}
	sentFrom = len(br.Sent())
	c.call(sid, "Target.setAutoAttach", map[string]any{"autoAttach": true, "flatten": true, "waitForDebuggerOnStart": true})
	for _, s := range br.Sent()[sentFrom:] {
		if strings.HasPrefix(s, "Target.setAutoAttach") && !strings.Contains(s, `"waitForDebuggerOnStart":false`) {
			t.Errorf("a target waits for the client under the owner's control: %s", s)
		}
	}
	sentFrom = len(br.Sent())
	if err := b.h.SetControl(host.Everywhere(), a.ID, host.ControlBoth); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the pauses to count again", func() bool {
		return strings.Contains(strings.Join(br.Sent()[sentFrom:], "\n"), `Debugger.setSkipAllPauses {"skip":false}`)
	})

	var first string
	for i := 0; i < 16; i++ {
		r := c.call("", "Target.attachToBrowserTarget", nil)
		c.ok(r, "a stand-in")
		if first == "" {
			var at struct {
				SessionID string `json:"sessionId"`
			}
			_ = json.Unmarshal(r.Result, &at)
			first = at.SessionID
		}
	}
	if r := c.call("", "Target.attachToBrowserTarget", nil); !refused(r) {
		t.Errorf("a 17th stand-in: %+v", r.Error)
	}
	nested := c.call(first, "Target.attachToBrowserTarget", nil)
	if !refused(nested) {
		t.Errorf("a stand-in past the cap from a stand-in: %+v", nested.Error)
	}
	c.takeEvents()
	c.ok(c.call("", "Target.detachFromTarget", map[string]any{"sessionId": first}), "detach a stand-in")
	told := false
	for _, e := range c.takeEvents() {
		if e.Method == "Target.detachedFromTarget" && e.SessionID == "" && strings.Contains(string(e.Params), first) {
			told = true
		}
	}
	if !told {
		t.Error("the end of a stand-in was not told where it was asked for")
	}
	r2 := c.call(first, "Target.attachToBrowserTarget", nil)
	if r2.Error == nil || r2.Error.Code != -32001 {
		t.Errorf("a stand-in that ended: %+v", r2)
	}
	c.ok(c.call("", "Target.attachToBrowserTarget", nil), "a stand-in in the place of one that ended")
}

// A session that was given a secret opens no door until it sleeps; one that had a door takes no secret
// until it sleeps.
func TestDoorAndSecrets(t *testing.T) {
	b := setupDoor(t)
	a := b.open("a", "shop")
	b.navigate(a.ID, "https://shop.test/")
	b.last().Change(func() { b.last().Kinds[cdptest.NodeField] = "input:password" })
	give := func(context.Context, page.SecretField) (string, bool, error) { return "s3cret-value", false, nil }
	fill := func() error {
		return b.h.Do(context.Background(), host.Everywhere(), a.ID, "browser_fill_secret", func(ctx context.Context, p *page.Page, _ bool) error {
			if _, err := p.Snapshot(ctx, page.SnapshotOptions{}); err != nil {
				return err
			}
			_, err := p.FillSecret(ctx, "e1", give)
			return err
		})
	}
	if err := fill(); err != nil {
		t.Fatalf("the fill: %v", err)
	}
	_, err := b.h.Door(context.Background(), host.Everywhere(), a.ID, store.Actor{KeyID: "k_app", Client: "playwright"}, newPeer(), func() error {
		t.Error("a door opened after a secret was filled")
		return nil
	})
	if !errors.Is(err, host.ErrDoorSecret) {
		t.Errorf("a door after a fill: %v", err)
	}

	// After a sleep the door opens; after the door no secret goes in.
	if err := b.h.Close(host.Everywhere(), a.ID, true, "test"); err != nil {
		t.Fatal(err)
	}
	c, done := openDoor(t, b, a.ID)
	c.p.leave()
	<-done
	b.last().Change(func() { b.last().Kinds[cdptest.NodeField] = "input:password" })
	var refused *page.SecretRefused
	if err := fill(); !errors.As(err, &refused) {
		t.Errorf("a fill after a door: %v", err)
	}
}

func TestDoorOwnerCallsOneAtATime(t *testing.T) {
	b := setupDoor(t)
	a := b.open("a", "")
	b.navigate(a.ID, "https://a.test/")
	openDoor(t, b, a.ID)
	owner := store.Actor{Client: "owner"}
	entered, release := make(chan int, 2), make(chan struct{})
	first := make(chan error, 1)
	go func() {
		first <- b.h.Call(context.Background(), host.Everywhere(), a.ID, "browser_snapshot", owner, func(ctx context.Context, _ *page.Page, _ host.Seen) error {
			entered <- 1
			<-release
			return nil
		})
	}()
	if got := <-entered; got != 1 {
		t.Fatal("the first call did not run")
	}
	second := make(chan error, 1)
	go func() {
		second <- b.h.Call(context.Background(), host.Everywhere(), a.ID, "browser_snapshot", owner, func(ctx context.Context, _ *page.Page, _ host.Seen) error {
			entered <- 2
			<-ctx.Done()
			return ctx.Err()
		})
	}()
	select {
	case <-entered:
		t.Fatal("a second owner call ran beside the first")
	case <-time.After(200 * time.Millisecond):
	}
	close(release)
	if err := within(t, "the first owner call", first); err != nil {
		t.Errorf("the first owner call: %v", err)
	}
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the second owner call did not run after the first")
	}
	go func() { _ = b.h.Close(host.Everywhere(), a.ID, false, "test") }()
	if err := within(t, "the second owner call", second); !errors.Is(err, host.ErrInterrupted) {
		t.Errorf("an owner call that a close ended: %v", err)
	}
}

func TestDoorInItsPoolBrowser(t *testing.T) {
	b := setupWith(t, 4, t.TempDir(), func(c *host.Config) { c.Addresses, c.SharedContexts = doorRule{}, 1 })
	a := b.open("a", "")
	b.navigate(a.ID, "https://a.test/")
	first := b.last()
	other := b.open("b", "")
	b.navigate(other.ID, "https://b.test/")
	second := b.last()
	if first == second {
		t.Fatal("the two sessions share a browser")
	}
	for _, tc := range []struct {
		id, want string
		br       *browser
	}{{a.ID, "https://a.test/", first}, {other.ID, "https://b.test/", second}} {
		tab, _ := tc.br.TabAt(tc.want)
		c, _ := openDoor(t, b, tc.id)
		r := c.call("", "Target.getTargets", nil)
		c.ok(r, "getTargets")
		if !strings.Contains(string(r.Result), tab.ID) || !strings.Contains(string(r.Result), tc.want) {
			t.Errorf("the door of %s lists %s", tc.want, r.Result)
		}
		c.p.leave()
		waitFor(t, "the door to close", func() bool { return !b.h.DoorOpen(tc.id) })
	}
}

func TestDoorLeavesExtensionsOut(t *testing.T) {
	b := setupDoor(t)
	a := b.open("a", "")
	b.navigate(a.ID, "https://a.test/")
	br := b.last()
	mine, _ := br.TabAt("https://a.test/")
	ext, ok := br.OpenPopup(mine.ID, "chrome-extension://abcdef/background.html")
	if !ok {
		t.Fatal("no extension page")
	}
	c, _ := openDoor(t, b, a.ID)
	r := c.call("", "Target.getTargets", nil)
	c.ok(r, "getTargets")
	if strings.Contains(string(r.Result), ext) {
		t.Errorf("an extension's page is listed: %s", r.Result)
	}
	if r := c.call("", "Target.attachToTarget", map[string]any{"targetId": ext, "flatten": true}); r.Error == nil || r.Error.Message != "No target with given id found" {
		t.Errorf("an extension's page was attached: %+v", r)
	}
}
