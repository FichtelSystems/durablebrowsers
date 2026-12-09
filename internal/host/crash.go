package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp"
	"github.com/FichtelSystems/durablebrowsers/internal/chrome"
	"github.com/FichtelSystems/durablebrowsers/internal/page"
	"github.com/FichtelSystems/durablebrowsers/internal/settings"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

const (
	crashLimit  = 3
	crashWindow = 10 * time.Minute
)

const (
	whyBrowser  = "the browser ended on its own"
	whyCrashed  = "its tab crashed"
	whyClosed   = "its tab was closed"
	whyDetached = "its tab was detached"
)

type crashLog struct {
	mu sync.Mutex
	at map[string][]int64
}

func (c *crashLog) add(id string, now int64) (failed bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.at == nil {
		c.at = map[string][]int64{}
	}
	since := now - crashWindow.Milliseconds()
	for sid, ts := range c.at {
		kept := ts[:0]
		for _, t := range ts {
			if t > since {
				kept = append(kept, t)
			}
		}
		if len(kept) == 0 {
			delete(c.at, sid)
		} else {
			c.at[sid] = kept
		}
	}
	ts := append(c.at[id], now)
	if len(ts) >= crashLimit {
		delete(c.at, id)
		return true
	}
	c.at[id] = ts
	return false
}

func (rt *runtime) lose(why string) {
	rt.goneOnce.Do(func() {
		rt.goneWhy = why
		close(rt.gone)
	})
}

func (h *Host) follow(rt *runtime) {
	rt.gone = make(chan struct{})
	root := rt.browser.CDP().Browser()
	first := rt.tabs.Selected()
	tab := rt.browser.CDP().Session(first.SessionID())
	lost := func(why, what, target, session string) {
		if rt.tabs.Lost(target, session, what) {
			rt.lose(why)
		}
	}
	ofTarget := func(why, what string) func(cdp.Event) {
		return func(e cdp.Event) {
			var ev struct {
				TargetID  string `json:"targetId"`
				SessionID string `json:"sessionId"`
			}
			if json.Unmarshal(e.Params, &ev) != nil {
				return
			}
			lost(why, what, ev.TargetID, ev.SessionID)
		}
	}
	session := first.SessionID()
	offs := []func(){
		tab.On("Inspector.targetCrashed", func(cdp.Event) { lost(whyCrashed, "crashed", "", session) }),
		tab.On("Inspector.detached", func(cdp.Event) { lost(whyDetached, "closed", "", session) }),
		root.On("Target.targetCrashed", ofTarget(whyCrashed, "crashed")),
		root.On("Target.targetDestroyed", ofTarget(whyClosed, "closed")),
		// A detach is of one session, never of the target: another session of the tab's target (a CDP door's)
		// may go while the tab stays.
		root.On("Target.detachedFromTarget", func(e cdp.Event) {
			var ev struct {
				SessionID string `json:"sessionId"`
			}
			if json.Unmarshal(e.Params, &ev) == nil && ev.SessionID != "" {
				lost(whyDetached, "closed", "", ev.SessionID)
			}
		}),
	}
	rt.unfollow = func() {
		for _, off := range offs {
			off()
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), infoWait)
	defer cancel()
	if err := root.Call(ctx, "Target.setDiscoverTargets", map[string]any{"discover": true}, nil); err != nil {
		h.cfg.Log.Warn("watch the browser's targets", "err", err)
	}
	if err := tab.Call(ctx, "Inspector.enable", nil, nil); err != nil {
		h.cfg.Log.Warn("watch the tab", "err", err)
	}
}

var goneSeen func()

// lockToEndOf takes the session's turn to put a lost runtime to rest.
func (h *Host) lockToEndOf(id string, rt *runtime) (unlock func()) {
	h.mu.Lock()
	t := h.hold(id)
	current := h.live[id] == rt
	var stop context.CancelCauseFunc
	if current {
		t.ends++
		stop = t.stop
	}
	h.mu.Unlock()
	if stop != nil {
		stop(ErrInterrupted)
	}
	t.sem <- struct{}{}
	if current {
		h.mu.Lock()
		t.ends--
		h.mu.Unlock()
	}
	return func() { <-t.sem; h.drop(id, t) }
}

