package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/chrome"
	"github.com/FichtelSystems/durablebrowsers/internal/fixture"
	"github.com/FichtelSystems/durablebrowsers/internal/keys"
)

const envServe = "DURABLEBROWSERS_TEST_SERVE"

// envBin names a built binary for the daemons of the real tests of this package: scripts/m1-proof.sh
// sets it, so that the proofs run on the binary itself.
const envBin = "DURABLEBROWSERS_BIN"

// TestRealHelperServe is the daemon of the real tests that run a daemon as a process (TestRealDurable,
// TestRealThirtyUnderFive): the test binary started again runs `serve` and nothing else, so that a
// test can kill a daemon as a process, job object and all.
func TestRealHelperServe(t *testing.T) {
	args := os.Getenv(envServe)
	if args == "" {
		t.Skip("only the daemon of the real tests that run a daemon as a process")
	}
	forgetWebView2()
	if err := serve(strings.Split(args, "\x1f")); err != nil {
		fmt.Fprintln(os.Stderr, "durablebrowsers:", err)
		os.Exit(1)
	}
	os.Exit(0)
}

type daemonProc struct {
	t    *testing.T
	dir  string
	cmd  *exec.Cmd
	base string
	done chan struct{}
}

func startDaemonProc(t *testing.T, dir, before string, extra ...string) *daemonProc {
	t.Helper()
	logs, err := os.OpenFile(filepath.Join(t.TempDir(), "daemon.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { logs.Close() })
	args := append([]string{"--data", dir, "--port", "0"}, extra...)
	var cmd *exec.Cmd
	if bin := os.Getenv(envBin); bin != "" {
		cmd = exec.Command(bin, append([]string{"serve"}, args...)...)
	} else {
		cmd = exec.Command(os.Args[0], "-test.run=^TestRealHelperServe$")
		cmd.Env = append(os.Environ(), envServe+"="+strings.Join(args, "\x1f"))
	}
	cmd.Stdout, cmd.Stderr = logs, logs
	hideWindow(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	d := &daemonProc{t: t, dir: dir, cmd: cmd, done: make(chan struct{})}
	go func() {
		_ = cmd.Wait()
		close(d.done)
	}()
	t.Cleanup(func() {
		select {
		case <-d.done:
		default:
			_ = cmd.Process.Kill()
			<-d.done
		}
	})
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		select {
		case <-d.done:
			t.Fatalf("the daemon ended at its start; its output is in %s", logs.Name())
		default:
		}
		raw, err := os.ReadFile(filepath.Join(dir, addrFile))
		if addr := strings.TrimSpace(string(raw)); err == nil && addr != "" && addr != before {
			d.base = "http://" + addr
			return d
		}
	}
	t.Fatal("the daemon wrote no address within 30 s")
	return nil
}

func (d *daemonProc) addr() string { return strings.TrimPrefix(d.base, "http://") }

func (d *daemonProc) call(method, path, bearer string, body, out any) int {
	d.t.Helper()
	var r io.Reader
	if body != nil {
		data, _ := json.Marshal(body)
		r = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, d.base+path, r)
	if err != nil {
		d.t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+bearer)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Durable-Client", "worker-1")
	res, err := (&http.Client{Timeout: 90 * time.Second}).Do(req)
	if err != nil {
		d.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer res.Body.Close()
	if out != nil {
		_ = json.NewDecoder(res.Body).Decode(out)
	}
	return res.StatusCode
}

func (d *daemonProc) tool(key, session, name string, args map[string]any) string {
	d.t.Helper()
	if args == nil {
		args = map[string]any{}
	}
	var res struct {
		Text    string `json:"text"`
		IsError bool   `json:"isError"`
	}
	if code := d.call("POST", "/api/v1/sessions/"+session+"/tools/"+name, key, args, &res); code != 200 || res.IsError {
		d.t.Fatalf("%s: %d\n%s", name, code, res.Text)
	}
	return res.Text
}

// What this proves is that a kill loses nothing that was written, not that Chrome writes faster.
func TestRealDurable(t *testing.T) {
	if os.Getenv("DURABLEBROWSERS_REAL_CHROME") == "" {
		t.Skip("set DURABLEBROWSERS_REAL_CHROME=1 to start a real browser")
	}
	site := fixture.Start(t)
	dir := t.TempDir()
	d := startDaemonProc(t, dir, "")
	owner, err := keys.LoadOwner(dir)
	if err != nil {
		t.Fatal(err)
	}
	token := owner.Token()

	var state struct {
		Workspaces []struct {
			ID string `json:"id"`
		} `json:"workspaces"`
	}
	if code := d.call("GET", "/api/v1/state", token, nil, &state); code != 200 || len(state.Workspaces) == 0 {
		t.Fatalf("state: %d %+v", code, state)
	}
	var made struct {
		Secret string `json:"secret"`
	}
	if code := d.call("POST", "/api/v1/workspaces/"+state.Workspaces[0].ID+"/keys", token, map[string]any{"name": "crash"}, &made); code != 201 || made.Secret == "" {
		t.Fatalf("key: %d", code)
	}
	key := made.Secret

	var session struct {
		ID string `json:"id"`
	}
	if code := d.call("POST", "/api/v1/workspaces/"+state.Workspaces[0].ID+"/sessions", key,
		map[string]any{"profile": "shop", "url": site.URL + "/login/submit?user=dw"}, &session); code != 201 || session.ID == "" {
		t.Fatalf("open: %d", code)
	}
	if got := d.tool(key, session.ID, "browser_snapshot", nil); !strings.Contains(got, "Signed in as dw") {
		t.Fatalf("after the sign-in:\n%s", got)
	}
	// A sleep writes the cookie to the profile; the next call wakes it.
	if code := d.call("DELETE", "/api/v1/sessions/"+session.ID+"?keep=1", key, nil, nil); code != 204 {
		t.Fatalf("sleep: %d", code)
	}
	if got := d.tool(key, session.ID, "browser_snapshot", nil); !strings.Contains(got, "Signed in as dw") {
		t.Fatalf("after the sleep:\n%s", got)
	}

	// A call that waits for a server that never answers, and the kill during it.
	asked := make(chan struct{}, 1)
	hang := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case asked <- struct{}{}:
		default:
		}
		<-r.Context().Done()
	}))
	defer hang.Close()
	go func() {
		// The answer never comes: the daemon is killed.
		body, _ := json.Marshal(map[string]any{"url": hang.URL + "/never"})
		req, _ := http.NewRequest("POST", d.base+"/api/v1/sessions/"+session.ID+"/tools/browser_navigate", bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("Content-Type", "application/json")
		if res, err := http.DefaultClient.Do(req); err == nil {
			res.Body.Close()
		}
	}()
	select {
	case <-asked:
	case <-time.After(30 * time.Second):
		t.Fatal("the call did not reach the server within 30 s")
	}
	old, err := chrome.Holders(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(old) == 0 {
		t.Fatal("no browser process of the daemon was found before the kill")
	}
	if err := d.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	<-d.done

	restarted := time.Now()
	d = startDaemonProc(t, dir, d.addr())
	up := time.Since(restarted)
	called := time.Now()
	got := d.tool(key, session.ID, "browser_snapshot", nil)
	answered := time.Since(called)
	first, _, _ := strings.Cut(got, "\n")
	if !strings.Contains(got, "woke") || !strings.Contains(got, "Signed in as dw") {
		t.Errorf("the call after the kill:\n%s", got)
	}
	t.Logf("M1 proof, durable: %d browser processes of the killed daemon; the new daemon up in %.1f s; the same session answered in %.1f s: %s; still signed in: %v",
		len(old), up.Seconds(), answered.Seconds(), first, strings.Contains(got, "Signed in as dw"))
	now, err := chrome.Holders(dir)
	if err != nil {
		t.Fatal(err)
	}
	// A process is its id and its start time: Windows gives an id that was freed to the next process,
	// which may be a browser of the new daemon.
	type ident struct {
		pid     int
		created int64
	}
	alive := map[ident]bool{}
	for _, h := range now {
		alive[ident{h.PID, h.Created}] = true
	}
	for _, h := range old {
		if alive[ident{h.PID, h.Created}] {
			t.Errorf("a browser process of the killed daemon is left: %d on %s", h.PID, h.UserDataDir)
		}
	}

	if code := d.call("POST", "/api/v1/quit", token, nil, nil); code != 204 {
		t.Errorf("quit: %d", code)
	}
	select {
	case <-d.done:
	case <-time.After(30 * time.Second):
		t.Error("the daemon did not stop within 30 s")
	}
	profiles := filepath.Join(dir, "profiles")
	for deadline := time.Now().Add(30 * time.Second); os.RemoveAll(profiles) != nil && time.Now().Before(deadline); {
		time.Sleep(250 * time.Millisecond)
	}
}
