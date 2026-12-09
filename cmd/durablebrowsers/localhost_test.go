package main

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/FichtelSystems/durablebrowsers/internal/api"
)

// A browser takes every name under localhost for this machine's loopback (the page's origin is
// http://<label>.localhost:<port>, #108); Go's resolver does not, so the tests' own clients (the page's part in
// them) connect to 127.0.0.1 for them. The commands' clients are not touched: they call 127.0.0.1 alone.
func init() {
	t := http.DefaultTransport.(*http.Transport)
	dial := t.DialContext
	t.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if host, port, err := net.SplitHostPort(addr); err == nil && strings.HasSuffix(strings.ToLower(host), ".localhost") {
			addr = net.JoinHostPort("127.0.0.1", port)
		}
		return dial(ctx, network, addr)
	}
}

// When the daemon starts again, its page has a new origin: the page of the earlier start reloads in the window,
// which does not go there but signs in at the new one.
func TestWindowSignsInAgainAfterTheDaemonStartedAgain(t *testing.T) {
	dir := t.TempDir()
	d := newInProcessDaemon(t, dir)
	d.start(t)
	f := &fakeWindow{t: t, webView: "150.0.3000.1", daemon: d, browser: &fake{}}
	f.during = func(cfg windowConfig) {
		first, err := cfg.signIn()
		if err != nil || !strings.HasPrefix(first, d.page()+"/?v=") {
			t.Fatalf("the window signs in at %q (%v)", first, err)
		}
		if code := pageSignsIn(t, first); code != 201 {
			t.Fatalf("the window's page signs in: %d", code)
		}
		earlier := d.page()

		// The daemon starts again on its port: a new process, with a new page origin.
		d.srv.Close()
		again := &api.Server{Store: d.st, Owner: d.api.Owner, Version: "test", Page: http.NotFoundHandler(), MCP: http.NotFoundHandler(), DataDir: dir}
		hs := httptest.NewUnstartedServer(again.Handler())
		hs.Listener.Close()
		hs.Listener = listenAgain(t, "127.0.0.1:"+strconv.Itoa(d.port))
		hs.Start()
		t.Cleanup(hs.Close)
		d.srv, d.api = hs, again
		announce(t, dir, hs.URL)
		if d.page() == earlier {
			t.Fatalf("the page's origin of the new start is the earlier one")
		}

		// The page of the earlier start reloads.
		if ok, again := cfg.allow(earlier + "/"); ok || !again {
			t.Errorf("the reload of the earlier page: allowed %v, signs in again %v", ok, again)
		}
		next, err := cfg.signIn()
		if err != nil || !strings.HasPrefix(next, d.page()+"/?v=") {
			t.Fatalf("the window signs in again at %q (%v), not at %s", next, err, d.page())
		}
		if ok, again := cfg.allow(next); !ok || again {
			t.Errorf("the window may not go to the new page: %v %v", ok, again)
		}
		if ok, _ := cfg.allow(earlier + "/"); ok {
			t.Error("the window may go back to the earlier page")
		}
		if code := pageSignsIn(t, next); code != 201 {
			t.Errorf("the window's page signs in at the new origin: %d", code)
		}
	}
	var out, errs bytes.Buffer
	if err := windowWith([]string{"--data", dir, "--port", strconv.Itoa(d.port)}, f.parts(), &out, &errs); err != nil {
		t.Fatal(err)
	}
}
