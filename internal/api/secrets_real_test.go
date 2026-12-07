package api_test

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func realCode(seed []byte, at time.Time) string {
	var c [8]byte
	binary.BigEndian.PutUint64(c[:], uint64(at.Unix()/30))
	m := hmac.New(sha1.New, seed)
	m.Write(c[:])
	s := m.Sum(nil)
	o := s[len(s)-1] & 0x0f
	return fmt.Sprintf("%06d", (binary.BigEndian.Uint32(s[o:o+4])&0x7fffffff)%1000000)
}

// The fixture's login on real Chrome, signed in with secrets: the username (a text field) and the password
// are typed by the daemon, the account page that shows the username back is answered with a mask, no picture
// or script is taken while the fields show, the form's GET (which puts both into an address) is scrubbed from
// the network list, and afterwards nothing the daemon answered, logged or stored holds a value or a code.
func TestRealFillSecretLeavesNoTrace(t *testing.T) {
	d, site, cs := startReal(t, "worker-1")
	owner := d.owner.Token()
	u, _ := url.Parse(site.URL)
	host := u.Hostname()
	const user = "agent-user-77"
	const pass = `Re4l Pa55&"x"<y>`
	seedBytes := []byte("12345678901234567890")
	seed := base32.StdEncoding.EncodeToString(seedBytes)
	for name, in := range map[string]map[string]any{
		"fixture-user": {"sites": []string{host}, "value": user, "kind": "text"},
		"fixture":      {"sites": []string{host}, "value": pass, "code": seed},
	} {
		if code := d.call("PUT", "/api/v1/workspaces/default/secrets/"+name, owner, in, nil); code != 201 {
			t.Fatalf("secret %s: %d", name, code)
		}
	}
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

	call(false, "browser_navigate", map[string]any{"url": site.URL + "/login"})
	call(false, "browser_network", map[string]any{}) // starts recording
	s := call(false, "browser_snapshot", map[string]any{})
	userRef, passRef, signIn := refOf(s, `textbox "Username"`), refOf(s, `textbox "Password"`), refOf(s, `button "Sign in"`)
	a := call(false, "browser_fill_secret", map[string]any{"ref": userRef, "secret": "fixture-user"})
	// The field may carry attributes ([focused]) before its ref.
	masked := func(text, name, ref string) bool {
		return regexp.MustCompile(`textbox "` + name + `"( \[[a-z]+\])* \[ref=` + ref + `\]: ••••`).MatchString(text)
	}
	if !masked(a, "Username", userRef) {
		t.Errorf("the text field after its fill:\n%s", a)
	}
	call(false, "browser_fill_secret", map[string]any{"ref": passRef, "secret": "fixture"})
	s = call(false, "browser_snapshot", map[string]any{})
	if !masked(s, "Password", passRef) {
		t.Errorf("the password field:\n%s", s)
	}
	for name, args := range map[string]map[string]any{
		"browser_screenshot": {},
		"browser_evaluate":   {"expression": "document.querySelector('[name=pass]').value"},
		"browser_animation":  {"ref": signIn},
	} {
		if a := call(true, name, args); !strings.Contains(a, "a secret was filled") {
			t.Errorf("%s while the secrets show:\n%s", name, a)
		}
	}
	a = call(false, "browser_click", map[string]any{"ref": signIn})
	if !strings.Contains(a, "Account") || !strings.Contains(a, "Signed in as ••••") {
		t.Errorf("the account page after the login:\n%s", a)
	}
	net := call(false, "browser_network", map[string]any{})
	if !strings.Contains(net, "/login/submit") {
		t.Errorf("the form's request is not listed:\n%s", net)
	}
	// Another document loaded: pictures again.
	call(false, "browser_screenshot", map[string]any{})

	// A one-time code into the login's text field.
	call(false, "browser_navigate", map[string]any{"url": site.URL + "/login"})
	s = call(false, "browser_snapshot", map[string]any{})
	before := time.Now()
	a = call(false, "browser_fill_secret", map[string]any{"ref": refOf(s, `textbox "Username"`), "secret": "fixture", "code": true})
	if !strings.Contains(a, "filled the one-time code of fixture") || !strings.Contains(a, "••••") {
		t.Errorf("the code's fill:\n%s", a)
	}
	var codes []string
	for _, at := range []time.Time{before.Add(-30 * time.Second), before, before.Add(30 * time.Second)} {
		codes = append(codes, realCode(seedBytes, at))
	}

	// Another site: the page's address; a frame of another site: the frame's own origin, checked in the page.
	other := strings.Replace(site.URL, "127.0.0.1", "localhost", 1)
	if other == site.URL {
		other = strings.Replace(site.URL, "localhost", "127.0.0.1", 1)
	}
	call(false, "browser_navigate", map[string]any{"url": other + "/login"})
	s = call(false, "browser_snapshot", map[string]any{})
	if a := call(true, "browser_fill_secret", map[string]any{"ref": refOf(s, `textbox "Password"`), "secret": "fixture"}); !strings.Contains(a, "not one of the secret's sites") {
		t.Errorf("another site:\n%s", a)
	}
	call(false, "browser_navigate", map[string]any{"url": site.URL + "/frame/cross"})
	var frameRef string
	for i := 0; i < 50 && frameRef == ""; i++ {
		s = call(false, "browser_snapshot", map[string]any{})
		if m := regexp.MustCompile(`textbox "Message" \[ref=(e[0-9]+)\]`).FindStringSubmatch(s); m != nil {
			frameRef = m[1]
		} else {
			time.Sleep(100 * time.Millisecond)
		}
	}
	if frameRef == "" {
		t.Fatalf("the frame's field never showed:\n%s", s)
	}
	if a := call(true, "browser_fill_secret", map[string]any{"ref": frameRef, "secret": "fixture"}); !strings.Contains(a, "not one of the secret's sites") {
		t.Errorf("a frame of another site:\n%s", a)
	}
	if a := call(false, "browser_screenshot", map[string]any{}); strings.Contains(a, "a secret was filled") {
		t.Errorf("a refused fill held the pictures:\n%s", a)
	}
	call(false, "browser_snapshot", map[string]any{})

	call(false, "browser_navigate", map[string]any{"url": site.URL + "/account?u=" + user})
	call(false, "browser_tabs", map[string]any{})
	call(false, "browser_close", map[string]any{})

	// What came back from REST: the state (a session's title and address), the log and the secrets' list.
	for _, path := range []string{"/api/v1/state", "/api/v1/workspaces/default/events?limit=200", "/api/v1/workspaces/default/secrets"} {
		var raw json.RawMessage
		if code := d.call("GET", path, owner, nil, &raw); code != 200 {
			t.Fatalf("%s: %d", path, code)
		}
		answers = append(answers, string(raw))
	}

	leaks := append([]string{pass, url.QueryEscape(pass), user, seed}, codes...)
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
	for _, suffix := range []string{"", "-wal"} {
		data, _ := os.ReadFile(filepath.Join(d.dir, "durablebrowsers.db"+suffix))
		for _, l := range leaks {
			if bytes.Contains(data, []byte(l)) {
				t.Errorf("the database file%s holds %q", suffix, l)
			}
		}
	}
}
