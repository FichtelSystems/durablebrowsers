package tools

import (
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

func TestOnlyTheWebIsStoppedToAsk(t *testing.T) {
	g := newRig(t)
	g.r.Self = []string{"127.0.0.1:4331"}
	g.call("browser_navigate", `{"url": "https://example.com/"}`)
	b := g.browser()
	tab := g.tab()
	base := b.Paused() // the navigation itself was asked about
	for _, u := range []string{"data:text/plain,x", "blob:https://example.com/1", "about:blank"} {
		b.Request(tab.ID, u)
	}
	if n := b.Paused() - base; n != 0 {
		t.Errorf("%d requests that are no address of the web were stopped to ask", n)
	}
	for _, u := range []string{
		"https://example.com/app.js", "https://cdn.example/x.css?v=4331", "https://example.com:443/",
		"https://example.com/file:x", "wss://example.com/socket",
	} {
		b.Request(tab.ID, u)
	}
	deadline := time.Now().Add(5 * time.Second)
	for (b.Paused()-base != 5 || b.Waiting() != 0) && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if n := b.Paused() - base; n != 5 || b.Waiting() != 0 || len(b.Stopped()) != 0 {
		t.Errorf("paused %d, waiting %d, failed %q: want 5 asked, all answered, none failed", n, b.Waiting(), b.Stopped())
	}
}

func (g *rig) setSettings(stored string) {
	g.t.Helper()
	if _, err := g.r.store.UpdateWorkspace(g.c.WorkspaceID, "", func(string) (string, error) { return stored, nil }); err != nil {
		g.t.Fatal(err)
	}
}

// The rules of a workspace: the private switch, the lists, their order, and what never changes.
func TestAddressRules(t *testing.T) {
	g := newRig(t)
	g.r.Self = []string{"127.0.0.1:4331"}
	ws := g.c.WorkspaceID
	type row struct{ url, want string }
	check := func(label string, rows []row) {
		t.Helper()
		for _, r := range rows {
			got := g.r.Refused(ws, r.url)
			if (r.want == "") != (got == "") || !strings.HasPrefix(got, r.want) {
				t.Errorf("%s: Refused(%q) = %q, want %q", label, r.url, got, r.want)
			}
			if strings.Contains(got, "example") {
				t.Errorf("%s: the reason holds the address: %q", label, got)
			}
		}
	}
	private := []string{
		"http://127.0.0.1:3000/", "http://localhost:3000/", "http://app.localhost/", "http://10.0.0.5/",
		"http://172.16.4.4/", "http://172.31.255.255/", "http://192.168.1.1/", "http://169.254.1.1/",
		"http://100.64.0.1/", "http://[::1]:3000/", "http://[fd12:3456::1]/", "http://[fe80::1]/",
		"http://[::ffff:10.0.0.1]/", "http://[::ffff:192.168.0.1]/", "http://[64:ff9b::a00:1]/", "http://[2002:a00:1::]/",
		"http://0.0.0.0:3000/", "ws://127.0.0.1:9/", "wss://10.1.1.1/",
	}
	public := []string{
		"https://example.com/", "http://8.8.8.8/", "http://172.32.0.1/", "http://100.128.0.1/", "http://[2606:4700::1111]/",
		"http://[::ffff:8.8.8.8]/", "wss://example.com/s", "about:blank",
	}
	never := []row{
		{"http://127.0.0.1:4331/", isSelf}, {"http://localhost:4331/", isSelf},
		{"http://169.254.169.254/latest/meta-data/", whyMetadata}, {"http://[fd00:ec2::254]/", whyMetadata},
		{"http://[::ffff:169.254.169.254]/", whyMetadata}, {"http://2852039166/", whyMetadata},
		{"http://[64:ff9b::a9fe:a9fe]/", whyMetadata},
	}
	// By default private addresses open (a dev server on localhost works): the daemon's own address and the
	// cloud's metadata service never do.
	var rows []row
	for _, u := range append(private, public...) {
		rows = append(rows, row{u, ""})
	}
	check("defaults", append(rows, never...))

	// Off, they are refused, and the rest is as it was.
	g.setSettings(`{"addresses":{"allowPrivate":false}}`)
	rows = nil
	for _, u := range private {
		rows = append(rows, row{u, whyPrivate})
	}
	for _, u := range public {
		rows = append(rows, row{u, ""})
	}
	check("allowPrivate off", append(rows, never...))

	// Blocked hosts: exact, wildcard, port; the apex is not a subdomain.
	g.setSettings(`{"addresses":{"blockedHosts":["bad.test","*.evil.test","slow.test:8080","[2001:db8::1]"]}}`)
	check("blocked", []row{
		{"https://bad.test/x", whyBlocked}, {"https://BAD.test./x", whyBlocked}, {"http://bad.test:81/", whyBlocked},
		{"https://sub.bad.test/", ""}, {"https://a.b.evil.test/", whyBlocked}, {"https://evil.test/", ""},
		{"https://notevil.test/", ""}, {"http://slow.test:8080/", whyBlocked}, {"http://slow.test/", ""},
		{"http://[2001:db8::1]/", whyBlocked}, {"https://good.test/", ""},
	})

	// Allowed hosts: only those; a blocked one is refused even if allowed; a private one needs the switch too; a
	// port pattern holds the port, and the scheme's own port is the default.
	g.setSettings(`{"addresses":{"allowedHosts":["shop.test","*.cdn.test","api.test:8443","other.test:443","localhost:3000"],"blockedHosts":["shop.test:666"]}}`)
	check("allowed", []row{
		{"https://shop.test/", ""}, {"https://shop.test:9000/", ""}, {"https://shop.test:666/", whyBlocked},
		{"https://a.cdn.test/x.js", ""}, {"https://cdn.test/", whyNotAllowed}, {"https://api.test:8443/", ""},
		{"https://api.test/", whyNotAllowed}, {"https://other.test/", ""}, {"http://other.test/", whyNotAllowed},
		{"wss://other.test/", ""}, {"https://elsewhere.test/", whyNotAllowed}, {"http://8.8.8.8/", whyNotAllowed},
		{"http://localhost:3000/", ""}, {"http://localhost:3001/", whyNotAllowed}, {"about:blank", ""},
	})
	g.setSettings(`{"addresses":{"allowPrivate":false,"allowedHosts":["localhost:3000"]}}`)
	check("allowed and private off", []row{
		{"http://localhost:3000/", whyPrivate}, {"http://localhost:3001/", whyPrivate}, {"https://elsewhere.test/", whyNotAllowed},
	})
}

// A rule that changes holds for the next call, with nothing restarted: the call check and the browser's guard
// read the workspace's settings each time.
func TestAddressRulesHoldAtOnce(t *testing.T) {
	g := newRig(t)
	g.call("browser_navigate", `{"url": "https://shop.test/"}`)
	b := g.browser()
	tab := g.tab()
	stopped := func(u string) bool {
		t.Helper()
		before := len(b.Stopped())
		b.Request(tab.ID, u)
		deadline := time.Now().Add(5 * time.Second)
		for b.Waiting() != 0 && time.Now().Before(deadline) {
			time.Sleep(5 * time.Millisecond)
		}
		return len(b.Stopped()) > before
	}
	if stopped("https://other.test/a.js") {
		t.Fatal("a request was stopped with no rule")
	}
	g.setSettings(`{"addresses":{"allowedHosts":["shop.test"]}}`)
	if !stopped("https://other.test/a.js") {
		t.Error("the next request of a running session did not meet the new allowed list")
	}
	if stopped("https://shop.test/a.js") {
		t.Error("an allowed host was stopped")
	}
	g.setSettings(`{"addresses":{"blockedHosts":["shop.test"]}}`)
	if !stopped("https://shop.test/a.js") {
		t.Error("the next request did not meet the new blocked list")
	}
	g.setSettings(`{}`)
	if stopped("https://shop.test/a.js") || stopped("http://10.0.0.1/") {
		t.Error("a request was stopped after the rules were taken away: private addresses open by default")
	}
	g.setSettings(`{"addresses":{"allowPrivate":false}}`)
	if !stopped("http://10.0.0.1/") {
		t.Error("a private address was not stopped with the switch off")
	}
	// The call names the same rule.
	if res := g.call("browser_navigate", `{"url": "http://192.168.1.1/"}`); !res.IsError || !strings.Contains(res.Text, "allowPrivate") {
		t.Errorf("a call to a private address: %+v", res)
	}
	text := g.call("browser_snapshot", `{}`).Text
	if !strings.Contains(text, "stopped") || strings.Contains(text, "10.0.0.1") {
		t.Errorf("the next answer says: %q", text)
	}
}

// A request that is stopped is a line of the log: the reason of the closed set and the host, never the path,
// the query or a login.
func TestStoppedRequestIsAnEvent(t *testing.T) {
	g := newRig(t)
	g.call("browser_navigate", `{"url": "https://shop.test/"}`)
	g.setSettings(`{"addresses":{"blockedHosts":["bad.test"],"allowPrivate":false}}`)
	b := g.browser()
	tab := g.tab()
	for range 3 { // the same host and reason again and again is one line
		b.Request(tab.ID, "https://user:hunter2@bad.test:8443/secret/path?token=abc#frag")
	}
	b.Request(tab.ID, "http://10.9.8.7/admin?x=1")
	deadline := time.Now().Add(5 * time.Second)
	var found []store.Event
	for time.Now().Before(deadline) {
		found = found[:0]
		evs, _, err := g.r.store.EventPage(store.EventQuery{WorkspaceID: g.c.WorkspaceID, Limit: 50})
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range evs {
			if e.Kind == store.EventStopped {
				found = append(found, e)
			}
		}
		if len(found) >= 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(found) != 2 {
		t.Fatalf("%d lines of stopped requests, want 2: %+v", len(found), found)
	}
	texts := found[0].Text + "\n" + found[1].Text
	for _, bad := range []string{"hunter2", "user", "secret", "token", "frag", "admin", "x=1", "/"} {
		if strings.Contains(texts, bad) {
			t.Errorf("the log holds %q: %q", bad, texts)
		}
	}
	for _, want := range []string{"bad.test:8443", "10.9.8.7", whyBlocked, whyPrivate} {
		if !strings.Contains(texts, want) {
			t.Errorf("the log lacks %q: %q", want, texts)
		}
	}
	for _, e := range found {
		if e.SessionID == "" || e.WorkspaceID != g.c.WorkspaceID || e.Actor != "daemon" || !e.Failed {
			t.Errorf("the line is %+v", e)
		}
	}
}
