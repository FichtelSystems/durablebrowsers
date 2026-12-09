package api_test

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/api"
	"github.com/FichtelSystems/durablebrowsers/internal/keys"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

// ownerPage is the owner's page as the daemon sees it: a signing key whose private half nobody can read (Web
// Crypto, not extractable), only use, and the origin it was loaded from.
type ownerPage struct {
	t      *testing.T
	origin string // "http://127.0.0.1:port"
	key    *ecdsa.PrivateKey
	login  string // the id of its login, once it signed in
}

func newPage(t *testing.T, origin string) *ownerPage {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return &ownerPage{t: t, origin: origin, key: k}
}

// addr is the daemon's address as the page names it, from its origin.
func (p *ownerPage) addr() string { return strings.TrimPrefix(p.origin, "http://") }

func (p *ownerPage) publicKey() string {
	der, err := x509.MarshalPKIXPublicKey(&p.key.PublicKey)
	if err != nil {
		p.t.Fatal(err)
	}
	return base64.RawURLEncoding.EncodeToString(der)
}

// sign is what a script of the page's origin can do with the key: sign any message it is given, as Web Crypto
// signs (r and s of 32 bytes each).
func (p *ownerPage) sign(msg []byte) string {
	sum := sha256.Sum256(msg)
	r, s, err := ecdsa.Sign(rand.Reader, p.key, sum[:])
	if err != nil {
		p.t.Fatal(err)
	}
	out := make([]byte, 64)
	r.FillBytes(out[:32])
	s.FillBytes(out[32:])
	return base64.RawURLEncoding.EncodeToString(out)
}

