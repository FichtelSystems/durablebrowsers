package api_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
)

type sessionRow struct {
	ID    string
	State string
}

func ownerSession(t *testing.T, d *daemon, profile string) sessionRow {
	t.Helper()
	var s sessionRow
	if code := d.call("POST", "/api/v1/workspaces/default/sessions", d.owner.Token(), map[string]any{"profile": profile}, &s); code != 201 {
		t.Fatalf("open %s: %d", profile, code)
	}
	return s
}

// ownerHands lets the owner work in the page beside the agent: by default only the agent does.
func ownerHands(t *testing.T, d *daemon, id string) {
	t.Helper()
	if code := d.call("PATCH", "/api/v1/sessions/"+id, d.owner.Token(), map[string]string{"control": "both"}, nil); code != 200 {
		t.Fatalf("control both: %d", code)
	}
}

func profileNamed(t *testing.T, d *daemon, name string) profileOut {
	t.Helper()
	var list struct{ Profiles []profileOut }
	d.call("GET", profiles, d.owner.Token(), nil, &list)
	for _, p := range list.Profiles {
		if p.Name == name {
			return p
		}
	}
	t.Fatalf("no profile %q in %+v", name, list)
	return profileOut{}
}

// A profile lists its size and the sites of its cookie file, never a value; a folder with no cookie file
// lists none.
func TestProfileListsSizeAndSites(t *testing.T) {
	d := start(t, t.TempDir(), false)
	owner := d.owner.Token()
	var p struct {
		ID        string
		SizeBytes int64
		Sites     []string
	}
	if code := d.call("POST", profiles, owner, map[string]any{"name": "shop"}, &p); code != 201 || p.Sites == nil || len(p.Sites) != 0 || p.SizeBytes != 0 {
		t.Fatalf("a profile that never ran: %d %+v", code, p)
	}
	net := filepath.Join(d.dir, "profiles", p.ID, "Default", "Network")
	if err := os.MkdirAll(net, 0o700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(filepath.Join(net, "Cookies")))
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`CREATE TABLE cookies (host_key TEXT, name TEXT, encrypted_value BLOB)`,
		`INSERT INTO cookies VALUES ('.gitlab.test', 'sess', x'73656372657476616c7565'), ('shop.test', 'user', x'01')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	var list struct {
		Profiles []struct {
			SizeBytes int64
			Sites     []string
		}
	}
	var raw json.RawMessage
	if code := d.call("GET", profiles, owner, nil, &raw); code != 200 {
		t.Fatal(code)
	}
	if err := json.Unmarshal(raw, &list); err != nil || len(list.Profiles) != 1 {
		t.Fatalf("%s %v", raw, err)
	}
	got := list.Profiles[0]
	if got.SizeBytes <= 0 || strings.Join(got.Sites, ",") != "gitlab.test,shop.test" {
		t.Errorf("size and sites: %+v", got)
	}
	if strings.Contains(string(raw), "secretvalue") {
		t.Errorf("a value in the list: %s", raw)
	}
}

func TestProfileCookiesAndExport(t *testing.T) {
	d := start(t, t.TempDir(), false)
	owner := d.owner.Token()
	s := ownerSession(t, d, "shop")
	p := profileNamed(t, d, "shop")
	set := map[string]any{"action": "set", "cookies": []any{map[string]any{"name": "user", "value": "hunter2-value", "domain": "shop.test"}}}
	if code := d.call("POST", "/api/v1/sessions/"+s.ID+"/tools/browser_cookies", owner, set, nil); code != 200 {
		t.Fatalf("set: %d", code)
	}
	var plain json.RawMessage
	if code := d.call("GET", "/api/v1/profiles/"+p.ID+"/cookies", owner, nil, &plain); code != 200 || !strings.Contains(string(plain), `"user"`) || strings.Contains(string(plain), "hunter2") {
		t.Errorf("names without values: %d %s", code, plain)
	}
	var withValues json.RawMessage
	if code := d.call("GET", "/api/v1/profiles/"+p.ID+"/cookies?values=1", owner, nil, &withValues); code != 200 || !strings.Contains(string(withValues), "hunter2-value") {
		t.Errorf("values asked for: %d %s", code, withValues)
	}
	if code := d.call("GET", "/api/v1/profiles/"+p.ID+"/cookies", d.key("claude"), nil, nil); code != 403 {
		t.Errorf("a key reading a profile's cookies: %d", code)
	}
	var out struct{ File, WorkspaceID string }
	var rawOut json.RawMessage
	if code := d.call("POST", "/api/v1/profiles/"+p.ID+"/export", owner, nil, &rawOut); code != 200 {
		t.Fatalf("export: %d %s", code, rawOut)
	}
	_ = json.Unmarshal(rawOut, &out)
	if !regexp.MustCompile(`^state-[a-z0-9]{10}\.json$`).MatchString(out.File) || strings.Contains(string(rawOut), "hunter2") {
		t.Errorf("the export's answer: %s", rawOut)
	}
	data, err := os.ReadFile(filepath.Join(d.dir, "states", out.WorkspaceID, out.File))
	if err != nil || !strings.Contains(string(data), "hunter2-value") {
		t.Errorf("the file holds the cookies: %v", err)
	}
	if strings.Contains(d.logs.String(), "hunter2") {
		t.Errorf("a cookie value in the log")
	}

	// A profile nothing runs on is not read by starting a browser.
	if code := d.call("DELETE", "/api/v1/sessions/"+s.ID+"?keep=1", owner, nil, nil); code != 204 {
		t.Fatalf("hibernate: %d", code)
	}
	before := len(d.browsers)
	var none errOut
	for _, path := range []string{"/cookies", "/cookies?values=1"} {
		if code := d.call("GET", "/api/v1/profiles/"+p.ID+path, owner, nil, &none); code != 409 || none.Error.Code != "not_running" {
			t.Errorf("cookies of a sleeping profile %s: %d %+v", path, code, none)
		}
	}
	if code := d.call("POST", "/api/v1/profiles/"+p.ID+"/export", owner, nil, &none); code != 409 || none.Error.Code != "not_running" {
		t.Errorf("export of a sleeping profile: %d %+v", code, none)
	}
	d.mu.Lock()
	started := len(d.browsers) - before
	d.mu.Unlock()
	if started != 0 {
		t.Errorf("%d browsers started to read a profile", started)
	}
}

// Clone and reset refuse a profile a browser runs on; a clone copies the folder, a reset empties it and
// closes the session that slept on it.
func TestProfileCloneAndReset(t *testing.T) {
	d := start(t, t.TempDir(), false)
	owner := d.owner.Token()
	s := ownerSession(t, d, "shop")
	p := profileNamed(t, d, "shop")
	folder := filepath.Join(d.dir, "profiles", p.ID)
	if err := os.MkdirAll(filepath.Join(folder, "Default"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "Default", "Preferences"), []byte("kept"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "SingletonLock"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	var bad errOut
	if code := d.call("POST", "/api/v1/profiles/"+p.ID+"/clone", owner, map[string]any{"name": "copy"}, &bad); code != 409 || bad.Error.Code != "in_use" {
		t.Errorf("clone in use: %d %+v", code, bad)
	}
	if code := d.call("POST", "/api/v1/profiles/"+p.ID+"/reset", owner, nil, &bad); code != 409 || bad.Error.Code != "in_use" {
		t.Errorf("reset in use: %d %+v", code, bad)
	}
	if _, err := os.Stat(filepath.Join(folder, "Default", "Preferences")); err != nil {
		t.Errorf("a refused reset left the folder: %v", err)
	}
	if code := d.call("DELETE", "/api/v1/sessions/"+s.ID+"?keep=1", owner, nil, nil); code != 204 {
		t.Fatalf("hibernate: %d", code)
	}
	if code := d.call("POST", "/api/v1/profiles/"+p.ID+"/clone", owner, map[string]any{"name": "shop"}, &bad); code != 409 || bad.Error.Code != "exists" {
		t.Errorf("clone onto a taken name: %d %+v", code, bad)
	}
	if code := d.call("POST", "/api/v1/profiles/"+p.ID+"/clone", owner, map[string]any{"name": ""}, &bad); code != 400 {
		t.Errorf("clone without a name: %d", code)
	}
	var c struct {
		ID, Name  string
		SizeBytes int64
	}
	if code := d.call("POST", "/api/v1/profiles/"+p.ID+"/clone", owner, map[string]any{"name": "copy"}, &c); code != 201 || c.Name != "copy" || c.ID == p.ID || c.SizeBytes != 4 {
		t.Fatalf("clone: %d %+v", code, c)
	}
	got, err := os.ReadFile(filepath.Join(d.dir, "profiles", c.ID, "Default", "Preferences"))
	if err != nil || string(got) != "kept" {
		t.Errorf("the clone's file: %q %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(d.dir, "profiles", c.ID, "SingletonLock")); err == nil {
		t.Errorf("a lock file was copied")
	}
	var one profileOut
	if code := d.call("POST", "/api/v1/profiles/"+p.ID+"/reset", owner, nil, &one); code != 200 || one.ID != p.ID {
		t.Fatalf("reset: %d %+v", code, one)
	}
	if _, err := os.Stat(folder); !os.IsNotExist(err) {
		t.Errorf("the folder after a reset: %v", err)
	}
	if again := profileNamed(t, d, "shop"); again.HeldBy != nil {
		t.Errorf("the session that slept on a reset profile: %+v", again.HeldBy)
	}
	if _, err := os.Stat(filepath.Join(d.dir, "profiles", c.ID, "Default", "Preferences")); err != nil {
		t.Errorf("a reset touched the clone: %v", err)
	}
	// A profile in the trash is neither cloned nor reset.
	if code := d.call("DELETE", "/api/v1/profiles/"+c.ID, owner, nil, nil); code != 204 {
		t.Fatal(code)
	}
	for _, act := range []string{"clone", "reset"} {
		if code := d.call("POST", "/api/v1/profiles/"+c.ID+"/"+act, owner, map[string]any{"name": "again"}, &bad); code != 409 || bad.Error.Code != "trashed" {
			t.Errorf("%s of the trash: %d %+v", act, code, bad)
		}
	}
}

func TestOwnerInputOverTheLiveSocket(t *testing.T) {
	d := start(t, t.TempDir(), false)
	owner := d.owner.Token()
	s := ownerSession(t, d, "shop")
	ownerHands(t, d, s.ID)
	_, ticket := d.socketTicket(d.login().Value, s.ID)
	ws, code, err := d.socket("/api/v1/sessions/"+s.ID+"/live?width=640", "ticket="+ticket)
	if err != nil {
		t.Fatalf("live: %d %v", code, err)
	}
	defer ws.CloseNow()
	picture(t, ws, "the live socket")
	send := func(m any) {
		t.Helper()
		data, _ := json.Marshal(m)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := ws.Write(ctx, websocket.MessageText, data); err != nil {
			t.Fatal(err)
		}
	}
	sent := func(want string) bool {
		d.mu.Lock()
		b := d.browsers[0]
		d.mu.Unlock()
		for range 100 {
			for _, c := range b.Sent() {
				if strings.Contains(c, want) {
					return true
				}
			}
			time.Sleep(50 * time.Millisecond)
		}
		return false
	}
	send(map[string]any{"kind": "click", "x": 2, "y": 0.5}) // out of the picture: dropped
	send(map[string]any{"kind": "nonsense"})
	send(map[string]any{"kind": "text", "text": "typed-by-the-owner"})
	if !sent("typed-by-the-owner") {
		t.Fatal("the owner's text did not reach the browser")
	}
	send(map[string]any{"kind": "key", "key": "Enter"})
	send(map[string]any{"kind": "click", "x": 0.5, "y": 0.5})
	if !sent("mousePressed") || !sent(`"Enter"`) {
		t.Errorf("the click and the key did not reach the browser")
	}
	d.mu.Lock()
	b := d.browsers[0]
	d.mu.Unlock()
	for _, c := range b.Sent() {
		if strings.Contains(c, "mousePressed") && strings.Contains(c, `"x":2`) {
			t.Errorf("a click outside the picture was sent: %s", c)
		}
	}

	// Input to a session that sleeps wakes nothing.
	if code := d.call("DELETE", "/api/v1/sessions/"+s.ID+"?keep=1", owner, nil, nil); code != 204 {
		t.Fatalf("hibernate: %d", code)
	}
	_, ticket = d.socketTicket(d.login().Value, s.ID)
	ws2, _, err := d.socket("/api/v1/sessions/"+s.ID+"/live", "ticket="+ticket)
	if err == nil {
		defer ws2.CloseNow()
		data, _ := json.Marshal(map[string]any{"kind": "text", "text": "lost"})
		_ = ws2.Write(context.Background(), websocket.MessageText, data)
	}
	time.Sleep(200 * time.Millisecond)
	var sess struct{ State string }
	var all struct{ Sessions []sessionRow }
	d.call("GET", "/api/v1/workspaces/default/sessions", owner, nil, &all)
	for _, x := range all.Sessions {
		sess.State = x.State
	}
	if sess.State != "hibernated" {
		t.Errorf("the session after input to a sleeping one: %q", sess.State)
	}
}

func typed(d *daemon, text string, wait time.Duration) bool {
	d.mu.Lock()
	b := d.browsers[0]
	d.mu.Unlock()
	for end := time.Now().Add(wait); ; time.Sleep(25 * time.Millisecond) {
		for _, c := range b.Sent() {
			if strings.HasPrefix(c, "Input.insertText") && strings.Contains(c, text) {
				return true
			}
		}
		if time.Now().After(end) {
			return false
		}
	}
}

func sendText(t *testing.T, ws *websocket.Conn, text string) {
	t.Helper()
	data, _ := json.Marshal(map[string]any{"kind": "text", "text": text})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = ws.Write(ctx, websocket.MessageText, data) // a socket that closed took none
}

func TestOwnerInputStopsWhenTheLoginEnds(t *testing.T) {
	d := start(t, t.TempDir(), false)
	owner := d.owner.Token()
	s := ownerSession(t, d, "shop")
	ownerHands(t, d, s.ID)
	l := d.login()
	_, ticket := d.socketTicket(l.Value, s.ID)
	ws, code, err := d.socket("/api/v1/sessions/"+s.ID+"/live?width=640", "ticket="+ticket)
	if err != nil {
		t.Fatalf("live: %d %v", code, err)
	}
	defer ws.CloseNow()
	picture(t, ws, "the live socket")
	sendText(t, ws, "before-the-end")
	if !typed(d, "before-the-end", 5*time.Second) {
		t.Fatal("the owner's text did not reach the browser")
	}
	if code := d.call("DELETE", "/api/v1/owner/logins/"+l.Login.ID, owner, nil, nil); code != 204 {
		t.Fatalf("end the login: %d", code)
	}
	for range 5 {
		sendText(t, ws, "after-the-end")
	}
	if typed(d, "after-the-end", time.Second) {
		t.Error("input reached the browser after the login ended")
	}
	if got := closedWith(ws); got != 4401 {
		t.Errorf("the socket closed with %d, want 4401", got)
	}
}

func TestKeysSendNoInputOverTheLiveSocket(t *testing.T) {
	d := start(t, t.TempDir(), false)
	owner := d.owner.Token()
	s := ownerSession(t, d, "shop")
	ownerHands(t, d, s.ID)
	key := d.key("claude")
	ws, code, err := d.socket("/api/v1/sessions/"+s.ID+"/live?width=640", key)
	if err != nil {
		t.Fatalf("a key's live socket: %d %v", code, err)
	}
	defer ws.CloseNow()
	picture(t, ws, "a key's live socket")
	sendText(t, ws, "from-a-key")

	app := d.appKey("softpipe", nil)
	managed := d.workspace(app.Secret, "built-by-app")
	appSession := d.openIn(app.Secret, managed.ID, map[string]string{"profile": "p"})
	aws, code, err := d.socket("/api/v1/sessions/"+appSession+"/live?width=640", app.Secret)
	if err != nil {
		t.Fatalf("an app key's live socket: %d %v", code, err)
	}
	defer aws.CloseNow()
	picture(t, aws, "an app key's live socket")
	sendText(t, aws, "from-an-app")

	// The owner's text, sent after, is the control: it arrives, theirs did not.
	_, ticket := d.socketTicket(d.login().Value, s.ID)
	ows, _, err := d.socket("/api/v1/sessions/"+s.ID+"/live?width=640", "ticket="+ticket)
	if err != nil {
		t.Fatal(err)
	}
	defer ows.CloseNow()
	picture(t, ows, "the owner's socket")
	sendText(t, ows, "from-the-owner")
	if !typed(d, "from-the-owner", 5*time.Second) {
		t.Fatal("the owner's text did not arrive")
	}
	_ = owner
	for _, text := range []string{"from-a-key", "from-an-app"} {
		d.mu.Lock()
		all := append([]*cdptest.Browser(nil), d.browsers...)
		d.mu.Unlock()
		for _, b := range all {
			for _, c := range b.Sent() {
				if strings.HasPrefix(c, "Input.insertText") && strings.Contains(c, text) {
					t.Errorf("%s reached a browser", text)
				}
			}
		}
	}
}

func TestOwnerInputGoesToTheSelectedTab(t *testing.T) {
	d := start(t, t.TempDir(), false)
	owner := d.owner.Token()
	s := ownerSession(t, d, "shop")
	ownerHands(t, d, s.ID)
	call := func(name string, args map[string]any) {
		t.Helper()
		if code := d.call("POST", "/api/v1/sessions/"+s.ID+"/tools/"+name, owner, args, nil); code != 200 {
			t.Fatalf("%s: %d", name, code)
		}
	}
	call("browser_navigate", map[string]any{"url": "https://one.test/"})
	call("browser_tabs", map[string]any{"action": "open", "url": "https://two.test/"})

	_, ticket := d.socketTicket(d.login().Value, s.ID)
	ws, code, err := d.socket("/api/v1/sessions/"+s.ID+"/live?width=640", "ticket="+ticket)
	if err != nil {
		t.Fatalf("live: %d %v", code, err)
	}
	defer ws.CloseNow()
	picture(t, ws, "the live socket")
	d.mu.Lock()
	b := d.browsers[0]
	d.mu.Unlock()
	pressed := func(host string) int {
		for _, tab := range b.Tabs() {
			if strings.Contains(tab.URL, host) {
				n := 0
				for _, m := range tab.Mouse {
					if strings.HasPrefix(m, "mousePressed") {
						n++
					}
				}
				return n
			}
		}
		t.Fatalf("no tab of %s", host)
		return 0
	}
	click := func(what string, one, two int) {
		t.Helper()
		data, _ := json.Marshal(map[string]any{"kind": "click", "x": 0.5, "y": 0.5})
		if err := ws.Write(context.Background(), websocket.MessageText, data); err != nil {
			t.Fatal(err)
		}
		for range 100 {
			if pressed("one.test") == one && pressed("two.test") == two {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatalf("%s: tab one has %d presses, tab two %d, want %d and %d", what, pressed("one.test"), pressed("two.test"), one, two)
	}
	click("the opened tab is selected", 0, 1)
	call("browser_tabs", map[string]any{"action": "select", "tab": "t1"})
	click("after selecting the first tab", 1, 1)
}
