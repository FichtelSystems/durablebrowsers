package host

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/chrome"
	"github.com/FichtelSystems/durablebrowsers/internal/settings"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

const installedEvery = time.Minute

const recycledPrefix = "recycled: "

// What the answer after a recycle says was kept of a session without a profile: its context in the
// shared browser is new, and only the cookies are carried into it.
const (
	keptCookies = "its cookies were kept; other site data was not"
	keptNothing = "its cookies and other site data were not kept"
	keptLight   = "its light profile was saved and read again"
)

type aging struct {
	browser Browser
	born    int64
	running string
	path    string
	install chrome.Install
	// profile is the profile a browser of a session's own runs on, pinned the Chrome for Testing build it
	// was started on, "" for the installed Chrome (#72); set before the runtime is live, never changed.
	profile, pinned string

	// The shared browser only, guarded by recycler.mu:
	shared bool
	dir    string
	// attrMu makes finding a tab's renderer one step per browser; claimed are the renderers already found,
	// by process id (attribute.go).
	attrMu  sync.Mutex
	claimed map[int]bool

	// lightKey is the light patterns set on the browser's guard, lightSet whether any were; guarded by
	// Host.lightMu (light.go).
	lightKey string
	lightSet bool

	users    int
	draining bool
	why      string
	ended    bool
	closing  bool
}

type recycler struct {
	mu       sync.Mutex
	draining map[*aging]bool
	installs map[string]readInstall
	// cookies are what a recycle of a session without a profile carries into its new context, by session,
	// for the one start that follows in the same turn.
	cookies map[string]json.RawMessage
}

type readInstall struct {
	in chrome.Install
	at int64
}

func (h *Host) installed(path string) chrome.Install {
	now := h.now()
	r := &h.rec
	r.mu.Lock()
	if e, ok := r.installs[path]; ok && now-e.at < installedEvery.Milliseconds() {
		r.mu.Unlock()
		return e.in
	}
	r.mu.Unlock()
	in := h.cfg.Installed(path)
	r.mu.Lock()
	if r.installs == nil {
		r.installs = map[string]readInstall{}
	}
	r.installs[path] = readInstall{in, now}
	r.mu.Unlock()
	return in
}

// The version it runs and its binary are what it told chrome.Launch; a browser that cannot say is
// never taken for an old one.
func (h *Host) newAging(b Browser) *aging {
	a := &aging{browser: b, born: h.now()}
	if v, ok := b.(interface{ Version() string }); ok {
		a.running = v.Version()
	}
	if p, ok := b.(interface{ Path() string }); ok {
		a.path = p.Path()
	}
	a.install = h.installed(a.path)
	return a
}

// recycleFor is the workspace's recycleAfter, zero for never.
func (h *Host) recycleFor(workspaceID string) time.Duration {
	d := settings.Default().RecycleAfter
	if ws, err := h.cfg.Store.Workspace(workspaceID); err == nil {
		if w, err := settings.Effective(ws.Settings); err == nil {
			d = w.RecycleAfter
		}
	}
	if d.Never() {
		return 0
	}
	return time.Duration(d)
}

func (h *Host) dueWhy(a *aging, workspaceID, sessionID string) string {
	if why := h.pinWhy(a); why != "" {
		return why
	}
	if d := h.recycleFor(workspaceID); d > 0 && h.now()-a.born >= d.Milliseconds() {
		return "the browser ran for its " + settings.Duration(d).String()
	}
	// An update that waits to be swapped in is not one yet: a browser started now runs the version before
	// (chrome.Install.Pending), so replacing one would only load its pages again.
	in := h.installed(a.path)
	if !in.Pending && chrome.Newer(in.Version, a.running) && (in.Version != a.install.Version || !in.Mod.Equal(a.install.Mod)) {
		return "a newer browser is installed (" + in.Version + ", it ran " + a.running + ")"
	}
	return h.memoryOver(sessionID, workspaceID)
}

