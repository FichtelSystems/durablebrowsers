package host

// What a CDP door does with each message of its client (door.go). Every message is read once into maps
// of raw values, and what goes to the browser is written again from what the door read: never the
// client's own bytes.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp"
)

var doorDomains = map[string]bool{
	"Accessibility": true, "Animation": true, "Audits": true, "CSS": true, "CacheStorage": true,
	"Console": true, "DOM": true, "DOMDebugger": true, "DOMSnapshot": true, "DOMStorage": true,
	"Debugger": true, "DeviceOrientation": true, "Emulation": true, "EventBreakpoints": true,
	"HeapProfiler": true, "IO": true, "IndexedDB": true, "Input": true, "Inspector": true,
	"LayerTree": true, "Log": true, "Media": true, "Network": true, "Overlay": true, "Page": true,
	"Performance": true, "PerformanceTimeline": true, "Preload": true, "Profiler": true,
	"Runtime": true, "Schema": true, "WebAudio": true,
}

const whyGuard = "the daemon's address rule answers every request, and a door may not take that over"

var doorRefused = map[string]string{
	"Network.setRequestInterception":                  whyGuard,
	"Network.continueInterceptedRequest":              whyGuard,
	"Network.getResponseBodyForInterception":          whyGuard,
	"Network.takeResponseBodyForInterceptionAsStream": whyGuard,
	"Network.loadNetworkResource":                     "it loads an address outside the page's own requests",
	"Network.setCookieControls":                       "it changes the whole browser",
	"Page.setDownloadBehavior":                        "a session's downloads go to its folder of the daemon",
	"DOM.setFileInputFiles":                           "a file reaches a page through browser_upload and its rule only",
	"Page.crash":                                      "the session's tab is the daemon's to end",
}

const (
	whyFiles = "a file reaches a page through browser_upload and its rule only: a drag carries no files"
	whyMain  = "the session's main tab is the daemon's to close"
	whyKeys  = "its parameters name a key twice in different cases, or a key the door reads in another case"
	whyOwner = "the owner has control of this session: only what watches goes through until the owner gives control back"
	whyNav   = "the door opens http and https addresses the session's rules allow, and about:blank, only"
)

// checkedKeys are the keys the door reads anywhere; one written in another case is refused, so that
// what the door read is what the browser reads.
var checkedKeys = []string{"id", "method", "params", "sessionId", "url", "targetId", "browserContextId",
	"flatten", "autoAttach", "discover", "data", "files", "frameId", "waitForDebuggerOnStart"}

type object map[string]json.RawMessage

func readObject(raw json.RawMessage) (object, bool, error) {
	o := object{}
	if len(raw) == 0 || string(raw) == "null" {
		return o, true, nil
	}
	if err := json.Unmarshal(raw, &o); err != nil {
		return nil, false, err
	}
	seen := make(map[string]bool, len(o))
	for k := range o {
		low := strings.ToLower(k)
		if seen[low] {
			return o, false, nil
		}
		seen[low] = true
		for _, c := range checkedKeys {
			if k != c && strings.EqualFold(k, c) {
				return o, false, nil
			}
		}
	}
	return o, true, nil
}

func (o object) encode() json.RawMessage {
	b, _ := json.Marshal(map[string]json.RawMessage(o))
	return b
}

// str reads a member that must be a string when it is there.
func (o object) str(key string) (string, error) {
	raw, ok := o[key]
	if !ok || string(raw) == "null" {
		return "", nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", fmt.Errorf("%s is not a string", key)
	}
	return s, nil
}

// flag reads a member that must be a boolean when it is there.
func (o object) flag(key string) (bool, error) {
	raw, ok := o[key]
	if !ok || string(raw) == "null" {
		return false, nil
	}
	var b bool
	if err := json.Unmarshal(raw, &b); err != nil {
		return false, fmt.Errorf("%s is not a boolean", key)
	}
	return b, nil
}

var badParams = &cdp.Error{Code: -32602, Message: "Invalid parameters"}

type call struct {
	id      int64
	method  string
	session string
	root    bool
	p       object
}

