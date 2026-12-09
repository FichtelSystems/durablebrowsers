package api

import (
	"cmp"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/keys"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

// The owner's sign-in of the page (web/API.md, "How the page signs in").

const (
	BearerPrefix = "dbs_"
	bearerLife   = 15 * time.Minute
	// nonceLife is how long a nonce of the daemon's may be signed.
	nonceLife  = 60 * time.Second
	maxNonces  = 12000
	signinRate = 200
)

type rateLimit struct {
	max    int // a test's; 0 is signinRate
	mu     sync.Mutex
	second int64
	n      int
}

func (l *rateLimit) allow(at time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if now := at.Unix(); now != l.second {
		l.second, l.n = now, 0
	}
	l.n++
	return l.n <= cmp.Or(l.max, signinRate)
}

// listener is the address of the listener the request came in on, as "127.0.0.1:4330": from the connection,
// never from the Host header, which the caller writes.
func listener(r *http.Request) string {
	if a, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr); ok {
		return a.String()
	}
	return ""
}

var errNoListener = errors.New("the address this request came in on is not known: nothing is made for it")

// signins are the nonces and bearers of the owner's page, in memory only: a daemon that starts again knows
// none, and its pages sign again.
type signins struct {
	limit   rateLimit
	mu      sync.Mutex
	nonces  map[string]pending
	bearers map[[32]byte]bearer
	clock   func() time.Time
}

func (s *signins) now() time.Time {
	if s.clock != nil {
		return s.clock()
	}
	return time.Now()
}

type pending struct {
	addr  string
	until time.Time
}

type bearer struct {
	login string
	addr  string
	until time.Time
}

func random(n int) (string, error) {
	raw := make([]byte, n)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw), nil
}

// nonce makes a nonce that may be signed on addr within nonceLife; false when too many wait.
func (s *signins) nonce(addr string, now time.Time) (string, bool, error) {
	if addr == "" {
		return "", false, errNoListener
	}
	n, err := random(32)
	if err != nil {
		return "", false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.nonces == nil {
		s.nonces = map[string]pending{}
	}
	for k, p := range s.nonces {
		if now.After(p.until) {
			delete(s.nonces, k)
		}
	}
	if len(s.nonces) >= maxNonces {
		return "", false, nil
	}
	s.nonces[n] = pending{addr: addr, until: now.Add(nonceLife)}
	return n, true, nil
}

func (s *signins) useNonce(n, addr string, now time.Time) bool {
	s.mu.Lock()
	p, ok := s.nonces[n]
	delete(s.nonces, n)
	s.mu.Unlock()
	return ok && p.addr == addr && !now.After(p.until)
}

// mint makes a bearer of login that works on addr until until.
func (s *signins) mint(login, addr string, until, now time.Time) (string, error) {
	if addr == "" {
		return "", errNoListener
	}
	v, err := random(32)
	if err != nil {
		return "", err
	}
	value := BearerPrefix + v
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.bearers == nil {
		s.bearers = map[[32]byte]bearer{}
	}
	for h, b := range s.bearers {
		if now.After(b.until) {
			delete(s.bearers, h)
		}
	}
	s.bearers[sha256.Sum256([]byte(value))] = bearer{login: login, addr: addr, until: until}
	return value, nil
}

// bearer finds a bearer that works on addr at the time now.
func (s *signins) bearer(value, addr string, now time.Time) (bearer, bool) {
	h := sha256.Sum256([]byte(value))
	s.mu.Lock()
	b, ok := s.bearers[h]
	s.mu.Unlock()
	if !ok || b.addr != addr || now.After(b.until) {
		return bearer{}, false
	}
	return b, true
}

// forget drops every bearer of a login that ended.
func (s *signins) forget(login string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for h, b := range s.bearers {
		if b.login == login {
			delete(s.bearers, h)
		}
	}
}

// fromBearer is identify for a bearer of the page: it must be one this process made on the address the
// request came in on, and its login must still sign in.
func (s *Server) fromBearer(r *http.Request, value string) (who, error) {
	at := s.signin.now()
	b, ok := s.signin.bearer(value, s.addrOf(r), at)
	if !ok {
		return who{}, keys.ErrInvalid
	}
	l, err := s.Store.Login(b.login)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return who{}, keys.ErrInvalid
		}
		s.logError("check a login", err)
		return who{}, errCheck
	}
	now := at.UnixMilli()
	if !l.Valid(now) {
		return who{}, keys.ErrInvalid
	}
	keys.TouchLogin(s.Store, &l, now)
	return who{owner: true, login: l.ID, ends: l.EndsAt}, nil
}