func (rt *runtime) stopFollowing() {
	if rt.unfollow != nil {
		rt.unfollow()
	}
}

// A browser that still runs, because only the tab went, is asked to quit on the host's time so that it
// writes its cookies; in the shared browser only the session's context goes.
func (h *Host) endLost(rt *runtime) (why, tail string) {
	close(rt.done)
	rt.stopFollowing()
	rt.tabs.Detach()
	defer h.dropUploads(rt)
	why = whyBrowser
	select {
	case <-rt.browser.Exited():
	default:
		why = whyDetached
		select {
		case <-rt.gone:
			why = rt.goneWhy
		default:
		}
		ctx, cancel := context.WithTimeout(context.Background(), endWait)
		defer cancel()
		if rt.own {
			if err := rt.browser.Close(ctx); err != nil {
				h.cfg.Log.Warn("close browser", "err", err)
			}
		} else {
			_ = rt.browser.CDP().Browser().Call(ctx, "Target.disposeBrowserContext", map[string]any{"browserContextId": rt.contextID}, nil)
			h.ctxs.drop(rt.browser, rt.contextID)
		}
	}
	h.leave(rt.age)
	if l, ok := rt.browser.(interface{ LogTail() string }); ok && rt.own {
		tail = l.LogTail()
	}
	return why, tail
}

func (h *Host) crashed(x *store.Session, why, tail string) {
	if h.crashes.add(x.ID, h.now()) {
		x.State = store.StateFailed
		x.Reason = fmt.Sprintf("it ended on its own %d times in %d min, the last time because %s", crashLimit, int(crashWindow.Minutes()), why)
		if tail != "" {
			x.Reason += "; the browser's log ends:\n" + tail
		}
	} else {
		x.State, x.Reason = store.StateHibernated, why
	}
	h.dropHandoff(x.ID)
	h.setState(x)
	h.event(*x, x.State+": "+x.Reason)
	if _, wait, _, ok := h.restingIdle(*x); ok {
		h.armResting(x.ID, wait)
	}
}

// Such a session closes then, as a live one would: the idle rule holds for it at rest too. ok is false
// for a session the rule is not for (it has a profile, is not at rest, or the workspace never puts
// sessions to sleep).
func (h *Host) restingIdle(x store.Session) (due bool, wait, idle time.Duration, ok bool) {
	if x.ProfileID != "" || (x.State != store.StateHibernated && x.State != store.StateFailed) {
		return false, 0, 0, false
	}
	if idle = h.idleFor(x.WorkspaceID); idle == 0 {
		return false, idleRecheck, 0, true
	}
	left := time.Duration(x.LastUsedAt+idle.Milliseconds()-h.now()) * time.Millisecond
	return left <= 0, left, idle, true
}

func (h *Host) armResting(id string, wait time.Duration) {
	h.cfg.Clock.AfterFunc(max(wait, 0), func() { h.lookResting(id) })
}

// lookResting closes a resting session without a profile that has gone unused for idleHibernate, and
// otherwise looks again when it may have.
func (h *Host) lookResting(id string) {
	h.mu.Lock()
	stopped := h.stopped
	h.mu.Unlock()
	if stopped {
		return
	}
	x, err := h.cfg.Store.Session(id)
	if err != nil {
		return
	}
	due, wait, _, ok := h.restingIdle(x)
	switch {
	case !ok:
		return
	case !due:
		h.armResting(id, wait)
		return
	}
	unlock, got := h.tryLock(id)
	if !got {
		h.armResting(id, idleRecheck)
		return
	}
	defer unlock()
	h.closeResting(id)
}

func (h *Host) closeResting(id string) bool {
	x, err := h.cfg.Store.Session(id)
	if err != nil {
		return false
	}
	due, _, idle, ok := h.restingIdle(x)
	if !ok || !due {
		return false
	}
	reason := "nobody used it for " + settings.Duration(idle).String()
	if err := h.closeTurn(id, false, reason, store.Actor{}, false); err != nil {
		h.cfg.Log.Error("close a resting session", "session", id, "err", err)
		return false
	}
	return true
}

