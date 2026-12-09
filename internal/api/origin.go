package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/FichtelSystems/durablebrowsers/internal/keys"
	"github.com/FichtelSystems/durablebrowsers/internal/web"
)

// A fresh origin for each start of the daemon (#108). The page is served at http://<label>.localhost:<port>,
// the label random at each start: no cache, service worker or storage that a program left in an origin while it
// held the daemon's port is ever the page's again, and a ticket of `open` goes to an origin nothing else has
// served. A browser takes every name under localhost for this machine's loopback, [::1] first: the daemon holds
// [::1] on its port too (serve), so no other program answers there while it runs.
//
// The label is no secret: whoever learns it can serve that origin only while it holds the port, and by then
// the daemon that had the label is gone and the next start has another.

const labelBytes = 16

// NewLabel is a label of the page's origin: 32 lowercase hex digits.
func NewLabel() (string, error) {
	raw := make([]byte, labelBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw), nil
}

// ready makes what each start has of its own: the label (unless the caller set one) and the daemon's key.
func (s *Server) ready() {
	s.startOnce.Do(func() {
		if s.Label == "" {
			l, err := NewLabel()
			if err != nil {
				panic("durablebrowsers: no random label for the page's origin: " + err.Error())
			}
			s.Label = l
		}
		k, err := keys.NewDaemonKey()
		if err != nil {
			panic("durablebrowsers: no key for the daemon: " + err.Error())
		}
		s.daemonKey = k
	})
}

// PageOrigin is the page's origin of this start on port.
func (s *Server) PageOrigin(port string) string {
	s.ready()
	return "http://" + s.Label + ".localhost:" + port
}

