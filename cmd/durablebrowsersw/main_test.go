package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	switch os.Getenv("LAUNCHER_HELPER") {
	case "":
		os.Exit(m.Run())
	case "fail":
		fmt.Fprintln(os.Stderr, "durablebrowsers: a tray for the data folder runs already")
		os.Exit(1)
	case "ok":
		os.Exit(0)
	case "args":
		if strings.Join(os.Args[1:], " ") != "window --with-tray --data C:\\a b" {
			fmt.Fprintln(os.Stderr, "args:", os.Args[1:])
			os.Exit(1)
		}
		os.Exit(0)
	case "orphan":
		// Fails at once, leaving a process that holds the standard error, as WebView2's processes do.
		child := exec.Command(os.Args[0])
		child.Env = append(os.Environ(), "LAUNCHER_HELPER=run")
		child.Stderr = os.Stderr
		_ = child.Start()
		fmt.Fprintln(os.Stderr, "durablebrowsers: WebView2 failed")
		os.Exit(1)
	case "run":
		time.Sleep(4 * time.Second)
		_ = os.WriteFile(os.Getenv("LAUNCHER_DONE"), nil, 0o600)
		os.Exit(1)
	}
}

func self(t *testing.T) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return exe
}

func TestLaunchShowsAnEarlyFailure(t *testing.T) {
	t.Setenv("LAUNCHER_HELPER", "fail")
	err := launch(self(t), nil, 30*time.Second)
	if err == nil || !strings.Contains(err.Error(), "runs already") {
		t.Fatalf("err %v, want the program's own error", err)
	}
}

func TestLaunchDoesNotWaitForOrphansOfAFailure(t *testing.T) {
	t.Setenv("LAUNCHER_HELPER", "orphan")
	done := filepath.Join(t.TempDir(), "done")
	t.Setenv("LAUNCHER_DONE", done)
	start := time.Now()
	err := launch(self(t), nil, 30*time.Second)
	if err == nil || !strings.Contains(err.Error(), "WebView2 failed") {
		t.Fatalf("err %v", err)
	}
	if d := time.Since(start); d > 3500*time.Millisecond {
		t.Fatalf("waited %s for the orphan", d)
	}
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if _, err := os.Stat(done); err == nil {
			time.Sleep(200 * time.Millisecond)
			return
		}
	}
}

func TestLaunchPassesTheArguments(t *testing.T) {
	t.Setenv("LAUNCHER_HELPER", "args")
	if err := launch(self(t), []string{"window", "--with-tray", "--data", `C:\a b`}, 30*time.Second); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LAUNCHER_HELPER", "ok")
	if err := launch(self(t), nil, 30*time.Second); err != nil {
		t.Fatal(err)
	}
}

func TestLaunchLetsARunningProgramGo(t *testing.T) {
	t.Setenv("LAUNCHER_HELPER", "run")
	done := filepath.Join(t.TempDir(), "done")
	t.Setenv("LAUNCHER_DONE", done)
	start := time.Now()
	if err := launch(self(t), nil, 300*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 3500*time.Millisecond {
		t.Fatalf("waited %s for a program that runs", d)
	}
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if _, err := os.Stat(done); err == nil {
			time.Sleep(200 * time.Millisecond)
			return
		}
	}
	t.Fatal("the program did not end")
}

func TestLaunchWithoutTheProgram(t *testing.T) {
	err := launch(filepath.Join(t.TempDir(), target), nil, time.Second)
	if err == nil || !strings.Contains(err.Error(), "install durablebrowsers again") {
		t.Fatalf("err %v", err)
	}
}

func TestHeadBufferKeepsTheStart(t *testing.T) {
	b := &headBuffer{max: 4}
	b.Write([]byte("abc"))
	b.Write([]byte("def"))
	if b.String() != "abcd" {
		t.Fatalf("%q", b.String())
	}
}

func TestNoArgumentsOpenTheWindow(t *testing.T) {
	if got := strings.Join(launchArgs(nil), " "); got != "window --with-tray" {
		t.Errorf("none: %q", got)
	}
	if got := strings.Join(launchArgs([]string{"tray"}), " "); got != "tray" {
		t.Errorf("tray: %q", got)
	}
}
