package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/FichtelSystems/durablebrowsers/internal/keys"
)

func announce(t *testing.T, dir, rawURL string) {
	t.Helper()
	if err := writeAddr(dir, strings.TrimPrefix(rawURL, "http://")); err != nil {
		t.Fatal(err)
	}
}

// proving makes a fake daemon answer a health challenge as the real one does: with a proof only a
// holder of token can make.
func proving(token string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/health" && r.URL.Query().Get("challenge") != "" {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]any{"ok": true, "version": "test", "proof": keys.Prove(token, r.URL.Query().Get("challenge"))})
			return
		}
		next.ServeHTTP(w, r)
	})
}

// A program that listens where the daemon was, with no daemon on the data folder: no command sends it
// the token.
func TestNoTokenGoesToAProgramThatOnlyListens(t *testing.T) {
	dir := t.TempDir()
	const token = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	if err := os.WriteFile(filepath.Join(dir, "owner.token"), []byte(token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var got []http.Header
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		got = append(got, r.Header.Clone())
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"ok": true, "version": "0.1.0", "ticket": "x", "sessions": [], "workspaces": [], "keys": []}`))
	}))
	defer other.Close()
	port := other.URL[strings.LastIndex(other.URL, ":")+1:]
	p, _ := strconv.Atoi(port)

	run := func(name string, args ...string) {
		t.Helper()
		var out bytes.Buffer
		var err error
		args = append(args, "--data", dir, "--port", port)
		switch name {
		case "session":
			err = sessionCommand(args, &out)
		case "profile":
			err = profileCommand(args, &out)
		case "key":
			err = keyCommand(args, &out)
		case "workspace":
			err = workspaceCommand(args, &out)
		case "open":
			err = openWith(append(args, "--print"), opener{}, &out, &out)
		case "stop":
			err = stopAt(common{data: dir, port: p})
		case "logins":
			err = logins(args, &out)
		}
		if err == nil || strings.Contains(err.Error(), token) || strings.Contains(out.String(), token) {
			t.Errorf("%s %v: err %v, out %q", name, args, err, out.String())
		}
	}

	run("session", "ls")
	run("workspace", "ls")
	run("open")
	run("stop")
	mu.Lock()
	if len(got) != 0 {
		t.Errorf("a data folder with no daemon sent %d requests to the port", len(got))
	}
	mu.Unlock()

	// An address in the data folder, that something else answers on: the challenge goes there, the token
	// does not.
	announce(t, dir, other.URL)
	run("session", "ls")
	run("session", "open")
	run("session", "close", "s_1")
	run("session", "hibernate", "s_1")
	run("profile", "ls")
	run("key", "create", "--name", "k")
	run("key", "ls")
	run("key", "revoke", "k_1")
	run("workspace", "ls")
	run("workspace", "create", "w")
	run("workspace", "rm", "w")
	run("open")
	run("stop")
	run("logins")
	mu.Lock()
	defer mu.Unlock()
	if len(got) == 0 {
		t.Fatal("the program was never asked: the test proves nothing")
	}
	for _, h := range got {
		if a := h.Get("Authorization"); a != "" {
			t.Errorf("the other program received an Authorization header")
		}
		if strings.Contains(strings.Join(h.Values("Cookie"), ""), token) {
			t.Error("the token is in a cookie")
		}
	}
}

func TestFindDaemon(t *testing.T) {
	const token = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	dir := t.TempDir()
	c := common{data: dir}
	if _, err := findDaemon(c); err == nil || !strings.Contains(err.Error(), "no daemon runs") {
		t.Errorf("no address: %v", err)
	}
	os.WriteFile(filepath.Join(dir, "owner.token"), []byte(token+"\n"), 0o600)
	os.WriteFile(filepath.Join(dir, addrFile), []byte("192.0.2.1:4330\n"), 0o600)
	if _, err := findDaemon(c); err == nil || !strings.Contains(err.Error(), "not an address of 127.0.0.1") {
		t.Errorf("a foreign address: %v", err)
	}
	// A daemon that holds another token is not this folder's.
	other := httptest.NewServer(proving("another token", http.NotFoundHandler()))
	defer other.Close()
	announce(t, dir, other.URL)
	if _, err := findDaemon(c); err == nil || !strings.Contains(err.Error(), "is not the daemon of the data folder") {
		t.Errorf("another daemon: %v", err)
	}
	own := httptest.NewServer(proving(token, http.NotFoundHandler()))
	defer own.Close()
	announce(t, dir, own.URL)
	if base, err := findDaemon(c); err != nil || base != own.URL {
		t.Errorf("the daemon's own: %q %v", base, err)
	}
	own.Close()
	if _, err := findDaemon(c); err == nil || !strings.Contains(err.Error(), "does not answer") {
		t.Errorf("a stale address: %v", err)
	}
}
