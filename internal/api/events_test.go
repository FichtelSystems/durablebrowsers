package api_test

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

// lockedBuffer is a log that two goroutines write.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type eventsOut struct {
	Events []struct {
		ID, SessionID, Kind, Tool, Args, Text, Client, KeyID, Agent string
		Project                                                     *struct{ ID, Path string }
		Size, Millis                                                int64
		Failed                                                      bool
		Rule                                                        string
	}
	Next string
}

func (d *daemon) pages(path, auth string, limit int) (all eventsOut, raw string) {
	d.t.Helper()
	cursor := ""
	for range 1000 {
		var page eventsOut
		var data json.RawMessage
		q := "?limit=" + strconv.Itoa(limit)
		if cursor != "" {
			q += "&cursor=" + cursor
		}
		if code := d.call("GET", path+q, auth, nil, &data); code != 200 {
			d.t.Fatalf("GET %s%s: %d %s", path, q, code, data)
		}
		raw += string(data)
		if err := json.Unmarshal(data, &page); err != nil {
			d.t.Fatal(err)
		}
		all.Events = append(all.Events, page.Events...)
		if page.Next == "" {
			return all, raw
		}
		cursor = page.Next
	}
	d.t.Fatal("paging does not end")
	return
}

// A password typed into a field is in no event, no line of the log and no error, in any of the reads; the
// call itself is there, with its tool, ref, time and the size of its answer.
func TestTheLogNeverHoldsWhatWasTyped(t *testing.T) {
	d := start(t, t.TempDir(), false)
	key := d.key("claude")
	cs := d.client("/mcp", "agent", key, map[string]string{
		"Durable-Client": "worker-1", "Durable-Agent": "claude-code", "Durable-Project": "/home/dw/src/shop",
	})
	const password = "hunter2-correct-horse"

	page := tool(t, cs, false, "browser_navigate", map[string]any{"url": "https://dw:" + password + "@shop.test/start?token=" + password + "#" + password})
	id := sessionOf(t, page)
	tool(t, cs, false, "browser_type", map[string]any{"ref": "e1", "text": password, "submit": true})
	// A refused call whose message could repeat what it was given.
	tool(t, cs, true, "browser_navigate", map[string]any{"url": "dw:" + password + "@shop.test/start"})
	tool(t, cs, false, "browser_navigate", map[string]any{"url": "dw:4711zq9@shop.test/start"})
	tool(t, cs, true, "browser_navigate", map[string]any{"url": "https://dw:" + password + "@shop.test:bad/"})
	tool(t, cs, true, "browser_type", map[string]any{"ref": "e99", "text": password})
	tool(t, cs, true, "browser_navigate", map[string]any{"url": "file:///c:/x?q=" + password})
	tool(t, cs, true, "browser_navigate", map[string]any{"url": "https://" + password + "@localhost:" + d.url[strings.LastIndex(d.url, ":")+1:] + "/"})

	ws := d.state(d.owner.Token()).Workspaces[0].ID
	sessionEvents, raw1 := d.pages("/api/v1/sessions/"+id+"/events", d.owner.Token(), 3)
	workspaceEvents, raw2 := d.pages("/api/v1/workspaces/"+ws+"/events", key, 200)
	if len(sessionEvents.Events) < 4 || len(workspaceEvents.Events) < len(sessionEvents.Events) {
		t.Fatalf("%d events of the session, %d of the workspace", len(sessionEvents.Events), len(workspaceEvents.Events))
	}
	stored, _, err := d.st.EventPage(store.EventQuery{Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	everything := raw1 + raw2 + d.logs.String() + "\n"
	for _, e := range stored {
		everything += strings.Join([]string{e.Actor, e.Text, e.Args, e.Tool, e.Rule, e.Client, e.KeyID}, "\n") + "\n"
	}
	for _, secret := range []string{password, "correct-horse", "4711zq9"} {
		if strings.Contains(everything, secret) {
			t.Errorf("%q is in an event or the log", secret)
		}
	}

	var typed, failed int
	for _, e := range workspaceEvents.Events {
		switch {
		case e.Tool == "browser_type" && !e.Failed:
			typed++
			if e.Args != "ref=e1 submit=•••• text=••••" || e.Client != "worker-1" || e.Agent != "claude-code" || e.Project == nil || e.Project.Path != "/home/dw/src/shop" || e.KeyID == "" {
				t.Errorf("the typing in the log: %+v", e)
			}
			if e.Size == 0 || e.Text != "https://shop.test" {
				t.Errorf("the typing has no answer: %+v", e)
			}
		case e.Failed:
			failed++
		}
	}
	if typed != 1 || failed < 3 {
		t.Errorf("%d typings and %d failures in %+v", typed, failed, sessionEvents.Events)
	}
	for _, e := range sessionEvents.Events {
		if e.Tool == "browser_navigate" && !e.Failed && e.Args != "url=https://shop.test" {
			t.Errorf("the address in the log: %q", e.Args)
		}
	}

	var s struct {
		Sessions []struct {
			ID        string
			LastEvent *struct{ Tool, Text string }
		}
	}
	d.call("GET", "/api/v1/state", d.owner.Token(), nil, &s)
	if len(s.Sessions) != 1 || s.Sessions[0].LastEvent == nil || s.Sessions[0].LastEvent.Tool != "browser_type" {
		t.Errorf("the last event in the state: %+v", s.Sessions)
	}
}

func TestEventsPageOnce(t *testing.T) {
	d := start(t, t.TempDir(), false)
	key := d.key("claude")
	ws := d.state(d.owner.Token()).Workspaces[0]
	other, err := d.st.CreateWorkspace("other", "")
	if err != nil {
		t.Fatal(err)
	}
	p, err := d.st.EnsureProject(ws.ID, "/src/shop", "shop", "")
	if err != nil {
		t.Fatal(err)
	}
	for i := range 500 {
		e := store.Event{WorkspaceID: ws.ID, SessionID: "s_aaaaaa", Kind: store.EventCall, Tool: "browser_click", Text: "n"}
		if i%2 == 0 {
			e.SessionID, e.ProjectID = "s_bbbbbb", p.ID
		}
		if err := d.st.AddEvent(e); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.st.JanitorAct(ws.ID, "", "closedDelete", "deleted s_x: closed 30 d"); err != nil {
		t.Fatal(err)
	}
	if err := d.st.AddEvent(store.Event{WorkspaceID: other.ID, SessionID: "s_cccccc", Kind: store.EventCall, Text: "elsewhere"}); err != nil {
		t.Fatal(err)
	}

	for _, size := range []int{7, 50, 200, 999} {
		all, _ := d.pages("/api/v1/workspaces/"+ws.ID+"/events", d.owner.Token(), size)
		seen := map[string]bool{}
		for i, e := range all.Events {
			if seen[e.ID] {
				t.Fatalf("page size %d: event %s twice", size, e.ID)
			}
			seen[e.ID] = true
			if i > 0 && id(e.ID) >= id(all.Events[i-1].ID) {
				t.Fatalf("page size %d: not newest first at %d", size, i)
			}
		}
		if len(seen) != 501 || all.Events[0].Rule != "closedDelete" {
			t.Errorf("page size %d: %d events, first %+v", size, len(seen), all.Events[0])
		}
	}
	if all, _ := d.pages("/api/v1/projects/"+p.ID+"/events", key, 100); len(all.Events) != 250 {
		t.Errorf("%d events of the project", len(all.Events))
	}
	x, err := d.st.CreateSession(store.Session{WorkspaceID: ws.ID, Kind: store.KindBrowser, State: store.StateLive})
	if err != nil {
		t.Fatal(err)
	}
	if all, _ := d.pages("/api/v1/sessions/"+x.ID+"/events", key, 100); len(all.Events) != 0 {
		t.Errorf("%d events of a session without any", len(all.Events))
	}

	// Who may read.
	for path, want := range map[string]int{
		"/api/v1/workspaces/" + other.ID + "/events":       404,
		"/api/v1/workspaces/" + ws.ID + "/events?limit=0":  400,
		"/api/v1/workspaces/" + ws.ID + "/events?limit=x":  400,
		"/api/v1/workspaces/" + ws.ID + "/events?cursor=x": 400,
		"/api/v1/projects/nope/events":                     404,
		"/api/v1/sessions/nope/events":                     404,
	} {
		if code := d.call("GET", path, key, nil, nil); code != want {
			t.Errorf("GET %s with a key: %d, want %d", path, code, want)
		}
	}
	if code := d.call("GET", "/api/v1/workspaces/"+ws.ID+"/events", "", nil, nil); code != 401 {
		t.Errorf("without a key: %d", code)
	}
	var big eventsOut
	d.call("GET", "/api/v1/workspaces/"+ws.ID+"/events?limit=100000", d.owner.Token(), nil, &big)
	if len(big.Events) != store.MaxEventPage || big.Next == "" {
		t.Errorf("a page of %d events with next %q", len(big.Events), big.Next)
	}
}

func id(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}
