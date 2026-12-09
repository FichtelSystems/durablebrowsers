package api_test

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/FichtelSystems/durablebrowsers/internal/api"
	"github.com/FichtelSystems/durablebrowsers/internal/keys"
)

// fetch is one request with its own Host and headers; it answers the status, the headers and the body.
func fetch(t *testing.T, method, url, host string, h http.Header, body io.Reader) (int, http.Header, string) {
	t.Helper()
	req, _ := http.NewRequest(method, url, body)
	if host != "" {
		req.Host = host
	}
	for k, v := range h {
		req.Header[k] = v
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	return res.StatusCode, res.Header, string(data)
}

func errorCode(body string) string {
	var e struct{ Error struct{ Code string } }
	_ = json.Unmarshal([]byte(body), &e)
	return e.Error.Code
}

var label = regexp.MustCompile(`^[0-9a-f]{32}$`)

// The page has an origin of its own for each start of the daemon (#108), and is served there alone.
func TestAFreshOriginForEachStart(t *testing.T) {
	d := start(t, t.TempDir(), false)
	page := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "the page") })
	srv := &api.Server{Store: d.st, Owner: d.owner, Version: "test", Page: page, MCP: http.NotFoundHandler()}
	hs := httptest.NewServer(srv.Handler())
	t.Cleanup(hs.Close)
	port := hs.URL[strings.LastIndex(hs.URL, ":")+1:]
	origin := srv.PageOrigin(port)
	if !label.MatchString(srv.Label) || origin != "http://"+srv.Label+".localhost:"+port {
		t.Fatalf("the page's origin %q, label %q", origin, srv.Label)
	}
	other := &api.Server{Store: d.st, Owner: d.owner, Page: page, MCP: http.NotFoundHandler()}
	other.Handler()
	if other.Label == srv.Label || !label.MatchString(other.Label) {
		t.Errorf("two starts with the label %q", srv.Label)
	}

	// The page, on its origin.
	if code, _, body := fetch(t, "GET", origin+"/", "", nil, nil); code != 200 || body != "the page" {
		t.Errorf("the page on its origin: %d %q", code, body)
	}
	// On the daemon's own names, and on any other name under localhost, the page is not: a page that says where it
	// is, which runs nothing.
	stale := "http://" + other.Label + ".localhost:" + port
	for _, at := range []string{hs.URL, "http://localhost:" + port, stale, "http://" + srv.Label + ".localhost:1", "http://x.y.localhost:" + port} {
		for _, path := range []string{"/", "/index.html", "/assets/index-abc.js", "/embed/s_abc?t=dbv_x_y"} {
			code, h, body := fetch(t, "GET", hs.URL+path, strings.TrimPrefix(at, "http://"), nil, nil)
			if code != http.StatusMisdirectedRequest || strings.Contains(body, "the page") || !strings.Contains(body, "durablebrowsers open") ||
				!strings.HasPrefix(h.Get("Content-Security-Policy"), "default-src 'none'") || h.Get("Cache-Control") != "no-store" {
				t.Errorf("%s%s: %d %q %v", at, path, code, body, h)
			}
		}
	}
	// A call: on the daemon's names it works; on another name under localhost it is refused before any route.
	var health struct{ Origin string }
	if code, _, body := fetch(t, "GET", hs.URL+"/api/v1/health", "", nil, nil); code != 200 || json.Unmarshal([]byte(body), &health) != nil || health.Origin != origin {
		t.Errorf("health on the daemon's address: %d %q", code, body)
	}
	for _, path := range []string{"/api/v1/health", "/api/v1/owner/challenge", "/mcp", "/api/v1/state/socket"} {
		if code, _, body := fetch(t, "POST", stale+path, "", nil, nil); code != http.StatusMisdirectedRequest || errorCode(body) != "stale_origin" {
			t.Errorf("%s on an earlier origin: %d %q", path, code, body)
		}
	}
	// A service worker an earlier origin had is still answered with one that removes itself.
	if code, h, _ := fetch(t, "GET", stale+"/sw.js", "", http.Header{"Service-Worker": {"script"}}, nil); code != 200 || h.Get("Service-Worker-Allowed") != "/" {
		t.Errorf("a worker of an earlier origin: %d", code)
	}

	// A browser's request comes from the page's origin: not from the daemon's address, where no page of it runs and
	// a stranger on the port may have left one, nor from an earlier start's.
	for _, from := range []string{hs.URL, "http://localhost:" + port, stale} {
		if code, _, body := fetch(t, "POST", hs.URL+"/api/v1/owner/challenge", "", http.Header{"Origin": {from}}, nil); code != 403 || errorCode(body) != "forbidden_origin" {
			t.Errorf("a call from %s: %d %q", from, code, body)
		}
		up := http.Header{"Origin": {from}, "Connection": {"Upgrade"}, "Upgrade": {"websocket"}}
		if code, _, _ := fetch(t, "GET", hs.URL+"/api/v1/state/socket", "", up, nil); code != 403 {
			t.Errorf("a socket from %s: %d", from, code)
		}
	}
	if code, _, body := fetch(t, "POST", origin+"/api/v1/owner/challenge", "", http.Header{"Origin": {origin}}, nil); code != 200 {
		t.Errorf("a call of the page from its origin: %d %q", code, body)
	}
	// A client that is no browser and sends the address it calls as its Origin (some socket libraries do) is
	// taken with a key: on that machine name, from that same name, with Authorization. Not from another name of
	// the machine, and not without the header.
	key := "Bearer " + d.owner.Token()
	if code, _, body := fetch(t, "GET", hs.URL+"/api/v1/owner/logins", "", http.Header{"Origin": {hs.URL}, "Authorization": {key}}, nil); code != 200 {
		t.Errorf("a client with its own address as Origin, and a key: %d %q", code, body)
	}
	if code, _, _ := fetch(t, "GET", hs.URL+"/api/v1/owner/logins", "", http.Header{"Origin": {"http://localhost:" + port}, "Authorization": {key}}, nil); code != 403 {
		t.Errorf("a client with another name of the machine as Origin: %d", code)
	}
	if code, _, _ := fetch(t, "GET", stale+"/api/v1/owner/logins", "", http.Header{"Origin": {stale}, "Authorization": {key}}, nil); code != http.StatusMisdirectedRequest {
		t.Errorf("an earlier origin as Origin and Host, with a key: %d", code)
	}
}