// A session in a shared browser that drains moves to the fresh one with its cookies; one of a
// workspace whose recycleAfter is never stays where it is, and the browser ends with its last user.
func (h *Host) recycle(x *store.Session) (note string) {
	h.mu.Lock()
	rt := h.live[x.ID]
	stopped := h.stopped
	h.mu.Unlock()
	if rt == nil || rt.age == nil || stopped {
		return ""
	}
	select {
	case <-rt.browser.Exited():
		return ""
	case <-rt.gone:
		return ""
	default:
	}
	if rt.age.shared && h.recycleFor(x.WorkspaceID) == 0 && h.memoryOver(x.ID, x.WorkspaceID) == "" {
		// Its site data lives only in this context: a workspace that never recycles keeps it until the session
		// closes or sleeps.
		return ""
	}
	why := h.drainingWhy(rt.age)
	if why == "" {
		if why = h.dueWhy(rt.age, x.WorkspaceID, x.ID); why == "" {
			return ""
		}
		if rt.age.shared && !strings.HasPrefix(why, memoryWhy) {
			h.drain(rt.age, why)
		}
	}
	done, ok := h.joinClose()
	if !ok {
		return ""
	}
	defer done()
	if !h.takeReserved(x.ID, rt) {
		return ""
	}
	if strings.HasPrefix(why, memoryWhy) {
		h.recycledForMemory(x.ID)
	}
	note = "the browser was replaced: " + why
	switch {
	case rt.lightProfile != "":
		note += "; " + keptLight
	case !rt.own:
		// The cookies of its context go with it; the context's other site data (localStorage, IndexedDB)
		// cannot be carried cheaply.
		if h.keepCookies(x.ID, rt) {
			note += "; " + keptCookies
		} else {
			note += "; " + keptNothing
		}
	}
	tab, saved := h.end(rt, true)
	switch {
	case !saved:
	case tab.Origin == "" && h.hasSavedTab(x.ID):
		// A page without an origin never replaces the tab still to come back to.
	default:
		h.saveTab(x.ID, tab)
	}
	// The call counts as a use from here, so that a session without a profile is not taken for one that
	// rests unused.
	x.State, x.Reason = store.StateHibernated, recycledPrefix+why
	h.setState(x)
	if err := h.cfg.Store.Touch(x.ID, h.now(), "", store.Actor{}); err != nil {
		h.cfg.Log.Error("save session", "session", x.ID, "err", err)
	}
	h.event(*x, recycledPrefix+strings.TrimPrefix(note, "the browser was replaced: "))
	h.cfg.OnChange()
	return note
}

func (h *Host) takeReserved(id string, rt *runtime) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.live[id] != rt {
		return false
	}
	delete(h.live, id)
	if rt.idle != nil {
		rt.idle.Stop()
		rt.idle = nil
	}
	rt.stopLightSave()
	h.keepPlaceLocked(id)
	return true
}

// afterRecycle cleans up after the start that followed a recycle: a place it did not use is given
// back, cookies it did not take are forgotten, and when it failed without saying why, the session's
// reason no longer says it was recycled (a later wake is a wake) and a session without a profile at
// rest is closed when it goes unused for idleHibernate, as after a crash.
func (h *Host) afterRecycle(id string, err error) {
	h.mu.Lock()
	h.releaseKeptLocked(id)
	h.mu.Unlock()
	h.rec.mu.Lock()
	delete(h.rec.cookies, id)
	h.rec.mu.Unlock()
	if err == nil {
		return
	}
	x, serr := h.cfg.Store.Session(id)
	if serr != nil || x.State == store.StateClosed || x.State == store.StateLive {
		return
	}
	if why, ok := strings.CutPrefix(x.Reason, recycledPrefix); ok {
		x.Reason = "its browser was replaced (" + why + ") and the new one did not start: " + err.Error()
		h.setState(&x)
		h.cfg.OnChange()
	}
	if _, wait, _, ok := h.restingIdle(x); ok {
		h.armResting(x.ID, wait)
	}
}

// keepCookies reads the cookies of a session's context in the shared browser before it is disposed,
// for its new context.
func (h *Host) keepCookies(id string, rt *runtime) bool {
	ctx, cancel := context.WithTimeout(context.Background(), infoWait)
	defer cancel()
	var res struct {
		Cookies json.RawMessage `json:"cookies"`
	}
	if err := rt.browser.CDP().Browser().Call(ctx, "Storage.getCookies", map[string]any{"browserContextId": rt.contextID}, &res); err != nil {
		h.cfg.Log.Warn("read the cookies of a recycled context", "session", id, "err", err)
		return false
	}
	h.rec.mu.Lock()
	if h.rec.cookies == nil {
		h.rec.cookies = map[string]json.RawMessage{}
	}
	h.rec.cookies[id] = res.Cookies
	h.rec.mu.Unlock()
	return true
}

