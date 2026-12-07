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

func TestDownloadsGoWithTheBrowser(t *testing.T) {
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
	var fake *cdptest.Browser
	launch := func(string) (host.Browser, error) {
		fake = cdptest.New()
		return fake, nil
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
	var tabs *page.Tabs
	if err := h.Do(context.Background(), host.Everywhere(), o.ID, "", func(ctx context.Context, p *page.Page, _ bool) error {
		tabs = p.Tabs()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	behavior, path := fake.DownloadPath("")
	session := filepath.Join(dir, "sessions", o.ID, "downloads")
	if behavior != "allowAndName" || filepath.Dir(path) != session {
		t.Fatalf("the browser was told %q %q, want a folder in %s", behavior, path, session)
	}
	tab := fake.Tabs()[0]
	fake.StartDownload(tab.ID, cdptest.Download{Name: "r.csv", URL: "https://files.test/r.csv", Data: []byte("a,b")})
	deadline := time.Now().Add(5 * time.Second)
	for len(tabs.Downloads()) != 1 || tabs.Downloads()[0].State != page.DownloadDone {
		if time.Now().After(deadline) {
			t.Fatalf("downloads: %+v", tabs.Downloads())
		}
		time.Sleep(10 * time.Millisecond)
	}
	if entries, err := os.ReadDir(path); err != nil || len(entries) != 1 {
		t.Fatalf("the runtime's folder: %v %v", entries, err)
	}
	if got := fake.Permissions("")["geolocation"]; got != "denied" {
		t.Errorf("geolocation is %q", got)
	}
	if _, err := st.UpdateWorkspace(ws.ID, "", func(string) (string, error) { return `{"permissions":["geolocation"]}`, nil }); err != nil {
		t.Fatal(err)
	}
	if err := h.Do(context.Background(), host.Everywhere(), o.ID, "", func(context.Context, *page.Page, bool) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if got := fake.Permissions("")["geolocation"]; got != "granted" {
		t.Errorf("geolocation after the setting is %q", got)
	}
	if got := fake.Permissions("")["camera"]; got != "denied" {
		t.Errorf("videoCapture is %q", got)
	}

	if err := h.Close(host.Everywhere(), o.ID, true, "asleep"); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(session); os.IsNotExist(err) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the downloads outlived the browser")
		}
		time.Sleep(20 * time.Millisecond)
	}
	h.Shutdown()

	left := filepath.Join(dir, "sessions", o.ID, "downloads", "r_old")
	if err := os.MkdirAll(left, 0o700); err != nil {
		t.Fatal(err)
	}
	h2, err := host.New(host.Config{Addresses: testRule{}, Store: st, DataDir: dir, MaxLive: 4, Launch: launch})
	if err != nil {
		t.Fatal(err)
	}
	defer h2.Shutdown()
	if _, err := os.Stat(left); !os.IsNotExist(err) {
		t.Errorf("a folder of downloads of the last run stayed: %v", err)
	}
}
