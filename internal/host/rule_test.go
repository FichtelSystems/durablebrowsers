package host_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/page"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

type testRule struct{}

func (testRule) Patterns() []string            { return []string{"file:*"} }
func (testRule) Refused(string, string) string { return "" }

func start(h *host.Host, workspaceID string) error {
	x, err := h.Open(context.Background(), host.OpenRequest{WorkspaceID: workspaceID, KeyID: "k", Client: "c", New: true})
	if err != nil {
		return err
	}
	return h.Do(context.Background(), host.Everywhere(), x.Session.ID, "browser_snapshot", func(context.Context, *page.Page, bool) error { return nil })
}

func TestNoRuleNoBrowser(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	ws, err := st.CreateWorkspace("default", "")
	if err != nil {
		t.Fatal(err)
	}
	launched := 0
	h, err := host.New(host.Config{Store: st, DataDir: dir, Launch: func(string) (host.Browser, error) {
		launched++
		return cdptest.New(), nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Shutdown)
	err = start(h, ws.ID)
	if err == nil || !strings.Contains(err.Error(), "no address rule") || launched != 0 {
		t.Errorf("without a rule: %v, %d browsers launched", err, launched)
	}
}

func TestFailedGuardClosesTheBrowser(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	ws, err := st.CreateWorkspace("default", "")
	if err != nil {
		t.Fatal(err)
	}
	var fb *browser
	var folder string
	h, err := host.New(host.Config{Addresses: testRule{}, Store: st, DataDir: dir, Launch: func(d string) (host.Browser, error) {
		folder = d
		if err := os.MkdirAll(d, 0o700); err != nil {
			return nil, err
		}
		fb = &browser{Browser: cdptest.New(), asked: make(chan closing, 1)}
		fb.Fail["Fetch.enable"] = "no interception here"
		return fb, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Shutdown)
	err = start(h, ws.ID)
	if err == nil || !strings.Contains(err.Error(), "address rule") {
		t.Fatalf("a start with a guard that failed: %v", err)
	}
	select {
	case c := <-fb.asked:
		if c.err != nil || !c.deadline {
			t.Errorf("closed on %+v, want a time of its own", c)
		}
	default:
		t.Error("the browser was not closed")
	}
	for range 200 {
		if _, err := os.Stat(folder); errors.Is(err, os.ErrNotExist) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Errorf("the folder %s is still there", folder)
}