// putCookies writes the cookies a recycle kept into a session's new context, before its page is loaded
// again.
func (h *Host) putCookies(ctx context.Context, x *store.Session, b Browser, contextID string) {
	h.rec.mu.Lock()
	cookies, ok := h.rec.cookies[x.ID]
	delete(h.rec.cookies, x.ID)
	h.rec.mu.Unlock()
	if !ok || len(cookies) == 0 || string(cookies) == "null" || string(cookies) == "[]" {
		return
	}
	if err := b.CDP().Browser().Call(ctx, "Storage.setCookies", map[string]any{"cookies": cookies, "browserContextId": contextID}, nil); err != nil {
		h.cfg.Log.Warn("put back the cookies of a recycled context", "session", x.ID, "err", err)
	}
}

func recycledWake(x *store.Session) bool { return strings.HasPrefix(x.Reason, recycledPrefix) }

func (h *Host) drainingWhy(a *aging) string {
	if !a.shared {
		return ""
	}
	h.rec.mu.Lock()
	defer h.rec.mu.Unlock()
	if a.draining {
		return a.why
	}
	return ""
}

func (h *Host) drain(a *aging, why string) {
	h.sharedMu.Lock()
	idle := h.drainLocked(a, why)
	h.sharedMu.Unlock()
	if idle {
		h.endShared(a)
	}
}

// drainLocked is drain for a caller that holds h.sharedMu.
func (h *Host) drainLocked(a *aging, why string) (idle bool) {
	h.unpool(a)
	h.rec.mu.Lock()
	defer h.rec.mu.Unlock()
	if a.draining || a.ended {
		return false
	}
	a.draining, a.why = true, why
	if a.users <= 0 {
		// Nobody will leave it: it ends now, and is never among the draining.
		a.ended = true
		return true
	}
	if h.rec.draining == nil {
		h.rec.draining = map[*aging]bool{}
	}
	h.rec.draining[a] = true
	h.cfg.Log.Info("the shared browser drains", "why", why, "sessions", a.users)
	return false
}

// The caller holds h.sharedMu, under which a browser that drains is never handed out.
func (h *Host) join(a *aging) {
	h.rec.mu.Lock()
	a.users++
	h.rec.mu.Unlock()
}

func (h *Host) leave(a *aging) {
	if a == nil || !a.shared {
		return
	}
	h.rec.mu.Lock()
	a.users--
	last := a.users <= 0 && a.draining && !a.ended
	if last {
		a.ended = true
		delete(h.rec.draining, a)
	}
	unused := a.users <= 0 && !a.draining && !a.ended && !h.warm.on.Load()
	h.rec.mu.Unlock()
	if last {
		h.endShared(a)
	}
	if unused {
		h.endIdleShared(a)
	}
	h.pokeWarm()
}

func (h *Host) endShared(a *aging) {
	ctx, cancel := context.WithTimeout(context.Background(), endWait)
	defer cancel()
	defer h.ctxs.dropBrowser(a.browser)
	if err := a.browser.Close(ctx); err != nil {
		h.cfg.Log.Warn("close the drained shared browser", "err", err)
	}
	h.cfg.Log.Info("the drained shared browser ended", "why", a.why)
	if a.dir != "" {
		go h.removeHeld(a.dir)
	}
}

func (h *Host) endDraining() {
	h.rec.mu.Lock()
	var left []*aging
	for a := range h.rec.draining {
		a.ended = true
		left = append(left, a)
	}
	h.rec.draining = nil
	h.rec.mu.Unlock()
	for _, a := range left {
		ctx, cancel := context.WithTimeout(context.Background(), endWait)
		_ = a.browser.Close(ctx)
		h.ctxs.dropBrowser(a.browser)
		cancel()
		if a.dir != "" {
			_ = os.RemoveAll(a.dir)
		}
	}
}

func (h *Host) DrainingBrowsers() int {
	h.rec.mu.Lock()
	defer h.rec.mu.Unlock()
	return len(h.rec.draining)
}
