package host_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/page"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

func TestUploadsGoWithTheBrowser(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	ws, err := st.CreateWorkspace("default", "")
	if err != nil {
		t.Fatal(err)
	}
	launch := func(string) (host.Browser, error) {
		b := cdptest.New()
		b.Kinds[cdptest.NodeLink] = "file"
		return b, nil
	}
	h, err := host.New(host.Config{Addresses: testRule{}, Store: st, DataDir: dir, MaxLive: 4, Launch: launch})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Shutdown()
	o, err := h.Open(context.Background(), host.OpenRequest{WorkspaceID: ws.ID, KeyID: "k_a", Client: "a", Profile: "shop", New: true})
	if err != nil {
		t.Fatal(err)
	}
	err = h.Do(context.Background(), host.Everywhere(), o.ID, "", func(ctx context.Context, p *page.Page, _ bool) error {
		if _, err := p.Snapshot(ctx, page.SnapshotOptions{}); err != nil {
			return err
		}
		_, _, err := p.Upload(ctx, "e3", []page.File{{Name: "a.txt", Data: []byte("x")}})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	session := filepath.Join(dir, "uploads", o.ID)
	if entries, err := os.ReadDir(session); err != nil || len(entries) != 1 {
		t.Fatalf("the session's uploads: %v %v", entries, err)
	}
	if err := h.Close(host.Everywhere(), o.ID, true, "asleep"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(session); os.IsNotExist(err) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the uploads outlived the browser")
		}
		time.Sleep(20 * time.Millisecond)
	}
	h.Shutdown()

	stale := filepath.Join(dir, "uploads", "s_stale", "r")
	if err := os.MkdirAll(stale, 0o700); err != nil {
		t.Fatal(err)
	}
	h2, err := host.New(host.Config{Addresses: testRule{}, Store: st, DataDir: dir, MaxLive: 4, Launch: launch})
	if err != nil {
		t.Fatal(err)
	}
	defer h2.Shutdown()
	if _, err := os.Stat(filepath.Dir(stale)); !os.IsNotExist(err) {
		t.Errorf("a folder of uploads of the last run stayed: %v", err)
	}
}
