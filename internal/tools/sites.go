package tools

import (
	"container/list"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

// A note is the owner's text, never the page's: it comes from the store, is one line, quoted (so it cannot
// end its line or start another), and its line says whose it is.

// Every space becomes one, and every other rune that is not printable goes: controls, bidi controls (which
// the owner's page would show reordered), zero-width and format characters, private use.
func CleanNote(text string) (string, error) {
	text = strings.Map(func(r rune) rune {
		if r == ' ' || strconv.IsPrint(r) {
			return r
		}
		return -1
	}, strings.Join(strings.Fields(text), " "))
	text = strings.Join(strings.Fields(text), " ")
	if text == "" || utf8.RuneCountInString(text) > store.MaxNoteRunes {
		return "", invalid("text", "one line of 1 to %d characters", store.MaxNoteRunes)
	}
	return text, nil
}

type arrivals struct {
	mu       sync.Mutex
	sessions map[string]*list.Element // of *sessionArrivals, the newest used at the front
	order    list.List
}

type sessionArrivals struct {
	id    string
	sites map[string]string
}

const maxArrivalSessions = 1024

func (a *arrivals) arrived(session, caller, site string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.sessions == nil {
		a.sessions = map[string]*list.Element{}
	}
	e, ok := a.sessions[session]
	if ok {
		a.order.MoveToFront(e)
	} else {
		e = a.order.PushFront(&sessionArrivals{id: session, sites: map[string]string{}})
		a.sessions[session] = e
		for a.order.Len() > maxArrivalSessions {
			old := a.order.Back()
			a.order.Remove(old)
			delete(a.sessions, old.Value.(*sessionArrivals).id)
		}
	}
	sites := e.Value.(*sessionArrivals).sites
	before, seen := sites[caller]
	sites[caller] = site
	return !seen || before != site
}

// forget drops what arrivals remembers of a session that closed.
func (a *arrivals) forget(session string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if e, ok := a.sessions[session]; ok {
		a.order.Remove(e)
		delete(a.sessions, session)
	}
}

// remembers says how many sessions arrivals remembers, for a test.
func (a *arrivals) remembers() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.sessions)
}

func (k *call) onSite(x store.Session, address string) string {
	site := WorkflowSite(address)
	caller := k.by.KeyID + "\x00" + k.by.Client + "\x00" + k.by.ProjectID
	if !k.r.arrivals.arrived(x.ID, caller, site) || site == "" {
		return ""
	}
	var out strings.Builder
	for _, line := range k.r.siteLines(k, x, site) {
		out.WriteString(line + "\n")
	}
	return out.String()
}

func (r *Registry) siteLines(k *call, x store.Session, site string) []string {
	var lines []string
	notes, err := r.store.SiteNotes(k.c.WorkspaceID, site, k.by.ProjectID, false)
	if err == nil {
		apps := map[string]string{}
		for _, n := range notes {
			lines = append(lines, r.noteLine(n, apps))
		}
	}
	// The workflows the caller sees there, named once, as the notes.
	if line := k.flowLine(site); line != "" {
		lines = append(lines, line)
	}
	if s, err := r.store.Site(k.c.WorkspaceID, site); err == nil && s.ProfileID != "" && !s.ProfileTrashed && s.ProfileID != x.ProfileID {
		lines = append(lines, "this workspace's profile for "+site+" is "+strconv.Quote(s.ProfileName)+
			": browser_open {\"profile\": "+strconv.Quote(s.ProfileName)+"} works there signed in")
	}
	return lines
}

func (r *Registry) noteLine(n store.SiteNote, apps map[string]string) string {
	who := "the owner's note"
	if n.KeyID != "" {
		name, ok := apps[n.KeyID]
		if !ok {
			name = "an app"
			if key, err := r.store.Key(n.KeyID); err == nil && key.Name != "" {
				name = "the app " + strconv.Quote(cut(printable(key.Name), 40))
			}
			apps[n.KeyID] = name
		}
		who = "a note of " + name
	}
	if n.ProjectID != "" {
		who += " for this project"
	}
	return who + " on " + n.Site + " (not the page's text): " + strconv.Quote(cutRunes(n.Text, store.MaxNoteRunes))
}

func (r *Registry) NoteLine(n store.SiteNote) string {
	return r.noteLine(n, map[string]string{})
}
