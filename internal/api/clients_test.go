package api_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/tools"
)

type headers struct {
	key  string
	more map[string]string
}

func (h headers) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+h.key)
	for k, v := range h.more {
		r.Header.Set(k, v)
	}
	return http.DefaultTransport.RoundTrip(r)
}

func (d *daemon) client(path, name, key string, more map[string]string) *mcp.ClientSession {
	d.t.Helper()
	c := mcp.NewClient(&mcp.Implementation{Name: name, Version: "1"}, nil)
	cs, err := c.Connect(context.Background(), &mcp.StreamableClientTransport{
		Endpoint:             d.url + path,
		HTTPClient:           &http.Client{Transport: headers{key, more}},
		DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		d.t.Fatalf("mcp connect: %v", err)
	}
	d.t.Cleanup(func() { cs.Close() })
	return cs
}

func (d *daemon) later(t time.Duration) { d.clock.Advance(t) }

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}

func TestCurrentFor(t *testing.T) {
	d := start(t, t.TempDir(), false)
	key := d.key("claude")
	cs := d.agent(key, "worker-1")

	opened := tool(t, cs, false, "browser_open", map[string]any{"profile": "gitlab", "url": "https://git.test/"})
	id := sessionOf(t, opened)
	if !strings.Contains(firstLine(opened), "new browser") {
		t.Errorf("the first open: %s", firstLine(opened))
	}
	d.later(20 * time.Minute)
	if again := tool(t, cs, false, "browser_navigate", map[string]any{"url": "https://git.test/a"}); sessionOf(t, again) != id || strings.Contains(again, "new browser") {
		t.Errorf("a call within currentFor: %s", firstLine(again))
	}
	// The daemon puts it to sleep, as the idle rule will.
	if err := d.h.Close(host.Everywhere(), id, true, "idle"); err != nil {
		t.Fatal(err)
	}
	d.later(29 * time.Minute)
	woke := tool(t, cs, false, "browser_snapshot", nil)
	if sessionOf(t, woke) != id || !strings.Contains(firstLine(woke), "woke") {
		t.Errorf("a call within currentFor, asleep: %s", firstLine(woke))
	}
	if err := d.h.Close(host.Everywhere(), id, true, "idle"); err != nil {
		t.Fatal(err)
	}

	d.later(31 * time.Minute)
	if got := tool(t, cs, true, "browser_snapshot", nil); !strings.Contains(got, "no browser is open") {
		t.Errorf("a snapshot after currentFor: %s", got)
	}
	fresh := tool(t, cs, false, "browser_navigate", map[string]any{"url": "https://docs.test/"})
	if sessionOf(t, fresh) == id || !strings.Contains(firstLine(fresh), "new browser") || strings.Contains(fresh, "woke") {
		t.Errorf("a call after currentFor: %s", firstLine(fresh))
	}
	for _, x := range d.state(d.owner.Token()).Sessions {
		if x.ID == id && x.State != "hibernated" {
			t.Errorf("the profile's session after currentFor: %s", x.State)
		}
	}
	// Named, it wakes.
	if back := tool(t, cs, false, "browser_open", map[string]any{"profile": "gitlab"}); sessionOf(t, back) != id || !strings.Contains(firstLine(back), "woke") {
		t.Errorf("the profile asked for by name: %s", firstLine(back))
	}

	// browser_close lets go even of a session that only sleeps.
	tool(t, cs, false, "browser_close", map[string]any{"keep": true})
	if next := tool(t, cs, false, "browser_navigate", map[string]any{"url": "https://docs.test/"}); sessionOf(t, next) == id {
		t.Errorf("the call after a close went to the closed one: %s", firstLine(next))
	}
}

func TestAlsoUsedBy(t *testing.T) {
	d := start(t, t.TempDir(), false)
	key := d.key("claude")
	one := d.client("/mcp/c/worker", "claude-code", key, nil)
	two := d.client("/mcp", "other", key, map[string]string{tools.ClientHeader: "worker", tools.AgentHeader: "codex"})

	first := tool(t, one, false, "browser_navigate", map[string]any{"url": "https://shop.test/"})
	if strings.Contains(first, "also used by") {
		t.Errorf("the first call: %s", firstLine(first))
	}
	if again := tool(t, one, false, "browser_snapshot", nil); strings.Contains(again, "also used by") {
		t.Errorf("the same program again: %s", firstLine(again))
	}
	d.later(12 * time.Second)
	got := tool(t, two, false, "browser_snapshot", nil)
	if sessionOf(t, got) != sessionOf(t, first) {
		t.Fatalf("one key and one label have two browsers")
	}
	if !strings.Contains(firstLine(got), "also used by worker (claude-code) 12 s ago") {
		t.Errorf("the second program: %s", firstLine(got))
	}
	d.later(3 * time.Minute)
	if back := tool(t, one, false, "browser_snapshot", nil); !strings.Contains(firstLine(back), "also used by worker (codex) 3 min ago") {
		t.Errorf("the first program after the second: %s", firstLine(back))
	}
	// browser_open says it too.
	d.later(5 * time.Second)
	if opened := tool(t, two, false, "browser_open", nil); !strings.Contains(firstLine(opened), "also used by worker (claude-code) 5 s ago") {
		t.Errorf("browser_open after the other program: %s", firstLine(opened))
	}

	var s struct {
		Sessions []struct{ ID, Client, Agent string }
	}
	d.call("GET", "/api/v1/state", d.owner.Token(), nil, &s)
	if len(s.Sessions) != 1 || s.Sessions[0].Client != "worker" || s.Sessions[0].Agent != "claude-code" {
		t.Errorf("the session in the state: %+v", s.Sessions)
	}
}