func ownerAllows(method string) bool {
	switch method {
	case "Runtime.runIfWaitingForDebugger", "Page.screencastFrameAck", "Page.startScreencast", "Page.stopScreencast",
		"IO.read", "IO.close", "DOM.pushNodesByBackendIdsToFrontend", "DOM.pushNodeByPathToFrontend",
		"Target.setAutoAttach", "Target.setDiscoverTargets", "Target.attachToTarget", "Target.detachFromTarget",
		"Target.attachToBrowserTarget", "Schema.getDomains", "Browser.getVersion":
		return true
	}
	if method == "Debugger.enable" {
		return false
	}
	_, name, _ := strings.Cut(method, ".")
	if name == "enable" || name == "disable" {
		return true
	}
	for _, pre := range []string{"get", "describe", "capture", "query", "request", "resolve", "release"} {
		if len(name) > len(pre) && strings.HasPrefix(name, pre) && name[len(pre)] >= 'A' && name[len(pre)] <= 'Z' {
			return true
		}
	}
	return false
}

func (d *door) navigable(u string) string {
	if u == "about:blank" {
		return ""
	}
	for _, r := range u {
		if r <= ' ' || r == 0x7f {
			return whyNav
		}
	}
	parsed, err := url.Parse(u)
	if err != nil {
		return whyNav
	}
	if s := strings.ToLower(parsed.Scheme); s != "http" && s != "https" {
		return whyNav
	}
	return d.sc.refused(u)
}

// Calls that go through are written to the browser in the order they came; the door's own ones are
// done before the next message is read.
func (d *door) handle(ctx context.Context, msg []byte) {
	top, plain, err := readObject(msg)
	var c call
	if err == nil {
		var id *int64
		if raw, ok := top["id"]; ok && json.Unmarshal(raw, &id) == nil && id != nil {
			c.id = *id
		} else {
			err = fmt.Errorf("no id")
		}
		if c.method, _ = top.str("method"); c.method == "" {
			err = fmt.Errorf("no method")
		}
		c.session, _ = top.str("sessionId")
	}
	if err != nil {
		d.fail(c.id, "", &cdp.Error{Code: -32700, Message: "Message must be a JSON object with an id and a method"})
		return
	}
	d.mu.Lock()
	if d.shut {
		d.mu.Unlock()
		return
	}
	d.calls++
	_, isRoot := d.roots[c.session]
	_, mine := d.sessions[c.session]
	d.mu.Unlock()
	if !isRoot && !mine {
		d.fail(c.id, c.session, noSession)
		return
	}
	c.root = isRoot
	p, plainParams, err := readObject(top["params"])
	if err != nil {
		d.fail(c.id, c.session, badParams)
		return
	}
	if !plain || !plainParams {
		d.refuse(c.id, c.session, c.method, whyKeys)
		return
	}
	c.p = p
	if d.sc.ownerHas() && !ownerAllows(c.method) {
		d.refuse(c.id, c.session, c.method, whyOwner)
		return
	}
	domain, _, _ := strings.Cut(c.method, ".")
	switch domain {
	case "Target":
		d.targetCall(ctx, c)
		return
	case "Browser":
		d.browserCall(ctx, c)
		return
	case "Storage":
		d.storageCall(c)
		return
	}
	if c.root {
		if c.method == "Schema.getDomains" {
			d.forwardAs(c.id, c.session, "", c.method, c.p.encode())
			return
		}
		d.refuse(c.id, c.session, c.method, "only a session of one of the session's targets takes it")
		return
	}
	if !doorDomains[domain] {
		d.refuse(c.id, c.session, c.method, "its domain is not on the door's list")
		return
	}
	if why, ok := doorRefused[c.method]; ok {
		d.refuse(c.id, c.session, c.method, why)
		return
	}
	switch c.method {
	case "Page.navigate":
		u, err := c.p.str("url")
		if err != nil {
			d.fail(c.id, c.session, badParams)
			return
		}
		if why := d.navigable(u); why != "" {
			d.refuse(c.id, c.session, c.method, why)
			return
		}
	case "Page.close":
		d.mu.Lock()
		main := d.targetOf[c.session] == d.sc.main
		d.mu.Unlock()
		if main {
			d.refuse(c.id, c.session, c.method, whyMain)
			return
		}
	case "Input.dispatchDragEvent":
		if why := dragFiles(c.p); why != "" {
			d.refuse(c.id, c.session, c.method, why)
			return
		}
	}
	switch c.method {
	case "Debugger.enable":
		d.mu.Lock()
		d.debugging[c.session] = true
		d.mu.Unlock()
	case "Debugger.disable":
		d.mu.Lock()
		delete(d.debugging, c.session)
		d.mu.Unlock()
	}
	d.forwardAs(c.id, c.session, c.session, c.method, c.p.encode())
}