func (h *Host) reopen(ctx context.Context, x *store.Session, rt *runtime, saved page.Tab) bool {
	if saved.URL == "" {
		saved = page.Tab{URL: x.URL}
	}
	if len(saved.Others) > 0 {
		var kept []page.Tab
		pos := saved.Position
		for i, o := range saved.Others {
			if h.rule().Refused(x.WorkspaceID, o.URL) != "" {
				if i < saved.Position {
					pos--
				}
				continue
			}
			kept = append(kept, o)
		}
		saved.Others, saved.Position = kept, pos
	}
	// Its saved tab can never be restored, so it counts as done with.
	refused := false
	if saved.URL != "" && saved.URL != "about:blank" {
		if why := h.rule().Refused(x.WorkspaceID, saved.URL); why != "" {
			h.event(*x, "woke on a blank page: the address it was on is refused: "+why)
			saved = page.Tab{URL: "about:blank", ID: saved.ID, Others: saved.Others, Position: saved.Position}
			refused = true
		}
	}
	_, err := rt.tabs.Restore(ctx, saved)
	return refused || err == nil
}

const DefaultLaunchWait = time.Minute

// The pauses between two starts on a held profile folder: from the first to the last, doubling.
var (
	launchFirst = 250 * time.Millisecond
	launchMost  = 4 * time.Second
)

// held says what holds a profile folder of a real Chrome, "" when nothing does: first the processes
// whose command line names it, then a file of it that another process still has open, which is how a
// process that is ending shows, once its command line can no longer be read.
func held(dataDir, dir string) (string, error) {
	hs, err := chrome.HoldersOf(dataDir, dir)
	if err != nil {
		return "", err
	}
	if len(hs) > 0 {
		return fmt.Sprintf("%d processes of a browser hold it", len(hs)), nil
	}
	f, err := chrome.InUse(dir)
	if err != nil || f == "" {
		return "", err
	}
	return f + " is open in another process", nil
}

// launchProfile starts a browser on a session's profile folder, and never while anything still holds
// it (issue 91): a browser of a daemon that was killed ends with its daemon, but its processes linger
// for seconds, and a Chrome started while its network service still has the profile's cookie database
// open runs without the cookies, signed out. version is the Chrome for Testing build the profile runs
// on, "" for the installed Chrome.
func (h *Host) launchProfile(ctx context.Context, dir, version string) (Browser, error) {
	deadline := time.Now().Add(h.cfg.LaunchWait)
	pause := launchFirst
	for {
		var err error
		why, herr := h.cfg.Held(dir)
		if herr != nil {
			h.cfg.Log.Warn("see what holds a profile folder", "folder", dir, "err", herr)
		}
		if why != "" {
			err = errors.New(why)
			h.cfg.Log.Info("wait for a profile folder that is still held", "folder", dir, "why", why)
		} else {
			b, lerr := h.launchOn(dir, version)
			if lerr == nil {
				return b, nil
			}
			if !errors.Is(lerr, chrome.ErrNoAnswer) {
				return nil, lerr
			}
			err = lerr
		}
		n, eerr := h.cfg.EndHolders(dir)
		if eerr != nil {
			h.cfg.Log.Warn("end what holds a profile folder", "folder", dir, "err", eerr)
		}
		if n > 0 {
			h.cfg.Log.Info("ended what held a profile folder", "folder", dir, "processes", n)
		}
		if !time.Now().Add(pause).Before(deadline) {
			return nil, fmt.Errorf("the profile folder is still held: %w", err)
		}
		select {
		case <-ctx.Done():
			return nil, err
		case <-time.After(pause):
		}
		pause = min(pause*2, launchMost)
	}
}

// A folder that is still held is removed with the retry, in the background.
func (h *Host) sweep() {
	for _, sub := range []string{"pool", "sessions", "uploads"} {
		entries, err := os.ReadDir(filepath.Join(h.cfg.DataDir, sub))
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			if sub == "sessions" {
				x, err := h.cfg.Store.Session(e.Name())
				if err == nil && x.State != store.StateClosed {
					h.dropHeld(filepath.Join(h.cfg.DataDir, sub, e.Name(), "downloads"))
					continue
				}
				if err != nil && !errors.Is(err, store.ErrNotFound) {
					continue
				}
			}
			dir := filepath.Join(h.cfg.DataDir, sub, e.Name())
			if h.cfg.RemoveAll(dir) != nil {
				go h.removeHeld(dir)
			}
		}
	}
}