func TestProjects(t *testing.T) {
	d := start(t, t.TempDir(), false)
	key := d.key("claude")
	shop := map[string]string{tools.ProjectHeader: `C:\src\shop\`, tools.ProjectRemoteHeader: "https://dw:secret@git.test/team/shop.git", tools.AgentHeader: "claude-code"}
	a := tool(t, d.client("/mcp/c/a", "x", key, shop), false, "browser_open", nil)
	b := tool(t, d.client("/mcp/c/b", "x", key, map[string]string{tools.ProjectHeader: `C:\src\shop`}), false, "browser_navigate", map[string]any{"url": "https://shop.test/"})
	c := tool(t, d.client("/mcp/c/c", "x", key, nil), false, "browser_navigate", map[string]any{"url": "https://shop.test/"})

	type project struct{ ID, Name, Path, Remote string }
	var s struct {
		Sessions []struct {
			ID, Agent string
			Project   *project
		}
	}
	d.call("GET", "/api/v1/state", d.owner.Token(), nil, &s)
	byID := map[string]*project{}
	agents := map[string]string{}
	for _, x := range s.Sessions {
		byID[x.ID], agents[x.ID] = x.Project, x.Agent
	}
	pa, pb := byID[sessionOf(t, a)], byID[sessionOf(t, b)]
	if pa == nil || pa.Path != `C:\src\shop` || pa.Name != "shop" || pa.Remote != "https://git.test/team/shop.git" {
		t.Errorf("the project of the first session: %+v", pa)
	}
	if pb == nil || pa == nil || pb.ID != pa.ID {
		t.Errorf("two sessions from one path have two projects: %+v %+v", pa, pb)
	}
	if byID[sessionOf(t, c)] != nil {
		t.Errorf("a session without a project has one: %+v", byID[sessionOf(t, c)])
	}
	if agents[sessionOf(t, a)] != "claude-code" || agents[sessionOf(t, b)] != "x" {
		t.Errorf("the agents: %v", agents)
	}
}

func TestProjectsHaveBrowsersOfTheirOwn(t *testing.T) {
	d := start(t, t.TempDir(), false)
	key := d.key("claude")
	in := func(path string) map[string]string {
		return map[string]string{tools.ProjectHeader: path, tools.AgentHeader: "claude-code"}
	}
	shop := tool(t, d.client("/mcp/c/claude-code", "claude-code", key, in(`C:\src\shop`)), false, "browser_navigate", map[string]any{"url": "https://shop.test/"})
	docs := tool(t, d.client("/mcp/c/claude-code", "claude-code", key, in(`C:\src\docs`)), false, "browser_navigate", map[string]any{"url": "https://docs.test/"})
	if sessionOf(t, shop) == sessionOf(t, docs) || !strings.Contains(firstLine(docs), "new browser") {
		t.Fatalf("two folders share a browser: %s / %s", firstLine(shop), firstLine(docs))
	}
	// A new connection from the shop's folder, as after a restart of the client.
	again := d.client("/mcp/c/claude-code", "claude-code", key, in(`C:\src\shop`))
	if back := tool(t, again, false, "browser_snapshot", nil); sessionOf(t, back) != sessionOf(t, shop) || strings.Contains(back, "also used by") {
		t.Errorf("the shop's folder again: %s", firstLine(back))
	}

	var s struct {
		Sessions []struct {
			ID      string
			Project *struct{ Name string }
		}
	}
	d.call("GET", "/api/v1/state", d.owner.Token(), nil, &s)
	names := map[string]string{}
	for _, x := range s.Sessions {
		if x.Project != nil {
			names[x.ID] = x.Project.Name
		}
	}
	if len(s.Sessions) != 2 || names[sessionOf(t, shop)] != "shop" || names[sessionOf(t, docs)] != "docs" {
		t.Errorf("the sessions in the state: %v", names)
	}

	took := tool(t, again, false, "browser_open", map[string]any{"session": sessionOf(t, docs)})
	if !strings.Contains(firstLine(took), "taken over from claude-code (in docs)") {
		t.Errorf("the takeover: %s", firstLine(took))
	}
}