const maxStandIns = 16

func dragFiles(p object) string {
	raw, ok := p["data"]
	if !ok || string(raw) == "null" {
		return ""
	}
	data, plain, err := readObject(raw)
	if err != nil || !plain {
		return whyKeys
	}
	if files, ok := data["files"]; ok && string(files) != "null" {
		var list []json.RawMessage
		if json.Unmarshal(files, &list) != nil || len(list) > 0 {
			return whyFiles
		}
	}
	p["data"] = data.encode()
	return ""
}

// forwardAs sends a call on a session of the browser (chromeSession) and answers the client on its own
// (clientSession), in the browser's order.
func (d *door) forwardAs(id int64, clientSession, chromeSession, method string, params json.RawMessage) {
	d.mu.Lock()
	if d.shut {
		d.mu.Unlock()
		return
	}
	d.nextP++
	n := d.nextP
	d.pending[n] = nil
	d.mu.Unlock()
	forget, err := d.sc.conn.Send(chromeSession, method, params, func(result json.RawMessage, err error) {
		d.mu.Lock()
		delete(d.pending, n)
		shut := d.shut
		d.mu.Unlock()
		switch {
		case shut:
		case err != nil:
			d.fail(id, clientSession, err)
		default:
			d.answer(id, clientSession, result)
		}
	})
	if err != nil {
		d.mu.Lock()
		delete(d.pending, n)
		d.mu.Unlock()
		d.fail(id, clientSession, err)
		return
	}
	d.mu.Lock()
	_, still := d.pending[n]
	if still {
		d.pending[n] = forget
	}
	shut := d.shut
	d.mu.Unlock()
	if shut {
		forget()
	}
}

// pinned reads a browserContextId a call names: none, or the session's, is the session's, and is
// written as the browser must read it; any other is refused (ok false).
func (d *door) pinned(p object) (object, bool) {
	c, err := p.str("browserContextId")
	if err != nil || (c != "" && c != d.sc.ctxID) {
		return nil, false
	}
	out := object{}
	for k, v := range p {
		out[k] = v
	}
	delete(out, "browserContextId")
	if d.sc.createCtx != "" {
		out["browserContextId"] = quoted(d.sc.createCtx)
	}
	return out, true
}

func (d *door) storageCall(c call) {
	switch c.method {
	case "Storage.getCookies", "Storage.setCookies", "Storage.clearCookies":
		p, ok := d.pinned(c.p)
		if !ok {
			d.refuse(c.id, c.session, c.method, "it names another browser context")
			return
		}
		d.forwardAs(c.id, c.session, "", c.method, p.encode())
	default:
		d.refuse(c.id, c.session, c.method, "only the cookies of the session's context are the door's")
	}
}

func (d *door) browserCall(ctx context.Context, c call) {
	switch c.method {
	case "Browser.getVersion":
		d.forwardAs(c.id, c.session, "", c.method, json.RawMessage(`{}`))
	case "Browser.setDownloadBehavior":
		if _, ok := d.pinned(c.p); !ok {
			d.refuse(c.id, c.session, c.method, "it names another browser context")
			return
		}
		d.answer(c.id, c.session, nil)
	case "Browser.getWindowForTarget":
		target, err := c.p.str("targetId")
		if err != nil {
			d.fail(c.id, c.session, badParams)
			return
		}
		if target == "" && !c.root {
			d.forwardAs(c.id, c.session, c.session, c.method, json.RawMessage(`{}`))
			return
		}
		if _, _, err := d.target(ctx, target); err != nil {
			d.fail(c.id, c.session, err)
			return
		}
		raw, _ := json.Marshal(map[string]string{"targetId": target})
		d.forwardAs(c.id, c.session, "", c.method, raw)
	default:
		d.refuse(c.id, c.session, c.method, "it acts on the whole browser")
	}
}