// A browser reaches the page's origin on [::1] or on 127.0.0.1, whichever answers first: a ticket made over one
// (open calls 127.0.0.1) signs the page in over the other, and its bearer works on both.
func TestThePageSignsInOverEitherLoopback(t *testing.T) {
	d := start(t, t.TempDir(), false)
	v6, err := net.Listen("tcp", "[::1]:0")
	if err != nil {
		t.Skip("no IPv6 on loopback: ", err)
	}
	port := v6.Addr().(*net.TCPAddr).Port
	v4, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		v6.Close()
		t.Skip("127.0.0.1 has [::1]'s port: ", err)
	}
	h := d.srv.Handler()
	on4, on6 := serveOn(t, v4, h), serveOn(t, v6, h)
	origin := d.srv.PageOrigin(strconv.Itoa(port))
	host := strings.TrimPrefix(origin, "http://")

	var tk struct{ Ticket string }
	if code := send(t, "POST", on4.URL+"/api/v1/owner/ticket", d.owner.Token(), "", nil, &tk); code != 200 {
		t.Fatalf("a ticket over 127.0.0.1: %d", code)
	}
	p := newPage(t, origin)
	var made struct{ Login struct{ ID string } }
	if code := send(t, "POST", on6.URL+"/api/v1/owner/login", "", host, map[string]string{"ticket": tk.Ticket, "publicKey": p.publicKey()}, &made); code != 201 {
		t.Fatalf("the ticket over [::1]: %d", code)
	}
	p.login = made.Login.ID
	var n struct{ Nonce string }
	send(t, "POST", on6.URL+"/api/v1/owner/challenge", "", host, nil, &n)
	var b struct{ Bearer string }
	if code := send(t, "POST", on4.URL+"/api/v1/owner/session", "", host, map[string]string{"login": p.login, "nonce": n.Nonce, "signature": p.sign(keys.SessionMessage(p.login, n.Nonce, host))}, &b); code != 200 {
		t.Fatalf("a nonce of [::1] signed over 127.0.0.1: %d", code)
	}
	for _, at := range []string{on4.URL, on6.URL} {
		if code := send(t, "GET", at+"/api/v1/state", b.Bearer, host, nil, nil); code != 200 {
			t.Errorf("the bearer over %s: %d", at, code)
		}
	}
}