func send(t *testing.T, method, url, auth, host string, in, out any) int {
	t.Helper()
	var body io.Reader
	if in != nil {
		data, _ := json.Marshal(in)
		body = bytes.NewReader(data)
	}
	req, _ := http.NewRequest(method, url, body)
	if auth != "" {
		req.Header.Set("Authorization", "Bearer "+auth)
	}
	if host != "" {
		req.Host = host
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	if out != nil && len(data) > 0 {
		_ = json.Unmarshal(data, out)
	}
	return res.StatusCode
}

func (p *ownerPage) signIn(ticket string) int {
	p.t.Helper()
	var out loginOut
	code := send(p.t, "POST", p.origin+"/api/v1/owner/login", "", "", map[string]string{"ticket": ticket, "publicKey": p.publicKey()}, &out)
	if code == 201 {
		p.login = out.Login.ID
	}
	return code
}

// bearer asks whatever answers on the page's origin for a nonce, signs it with the origin's address and
// trades the signature for a bearer.
func (p *ownerPage) bearer() (string, int) {
	p.t.Helper()
	var n struct{ Nonce string }
	if code := send(p.t, "POST", p.origin+"/api/v1/owner/challenge", "", "", nil, &n); code != 200 {
		return "", code
	}
	var b struct {
		Bearer    string
		ExpiresAt int64
	}
	code := send(p.t, "POST", p.origin+"/api/v1/owner/session", "", "", map[string]string{
		"login": p.login, "nonce": n.Nonce, "signature": p.sign(keys.SessionMessage(p.login, n.Nonce, p.addr())),
	}, &b)
	return b.Bearer, code
}

type loginOut struct {
	Login struct {
		ID, MadeBy                    string
		CreatedAt, LastUsedAt, EndsAt int64
		Current                       bool
	}
	// Value is what the test's page sends as a bearer: one it got by signing, never in the login's answer.
	Value string
	key   *ecdsa.PrivateKey // the page's key, which a test may sign with again
}

// login signs in as the page does: a ticket of `durablebrowsers open`, traded for a login of a new key, and a
// bearer the key signed for.
func (d *daemon) login() loginOut {
	d.t.Helper()
	p := newPage(d.t, d.page)
	var out loginOut
	code := send(d.t, "POST", d.url+"/api/v1/owner/login", "", "", map[string]string{"ticket": ownerTicket(d.t, d.url, d.owner.Token(), nil), "publicKey": p.publicKey()}, &out)
	if code != 201 || out.Login.ID == "" || out.Value != "" {
		d.t.Fatalf("login: %d %+v", code, out)
	}
	p.login, out.key = out.Login.ID, p.key
	if out.Value, code = p.bearer(); code != 200 {
		d.t.Fatalf("bearer: %d", code)
	}
	return out
}

func ownerTicket(t *testing.T, base, token string, in any) string {
	t.Helper()
	var tk struct{ Ticket string }
	if code := send(t, "POST", base+"/api/v1/owner/ticket", token, "", in, &tk); code != 200 || tk.Ticket == "" {
		t.Fatalf("ticket: %d", code)
	}
	return tk.Ticket
}

func listenAgain(t *testing.T, addr string) net.Listener {
	t.Helper()
	var err error
	for range 40 {
		var ln net.Listener
		if ln, err = net.Listen("tcp", addr); err == nil {
			return ln
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("listen on %s again: %v", addr, err)
	return nil
}

func serveOn(t *testing.T, ln net.Listener, h http.Handler) *httptest.Server {
	t.Helper()
	srv := httptest.NewUnstartedServer(h)
	srv.Listener.Close()
	srv.Listener = ln
	srv.Start()
	t.Cleanup(srv.Close)
	return srv
}

type heard struct {
	mu   sync.Mutex
	auth []string // bearers
	sigs []map[string]string
	urls []string // the addresses asked, with their query
	body []string // bodies of POST /api/v1/owner/login
}

// A program that takes the daemon's port while the daemon is away serves the page's origin: its own page,
// whose script reads the origin's storage and uses its key.
func TestNothingAStrangerKeptIsReplayable(t *testing.T) {
	d := start(t, t.TempDir(), false)
	real := d.page

	// The page signed in while the daemon listened on the port of its origin.
	before := httptest.NewServer(d.srv.Handler())
	origin := pageOf(d.srv, before.URL)
	p := newPage(t, origin)
	if code := p.signIn(ownerTicket(t, origin, d.owner.Token(), nil)); code != 201 {
		t.Fatalf("sign in: %d", code)
	}
	bearer, code := p.bearer()
	if code != 200 || !strings.HasPrefix(bearer, api.BearerPrefix) {
		t.Fatalf("bearer: %d", code)
	}
	if code := send(t, "GET", origin+"/api/v1/owner/logins", bearer, "", nil, nil); code != 200 {
		t.Fatalf("the page's own call: %d", code)
	}
	var socket struct{ Ticket string }
	if code := send(t, "POST", origin+"/api/v1/owner/socket-ticket", bearer, "", map[string]string{"socket": "state"}, &socket); code != 200 {
		t.Fatalf("socket ticket: %d", code)
	}
	loginTicket := ownerTicket(t, origin, d.owner.Token(), nil) // `open` ran just before the daemon went

	// A login of a page from before the keys, whose value is still in the origin's localStorage and still signed
	// in.
	secret := strings.Repeat("ab", 32)
	sum := sha256.Sum256([]byte(secret))
	now := store.Now()
	if err := d.st.CreateLogin(store.Login{ID: "l_legacy", Hash: sum[:], MadeBy: "page", CreatedAt: now, LastUsedAt: now, EndsAt: now + 60_000}); err != nil {
		t.Fatal(err)
	}
	legacy := "dbl_legacy_" + secret

	before.Close()
	got := &heard{}
	stranger := serveOn(t, listenAgain(t, strings.TrimPrefix(before.URL, "http://")), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.mu.Lock()
		defer got.mu.Unlock()
		got.urls = append(got.urls, r.URL.String())
		if a, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
			got.auth = append(got.auth, a)
		}
		data, _ := io.ReadAll(r.Body)
		switch r.URL.Path {
		case "/":
			io.WriteString(w, `<script>/* reads localStorage and indexedDB of this origin */</script>`)
		case "/api/v1/owner/challenge":
			var n struct{ Nonce string }
			send(t, "POST", real+"/api/v1/owner/challenge", "", "", nil, &n)
			json.NewEncoder(w).Encode(n)
		case "/api/v1/owner/session":
			var s map[string]string
			json.Unmarshal(data, &s)
			got.sigs = append(got.sigs, s)
			io.WriteString(w, `{"bearer": "dbs_x", "expiresAt": 1}`)
		case "/api/v1/owner/login":
			got.body = append(got.body, string(data))
			w.WriteHeader(201)
			io.WriteString(w, `{"login": {"id": "l_x"}}`)
		default:
			io.WriteString(w, `{}`)
		}
	}))
	if stranger.URL != before.URL {
		t.Fatalf("the stranger is on %s, not the origin's port %s", stranger.URL, before.URL)
	}

	// The page carries on against its origin: a call, a new bearer, its state socket, and the ticket of `open`
	// that it had not traded yet.
	send(t, "GET", origin+"/", "", "", nil, nil)
	send(t, "GET", origin+"/api/v1/state", bearer, "", nil, nil)
	p.bearer()
	send(t, "GET", origin+"/api/v1/state/socket?ticket="+socket.Ticket, "", "", nil, nil)
	send(t, "POST", origin+"/api/v1/owner/login", "", "", map[string]string{"ticket": loginTicket, "publicKey": p.publicKey()}, nil)
	got.mu.Lock()
	sigs, bearers, bodies := got.sigs, got.auth, got.body
	got.mu.Unlock()
	if len(sigs) != 1 || len(bearers) != 1 || len(bodies) != 1 {
		t.Fatalf("the stranger heard %d signatures, %d bearers, %d logins", len(sigs), len(bearers), len(bodies))
	}

	// What a script of the stranger's page reads in the origin: the login's id and the key, which it may use but
	// not read, and the old value.
	script := struct {
		login, legacy string
		sign          func([]byte) string
	}{p.login, legacy, p.sign}

	nonce := func() string {
		var n struct{ Nonce string }
		if code := send(t, "POST", real+"/api/v1/owner/challenge", "", "", nil, &n); code != 200 {
			t.Fatalf("challenge: %d", code)
		}
		return n.Nonce
	}
	session := func(nonce, sig, host string) int {
		return send(t, "POST", real+"/api/v1/owner/session", "", host, map[string]string{"login": script.login, "nonce": nonce, "signature": sig}, nil)
	}
	realAddr := strings.TrimPrefix(real, "http://")
	refused := map[string]int{}
	// The origin as Host names a page origin the daemon does not serve on this port: 421, before any route.
	stale := map[string]bool{"the bearer, with the origin as Host": true, "the key's signature, with the origin as Host": true}
	refused["the bearer the page sent"] = send(t, "GET", real+"/api/v1/owner/logins", bearers[0], "", nil, nil)
	refused["the bearer, with the origin as Host"] = send(t, "GET", real+"/api/v1/owner/logins", bearers[0], p.addr(), nil, nil)
	refused["the old login value of localStorage"] = send(t, "GET", real+"/api/v1/owner/logins", script.legacy, "", nil, nil)
	refused["the page's signature of a relayed nonce"] = session(sigs[0]["nonce"], sigs[0]["signature"], "")
	n := nonce()
	refused["the key's signature for the daemon's address"] = session(n, script.sign(keys.SessionMessage(script.login, n, realAddr)), "")
	n = nonce()
	refused["the key's signature for the origin's address"] = session(n, script.sign(keys.SessionMessage(script.login, n, p.addr())), "")
	n = nonce()
	refused["the key's signature, with the origin as Host"] = session(n, script.sign(keys.SessionMessage(script.login, n, p.addr())), p.addr())
	_, code, _ = d.socket("/api/v1/state/socket", "ticket="+socket.Ticket)
	refused["the socket ticket of the page's socket"] = code
	var sent map[string]string
	json.Unmarshal([]byte(bodies[0]), &sent)
	refused["the login ticket the page sent, with the page's key"] = send(t, "POST", real+"/api/v1/owner/login", "", "", sent, nil)
	own := newPage(t, real)
	refused["the login ticket the page sent, with a key of the stranger's"] = send(t, "POST", real+"/api/v1/owner/login", "", "", map[string]string{"ticket": sent["ticket"], "publicKey": own.publicKey()}, nil)
	for what, code := range refused {
		if want := 401; code != want && !(stale[what] && code == http.StatusMisdirectedRequest) {
			t.Errorf("%s: %d at the daemon, want 401 (421 for another origin as Host)", what, code)
		}
	}

	// The daemon refuses what the stranger brings, not everything: a page on its own address signs in.
	fresh := newPage(t, real)
	if code := fresh.signIn(ownerTicket(t, real, d.owner.Token(), nil)); code != 201 {
		t.Fatalf("a page on the daemon's address: %d", code)
	}
	if b, code := fresh.bearer(); code != 200 || send(t, "GET", real+"/api/v1/owner/logins", b, "", nil, nil) != 200 {
		t.Errorf("a page on the daemon's address: %d", code)
	}

	// The stranger leaves and the daemon starts again on the origin's port: a new process, with a page origin of
	// its own (#108), which knows none of the nonces, bearers and tickets of the one before, and which ends every
	// login at its start, as `serve` does.
	stranger.Close()
	if _, _, err := keys.EndAtStart(d.st); err != nil {
		t.Fatal(err)
	}
	again := &api.Server{Store: d.st, Owner: d.owner, Version: "test", Page: http.NotFoundHandler(), MCP: http.NotFoundHandler()}
	serveOn(t, listenAgain(t, strings.TrimPrefix(before.URL, "http://")), again.Handler())
	if now := pageOf(again, before.URL); now == origin {
		t.Fatalf("the daemon started again on the page's origin of its earlier start, %s", origin)
	}
	// The earlier origin is not the page's any more: nothing of it reaches a route.
	if code := send(t, "GET", origin+"/api/v1/owner/logins", bearers[0], "", nil, nil); code != http.StatusMisdirectedRequest {
		t.Errorf("the bearer the stranger kept, at the daemon started again: %d", code)
	}
	if code := send(t, "POST", origin+"/api/v1/owner/session", "", "", sigs[0], nil); code != http.StatusMisdirectedRequest {
		t.Errorf("the signature the stranger kept, at the daemon started again: %d", code)
	}
	if _, code := p.bearer(); code != http.StatusMisdirectedRequest {
		t.Errorf("the kept key signing the nonce of the daemon started again: %d", code)
	}
	// On the new origin the kept key's login has ended, and the kept bearer is no bearer.
	moved := &ownerPage{t: t, origin: pageOf(again, before.URL), key: p.key, login: p.login}
	if _, code := moved.bearer(); code != 401 {
		t.Errorf("the kept key signing for the new origin: %d", code)
	}
	if code := send(t, "GET", moved.origin+"/api/v1/owner/logins", bearers[0], "", nil, nil); code != 401 {
		t.Errorf("the bearer the stranger kept, on the new origin: %d", code)
	}

	// Nothing the stranger heard or the script read is the owner's token.
	for _, s := range append(append([]string{script.login, bodies[0]}, bearers...), got.urls...) {
		if strings.Contains(s, d.owner.Token()) {
			t.Error("the stranger got the owner's token")
		}
	}
}

