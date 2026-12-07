package api_test

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestRealAddressRules(t *testing.T) {
	d, site, cs := startReal(t, "rules")
	port := d.url[strings.LastIndex(d.url, ":")+1:]
	self := d.url + "/api/v1/state"                          // by its own name
	rebind := "http://rebind.test:" + port + "/api/v1/state" // a name the resolver turns into 127.0.0.1
	to := func(path, address string) string { return site.URL + path + "?to=" + url.QueryEscape(address) }

	dir := t.TempDir()
	report := filepath.Join(dir, "report.html")
	other := filepath.Join(dir, "other.html")
	fileURL := func(p string) string { return "file:///" + filepath.ToSlash(p) }
	if err := os.WriteFile(report, []byte(`<!doctype html><title>Report</title><h1>Report</h1><a href="`+fileURL(other)+`">Other report</a>`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(other, []byte(`<!doctype html><title>Other report</title><h1>Other report</h1>`), 0o600); err != nil {
		t.Fatal(err)
	}

	tool(t, cs, false, "browser_open", map[string]any{"url": site.URL + "/"})
	stopped := func(t *testing.T, answer string) {
		t.Helper()
		if !strings.Contains(answer, "stopped") || !strings.Contains(answer, "durablebrowsers itself") {
			t.Errorf("the answer does not say the request was stopped:\n%.600s", answer)
		}
	}
	waitFor := func(t *testing.T, text string) string {
		t.Helper()
		var all string
		for range 20 {
			snap := tool(t, cs, false, "browser_snapshot", map[string]any{})
			all += snap
			if strings.Contains(snap, text) {
				return all
			}
			time.Sleep(200 * time.Millisecond)
		}
		t.Fatalf("no snapshot has %q:\n%.800s", text, all)
		return ""
	}

	names := map[string]string{self: "by its own name", rebind: "by a name that resolves to it"}
	for _, address := range []string{self, rebind} {
		name := names[address]
		t.Run("redirect "+name, func(t *testing.T) {
			stopped(t, tool(t, cs, true, "browser_navigate", map[string]any{"url": to("/rules/redirect", address)}))
		})
		t.Run("link "+name, func(t *testing.T) {
			page := tool(t, cs, false, "browser_navigate", map[string]any{"url": to("/rules/link", address)})
			stopped(t, tool(t, cs, false, "browser_click", map[string]any{"ref": refIn(t, page, `link "Go there"`)}))
		})
		t.Run("fetch "+name, func(t *testing.T) {
			page := tool(t, cs, false, "browser_navigate", map[string]any{"url": to("/rules/fetch", address)})
			stopped(t, page+waitFor(t, "Failed: TypeError"))
		})
		t.Run("frame "+name, func(t *testing.T) {
			page := tool(t, cs, false, "browser_navigate", map[string]any{"url": to("/rules/frame", address)})
			stopped(t, page+tool(t, cs, false, "browser_snapshot", map[string]any{}))
		})
	}

	// A session with a profile has a browser of its own, with a guard of its own.
	t.Run("a browser of the session's own", func(t *testing.T) {
		own := d.agent(d.secret, "rules-own")
		page := tool(t, own, false, "browser_open", map[string]any{"profile": "rules", "url": to("/rules/fetch", rebind)})
		snap := page
		for i := 0; i < 20 && !strings.Contains(snap, "Failed: TypeError"); i++ {
			time.Sleep(200 * time.Millisecond)
			snap = tool(t, own, false, "browser_snapshot", map[string]any{})
			page += snap
		}
		stopped(t, page)
		tool(t, own, false, "browser_close", map[string]any{})
	})

	// file: is refused by a call, and Chrome lets no page of the web reach it.
	t.Run("file: is refused", func(t *testing.T) {
		if answer := tool(t, cs, true, "browser_navigate", map[string]any{"url": fileURL(report)}); !strings.Contains(answer, "file: addresses are refused") {
			t.Errorf("a call to file: %s", answer)
		}
		if answer := tool(t, cs, true, "browser_navigate", map[string]any{"url": to("/rules/redirect", fileURL(report))}); strings.Contains(answer, "Report") {
			t.Errorf("a redirect to file: opened it: %s", answer)
		}
		page := tool(t, cs, false, "browser_navigate", map[string]any{"url": to("/rules/link", fileURL(report))})
		clicked := tool(t, cs, false, "browser_click", map[string]any{"ref": refIn(t, page, `link "Go there"`)})
		if strings.Contains(clicked, "Report") {
			t.Errorf("a link to file: opened it: %s", clicked)
		}
		page = tool(t, cs, false, "browser_navigate", map[string]any{"url": to("/rules/fetch", fileURL(report))})
		if snap := waitFor(t, "Failed: TypeError"); strings.Contains(page+snap, "Answered") {
			t.Errorf("a fetch of file: was answered: %s", snap)
		}
		page = tool(t, cs, false, "browser_navigate", map[string]any{"url": to("/rules/frame", fileURL(report))})
		if snap := tool(t, cs, false, "browser_snapshot", map[string]any{}); strings.Contains(page+snap, `heading "Report"`) {
			t.Errorf("a frame of file: shows it: %s", snap)
		}
	})

	t.Run("file: with the setting", func(t *testing.T) {
		ws, err := d.st.Workspace("default")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := d.st.UpdateWorkspace(ws.ID, "", func(string) (string, error) { return `{"allowSchemes":["file"]}`, nil }); err != nil {
			t.Fatal(err)
		}
		page := tool(t, cs, false, "browser_navigate", map[string]any{"url": fileURL(report)})
		if !strings.Contains(page, `heading "Report"`) {
			t.Fatalf("file: did not open with the setting:\n%s", page)
		}
		clicked := tool(t, cs, false, "browser_click", map[string]any{"ref": refIn(t, page, `link "Other report"`)})
		if !strings.Contains(clicked, `heading "Other report"`) || strings.Contains(clicked, "stopped") {
			t.Errorf("a link from file: to file: with the setting:\n%s", clicked)
		}

		page = tool(t, cs, false, "browser_navigate", map[string]any{"url": fileURL(report)})
		if _, err := d.st.UpdateWorkspace(ws.ID, "", func(string) (string, error) { return `{}`, nil }); err != nil {
			t.Fatal(err)
		}
		clicked = tool(t, cs, false, "browser_click", map[string]any{"ref": refIn(t, page, `link "Other report"`)})
		if strings.Contains(clicked, `heading "Other report"`) || !strings.Contains(clicked, "stopped 1 request: file: addresses are refused") {
			t.Errorf("a link from file: to file: after the setting went:\n%s", clicked)
		}
	})

	none := func(t *testing.T) {
		t.Helper()
		if got := d.takeBrowserRequests(); len(got) != 0 {
			t.Errorf("a browser reached the daemon: %q", got)
		}
	}
	ways := []struct {
		name string
		do   func(t *testing.T, address string)
	}{
		{"worker", func(t *testing.T, address string) {
			tool(t, cs, false, "browser_navigate", map[string]any{"url": to("/rules/worker", address)})
			waitFor(t, "Worker ")
		}},
		{"service worker", func(t *testing.T, address string) {
			tool(t, cs, false, "browser_navigate", map[string]any{"url": to("/rules/sw", address)})
			waitFor(t, "Worker ")
		}},
		{"beacon", func(t *testing.T, address string) {
			tool(t, cs, false, "browser_navigate", map[string]any{"url": to("/rules/beacon", address)})
			waitFor(t, "Beacon queued true")
			time.Sleep(time.Second)
		}},
		{"ping", func(t *testing.T, address string) {
			page := tool(t, cs, false, "browser_navigate", map[string]any{"url": to("/rules/ping", address)})
			tool(t, cs, false, "browser_click", map[string]any{"ref": refIn(t, page, `link "Go and ping"`)})
			time.Sleep(time.Second)
		}},
		{"prefetch", func(t *testing.T, address string) {
			tool(t, cs, false, "browser_navigate", map[string]any{"url": to("/rules/prefetch", address)})
			time.Sleep(time.Second)
		}},
		{"report-uri", func(t *testing.T, address string) {
			tool(t, cs, false, "browser_navigate", map[string]any{"url": to("/rules/report", address)})
			time.Sleep(time.Second)
		}},
	}
	for i, way := range ways {
		collect := fmt.Sprintf("%s/rules/collect/%d", site.URL, i)
		t.Run(way.name+" reaches the site", func(t *testing.T) {
			way.do(t, collect)
			hit := fmt.Sprintf("/rules/collect/%d", i)
			for end := time.Now().Add(2 * time.Second); !slices.Contains(site.Hits(), hit) && time.Now().Before(end); {
				time.Sleep(100 * time.Millisecond)
			}
			if !slices.Contains(site.Hits(), hit) {
				page := tool(t, cs, false, "browser_snapshot", map[string]any{})
				t.Errorf("the site received nothing: %q; the page:\n%.600s", site.Hits(), page)
			}
		})
		for _, address := range []string{self, rebind} {
			t.Run(way.name+" "+names[address], func(t *testing.T) {
				way.do(t, address)
				none(t)
			})
		}
	}
	for _, address := range []string{self, rebind} {
		t.Run("socket "+names[address], func(t *testing.T) {
			ws := strings.Replace(strings.TrimSuffix(address, "/api/v1/state"), "http", "ws", 1) + "/api/v1/state/socket"
			tool(t, cs, false, "browser_navigate", map[string]any{"url": to("/rules/socket", ws)})
			waitFor(t, "Socket closed")
			// Fetch does not see a socket: its handshake reaches the daemon, whose guard refuses it, by its Host or by
			// its Origin.
			got := d.takeBrowserRequests()
			if len(got) != 1 || !strings.HasPrefix(got[0], "GET /api/v1/state/socket ") || !strings.HasSuffix(got[0], "-> 403") {
				t.Errorf("the socket's handshake: %q", got)
			}
		})
	}

	for _, address := range []string{self, rebind} {
		t.Run("pop-up "+names[address], func(t *testing.T) {
			page := tool(t, cs, false, "browser_navigate", map[string]any{"url": to("/rules/popup", address)})
			time.Sleep(500 * time.Millisecond)
			stopped(t, page+tool(t, cs, false, "browser_snapshot", map[string]any{}))
		})
	}

	none(t)
}
