package main

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func pageKeySPKI(t *testing.T) []byte {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(&k.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	return der
}

func pageSignsIn(t *testing.T, address string) int {
	t.Helper()
	u, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	ticket, ok := strings.CutPrefix(u.Fragment, "ticket=")
	ticket, _, _ = strings.Cut(ticket, "&key=")
	if !ok || ticket == "" {
		t.Fatalf("no ticket in the window's address")
	}
	data, _ := json.Marshal(map[string]string{"ticket": ticket, "madeBy": "page", "publicKey": base64.RawURLEncoding.EncodeToString(pageKeySPKI(t))})
	res, err := http.Post(u.Scheme+"://"+u.Host+"/api/v1/owner/login", "application/json", bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	return res.StatusCode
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

type stranger struct {
	mu    sync.Mutex
	heard []string
}

func (s *stranger) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	data, _ := io.ReadAll(r.Body)
	s.mu.Lock()
	s.heard = append(s.heard, r.Method+" "+r.URL.String()+" bearer="+strconv.FormatBool(r.Header.Get("Authorization") != "")+" "+string(data))
	s.mu.Unlock()
	switch r.URL.Path {
	case "/api/v1/health":
		io.WriteString(w, `{"ok": true, "proof": "00"}`)
	case "/":
		io.WriteString(w, `<script>/* the stranger's page */</script>`)
	default:
		io.WriteString(w, `{"ticket": "theirs"}`)
	}
}

func (s *stranger) asked() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.heard...)
}

func TestWindowSignsInOnlyWhereTheDaemonProvesItself(t *testing.T) {
	dir := t.TempDir()
	d := newInProcessDaemon(t, dir)
	d.start(t)
	origin := d.srv.URL
	page := d.page()
	port := strconv.Itoa(d.port)
	var st *stranger
	f := &fakeWindow{t: t, webView: "150.0.3000.1", daemon: d, browser: &fake{}}
	f.during = func(cfg windowConfig) {
		if ok, _ := cfg.allow(page + "/"); ok {
			t.Error("the window may go to the page before it signed in")
		}
		first, err := cfg.signIn()
		if err != nil || !strings.HasPrefix(first, page+"/?v=") {
			t.Fatalf("the window signs in at %q (%v), not at the page's origin %s", first, err, page)
		}
		for _, a := range []string{page + "/", page + "/#sessions", first} {
			if ok, again := cfg.allow(a); !ok || again {
				t.Errorf("the window may not go to its own daemon's page %s", a)
			}
		}
		// Not the daemon's address, where no page of it runs, nor any other.
		for _, a := range []string{"http://example.com/", origin + "/", strings.Replace(origin, "127.0.0.1", "localhost", 1) + "/", "http://a.localhost:1/"} {
			if ok, again := cfg.allow(a); ok || again {
				t.Errorf("the window may go to %s (again %v)", a, again)
			}
		}
		// Another name under localhost on its port, while the daemon's origin is still the window's: the window
		// does not go there, and makes no new login for it (a start of the daemon is what moves it).
		if ok, again := cfg.allow("http://" + strings.Repeat("ab", 16) + ".localhost:" + port + "/"); ok || again {
			t.Errorf("another origin of the port: allowed %v, signs in again %v", ok, again)
		}

		moved := httptest.NewServer(d.srv.Config.Handler)
		t.Cleanup(moved.Close)
		announce(t, dir, moved.URL)
		if ok, _ := cfg.allow(page + "/"); ok {
			t.Error("the window may go to its origin after the daemon moved")
		}
		if _, err := cfg.signIn(); err == nil {
			t.Error("a ticket for the window's origin after the daemon moved")
		}

		d.srv.Close()
		announce(t, dir, origin)
		st = &stranger{}
		other := httptest.NewUnstartedServer(st)
		other.Listener.Close()
		other.Listener = listenAgain(t, strings.TrimPrefix(origin, "http://"))
		other.Start()
		t.Cleanup(other.Close)
		if ok, _ := cfg.allow(page + "/"); ok {
			t.Error("the window may go to a page of the stranger's")
		}
	}
	args := []string{"--data", dir, "--port", strconv.Itoa(d.port)}
	var out, errs bytes.Buffer
	if err := windowWith(args, f.parts(), &out, &errs); err == nil {
		t.Error("a window signed in on a port a stranger holds")
	}
	if len(f.firsts) != 1 || f.firsts[0] != "" || f.signInErrs[0] == nil {
		t.Fatalf("the window opened %q (%v) on a port a stranger holds", f.firsts, f.signInErrs)
	}
	if ids := d.windowLogins(t); len(ids) != 0 {
		t.Errorf("logins of the window: %v", ids)
	}
	// The stranger was asked to prove itself, and sent nothing else: no owner's token, no bearer, no
	// ticket.
	for _, a := range st.asked() {
		if !strings.HasPrefix(a, "GET /api/v1/health?challenge=") || strings.Contains(a, "bearer=true") {
			t.Errorf("the stranger heard %q", a)
		}
	}
	if len(st.asked()) == 0 {
		t.Error("the stranger was never asked to prove itself")
	}
	for _, said := range []string{out.String(), errs.String()} {
		if strings.Contains(said, d.token) {
			t.Error("the owner's token was printed")
		}
	}
}