type ticketIn struct {
	MadeBy string `json:"madeBy,omitempty"`
}

// ticket makes a one-time ticket that `durablebrowsers open` or the window hands the page, which trades it
// for a login on the address the ticket was made on. {"madeBy": "window"} marks the login it becomes as the
// window's; only the owner's token makes such a ticket, and nothing the page sends changes what a ticket's
// login is made by.
func (s *Server) ticket(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	var in ticketIn
	if r.ContentLength != 0 && !body(w, r, &in) {
		return
	}
	if in.MadeBy != "" && in.MadeBy != keys.MadeByPage && in.MadeBy != keys.MadeByWindow {
		fail(w, http.StatusBadRequest, "bad_request", `madeBy is "page" or "window"`)
		return
	}
	t, err := s.mint(ticket{kind: ticketLogin, madeBy: in.MadeBy, addr: s.addrOf(r)}, ticketLife)
	if err != nil {
		failWith(w, err)
		return
	}
	s.ready()
	writeJSON(w, http.StatusOK, loginTicketJSON{Ticket: t, Origin: s.ownOrigin(r), DaemonKey: s.daemonKey.Public()})
}

// loginTicketJSON is what `open` and the window open the page with: the ticket goes into the fragment of an
// address at origin, with daemonKey, which the page holds the daemon's answer to its login to.
type loginTicketJSON struct {
	Ticket    string `json:"ticket"`
	Origin    string `json:"origin" doc:"the page's origin of this start of the daemon, where the ticket works: http://<label>.localhost:<port>"`
	DaemonKey string `json:"daemonKey" doc:"the public key of this start of the daemon, SPKI in base64url"`
}

type loginIn struct {
	Ticket    string `json:"ticket"`
	MadeBy    string `json:"madeBy,omitempty"`
	PublicKey string `json:"publicKey"`
}

// madeLoginJSON is a new login: nothing secret. The page keeps daemonKey with the login and takes a proof of the
// daemon's only under it (#108).
type madeLoginJSON struct {
	Login     loginJSON `json:"login"`
	DaemonKey string    `json:"daemonKey" doc:"the public key of this start of the daemon, SPKI in base64url"`
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	var in loginIn
	if !body(w, r, &in) {
		return
	}
	if in.MadeBy != "" && in.MadeBy != keys.MadeByPage && in.MadeBy != keys.MadeByWindow {
		fail(w, http.StatusBadRequest, "bad_request", `madeBy is "page" or "window"`)
		return
	}
	spki, err := base64.RawURLEncoding.DecodeString(in.PublicKey)
	if err == nil {
		_, err = keys.ParseLoginKey(spki)
	}
	if err != nil {
		fail(w, http.StatusBadRequest, "bad_request", "publicKey is the page's ECDSA P-256 public key as SPKI in base64url: a page older than the daemon sends none, reload it")
		return
	}
	addr := s.addrOf(r)
	t, ok := s.redeem(in.Ticket, ticketLogin, addr)
	if !ok {
		fail(w, http.StatusUnauthorized, "unauthorized", "this ticket is used up or too old: run `durablebrowsers open` again")
		return
	}
	s.removeOpenPage(in.Ticket)
	madeBy := cmp.Or(t.madeBy, keys.MadeByPage)
	l, err := keys.RegisterLogin(s.Store, madeBy, spki, addr)
	if err != nil {
		failWith(w, err)
		return
	}
	s.ready()
	writeJSON(w, http.StatusCreated, madeLoginJSON{Login: loginOut(l, ""), DaemonKey: s.daemonKey.Public()})
}

type nonceJSON struct {
	Nonce string `json:"nonce"`
}

