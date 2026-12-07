package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/api"
	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/keys"
	"github.com/FichtelSystems/durablebrowsers/internal/mcpserver"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
	"github.com/FichtelSystems/durablebrowsers/internal/tools"
)

// gcDaemon is a daemon on a data folder of its own, with a host on a fake clock, prepared so that the
// janitor has something to do: a session asleep for 8 days, a profile 8 days in the trash with its
// folder, and a session closed 31 days ago.
func gcDaemon(t *testing.T) (dir string, st *store.Store, sleeping, trashed, closed string) {
	t.Helper()
	dir = t.TempDir()
	st, err := store.Open(filepath.Join(dir, "durablebrowsers.db"))
	if err != nil {
		t.Fatal(err)
	}
	owner, err := keys.LoadOwner(dir)
	if err != nil {
		t.Fatal(err)
	}
	ws, err := st.CreateWorkspace("default", "")
	if err != nil {
		t.Fatal(err)
	}
	clock := host.NewFakeClock(time.Now())
	srv := &api.Server{Store: st, Owner: owner, Version: "test", Page: http.NotFoundHandler(), DataDir: dir}
	h, err := host.New(host.Config{Store: st, DataDir: dir, OnChange: srv.Changed, MaxLive: 4, Clock: clock,
		Launch: func(string) (host.Browser, error) { return cdptest.New(), nil }})
	if err != nil {
		t.Fatal(err)
	}
	reg := tools.New(h, st)
	srv.Host, srv.Tools, srv.MCP = h, reg, mcpserver.New(reg, st, "test")
	hs := httptest.NewServer(srv.Handler())
	reg.Self = []string{strings.TrimPrefix(hs.URL, "http://")}
	t.Cleanup(func() { h.Shutdown(); hs.Close(); st.Close() })
	announce(t, dir, hs.URL)

	open := func(profile string) string {
		o, err := h.Open(context.Background(), host.OpenRequest{WorkspaceID: ws.ID, KeyID: "k_a", Client: profile, Profile: profile, New: true})
		if err != nil {
			t.Fatal(err)
		}
		return o.ID
	}
	closed = open("")
	if err := h.Close(host.Everywhere(), closed, false, "done"); err != nil {
		t.Fatal(err)
	}
	clock.Advance(23 * 24 * time.Hour)
	sleeping = open("gitlab")
	if err := h.Close(host.Everywhere(), sleeping, true, "paused"); err != nil {
		t.Fatal(err)
	}
	p, err := st.EnsureProfile(ws.ID, "old")
	if err != nil {
		t.Fatal(err)
	}
	trashed = p.ID
	cookies := filepath.Join(dir, "profiles", p.ID, "Default", "Network", "Cookies")
	if err := os.MkdirAll(filepath.Dir(cookies), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cookies, []byte("kept"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := h.TrashProfile(p.ID, "by the owner"); err != nil {
		t.Fatal(err)
	}
	clock.Advance(8 * 24 * time.Hour)
	return dir, st, sleeping, trashed, closed
}

func tree(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, path)
		if d.IsDir() {
			out[rel+"/"] = ""
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(data)
		out[rel] = hex.EncodeToString(sum[:])
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func rows(t *testing.T, st *store.Store, ids ...string) string {
	t.Helper()
	var b strings.Builder
	for _, id := range ids {
		if x, err := st.Session(id); err == nil {
			b.WriteString(x.ID + " " + x.State + " " + x.Reason + "\n")
		} else if p, err := st.Profile(id); err == nil {
			b.WriteString(p.ID + " trashed " + strconv.FormatInt(p.TrashedAt, 10) + "\n")
		} else {
			b.WriteString(id + " gone\n")
		}
		evs, _ := st.Events(id, 100)
		for _, e := range evs {
			b.WriteString("  " + e.Kind + " " + e.Text + "\n")
		}
	}
	all, _, _ := st.EventPage(store.EventQuery{Limit: store.MaxEventPage})
	b.WriteString(strconv.Itoa(len(all)) + " events\n")
	return b.String()
}

func gcRun(t *testing.T, dir string, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	err := gcCommand(append(args, "--data", dir, "--port", strconv.Itoa(freePort(t))), &out)
	return out.String(), err
}

func TestGCDryRunChangesNothing(t *testing.T) {
	dir, st, sleeping, trashed, closed := gcDaemon(t)
	files, db := tree(t, dir), rows(t, st, sleeping, trashed, closed)

	out, err := gcRun(t, dir, "--dry-run")
	if err != nil {
		t.Fatalf("gc --dry-run: %v", err)
	}
	for _, want := range []string{
		"would take 3 acts",
		"hibernatedClose", "closed " + sleeping + ": hibernated 7d without use",
		"closedDelete", "deleted " + closed + ": closed 30d ago",
		"trashPurge", `purged profile "old" (` + trashed + `): in the trash for 7d`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("gc --dry-run does not say %q:\n%s", want, out)
		}
	}
	after := tree(t, dir)
	if !sameTree(files, after) {
		t.Errorf("the data folder changed:\nbefore %v\nafter  %v", keysOf(files), keysOf(after))
	}
	if got := rows(t, st, sleeping, trashed, closed); got != db {
		t.Errorf("the database changed:\nbefore\n%s\nafter\n%s", db, got)
	}

	var plan struct{ Acts []janitorAct }
	out, err = gcRun(t, dir, "--dry-run", "--json")
	asJSON(t, out, &plan)
	if err != nil || len(plan.Acts) != 3 {
		t.Fatalf("gc --dry-run --json: %v %s", err, out)
	}

	out, err = gcRun(t, dir)
	if err != nil || !strings.Contains(out, "ran: 3 acts") {
		t.Fatalf("gc: %v\n%s", err, out)
	}
	if x, _ := st.Session(sleeping); x.State != store.StateClosed {
		t.Errorf("the sleeping session after gc: %s", x.State)
	}
	if _, err := st.Session(closed); err == nil {
		t.Error("the closed session's record stays after gc")
	}
	if _, err := os.Stat(filepath.Join(dir, "profiles", trashed)); !os.IsNotExist(err) {
		t.Errorf("the trashed profile's folder after gc: %v", err)
	}
	if out, err = gcRun(t, dir, "--dry-run"); err != nil || !strings.Contains(out, "nothing to do") {
		t.Errorf("gc --dry-run after gc: %v %q", err, out)
	}
	if _, err := gcRun(t, dir, "now"); err == nil || !strings.Contains(err.Error(), "usage") {
		t.Errorf("gc with a word: %v", err)
	}
}

func sameTree(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		w, ok := b[k]
		if !ok || (v != w && !strings.HasPrefix(filepath.Base(k), "durablebrowsers.db")) {
			return false
		}
	}
	return true
}

func keysOf(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k, v := range m {
		out = append(out, k+"="+v[:min(8, len(v))])
	}
	sort.Strings(out)
	return out
}

func TestGCRunThatTakesLong(t *testing.T) {
	dir := t.TempDir()
	const token = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	if err := os.WriteFile(filepath.Join(dir, "owner.token"), []byte(token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	release := make(chan struct{})
	srv := httptest.NewServer(proving(token, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
	})))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(release) })
	announce(t, dir, srv.URL)
	was := gcClient
	gcClient = &http.Client{Timeout: 200 * time.Millisecond, Transport: &http.Transport{Proxy: nil}}
	defer func() { gcClient = was }()
	_, err := gcRun(t, dir)
	if err == nil || !strings.Contains(err.Error(), "may still be going on") || strings.Contains(err.Error(), "start `durablebrowsers serve`") {
		t.Errorf("a run that takes long: %v", err)
	}
}
