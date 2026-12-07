package api_test

import (
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestRealLightProfileAndForks(t *testing.T) {
	d, site, cs := startReal(t, "agent-1")
	owner := d.owner.Token()
	var mail struct{ ID, Mode string }
	if code := d.call("POST", profiles, owner, map[string]any{"name": "mail", "mode": "light"}, &mail); code != 201 || mail.Mode != "light" {
		t.Fatalf("a light profile: %d %+v", code, mail)
	}

	// Sign in: the fixture's form sets the cookie; the page keeps a token in localStorage and a record in
	// IndexedDB, as a single-page app does.
	open := tool(t, cs, false, "browser_open", map[string]any{"profile": "mail", "url": site.URL + "/login/submit?user=dw"})
	if !strings.Contains(open, "Signed in as dw") {
		t.Fatalf("not signed in:\n%.600s", open)
	}
	id := sessionOf(t, open)
	var row struct{ Kind string }
	if code := d.call("GET", "/api/v1/sessions/"+id, owner, nil, &row); code != 200 || row.Kind != "tab" {
		t.Fatalf("a light profile's session runs as %q (%d)", row.Kind, code)
	}
	put := `new Promise((ok, fail) => {
		localStorage.setItem("token", "t-123")
		const r = indexedDB.open("auth", 3)
		r.onupgradeneeded = () => r.result.createObjectStore("kv")
		r.onsuccess = () => {
			const tx = r.result.transaction("kv", "readwrite")
			tx.objectStore("kv").put({who: "dw", at: new Date(5)}, "session")
			tx.oncomplete = () => { r.result.close(); ok("stored") }
			tx.onerror = () => fail(tx.error)
		}
		r.onerror = () => fail(r.error)
	})`
	if got := tool(t, cs, false, "browser_evaluate", map[string]any{"expression": put}); !strings.Contains(got, "stored") {
		t.Fatalf("storing: %s", got)
	}

	// Sleep and wake.
	tool(t, cs, false, "browser_close", map[string]any{"keep": true})
	woke := tool(t, cs, false, "browser_open", map[string]any{"profile": "mail", "url": site.URL + "/account"})
	if !strings.Contains(woke, "Signed in as dw") {
		t.Fatalf("woke signed out:\n%.600s", woke)
	}
	read := `new Promise((ok, fail) => {
		const token = localStorage.getItem("token")
		const r = indexedDB.open("auth")
		r.onsuccess = () => {
			const db = r.result
			if (!db.objectStoreNames.contains("kv")) { ok(token + " no-store v" + db.version); db.close(); return }
			const g = db.transaction("kv").objectStore("kv").get("session")
			g.onsuccess = () => { ok(token + " " + (g.result && g.result.who) + " " + (g.result && g.result.at instanceof Date) + " v" + db.version); db.close() }
			g.onerror = () => fail(g.error)
		}
		r.onerror = () => fail(r.error)
	})`
	if got := tool(t, cs, false, "browser_evaluate", map[string]any{"expression": read}); !strings.Contains(got, "t-123 dw true v3") {
		t.Fatalf("the site's storage after the wake: %s", got)
	}

	// Three forks, signed in at once beside the profile's own session.
	var forks []*mcp.ClientSession
	for _, name := range []string{"fork-1", "fork-2", "fork-3"} {
		f := d.agent(d.secret, name)
		forks = append(forks, f)
		got := tool(t, f, false, "browser_open", map[string]any{"profile": "mail", "fork": true, "url": site.URL + "/account"})
		if !strings.Contains(got, "Signed in as dw") || !strings.Contains(got, `a fork of profile "mail"`) {
			t.Fatalf("%s is not signed in:\n%.600s", name, got)
		}
	}
	// The first signs out.
	tool(t, forks[0], false, "browser_cookies", map[string]any{"action": "clear", "all": true})
	if got := tool(t, forks[0], false, "browser_navigate", map[string]any{"url": site.URL + "/account"}); !strings.Contains(got, "Signed in as nobody") {
		t.Fatalf("fork-1 did not sign out:\n%.600s", got)
	}
	for i, f := range forks[1:] {
		if got := tool(t, f, false, "browser_navigate", map[string]any{"url": site.URL + "/account"}); !strings.Contains(got, "Signed in as dw") {
			t.Errorf("fork-%d lost its login with fork-1's sign-out:\n%.600s", i+2, got)
		}
	}
	if got := tool(t, cs, false, "browser_navigate", map[string]any{"url": site.URL + "/account"}); !strings.Contains(got, "Signed in as dw") {
		t.Errorf("the profile's own session lost its login:\n%.600s", got)
	}
	// Nothing went back: the profile sleeps and wakes signed in.
	tool(t, cs, false, "browser_close", map[string]any{"keep": true})
	if got := tool(t, cs, false, "browser_open", map[string]any{"profile": "mail", "url": site.URL + "/account"}); !strings.Contains(got, "Signed in as dw") {
		t.Errorf("the profile after the forks:\n%.600s", got)
	}
}