// addrOf is the daemon's address for what a request makes or redeems (tickets, nonces, bearers, logins, the
// daemon's proofs): the page's origin of this start without its scheme ("<label>.localhost:4330") for a request
// that came in on a loopback listener, which is where the page signs for, whichever of 127.0.0.1 and [::1] the
// browser reached; the listener's own address on the listener beyond loopback (#71), where none of those is
// made (localOnly); "" when the listener is not known. It is made from the listener, never from Host.
func (s *Server) addrOf(r *http.Request) string {
	l := listener(r)
	host, port, err := net.SplitHostPort(l)
	if err != nil {
		return ""
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() && !onRemote(r) {
		s.ready()
		return s.Label + ".localhost:" + port
	}
	if onRemote(r) {
		return l
	}
	return ""
}

// ownOrigin is the daemon's origin as a browser sends it in Origin, in the scheme the request was served with:
// the page's on loopback; "" when the listener is not known.
func (s *Server) ownOrigin(r *http.Request) string {
	if a := s.addrOf(r); a != "" {
		return scheme(r) + "://" + a
	}
	return ""
}

// pageHost reports whether the request names the page's origin of this start, which is on loopback alone.
func (s *Server) pageHost(r *http.Request) bool {
	if onRemote(r) {
		return false
	}
	a := s.addrOf(r)
	return a != "" && strings.EqualFold(r.Host, a)
}

// ownClient reports whether a request with an Origin is a client's that is no browser: some socket libraries send
// the address they call as their Origin (Python's websocket-client does). It is taken on a name of this machine
// or of the listener beyond loopback, from that same name in the scheme it was served with (https there), with an
// Authorization header: no page of the daemon's runs there, and what a page of a stranger's in that origin could
// send as a bearer it could send from anywhere.
func ownClient(r *http.Request, kind int, origin string) bool {
	return (kind == hostMachine || kind == hostRemote) && strings.EqualFold(origin, scheme(r)+"://"+r.Host) &&
		r.Header.Get("Authorization") != ""
}

type pageHostKey struct{}

// onPageHost reports whether the guard found the request on the page's origin.
func onPageHost(r *http.Request) bool {
	on, _ := r.Context().Value(pageHostKey{}).(bool)
	return on
}

// The kinds of names the guard takes: the page's origin, a name of this machine (127.0.0.1, [::1], localhost:
// commands, clients, apps; never the page), another name under localhost (an origin of an earlier start,
// or none of this daemon's), and a name of the listener beyond loopback on that listener (keys alone).
const (
	hostForeign = iota
	hostPage
	hostMachine
	hostStale
	hostRemote
)

func (s *Server) hostKind(r *http.Request) int {
	// The listener beyond loopback takes its own names alone, and is never the page, nor a name of this machine:
	// a client there that sends Host: localhost is no client of this machine.
	if onRemote(r) {
		if s.remoteName(r.Host) {
			return hostRemote
		}
		return hostForeign
	}
	// A connection that is not of loopback came in on no listener of the daemon's that takes it.
	if !loopbackConn(r) {
		return hostForeign
	}
	if s.pageHost(r) {
		return hostPage
	}
	name := r.Host
	if h, _, err := net.SplitHostPort(r.Host); err == nil {
		name = h
	}
	name = strings.ToLower(name)
	if name == "localhost" {
		return hostMachine
	}
	if strings.HasSuffix(name, ".localhost") {
		return hostStale
	}
	if ip := net.ParseIP(strings.Trim(name, "[]")); ip != nil && ip.IsLoopback() {
		return hostMachine
	}
	return hostForeign
}

const staleMessage = "this is not the address of the daemon's page: the page has a new address at every start of the daemon. Run `durablebrowsers open`"

// notHere answers a request of a name under localhost that is not the page's origin of this start: 421 with
// stale_origin for a call, the page that says where the page is for anything else.
func notHere(w http.ResponseWriter, r *http.Request) {
	if apiPath(r.URL.Path) {
		fail(w, http.StatusMisdirectedRequest, "stale_origin", staleMessage)
		return
	}
	web.NotHere(w)
}

func apiPath(p string) bool {
	return strings.HasPrefix(p, "/api/") || p == "/api" || p == "/mcp" || strings.HasPrefix(p, "/mcp/")
}

// pageOnly serves the page (and the embed page) on the page's origin alone: on a name of this machine it says
// where the page is. A page on 127.0.0.1 would sign in nowhere (its calls come from another origin than the
// page's) and is an origin a stranger on the port may have left code in.
func (s *Server) pageOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !onPageHost(r) {
			web.NotHere(w)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// proof is the daemon's signature of this start on a challenge of the page's, for the address the request came
// in on. "" with no challenge.
func (s *Server) proof(r *http.Request, challenge string) (string, error) {
	if challenge == "" {
		return "", nil
	}
	addr := s.addrOf(r)
	if addr == "" {
		return "", errNoListener
	}
	s.ready()
	return s.daemonKey.Prove(challenge, addr)
}

// socketChallenge reads the challenge a page puts in a socket's address; false (and the answer written) for
// one that is not a challenge.
func socketChallenge(w http.ResponseWriter, r *http.Request) (string, bool) {
	q := r.URL.Query()
	if !q.Has("challenge") {
		return "", true
	}
	c := q.Get("challenge")
	if len(q["challenge"]) != 1 || !keys.ValidChallenge(c) {
		fail(w, http.StatusBadRequest, "bad_request", "a challenge is 32 to 128 characters of A-Z, a-z, 0-9, _ and -")
		return "", false
	}
	return c, true
}

type proofJSON struct {
	Proof string `json:"proof"`
}

// proveOnSocket writes the daemon's proof on the page's challenge as the socket's first message, before anything
// else is written on it: the page sends nothing on a socket that has not proved itself.
func (s *Server) proveOnSocket(ctx context.Context, conn *websocket.Conn, r *http.Request, challenge string) bool {
	if challenge == "" {
		return true
	}
	p, err := s.proof(r, challenge)
	if err != nil {
		conn.Close(websocket.StatusInternalError, "the daemon could not prove itself")
		return false
	}
	msg, _ := json.Marshal(proofJSON{Proof: p})
	wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return conn.Write(wctx, websocket.MessageText, msg) == nil
}
