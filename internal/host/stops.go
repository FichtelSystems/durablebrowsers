package host

import (
	"fmt"
	"net/url"
	"strings"
	"sync"
	"unicode"

	"github.com/FichtelSystems/durablebrowsers/internal/address"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

const whyUnplaced = "this request belongs to no session of this browser, so it is refused"

// No workspace at all means the request is no session's and is refused: the settings' defaults are the
// loosest rule and never stand in for an owner.
type owner struct {
	workspaces []string
	sessionID  string
	tell       func(why string)
}

func (o owner) refused(a Addresses, url string) string {
	if len(o.workspaces) == 0 {
		return whyUnplaced
	}
	for _, ws := range o.workspaces {
		if why := a.Refused(ws, url); why != "" {
			return why
		}
	}
	return ""
}

type ctxEntry struct {
	browser                Browser
	workspaceID, sessionID string
}

type ctxTable struct {
	mu sync.Mutex
	m  map[ctxKey]ctxEntry
}

type ctxKey struct {
	browser Browser
	id      string
}

func (t *ctxTable) add(id string, b Browser, workspaceID, sessionID string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.m == nil {
		t.m = map[ctxKey]ctxEntry{}
	}
	t.m[ctxKey{b, id}] = ctxEntry{b, workspaceID, sessionID}
}

func (t *ctxTable) drop(b Browser, id string) {
	t.mu.Lock()
	delete(t.m, ctxKey{b, id})
	t.mu.Unlock()
}

func (t *ctxTable) dropBrowser(b Browser) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for k := range t.m {
		if k.browser == b {
			delete(t.m, k)
		}
	}
}

func (t *ctxTable) find(b Browser, id string) (ctxEntry, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	e, ok := t.m[ctxKey{b, id}]
	return e, ok
}

func (t *ctxTable) workspacesOf(b Browser) []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	var out []string
	for _, e := range t.m {
		seen := false
		for _, w := range out {
			seen = seen || w == e.workspaceID
		}
		if e.browser == b && !seen {
			out = append(out, e.workspaceID)
		}
	}
	return out
}

// What the log keeps of the requests a page makes that the rules stop: a host and a reason once for
// stopLogEvery, and at most stopLogBudget lines for a session in that time, so that a page that cycles
// through hosts cannot make one write, and one webhook, for each request.
const (
	stopLogEvery  = 30_000
	stopLogBudget = 20
	maxStopKeys   = 1024
)

type stopLog struct {
	mu       sync.Mutex
	last     map[string]int64
	sessions map[string]*stopBudget
}

type stopBudget struct {
	start int64
	lines int
	extra int
}

func (l *stopLog) take(session, key string, now int64) (summary string, write bool, spent bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.sessions == nil || len(l.sessions) >= maxStopKeys {
		l.sessions = map[string]*stopBudget{}
	}
	bud := l.sessions[session]
	if bud == nil {
		bud = &stopBudget{start: now}
		l.sessions[session] = bud
	}
	if now-bud.start >= stopLogEvery {
		if bud.extra > 0 {
			summary = fmt.Sprintf("and %d more stopped requests in the last %d s, not written one by one", bud.extra, stopLogEvery/1000)
		}
		*bud = stopBudget{start: now}
	}
	if l.last == nil || len(l.last) >= maxStopKeys {
		l.last = map[string]int64{}
	}
	if at, ok := l.last[key]; ok && now-at < stopLogEvery {
		return summary, false, false
	}
	if bud.lines >= stopLogBudget {
		bud.extra++
		return summary, false, false
	}
	l.last[key] = now
	bud.lines++
	return summary, true, bud.lines == stopLogBudget
}

// logStop writes the line of a request the rules stopped: the reason of the closed set and the
// address's host with its port, never a path, a query, a fragment or a login.
func (h *Host) logStop(o owner, why, rawURL string) {
	if o.sessionID == "" {
		return
	}
	hostPort := stoppedHost(rawURL)
	summary, write, spent := h.stops.take(o.sessionID, o.sessionID+"\x00"+why+"\x00"+hostPort, h.now())
	ws := ""
	if len(o.workspaces) == 1 {
		ws = o.workspaces[0]
	}
	add := func(text string) {
		_ = h.cfg.Store.AddEvent(store.Event{WorkspaceID: ws, SessionID: o.sessionID, Kind: store.EventStopped, Actor: "daemon", Text: text, Failed: true})
	}
	if summary != "" {
		add(summary)
	}
	if write {
		add(why + " (" + hostPort + ")")
	}
	if spent {
		add(fmt.Sprintf("the budget of %d lines in %d s is spent: more stopped requests are counted, not written", stopLogBudget, stopLogEvery/1000))
	}
}

func stoppedHost(raw string) string {
	u, err := url.Parse(address.Bare(raw))
	if err != nil || u.Host == "" || len(u.Host) > 260 {
		return "?"
	}
	h := strings.ToLower(u.Host)
	if strings.ContainsFunc(h, func(r rune) bool {
		return unicode.IsControl(r) || unicode.IsSpace(r) || r == '@' || r > unicode.MaxASCII
	}) {
		return "?"
	}
	return h
}