// challenge makes a nonce for the page to sign.
func (s *Server) challenge(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	now := s.signin.now()
	if !s.signin.limit.allow(now) {
		busySignin(w)
		return
	}
	n, ok, err := s.signin.nonce(s.addrOf(r), now)
	if err != nil {
		failWith(w, err)
		return
	}
	if !ok {
		busySignin(w)
		return
	}
	writeJSON(w, http.StatusOK, nonceJSON{Nonce: n})
}

func busySignin(w http.ResponseWriter) {
	w.Header().Set("Retry-After", "1")
	fail(w, http.StatusTooManyRequests, "rate_limited", "too many sign-ins asked for: try again in a second")
}

type sessionIn struct {
	Login     string `json:"login"`
	Nonce     string `json:"nonce"`
	Signature string `json:"signature"`
	Challenge string `json:"challenge,omitempty" doc:"the page's own nonce: the answer's proof is the daemon's signature on it"`
}

type bearerJSON struct {
	Bearer    string `json:"bearer"`
	ExpiresAt int64  `json:"expiresAt"`
	Login     string `json:"login"`
	Proof     string `json:"proof,omitempty" doc:"with challenge: the daemon's signature of this start on it, which the page checks before it uses the bearer"`
}

// A nonce that is unknown, used, too old or of another address is 400 stale_nonce (the page asks for a new
// one); a login that does not sign in here, or a signature that does not check, is 401 (the page forgets its
// key).
func (s *Server) ownerSession(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	if !s.signin.limit.allow(s.signin.now()) {
		busySignin(w)
		return
	}
	var in sessionIn
	if !body(w, r, &in) {
		return
	}
	sig, err := base64.RawURLEncoding.DecodeString(in.Signature)
	if err != nil || !keys.ValidLoginID(in.Login) || !keys.ValidChallenge(in.Nonce) || (in.Challenge != "" && !keys.ValidChallenge(in.Challenge)) {
		fail(w, http.StatusBadRequest, "bad_request", "login is a login's id, nonce one of POST /api/v1/owner/challenge, signature base64url, challenge 32 to 128 of [A-Za-z0-9_-]")
		return
	}
	addr, now := s.addrOf(r), s.signin.now()
	if !s.signin.useNonce(in.Nonce, addr, now) {
		fail(w, http.StatusBadRequest, "stale_nonce", "this nonce is used up, too old or not this daemon's: ask for a new one")
		return
	}
	l, err := keys.CheckSession(s.Store, in.Login, in.Nonce, addr, sig)
	if errors.Is(err, keys.ErrInvalid) {
		fail(w, http.StatusUnauthorized, "unauthorized", "this login does not sign in here: open the page with `durablebrowsers open`")
		return
	}
	if err != nil {
		s.logError("check a login", err)
		fail(w, http.StatusInternalServerError, "failed", errCheck.Error())
		return
	}
	until := now.Add(bearerLife)
	if ends := time.UnixMilli(l.EndsAt); ends.Before(until) {
		until = ends
	}
	proof, err := s.proof(r, in.Challenge)
	if err != nil {
		failWith(w, err)
		return
	}
	value, err := s.signin.mint(l.ID, addr, until, now)
	if err != nil {
		failWith(w, err)
		return
	}
	writeJSON(w, http.StatusOK, bearerJSON{Bearer: value, ExpiresAt: until.UnixMilli(), Login: l.ID, Proof: proof})
}

// serviceWorkerGone answers a browser that fetches a service worker's script (the request says
// `Service-Worker: script`): with a worker that removes itself, whatever the path, and the cache of the
// origin with it.
func serviceWorkerGone(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Content-Type", "text/javascript; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("Clear-Site-Data", `"cache"`)
	h.Set("X-Content-Type-Options", "nosniff")
	// A worker registered with a scope wider than its script's folder is updated only with this header; without
	// it the update is refused and the stranger's worker stays.
	h.Set("Service-Worker-Allowed", "/")
	_, _ = w.Write([]byte(serviceWorkerScript))
}

const serviceWorkerScript = `self.addEventListener("install", () => self.skipWaiting());
self.addEventListener("activate", (e) => e.waitUntil(self.registration.unregister()));
self.addEventListener("fetch", () => {});
`