func (d *door) targetCall(ctx context.Context, c call) {
	target, err1 := c.p.str("targetId")
	sid, err2 := c.p.str("sessionId")
	flatten, err3 := c.p.flag("flatten")
	if err1 != nil || err2 != nil || err3 != nil {
		d.fail(c.id, c.session, badParams)
		return
	}
	switch c.method {
	case "Target.setAutoAttach":
		auto, err := c.p.flag("autoAttach")
		if err != nil {
			d.fail(c.id, c.session, badParams)
			return
		}
		if !flatten {
			d.refuse(c.id, c.session, c.method, "the door has flat sessions only (flatten: true)")
			return
		}
		if !c.root {
			if d.sc.ownerHas() {
				c.p["waitForDebuggerOnStart"] = json.RawMessage(`false`)
			}
			d.forwardAs(c.id, c.session, c.session, c.method, c.p.encode())
			return
		}
		d.mu.Lock()
		r := d.roots[c.session]
		r.autoAttach = auto
		if !auto {
			r.attached = map[string]chan struct{}{}
		}
		d.mu.Unlock()
		if auto {
			raws, err := d.targetRaws(ctx)
			if err != nil {
				d.fail(c.id, c.session, err)
				return
			}
			for _, raw := range raws {
				var t targetInfo
				if json.Unmarshal(raw, &t) == nil && attachable(t.Type) {
					d.autoAttachTo(ctx, c.session, t.TargetID, raw)
				}
			}
		}
		d.answer(c.id, c.session, nil)
	case "Target.setDiscoverTargets":
		discover, err := c.p.flag("discover")
		if err != nil {
			d.fail(c.id, c.session, badParams)
			return
		}
		if !c.root {
			d.refuse(c.id, c.session, c.method, "the door discovers targets on a browser session only")
			return
		}
		d.mu.Lock()
		r := d.roots[c.session]
		was := r.discover
		r.discover = discover
		d.mu.Unlock()
		if discover && !was {
			raws, err := d.targetRaws(ctx)
			if err != nil {
				d.fail(c.id, c.session, err)
				return
			}
			for _, raw := range raws {
				d.event(c.session, "Target.targetCreated", map[string]any{"targetInfo": raw})
			}
		}
		d.answer(c.id, c.session, nil)
	case "Target.getTargets":
		raws, err := d.targetRaws(ctx)
		if err != nil {
			d.fail(c.id, c.session, err)
			return
		}
		res, _ := json.Marshal(map[string]any{"targetInfos": raws})
		d.answer(c.id, c.session, res)
	case "Target.getTargetInfo":
		if target == "" {
			chrome := c.session
			if c.root {
				chrome = ""
			}
			d.forwardAs(c.id, c.session, chrome, c.method, json.RawMessage(`{}`))
			return
		}
		raw, _, err := d.target(ctx, target)
		if err != nil {
			d.fail(c.id, c.session, err)
			return
		}
		res, _ := json.Marshal(map[string]any{"targetInfo": raw})
		d.answer(c.id, c.session, res)
	case "Target.attachToTarget":
		if !flatten {
			d.refuse(c.id, c.session, c.method, "the door has flat sessions only (flatten: true)")
			return
		}
		raw, _, err := d.target(ctx, target)
		if err != nil {
			d.fail(c.id, c.session, err)
			return
		}
		s, err := d.attach(ctx, c.session, target, raw)
		if err != nil {
			d.fail(c.id, c.session, err)
			return
		}
		res, _ := json.Marshal(map[string]any{"sessionId": s})
		d.answer(c.id, c.session, res)
	case "Target.attachToBrowserTarget":
		d.mu.Lock()
		if len(d.standIn) >= maxStandIns {
			d.mu.Unlock()
			d.refuse(c.id, c.session, c.method, fmt.Sprintf("a door has at most %d browser sessions of its own", maxStandIns))
			return
		}
		d.nextB++
		b := fmt.Sprintf("durablebrowsers-browser-%d", d.nextB)
		d.roots[b] = &root{attached: map[string]chan struct{}{}}
		d.standIn[b] = c.session
		d.mu.Unlock()
		d.event(c.session, "Target.attachedToTarget", map[string]any{"sessionId": b, "waitingForDebugger": false,
			"targetInfo": map[string]any{"targetId": b, "type": "browser", "title": "", "url": "", "attached": true, "canAccessOpener": false}})
		res, _ := json.Marshal(map[string]any{"sessionId": b})
		d.answer(c.id, c.session, res)
	case "Target.detachFromTarget":
		d.mu.Lock()
		if sid == "" && target != "" {
			for s, t := range d.targetOf {
				if t == target && d.sessions[s] == "" {
					sid = s
				}
			}
		}
		_, isRoot := d.roots[sid]
		_, mine := d.sessions[sid]
		var through []string
		askedBy := d.standIn[sid]
		if isRoot && sid != "" {
			delete(d.roots, sid)
			delete(d.standIn, sid)
			for s, v := range d.via {
				if v == sid {
					through = append(through, s)
				}
			}
		}
		d.mu.Unlock()
		switch {
		case isRoot && sid != "":
			for _, s := range through {
				d.forget(s)
				d.detach(s)
			}
			d.event(askedBy, "Target.detachedFromTarget", map[string]any{"sessionId": sid, "targetId": sid})
			d.answer(c.id, c.session, nil)
		case !mine || sid == "":
			d.fail(c.id, c.session, noSession)
		default:
			raw, _ := json.Marshal(map[string]any{"sessionId": sid})
			d.forwardAs(c.id, c.session, "", c.method, raw)
		}
	case "Target.closeTarget", "Target.activateTarget":
		if c.method == "Target.closeTarget" && target == d.sc.main {
			d.refuse(c.id, c.session, c.method, whyMain)
			return
		}
		if _, _, err := d.target(ctx, target); err != nil {
			d.fail(c.id, c.session, err)
			return
		}
		raw, _ := json.Marshal(map[string]any{"targetId": target})
		d.forwardAs(c.id, c.session, "", c.method, raw)
	case "Target.createTarget":
		d.createTarget(ctx, c)
	case "Target.getBrowserContexts":
		d.answer(c.id, c.session, json.RawMessage(`{"browserContextIds":[]}`))
	default:
		d.refuse(c.id, c.session, c.method, "it reaches beyond the session's targets")
	}
}

