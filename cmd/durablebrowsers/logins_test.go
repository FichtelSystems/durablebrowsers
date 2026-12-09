package main

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/api"
	"github.com/FichtelSystems/durablebrowsers/internal/keys"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

func loginsDaemon(t *testing.T, dir string) (port string, asked *[]string) {
	t.Helper()
	const token = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	if err := os.WriteFile(filepath.Join(dir, "owner.token"), []byte(token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	asked = &[]string{}
	srv := httptest.NewServer(proving(token, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			http.Error(w, `{"error": {"code": "unauthorized", "message": "no"}}`, http.StatusUnauthorized)
			return
		}
		*asked = append(*asked, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1/owner/logins":
			io.WriteString(w, `{"logins": [{"id": "l_abc", "madeBy": "page", "createdAt": 1700000000000, "lastUsedAt": 1700000060000, "endsAt": 1702592000000, "current": false}]}`)
		case "DELETE /api/v1/owner/logins":
			io.WriteString(w, `{"ended": 3}`)
		case "DELETE /api/v1/owner/logins/l_abc":
			w.WriteHeader(http.StatusNoContent)
		default:
			http.Error(w, `{"error": {"code": "not_found", "message": "no such login"}}`, http.StatusNotFound)
		}
	})))
	t.Cleanup(srv.Close)
	announce(t, dir, srv.URL)
	return srv.URL[strings.LastIndex(srv.URL, ":")+1:], asked
}

func TestLoginsCommand(t *testing.T) {
	dir := t.TempDir()
	port, asked := loginsDaemon(t, dir)
	run := func(args ...string) (string, error) {
		var out bytes.Buffer
		err := logins(append(args, "--data", dir, "--port", port), &out)
		return out.String(), err
	}
	out, err := run()
	if err != nil || !strings.Contains(out, "l_abc") || !strings.Contains(out, "page") || !strings.Contains(out, "LAST USED") {
		t.Errorf("list: %v\n%s", err, out)
	}
	if out, err := run("end", "l_abc"); err != nil || !strings.Contains(out, "l_abc ended") {
		t.Errorf("end one: %v %q", err, out)
	}
	var buf bytes.Buffer
	if err := logins([]string{"--data", dir, "--port", port, "end", "--all"}, &buf); err != nil || !strings.Contains(buf.String(), "3 logins ended") {
		t.Errorf("end all: %v %q", err, buf.String())
	}
	if _, err := run("end", "l_nobody"); err == nil || !strings.Contains(err.Error(), "no such login") {
		t.Errorf("end an unknown login: %v", err)
	}
	for _, bad := range [][]string{{"end"}, {"end", "l_a", "l_b"}, {"--all"}, {"end", "l_abc", "--all"}, {"show"}} {
		if _, err := run(bad...); err == nil || !strings.Contains(err.Error(), "usage") {
			t.Errorf("logins %v: %v", bad, err)
		}
	}
	want := []string{"GET /api/v1/owner/logins", "DELETE /api/v1/owner/logins/l_abc", "DELETE /api/v1/owner/logins", "DELETE /api/v1/owner/logins/l_nobody"}
	if strings.Join(*asked, ",") != strings.Join(want, ",") {
		t.Errorf("asked %v", *asked)
	}
}

// Every start ends every login, the window's too (#108: a login is bound to the page's origin of its start);
// a page that open left goes at a start either way.
func TestStartSignIn(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	page := filepath.Join(dir, api.OpenPage)

	if _, err := keys.LoadOwner(dir); err != nil { // the first start: a new token
		t.Fatal(err)
	}
	pageLogin, err := keys.RegisterLogin(st, keys.MadeByPage, pageKeySPKI(t), "127.0.0.1:4471")
	if err != nil {
		t.Fatal(err)
	}
	windowLogin, err := keys.RegisterLogin(st, keys.MadeByWindow, pageKeySPKI(t), "127.0.0.1:4471")
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(page, []byte("old"), 0o600)
	// View links of a key and of the owner's token: neither ends with a login.
	ws, err := st.CreateWorkspace("default", "")
	if err != nil {
		t.Fatal(err)
	}
	x, err := st.CreateSession(store.Session{WorkspaceID: ws.ID, Kind: store.KindTab, State: store.StateLive})
	if err != nil {
		t.Fatal(err)
	}
	k, _, err := keys.Mint(st, ws.ID, "board", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, maker := range []string{k.ID, ""} {
		if _, _, err := keys.MintView(st, x.ID, maker, "", keys.ViewMaxLife, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	var logs bytes.Buffer
	again, _ := keys.LoadOwner(dir) // a start on the same token
	if err := startSignIn(st, again, dir, slog.New(slog.NewTextHandler(&logs, nil))); err != nil {
		t.Fatal(err)
	}
	// A start on the same token ends every login: what a stranger kept while the daemon was away is useless at
	// the one that comes back, and the window signs in again at the new origin.
	if list, _ := st.Logins(store.Now()); len(list) != 0 {
		t.Errorf("after a start on the same token: %+v, want none (the page's %s and the window's %s ended)", list, pageLogin.ID, windowLogin.ID)
	}
	// And every view link (#141): a token a stranger on the port was sent shows nothing at this start.
	if list, _ := st.ViewTokens(x.ID, store.Now()); len(list) != 0 {
		t.Errorf("after a start: view links %+v, want none", list)
	}
	if !strings.Contains(logs.String(), "every view link ended") || !strings.Contains(logs.String(), "views=2") {
		t.Errorf("the start's log does not say the view links ended: %s", logs.String())
	}
	if _, err := os.Stat(page); !os.IsNotExist(err) {
		t.Errorf("a stale page stays: %v", err)
	}
	if _, err := keys.RegisterLogin(st, keys.MadeByPage, pageKeySPKI(t), "127.0.0.1:4471"); err != nil {
		t.Fatal(err)
	}

	// The token is deleted: the next start makes a new one and ends every login, the window's too.
	if err := os.Remove(filepath.Join(dir, "owner.token")); err != nil {
		t.Fatal(err)
	}
	fresh, err := keys.LoadOwner(dir)
	if err != nil || !fresh.Made() {
		t.Fatalf("a new token: %v", err)
	}
	if err := startSignIn(st, fresh, dir, log); err != nil {
		t.Fatal(err)
	}
	if list, _ := st.Logins(store.Now()); len(list) != 0 {
		t.Errorf("a new token left %d logins", len(list))
	}
}