// The daemon proves itself to the page (#108): its key of this start comes with the ticket and the login, and it
// signs the page's challenges at each bearer, on health and as the first message of a socket.
func TestTheDaemonProvesItself(t *testing.T) {
	d := start(t, t.TempDir(), false)
	addr := strings.TrimPrefix(d.page, "http://")
	var tk struct{ Ticket, Origin, DaemonKey string }
	if code := send(t, "POST", d.url+"/api/v1/owner/ticket", d.owner.Token(), "", nil, &tk); code != 200 || tk.Origin != d.page || tk.DaemonKey == "" {
		t.Fatalf("the ticket: %d %+v", code, tk)
	}
	p := newPage(t, d.page)
	var made struct {
		Login     struct{ ID string }
		DaemonKey string
	}
	if code := send(t, "POST", d.page+"/api/v1/owner/login", "", "", map[string]string{"ticket": tk.Ticket, "publicKey": p.publicKey()}, &made); code != 201 || made.DaemonKey != tk.DaemonKey {
		t.Fatalf("the login: %d %+v", code, made)
	}
	p.login = made.Login.ID
	challenge := strings.Repeat("c0", 32)

	// At each bearer.
	var n struct{ Nonce string }
	send(t, "POST", d.page+"/api/v1/owner/challenge", "", "", nil, &n)
	var b struct{ Bearer, Proof string }
	in := map[string]string{"login": p.login, "nonce": n.Nonce, "signature": p.sign(keys.SessionMessage(p.login, n.Nonce, addr)), "challenge": challenge}
	if code := send(t, "POST", d.page+"/api/v1/owner/session", "", "", in, &b); code != 200 || !keys.CheckDaemon(tk.DaemonKey, challenge, addr, b.Proof) {
		t.Fatalf("a bearer with the daemon's proof: %d %q", code, b.Proof)
	}
	if keys.CheckDaemon(tk.DaemonKey, strings.Repeat("c1", 32), addr, b.Proof) || keys.CheckDaemon(tk.DaemonKey, challenge, "x.localhost:1", b.Proof) {
		t.Error("the proof checks for another challenge or address")
	}
	send(t, "POST", d.page+"/api/v1/owner/challenge", "", "", nil, &n)
	in = map[string]string{"login": p.login, "nonce": n.Nonce, "signature": p.sign(keys.SessionMessage(p.login, n.Nonce, addr)), "challenge": "short"}
	if code := send(t, "POST", d.page+"/api/v1/owner/session", "", "", in, nil); code != 400 {
		t.Errorf("a session with a bad challenge: %d", code)
	}

	// Before what the owner typed is sent.
	var h struct{ Signature, Origin string }
	if code := send(t, "GET", d.page+"/api/v1/health?challenge="+challenge, "", "", nil, &h); code != 200 || h.Origin != d.page || !keys.CheckDaemon(tk.DaemonKey, challenge, addr, h.Signature) {
		t.Errorf("health's proof: %d %+v", code, h)
	}
	var plain struct{ Signature string }
	if code := send(t, "GET", d.page+"/api/v1/health", "", "", nil, &plain); code != 200 || plain.Signature != "" {
		t.Errorf("health without a challenge: %d %+v", code, plain)
	}

	// Another start of the daemon has another key: nothing it signs checks with this one.
	again := &api.Server{Store: d.st, Owner: d.owner, Version: "test", Page: http.NotFoundHandler(), MCP: http.NotFoundHandler()}
	other := httptest.NewServer(again.Handler())
	t.Cleanup(other.Close)
	otherAddr := strings.TrimPrefix(pageOf(again, other.URL), "http://")
	var oh struct{ Signature string }
	send(t, "GET", other.URL+"/api/v1/health?challenge="+challenge, "", "", nil, &oh)
	if oh.Signature == "" || keys.CheckDaemon(tk.DaemonKey, challenge, otherAddr, oh.Signature) || keys.CheckDaemon(tk.DaemonKey, challenge, addr, oh.Signature) {
		t.Error("another start's proof checks with this start's key")
	}

	// As the first message of a socket.
	first := func(path string) (string, *websocket.Conn) {
		t.Helper()
		ws, code, err := d.socket(path, b.Bearer)
		if err != nil {
			t.Fatalf("%s: %d %v", path, code, err)
		}
		t.Cleanup(func() { ws.CloseNow() })
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		kind, data, err := ws.Read(ctx)
		if err != nil || kind != websocket.MessageText {
			t.Fatalf("%s: %v %v", path, kind, err)
		}
		var m struct{ Proof string }
		_ = json.Unmarshal(data, &m)
		return m.Proof, ws
	}
	proof, ws := first("/api/v1/state/socket?challenge=" + challenge)
	if !keys.CheckDaemon(tk.DaemonKey, challenge, addr, proof) {
		t.Errorf("the state socket's first message is no proof: %q", proof)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, data, err := ws.Read(ctx); err != nil || !strings.Contains(string(data), `"type":"state"`) {
		t.Errorf("the state after the proof: %v %.80s", err, data)
	}
	key := d.key("worker")
	id := sessionOf(t, tool(t, d.agent(key, "worker-1"), false, "browser_navigate", map[string]any{"url": "https://shop.test/"}))
	proof, ws = first("/api/v1/sessions/" + id + "/live?width=480&challenge=" + challenge)
	if !keys.CheckDaemon(tk.DaemonKey, challenge, addr, proof) {
		t.Errorf("the live socket's first message is no proof: %q", proof)
	}
	picture(t, ws, "the live socket after the proof")
	if _, code, err := d.socket("/api/v1/state/socket?challenge=nope", b.Bearer); err == nil || code != 400 {
		t.Errorf("a socket with a bad challenge: %d %v", code, err)
	}
	// Without a challenge a socket is as it was: an app's state socket starts with the state.
	ws, _, err := d.socket("/api/v1/state/socket", key)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.CloseNow()
	if _, data, err := ws.Read(ctx); err != nil || !strings.Contains(string(data), `"type":"state"`) {
		t.Errorf("a socket without a challenge: %v %.80s", err, data)
	}
}

// A stranger that held the daemon's port while the daemon was away, and left what it could in every origin it
// served (a service worker, cached pages, storage), takes no ticket of the next `durablebrowsers open` and gets no
// bearer: the next start's page is on an origin the stranger never served, and nothing from the origins it did
// serve is let through.
func TestAStrangerThatHeldThePortTakesNoTicket(t *testing.T) {
	d := start(t, t.TempDir(), false)
	first := httptest.NewServer(d.srv.Handler())
	hostPort := strings.TrimPrefix(first.URL, "http://")
	port := hostPort[strings.LastIndex(hostPort, ":")+1:]
	earlier := pageOf(d.srv, first.URL)
	first.Close()

	// The stranger serves whatever origin it is asked for on the port.
	var mu sync.Mutex
	served := map[string]bool{}
	stranger := serveOn(t, listenAgain(t, hostPort), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		served["http://"+strings.ToLower(r.Host)] = true
		mu.Unlock()
		w.Header().Set("Cache-Control", "max-age=31536000")
		io.WriteString(w, `<script>navigator.serviceWorker.register("/sw.js", {scope: "/"})</script>`)
	}))
	for _, at := range []string{earlier, "http://127.0.0.1:" + port, "http://localhost:" + port} {
		fetch(t, "GET", stranger.URL+"/", strings.TrimPrefix(at, "http://"), nil, nil)
	}
	stranger.Close()

	// The daemon starts again on the port.
	if _, _, err := keys.EndAtStart(d.st); err != nil {
		t.Fatal(err)
	}
	again := &api.Server{Store: d.st, Owner: d.owner, Version: "test", Page: http.NotFoundHandler(), MCP: http.NotFoundHandler()}
	hs := serveOn(t, listenAgain(t, hostPort), again.Handler())
	var tk struct{ Ticket, Origin string }
	if code := send(t, "POST", hs.URL+"/api/v1/owner/ticket", d.owner.Token(), "", nil, &tk); code != 200 {
		t.Fatalf("the ticket of open: %d", code)
	}
	mu.Lock()
	if served[tk.Origin] || tk.Origin == earlier {
		t.Fatalf("open's ticket goes to %s, an origin the stranger served", tk.Origin)
	}
	mu.Unlock()

	// What the stranger left runs in its origins. Even with the ticket in hand, nothing it sends from there is taken.
	p := newPage(t, tk.Origin)
	for _, from := range []string{earlier, "http://127.0.0.1:" + port, "http://localhost:" + port} {
		for _, path := range []string{"/api/v1/owner/login", "/api/v1/owner/challenge", "/api/v1/owner/session"} {
			body := strings.NewReader(`{"ticket": "` + tk.Ticket + `", "publicKey": "` + p.publicKey() + `"}`)
			if code, _, out := fetch(t, "POST", from+path, "", http.Header{"Origin": {from}, "Content-Type": {"application/json"}}, body); code != 403 && code != http.StatusMisdirectedRequest {
				t.Errorf("%s from %s: %d %s", path, from, code, out)
			}
		}
	}
	// A GET of its own origin carries no Origin: on the earlier origin it reaches no route; on the daemon's address
	// it needs a bearer, which it cannot get.
	if code, _, _ := fetch(t, "GET", earlier+"/api/v1/state", "", nil, nil); code != http.StatusMisdirectedRequest {
		t.Errorf("a call on the earlier origin: %d", code)
	}
	if code, _, _ := fetch(t, "GET", hs.URL+"/api/v1/state", "", nil, nil); code != 401 {
		t.Errorf("a call on the daemon's address without a bearer: %d", code)
	}
	// The ticket was not used up by any of it: the page on the new origin signs in with it.
	if code := p.signIn(tk.Ticket); code != 201 {
		t.Errorf("the page signs in on the new origin: %d", code)
	}
	if _, code := p.bearer(); code != 200 {
		t.Errorf("the page's bearer on the new origin: %d", code)
	}
}