func (d *door) createTarget(ctx context.Context, c call) {
	u, err := c.p.str("url")
	if err != nil {
		d.fail(c.id, c.session, badParams)
		return
	}
	if u != "" {
		if why := d.navigable(u); why != "" {
			d.refuse(c.id, c.session, c.method, why)
			return
		}
	}
	p, ok := d.pinned(c.p)
	if !ok {
		d.refuse(c.id, c.session, c.method, "it names another browser context")
		return
	}
	cctx, cancel := context.WithTimeout(ctx, doorWait)
	defer cancel()
	var res struct {
		TargetID string `json:"targetId"`
	}
	if err := d.sc.conn.Browser().Call(cctx, "Target.createTarget", p.encode(), &res); err != nil {
		d.fail(c.id, c.session, err)
		return
	}
	d.mu.Lock()
	d.known[res.TargetID] = true
	d.mu.Unlock()
	if roots := d.rootsWhere(func(r *root) bool { return r.autoAttach }); len(roots) > 0 {
		if raw, _, err := d.target(ctx, res.TargetID); err == nil {
			for _, id := range roots {
				d.autoAttachTo(ctx, id, res.TargetID, raw)
			}
		}
	}
	out, _ := json.Marshal(map[string]any{"targetId": res.TargetID})
	d.answer(c.id, c.session, out)
}
