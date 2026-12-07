package api

import (
	"net/http"
	"sync"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/store"
	"github.com/FichtelSystems/durablebrowsers/internal/tools"
)

// A write refused because it holds the value of one of the workspace's secrets (a workflow's value or
// default, a note for agents) says that it does: so it answers a guess. secretProbes keeps a caller from
// guessing on: each refusal is counted per caller (a key, or the owner's token and page together) and written
// to the workspace's log, so the owner sees the probing; after probeLimit refusals within probeWindow the
// caller's writes that would be checked are refused for probeHold without being checked.

const (
	probeLimit  = 3
	probeWindow = 10 * time.Minute
	probeHold   = 10 * time.Minute
)

type secretProbes struct {
	mu sync.Mutex
	by map[string]*probes
}

type probes struct {
	n     int
	since time.Time // the first refusal of the window
	until time.Time // held until then
}

// held reports whether a caller's checked writes are refused for now.
func (g *secretProbes) held(who string, now time.Time) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	p := g.by[who]
	return p != nil && now.Before(p.until)
}

// refused counts a refusal of a caller's.
func (g *secretProbes) refused(who string, now time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.by == nil {
		g.by = map[string]*probes{}
	}
	p := g.by[who]
	if p == nil || now.Sub(p.since) > probeWindow {
		p = &probes{since: now}
		g.by[who] = p
	}
	p.n++
	if p.n >= probeLimit {
		p.until, p.n, p.since = now.Add(probeHold), 0, now
	}
}

// ToolProbes is the same guard for the tools' writes (browser_workflow save, tools.Registry.Probes): a
// refusal there counts with the routes', and a caller held here is held there.
func (s *Server) ToolProbes() tools.SecretProbes { return toolProbes{s} }

type toolProbes struct{ s *Server }

func (p toolProbes) Held(who string) bool { return p.s.probes.held(who, p.s.clock().Now()) }
func (p toolProbes) Refused(who string)   { p.s.probes.refused(who, p.s.clock().Now()) }

// prober names a caller for the guard: a key by its id, the owner as one.
func prober(c who) string {
	if c.owner {
		return "owner"
	}
	return c.key.ID
}

func (s *Server) probeHeld(w http.ResponseWriter, r *http.Request) bool {
	if !s.probes.held(prober(caller(r)), s.clock().Now()) {
		return false
	}
	fail(w, http.StatusTooManyRequests, "too_many_refusals", "several writes were refused for holding a secret's value: wait before writing again")
	return true
}

// secretRefusal counts a refusal and writes it to the workspace's log: which caller, what it wrote (the
// route's thing and the member), never the text.
func (s *Server) secretRefusal(r *http.Request, workspaceID, what, field string) {
	c := caller(r)
	s.probes.refused(prober(c), s.clock().Now())
	actor, keyID, client := "owner", "", "owner"
	if !c.owner {
		keyID, client = c.key.ID, c.headers.Client
		actor = keyID
		if client != "" {
			actor += " " + client
		}
	}
	err := s.Store.AddEvent(store.Event{WorkspaceID: workspaceID, Kind: store.EventCall, Actor: actor, KeyID: keyID, Client: client,
		Tool: what, Args: field, Text: "refused: it holds the value of one of the workspace's secrets", Failed: true})
	if err != nil {
		s.logError("log a refused secret", err)
	}
	s.Changed()
}
