package api_test

import (
	"bytes"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// A password the agent types itself with browser_type, into a form that the site sends by GET, is in no
// answer, no event, no log, not in the session's address (the state, then the record after a close) and in
// neither the database nor its WAL: the daemon knows it went into a password field.
func TestRealTypedPasswordLeavesNoTrace(t *testing.T) {
	d, site, cs := startReal(t, "worker-1")
	owner := d.owner.Token()
	const user = "typed-user-88"
	const pass = `Typ3d Pa55&"x"<y>`
	var answers []string
	call := func(wantErr bool, name string, args map[string]any) string {
		t.Helper()
		a := tool(t, cs, wantErr, name, args)
		answers = append(answers, a)
		return a
	}
	refOf := func(snapshot, line string) string {
		t.Helper()
		m := regexp.MustCompile(regexp.QuoteMeta(line) + `[^\n]*\[ref=(e[0-9]+)\]`).FindStringSubmatch(snapshot)
		if m == nil {
			t.Fatalf("no %s in:\n%s", line, snapshot)
		}
		return m[1]
	}

	call(false, "browser_navigate", map[string]any{"url": site.URL + "/login/get"})
	call(false, "browser_network", map[string]any{}) // starts recording
	s := call(false, "browser_snapshot", map[string]any{})
	userRef, passRef, signIn := refOf(s, `textbox "Username"`), refOf(s, `textbox "Password"`), refOf(s, `button "Sign in"`)
	if a := call(false, "browser_type", map[string]any{"ref": userRef, "text": user, "clear": true}); strings.Contains(a, "masked from now on") {
		t.Errorf("a username is not a password:\n%s", a)
	}
	a := call(false, "browser_type", map[string]any{"ref": passRef, "text": pass, "clear": true})
	if !strings.Contains(a, "a password: its value is masked from now on") {
		t.Errorf("the typing's answer does not say the value is masked:\n%s", a)
	}
	if !regexp.MustCompile(`textbox "Password"( \[[a-z]+\])* \[ref=` + passRef + `\]: ••••`).MatchString(call(false, "browser_snapshot", map[string]any{})) {
		t.Error("the password field shows no mask")
	}
	// The pictures are not held: the agent typed the value itself.
	call(false, "browser_screenshot", map[string]any{})
	a = call(false, "browser_click", map[string]any{"ref": signIn})
	if !strings.Contains(a, "Signed in by GET") {
		t.Errorf("the page after the sign-in:\n%s", a)
	}
	// The form's GET put the value into the address of this page.
	call(false, "browser_evaluate", map[string]any{"expression": "location.search"})
	call(false, "browser_network", map[string]any{})
	call(false, "browser_tabs", map[string]any{})
	call(false, "browser_snapshot", map[string]any{})
	var state json.RawMessage
	if code := d.call("GET", "/api/v1/state", owner, nil, &state); code != 200 {
		t.Fatalf("state: %d", code)
	}
	if !strings.Contains(string(state), "/login/done") {
		t.Errorf("the state does not list the session's page:\n%s", state)
	}
	answers = append(answers, string(state))
	call(false, "browser_close", map[string]any{})
	for _, path := range []string{"/api/v1/state", "/api/v1/workspaces/default/events?limit=200"} {
		var raw json.RawMessage
		if code := d.call("GET", path, owner, nil, &raw); code != 200 {
			t.Fatalf("%s: %d", path, code)
		}
		answers = append(answers, string(raw))
	}

	leaks := []string{pass, url.QueryEscape(pass), url.PathEscape(pass), "Typ3d+Pa55", "Typ3d%20Pa55", "Pa55%26"}
	look := func(where, text string) {
		t.Helper()
		for _, l := range leaks {
			if strings.Contains(text, l) {
				t.Errorf("%s holds %q:\n%s", where, l, text)
			}
		}
	}
	for _, a := range answers {
		look("an answer", a)
	}
	events, err := d.st.EventsAfter(0, nil, 2000)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range events {
		look("an event", strings.Join([]string{e.Text, e.Args, e.Tool, e.Actor, e.Item, e.State}, "\n"))
	}
	look("the daemon's log", d.logs.String())
	stored := false
	for _, suffix := range []string{"", "-wal"} {
		data, _ := os.ReadFile(filepath.Join(d.dir, "durablebrowsers.db"+suffix))
		for _, l := range leaks {
			if bytes.Contains(data, []byte(l)) {
				t.Errorf("the database file%s holds %q", suffix, l)
			}
		}
		stored = stored || bytes.Contains(data, []byte("/login/done"))
	}
	if !stored {
		t.Error("the session's address was never stored: the test proves nothing")
	}
}
