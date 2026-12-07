package api_test

import (
	"fmt"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

func TestRealHostRules(t *testing.T) {
	d, site, cs := startReal(t, "hostrules")
	u, err := url.Parse(site.URL)
	if err != nil {
		t.Fatal(err)
	}
	port := u.Port()
	allowed := site.URL                   // 127.0.0.1:<port>
	other := "http://rebind.test:" + port // the same site by another host
	to := func(base, path, address string) string { return base + path + "?to=" + url.QueryEscape(address) }
	ws, err := d.st.Workspace("default")
	if err != nil {
		t.Fatal(err)
	}
	set := func(settings string) {
		t.Helper()
		if _, err := d.st.UpdateWorkspace(ws.ID, "", func(string) (string, error) { return settings, nil }); err != nil {
			t.Fatal(err)
		}
	}
	waitFor := func(t *testing.T, text string) string {
		t.Helper()
		var all string
		for range 25 {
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
	notAllowed := "not on the workspace's allowed list"
	stopped := func(t *testing.T, answer string) {
		t.Helper()
		if !strings.Contains(answer, "stopped") || !strings.Contains(answer, notAllowed) {
			t.Errorf("the answer does not say the request was stopped by the allowed list:\n%.600s", answer)
		}
	}

	set(`{"addresses":{"allowedHosts":["127.0.0.1:` + port + `"]}}`)
	tool(t, cs, false, "browser_open", map[string]any{"url": allowed + "/"})
	d.takeBrowserRequests()

	// The controls: the allowed host's own script, picture and fetch work.
	t.Run("the allowed host works", func(t *testing.T) {
		tool(t, cs, false, "browser_navigate", map[string]any{"url": to(allowed, "/rules/script", allowed+"/rules/hello.js")})
		waitFor(t, "Script ran")
		tool(t, cs, false, "browser_navigate", map[string]any{"url": to(allowed, "/rules/image", allowed+"/rules/dot.png")})
		waitFor(t, "Picture shown")
		tool(t, cs, false, "browser_navigate", map[string]any{"url": to(allowed, "/rules/fetch", allowed+"/rules/collect/0")})
		waitFor(t, "Answered: collected")
	})
	t.Run("redirect", func(t *testing.T) {
		stopped(t, tool(t, cs, true, "browser_navigate", map[string]any{"url": to(allowed, "/rules/redirect", other+"/rules/collect/1")}))
	})
	t.Run("link", func(t *testing.T) {
		page := tool(t, cs, false, "browser_navigate", map[string]any{"url": to(allowed, "/rules/link", other+"/rules/collect/2")})
		stopped(t, tool(t, cs, false, "browser_click", map[string]any{"ref": refIn(t, page, `link "Go there"`)}))
	})
	t.Run("script", func(t *testing.T) {
		page := tool(t, cs, false, "browser_navigate", map[string]any{"url": to(allowed, "/rules/script", other+"/rules/hello.js")})
		stopped(t, page+waitFor(t, "Script failed"))
	})
	t.Run("picture", func(t *testing.T) {
		page := tool(t, cs, false, "browser_navigate", map[string]any{"url": to(allowed, "/rules/image", other+"/rules/dot.png")})
		stopped(t, page+waitFor(t, "Picture failed"))
	})
	t.Run("fetch", func(t *testing.T) {
		page := tool(t, cs, false, "browser_navigate", map[string]any{"url": to(allowed, "/rules/fetch", other+"/rules/collect/3")})
		stopped(t, page+waitFor(t, "Failed: TypeError"))
	})
	t.Run("frame", func(t *testing.T) {
		page := tool(t, cs, false, "browser_navigate", map[string]any{"url": to(allowed, "/rules/frame", other+"/rules/collect/4")})
		stopped(t, page+tool(t, cs, false, "browser_snapshot", map[string]any{}))
	})
	t.Run("web socket", func(t *testing.T) {
		tool(t, cs, false, "browser_navigate", map[string]any{"url": to(allowed, "/rules/socket", "ws://rebind.test:"+port+"/rules/ws")})
		waitFor(t, "Socket ")
		deadline := time.Now().Add(3 * time.Second)
		for !slices.Contains(site.Hits(), "/rules/ws") && time.Now().Before(deadline) {
			time.Sleep(100 * time.Millisecond)
		}
		if !slices.Contains(site.Hits(), "/rules/ws") {
			t.Errorf("the socket to the other host did not reach the site: the rules now see web sockets, update the documentation: %q", site.Hits())
		}
	})

	// None of the stopped requests reached the site: only the control's own.
	hits := site.Hits()
	for i := 1; i <= 4; i++ {
		if slices.Contains(hits, fmt.Sprintf("/rules/collect/%d", i)) {
			t.Errorf("the site received /rules/collect/%d from the other host: %q", i, hits)
		}
	}
	if countOf(hits, "/rules/hello.js") != 1 {
		t.Errorf("the script of the other host reached the site: %q", hits)
	}
	if countOf(hits, "/rules/dot.png") != 1 {
		t.Errorf("the picture of the other host reached the site: %q", hits)
	}
	if !slices.Contains(hits, "/rules/collect/0") {
		t.Errorf("the allowed fetch did not reach the site: %q", hits)
	}

	// The log has the host and the reason, nothing of the address.
	events, _, err := d.st.EventPage(store.EventQuery{WorkspaceID: ws.ID, Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, e := range events {
		if e.Kind != store.EventStopped {
			continue
		}
		found++
		if !strings.Contains(e.Text, "(rebind.test:"+port+")") || strings.Contains(e.Text, "collect") || strings.Contains(e.Text, "hello") || strings.Contains(e.Text, "?to") {
			t.Errorf("a line of a stopped request: %q", e.Text)
		}
	}
	if found == 0 {
		t.Error("no line of the log says a request was stopped")
	}

	// The rules change under the running session: the next request meets them.
	t.Run("a change holds for the next request", func(t *testing.T) {
		set(`{}`)
		tool(t, cs, false, "browser_navigate", map[string]any{"url": to(allowed, "/rules/script", other+"/rules/hello.js")})
		waitFor(t, "Script ran")
		set(`{"addresses":{"blockedHosts":["rebind.test"]}}`)
		page := tool(t, cs, false, "browser_navigate", map[string]any{"url": to(allowed, "/rules/script", other+"/rules/hello.js")})
		if all := page + waitFor(t, "Script failed"); !strings.Contains(all, "blocked list") {
			t.Errorf("a blocked host:\n%.600s", all)
		}
		set(`{"addresses":{"allowPrivate":false}}`)
		if answer := tool(t, cs, true, "browser_navigate", map[string]any{"url": allowed + "/"}); !strings.Contains(answer, "allowPrivate") {
			t.Errorf("a private address without the switch:\n%.400s", answer)
		}
	})
}

func countOf(list []string, s string) int {
	n := 0
	for _, x := range list {
		if x == s {
			n++
		}
	}
	return n
}
