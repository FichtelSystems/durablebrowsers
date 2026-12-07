package main

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const startToken = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func startDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "owner.token"), []byte(startToken+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestStartReportsADaemonThatEnds(t *testing.T) {
	dir := startDir(t)
	spawn := func(common) (<-chan struct{}, error) {
		os.WriteFile(filepath.Join(dir, "daemon.log"), []byte("starting\n127.0.0.1:4449 is taken\n"), 0o600)
		done := make(chan struct{})
		close(done)
		return done, nil
	}
	var out bytes.Buffer
	err := startAndWait(common{data: dir, port: 4449}, spawn, &out, 5*time.Second)
	if err == nil || !strings.Contains(err.Error(), "127.0.0.1:4449 is taken") || !strings.Contains(err.Error(), "doctor") {
		t.Fatalf("error: %v", err)
	}
	if out.Len() != 0 {
		t.Errorf("printed %q", out.String())
	}
}

// A daemon that stays and never answers: the time runs out, with the log.
func TestStartReportsADaemonThatNeverAnswers(t *testing.T) {
	dir := startDir(t)
	spawn := func(common) (<-chan struct{}, error) {
		os.WriteFile(filepath.Join(dir, "daemon.log"), []byte("opening the database\n"), 0o600)
		return make(chan struct{}), nil
	}
	err := startAndWait(common{data: dir}, spawn, &bytes.Buffer{}, 300*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "opening the database") || !strings.Contains(err.Error(), "does not answer") {
		t.Fatalf("error: %v", err)
	}
}

func TestStartPrintsTheAddressOfADaemonThatAnswers(t *testing.T) {
	dir := startDir(t)
	d := httptest.NewServer(proving(startToken, http.NotFoundHandler()))
	defer d.Close()
	spawn := func(common) (<-chan struct{}, error) {
		go func() {
			time.Sleep(250 * time.Millisecond)
			announce(t, dir, d.URL)
		}()
		return make(chan struct{}), nil
	}
	var out bytes.Buffer
	if err := startAndWait(common{data: dir}, spawn, &out, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	if want := "durablebrowsers runs on " + d.URL + "\n"; out.String() != want {
		t.Errorf("printed %q, want %q", out.String(), want)
	}
}

func TestStartLeavesARunningDaemon(t *testing.T) {
	dir := startDir(t)
	d := httptest.NewServer(proving(startToken, http.NotFoundHandler()))
	defer d.Close()
	announce(t, dir, d.URL)
	spawn := func(common) (<-chan struct{}, error) {
		t.Error("spawned a second daemon")
		return nil, nil
	}
	var out bytes.Buffer
	if err := startAndWait(common{data: dir}, spawn, &out, time.Second); err != nil || !strings.Contains(out.String(), d.URL) {
		t.Errorf("%v %q", err, out.String())
	}
}

func TestDoctorFindsTheDataFolderDaemonOnAnotherPort(t *testing.T) {
	dir := startDir(t)
	mux := http.NewServeMux()
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusUnauthorized) })
	d := httptest.NewServer(proving(startToken, mux))
	defer d.Close()
	announce(t, dir, d.URL)
	rs := runDoctor(context.Background(), common{data: dir, port: freePort(t)}, fakeEnv("/x/chrome", nil))
	p, m := byName(rs, "port"), byName(rs, "mcp")
	if p.Status != statusOK || !strings.Contains(p.Detail, strings.TrimPrefix(d.URL, "http://")) {
		t.Errorf("port: %+v", p)
	}
	if m.Status != statusOK || !strings.Contains(m.Detail, d.URL) {
		t.Errorf("mcp: %+v", m)
	}
}
