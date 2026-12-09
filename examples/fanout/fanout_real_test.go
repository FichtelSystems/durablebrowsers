package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestRealFanout runs the example against a daemon of its own: the binary built here, a temporary
// data folder, port 0, real Chrome. The key is an app key the owner made with the CDP door.
func TestRealFanout(t *testing.T) {
	if os.Getenv("DURABLEBROWSERS_REAL_CHROME") == "" {
		t.Skip("set DURABLEBROWSERS_REAL_CHROME=1 to start a real browser")
	}
	exe := filepath.Join(t.TempDir(), "durablebrowsers.exe")
	build := exec.Command("go", "build", "-o", exe, "github.com/FichtelSystems/durablebrowsers/cmd/durablebrowsers")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building the daemon: %v\n%s", err, out)
	}
	data := t.TempDir()
	// 12: ten sessions and the door's page are live together.
	daemon := exec.Command(exe, "serve", "--data", data, "--port", "0", "--max-live", "12", "--memory-budget", "512GB")
	daemon.Stdout, daemon.Stderr = os.Stderr, os.Stderr
	hide(daemon)
	if err := daemon.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _ = daemon.Wait(); close(done) }()
	var base, owner string
	for deadline := time.Now().Add(30 * time.Second); base == "" && time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		select {
		case <-done:
			t.Fatal("the daemon ended at its start")
		default:
		}
		addr, err := os.ReadFile(filepath.Join(data, "daemon.addr"))
		token, err2 := os.ReadFile(filepath.Join(data, "owner.token"))
		if err == nil && err2 == nil && strings.Contains(string(addr), ":") {
			base, owner = "http://"+strings.TrimSpace(string(addr)), strings.TrimSpace(string(token))
			if res, err := http.Get(base + "/api/v1/health"); err != nil {
				base = ""
			} else {
				res.Body.Close()
			}
		}
	}
	if base == "" {
		_ = daemon.Process.Kill()
		t.Fatal("the daemon did not answer within 30 s")
	}
	t.Cleanup(func() {
		quit, _ := http.NewRequest("POST", base+"/api/v1/quit", nil)
		quit.Header.Set("Authorization", "Bearer "+owner)
		if res, err := http.DefaultClient.Do(quit); err == nil {
			res.Body.Close()
		}
		select {
		case <-done:
		case <-time.After(60 * time.Second):
			_ = daemon.Process.Kill()
			<-done
		}
	})

	body, _ := json.Marshal(map[string]any{"name": "fanout", "cdp": true, "limits": map[string]any{"maxSessions": 20, "maxLive": 12}})
	req, _ := http.NewRequest("POST", base+"/api/v1/app-keys", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+owner)
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var made struct {
		Secret string `json:"secret"`
	}
	if res.StatusCode != 201 || json.NewDecoder(res.Body).Decode(&made) != nil || made.Secret == "" {
		t.Fatalf("making the app key: %s", res.Status)
	}

	var log testLog
	log.t = t
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	rep, err := Run(ctx, Config{URL: base, Key: made.Secret, Workspace: "fanout-test", Log: log})
	if err != nil {
		t.Fatal(err)
	}
	t.Log(rep)
	if rep.Sessions != sessionCount || rep.Calls != 3*sessionCount {
		t.Errorf("sessions %d, calls %d", rep.Sessions, rep.Calls)
	}
	if !strings.HasPrefix(rep.DoorTitle, "fanout page") {
		t.Errorf("the door read %q", rep.DoorTitle)
	}
	if rep.Events["action.done"] < sessionCount || rep.Events["session.opened"] < sessionCount {
		t.Errorf("the stream sent %v", rep.Events)
	}

	// The workspace is gone with its sessions.
	get, _ := http.NewRequest("GET", base+"/api/v1/workspaces", nil)
	get.Header.Set("Authorization", "Bearer "+made.Secret)
	list, err := http.DefaultClient.Do(get)
	if err != nil {
		t.Fatal(err)
	}
	defer list.Body.Close()
	var ws struct {
		Workspaces []struct{ Name string } `json:"workspaces"`
	}
	_ = json.NewDecoder(list.Body).Decode(&ws)
	for _, w := range ws.Workspaces {
		if w.Name == "fanout-test" {
			t.Errorf("the workspace is still there")
		}
	}
}

type testLog struct{ t *testing.T }

func (l testLog) Write(p []byte) (int, error) {
	l.t.Log(strings.TrimRight(string(p), "\n"))
	return len(p), nil
}

// CREATE_NO_WINDOW on Windows, as every child of this repo.
func hide(cmd *exec.Cmd) {
	cmd.SysProcAttr = noWindow()
}