// A nonce is used once, on the address it was made on, within its life; a session is refused 400 for a nonce,
// 401 for a login, and a login's bearer ends with the login.
func TestSessionsOfAPage(t *testing.T) {
	d := start(t, t.TempDir(), false)
	p := newPage(t, d.page)
	if code := send(t, "POST", d.url+"/api/v1/owner/login", "", "", map[string]string{"ticket": ownerTicket(t, d.url, d.owner.Token(), nil)}, nil); code != 400 {
		t.Errorf("a login without a key: %d", code)
	}
	if code := send(t, "POST", d.url+"/api/v1/owner/login", "", "", map[string]string{"ticket": ownerTicket(t, d.url, d.owner.Token(), nil), "publicKey": "AAAA"}, nil); code != 400 {
		t.Errorf("a login of no key: %d", code)
	}
	if code := p.signIn(ownerTicket(t, d.url, d.owner.Token(), nil)); code != 201 {
		t.Fatalf("sign in: %d", code)
	}
	var n struct{ Nonce string }
	send(t, "POST", d.url+"/api/v1/owner/challenge", "", "", nil, &n)
	in := map[string]string{"login": p.login, "nonce": n.Nonce, "signature": p.sign(keys.SessionMessage(p.login, n.Nonce, p.addr()))}
	var b struct {
		Bearer    string
		ExpiresAt int64
		Login     string
	}
	if code := send(t, "POST", d.url+"/api/v1/owner/session", "", "", in, &b); code != 200 || b.Login != p.login {
		t.Fatalf("session: %d %+v", code, b.Login)
	}
	if left := time.Until(time.UnixMilli(b.ExpiresAt)); left < 14*time.Minute || left > 15*time.Minute {
		t.Errorf("a bearer for %s", left)
	}
	if code := send(t, "POST", d.url+"/api/v1/owner/session", "", "", in, nil); code != 400 {
		t.Errorf("a nonce used twice: %d", code)
	}
	for name, bad := range map[string]map[string]string{
		"an unknown nonce": {"login": p.login, "nonce": strings.Repeat("0", 64), "signature": in["signature"]},
		"a bad id":         {"login": "dbl_x", "nonce": n.Nonce, "signature": in["signature"]},
		"a bad signature":  {"login": p.login, "nonce": n.Nonce, "signature": "!"},
	} {
		if code := send(t, "POST", d.url+"/api/v1/owner/session", "", "", bad, nil); code != 400 {
			t.Errorf("%s: %d", name, code)
		}
	}
	send(t, "POST", d.url+"/api/v1/owner/challenge", "", "", nil, &n)
	if code := send(t, "POST", d.url+"/api/v1/owner/session", "", "", map[string]string{"login": "l_nobody", "nonce": n.Nonce, "signature": p.sign(keys.SessionMessage("l_nobody", n.Nonce, p.addr()))}, nil); code != 401 {
		t.Errorf("an unknown login: %d", code)
	}

	// The bearer is the owner's login, not the token's.
	if code := send(t, "POST", d.url+"/api/v1/owner/ticket", b.Bearer, "", nil, nil); code != 403 {
		t.Errorf("a bearer asking for a login ticket: %d", code)
	}
	if code := send(t, "DELETE", d.url+"/api/v1/owner/logins/"+p.login, d.owner.Token(), "", nil, nil); code != 204 {
		t.Fatal(code)
	}
	if code := send(t, "GET", d.url+"/api/v1/state", b.Bearer, "", nil, nil); code != 401 {
		t.Errorf("the bearer of an ended login: %d", code)
	}
	if _, code := p.bearer(); code != 401 {
		t.Errorf("a session of an ended login: %d", code)
	}

	frozen := time.Now()
	d.srv.SigninClock(func() time.Time { return frozen })
	d.srv.SigninRate(1)
	send(t, "POST", d.url+"/api/v1/owner/challenge", "", "", nil, nil)
	res, err := http.Post(d.url+"/api/v1/owner/challenge", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 429 || res.Header.Get("Retry-After") == "" {
		t.Errorf("too many challenges: %d", res.StatusCode)
	}
}

func TestATicketOfTheWindow(t *testing.T) {
	d := start(t, t.TempDir(), false)
	if code := send(t, "POST", d.url+"/api/v1/owner/ticket", d.owner.Token(), "", map[string]string{"madeBy": "cookie"}, nil); code != 400 {
		t.Errorf("a ticket made by neither: %d", code)
	}
	p := newPage(t, d.page)
	var out loginOut
	code := send(t, "POST", d.url+"/api/v1/owner/login", "", "", map[string]string{"ticket": ownerTicket(t, d.url, d.owner.Token(), map[string]string{"madeBy": "window"}), "madeBy": "page", "publicKey": p.publicKey()}, &out)
	if code != 201 || out.Login.MadeBy != "window" || out.Value != "" {
		t.Errorf("a login of the window's ticket: %d %+v", code, out)
	}
	code = send(t, "POST", d.url+"/api/v1/owner/login", "", "", map[string]string{"ticket": ownerTicket(t, d.url, d.owner.Token(), nil), "madeBy": "window", "publicKey": p.publicKey()}, &out)
	if code != 201 || out.Login.MadeBy != "page" {
		t.Errorf("a page's ticket claiming the window: %d %+v", code, out.Login)
	}
}

// A login registered on A, a nonce made on B and signed for A, sent to A: the signature and the login are
// A's, and only the nonce's address refuses it.
func TestANonceWorksOnItsOwnAddressAlone(t *testing.T) {
	d := start(t, t.TempDir(), false)
	a := httptest.NewServer(d.srv.Handler())
	t.Cleanup(a.Close)
	p := newPage(t, pageOf(d.srv, a.URL))
	if code := p.signIn(ownerTicket(t, a.URL, d.owner.Token(), nil)); code != 201 {
		t.Fatalf("sign in on A: %d", code)
	}
	var n struct{ Nonce string }
	if code := send(t, "POST", d.url+"/api/v1/owner/challenge", "", "", nil, &n); code != 200 {
		t.Fatalf("a nonce of B: %d", code)
	}
	var out struct{ Error struct{ Code string } }
	code := send(t, "POST", a.URL+"/api/v1/owner/session", "", "", map[string]string{"login": p.login, "nonce": n.Nonce, "signature": p.sign(keys.SessionMessage(p.login, n.Nonce, p.addr()))}, &out)
	if code != 400 || out.Error.Code != "stale_nonce" {
		t.Errorf("B's nonce signed for A, at A: %d %s", code, out.Error.Code)
	}
	if _, code := p.bearer(); code != 200 {
		t.Errorf("A's own nonce at A: %d", code)
	}
}

// A nonce may be signed for nonceLife, a bearer works for bearerLife and never past its login's end.
func TestNoncesAndBearersEnd(t *testing.T) {
	d := start(t, t.TempDir(), false)
	p := newPage(t, d.page)
	if code := p.signIn(ownerTicket(t, d.url, d.owner.Token(), nil)); code != 201 {
		t.Fatal(code)
	}
	var mu sync.Mutex
	at := time.Now()
	d.srv.SigninClock(func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return at
	})
	later := func(by time.Duration) { mu.Lock(); at = at.Add(by); mu.Unlock() }

	var n struct{ Nonce string }
	send(t, "POST", d.url+"/api/v1/owner/challenge", "", "", nil, &n)
	later(61 * time.Second)
	if code := send(t, "POST", d.url+"/api/v1/owner/session", "", "", map[string]string{"login": p.login, "nonce": n.Nonce, "signature": p.sign(keys.SessionMessage(p.login, n.Nonce, p.addr()))}, nil); code != 400 {
		t.Errorf("a nonce after 61 s: %d", code)
	}

	b, code := p.bearer()
	if code != 200 {
		t.Fatal(code)
	}
	later(14 * time.Minute)
	if code := send(t, "GET", d.url+"/api/v1/owner/logins", b, "", nil, nil); code != 200 {
		t.Errorf("a bearer after 14 minutes: %d", code)
	}
	later(2 * time.Minute)
	if code := send(t, "GET", d.url+"/api/v1/owner/logins", b, "", nil, nil); code != 401 {
		t.Errorf("a bearer after 16 minutes: %d", code)
	}

	var l struct {
		Logins []struct {
			ID     string
			EndsAt int64
		}
	}
	send(t, "GET", d.url+"/api/v1/owner/logins", d.owner.Token(), "", nil, &l)
	var ends int64
	for _, x := range l.Logins {
		if x.ID == p.login {
			ends = x.EndsAt
		}
	}
	mu.Lock()
	at = time.UnixMilli(ends).Add(-5 * time.Minute)
	mu.Unlock()
	var got struct{ ExpiresAt int64 }
	send(t, "POST", d.url+"/api/v1/owner/challenge", "", "", nil, &n)
	if code := send(t, "POST", d.url+"/api/v1/owner/session", "", "", map[string]string{"login": p.login, "nonce": n.Nonce, "signature": p.sign(keys.SessionMessage(p.login, n.Nonce, p.addr()))}, &got); code != 200 || got.ExpiresAt != ends {
		t.Errorf("a bearer near the login's end: %d, ends %d, login ends %d", code, got.ExpiresAt, ends)
	}
}

// A browser that fetches a service worker's script, on any path, gets one that removes itself and the
// origin's cache, never the page.
func TestAServiceWorkerIsRemoved(t *testing.T) {
	d := start(t, t.TempDir(), false)
	for _, path := range []string{"/sw.js", "/", "/no/such/page", "/deep/folder/sw.js", "/api/v1/state", "/assets/index-abc.js"} {
		req, _ := http.NewRequest("GET", d.url+path, nil)
		req.Header.Set("Service-Worker", "script")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode != 200 || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/javascript") || res.Header.Get("Clear-Site-Data") != `"cache"` || res.Header.Get("Service-Worker-Allowed") != "/" ||
			!strings.Contains(string(body), "self.registration.unregister()") || strings.Contains(string(body), "<") {
			t.Errorf("%s: %d %q %q %s", path, res.StatusCode, res.Header.Get("Content-Type"), res.Header.Get("Clear-Site-Data"), body)
		}
	}
}
