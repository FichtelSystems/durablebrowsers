package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"

	"github.com/FichtelSystems/durablebrowsers/internal/api"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

const firstStateMax = 64 << 10

const oneChangeMax = 2 << 10

type stateMsg struct {
	V       int               `json:"v"`
	Type    string            `json:"type"`
	Seq     int64             `json:"seq"`
	State   json.RawMessage   `json:"state"`
	Changes []json.RawMessage `json:"changes"`
	size    int
}

type change struct {
	Kind        string `json:"kind"`
	ID          string `json:"id"`
	WorkspaceID string `json:"workspaceId"`
	Session     json.RawMessage
	Event       json.RawMessage
}

func (c change) sessionID() string {
	if c.Kind == "sessionGone" {
		return c.ID
	}
	var s struct{ ID string }
	_ = json.Unmarshal(c.Session, &s)
	return s.ID
}

func fillSessions(t *testing.T, d *daemon, ws string, n int) []string {
	t.Helper()
	base := store.Now() - int64(n)*1000
	var ids []string
	for i := range n {
		x, err := d.st.CreateSession(store.Session{
			WorkspaceID: ws, Kind: "tab", State: store.StateHibernated, Client: fmt.Sprintf("worker-%d", i), Agent: "claude-code",
			URL: fmt.Sprintf("https://shop.example/admin/orders/%d?tab=details", 10000+i), Title: fmt.Sprintf("Order %d · Shop admin", 10000+i),
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := d.st.Touch(x.ID, base+int64(i)*1000, "browser_click e7", store.Actor{}); err != nil {
			t.Fatal(err)
		}
		if err := d.st.AddEvent(store.Event{WorkspaceID: ws, SessionID: x.ID, Kind: store.EventCall, Actor: "k_x worker", Client: x.Client,
			Agent: "claude-code", Tool: "browser_click", Args: "ref=e7 session=" + x.ID, Text: "https://shop.example", Size: 2120, Millis: 84}); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, x.ID)
	}
	d.srv.Changed()
	return ids
}

func defaultWorkspace(t *testing.T, d *daemon) string {
	t.Helper()
	all, err := d.st.Workspaces()
	if err != nil || len(all) == 0 {
		t.Fatal(err)
	}
	return all[0].ID
}

func next(t *testing.T, c *websocket.Conn) stateMsg {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, data, err := c.Read(ctx)
	if err != nil {
		t.Fatalf("no message: %v", err)
	}
	var m stateMsg
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	m.size = len(data)
	return m
}

func quiet(c *websocket.Conn, d time.Duration) (string, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	_, data, err := c.Read(ctx)
	return string(data), err != nil
}

func changesOf(t *testing.T, m stateMsg) []change {
	t.Helper()
	if m.V != 1 || m.Type != "changes" {
		t.Fatalf("not a change message: v%d %s", m.V, m.Type)
	}
	out := make([]change, len(m.Changes))
	for i, raw := range m.Changes {
		if err := json.Unmarshal(raw, &out[i]); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

func stateSocket(t *testing.T, d *daemon, auth string) *websocket.Conn {
	t.Helper()
	c, _, err := d.socket("/api/v1/state/socket", auth)
	if err != nil {
		t.Fatal(err)
	}
	c.SetReadLimit(1 << 20)
	t.Cleanup(func() { c.CloseNow() })
	return c
}

func TestStateSocketSendsAFirstPageThenChanges(t *testing.T) {
	d := start(t, t.TempDir(), false)
	ws := defaultWorkspace(t, d)
	ids := fillSessions(t, d, ws, 300)
	c := stateSocket(t, d, d.owner.Token())

	first := next(t, c)
	if first.V != 1 || first.Type != "state" || first.Seq != 1 {
		t.Fatalf("the first message: v%d %s seq %d", first.V, first.Type, first.Seq)
	}
	if first.size > firstStateMax {
		t.Errorf("the first message of 300 sessions is %d bytes, more than %d", first.size, firstStateMax)
	}
	var st struct {
		Sessions  []struct{ ID string }
		FirstPage int
		Counts    struct {
			Sessions, Hibernated int
			Workspaces           map[string]struct{ Sessions int }
		}
	}
	if err := json.Unmarshal(first.State, &st); err != nil {
		t.Fatal(err)
	}
	if len(st.Sessions) != api.FirstPage || st.FirstPage != api.FirstPage || st.Counts.Sessions != 300 || st.Counts.Hibernated != 300 || st.Counts.Workspaces[ws].Sessions != 300 {
		t.Fatalf("the first state: %d sessions, page %d, counts %+v", len(st.Sessions), st.FirstPage, st.Counts)
	}
	if st.Sessions[0].ID != ids[299] || st.Sessions[49].ID != ids[250] {
		t.Errorf("the first page is not the newest used: %s … %s", st.Sessions[0].ID, st.Sessions[49].ID)
	}
	t.Logf("the first message of 300 sessions: %d bytes", first.size)

	// One session in the first page changes its page.
	if err := d.st.SetPage(ids[280], "https://shop.example/admin/orders/1", "Order 1"); err != nil {
		t.Fatal(err)
	}
	d.srv.Changed()
	m := next(t, c)
	got := changesOf(t, m)
	if len(got) != 1 || got[0].Kind != "session" || got[0].sessionID() != ids[280] || m.Seq != 2 {
		t.Fatalf("one changed session sent %+v (seq %d)", got, m.Seq)
	}
	if m.size > oneChangeMax {
		t.Errorf("one changed session is %d bytes, more than %d", m.size, oneChangeMax)
	}
	t.Logf("one changed session: %d bytes", m.size)

	// A session outside the first page is sent too: a view that paged holds it.
	if err := d.st.SetPage(ids[3], "https://shop.example/", "Shop"); err != nil {
		t.Fatal(err)
	}
	d.srv.Changed()
	if got := changesOf(t, next(t, c)); len(got) != 1 || got[0].sessionID() != ids[3] {
		t.Fatalf("a change outside the first page: %+v", got)
	}

	if err := d.st.SetState(ids[290], store.StateClosed, "closed by owner"); err != nil {
		t.Fatal(err)
	}
	d.srv.Changed()
	got = changesOf(t, next(t, c))
	kinds := []string{}
	for _, g := range got {
		kinds = append(kinds, g.Kind+":"+g.sessionID())
	}
	want := []string{"sessionGone:" + ids[290], "session:" + ids[249], "counts:"}
	if strings.Join(kinds, " ") != strings.Join(want, " ") {
		t.Errorf("a close in the first page sent %v, want %v", kinds, want)
	}

	// A page that cannot apply a change asks for a whole state.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := c.Write(ctx, websocket.MessageText, []byte(`{"v":1,"type":"resync"}`)); err != nil {
		t.Fatal(err)
	}
	if m := next(t, c); m.Type != "state" || m.Seq != 5 {
		t.Errorf("after a resync: %s seq %d", m.Type, m.Seq)
	}

	d.srv.Changed()
	if data, ok := quiet(c, 400*time.Millisecond); !ok {
		t.Errorf("a change of nothing sent %s", data)
	}
}

func TestOneReadPerChangeForEverySocket(t *testing.T) {
	d := start(t, t.TempDir(), false)
	ws := defaultWorkspace(t, d)
	key := d.key("claude")
	ids := fillSessions(t, d, ws, 20)
	login := d.login()
	socks := []*websocket.Conn{stateSocket(t, d, d.owner.Token()), stateSocket(t, d, login.Value), stateSocket(t, d, key)}
	for _, c := range socks {
		if m := next(t, c); m.Type != "state" {
			t.Fatalf("first: %s", m.Type)
		}
	}
	before := d.srv.StateReads()
	for round := range 3 {
		if err := d.st.SetPage(ids[round], "https://shop.example/"+fmt.Sprint(round), "round"); err != nil {
			t.Fatal(err)
		}
		d.srv.Changed()
		for i, c := range socks {
			// The key's last use may come along for the owners: only the sessions count.
			got := slices.DeleteFunc(changesOf(t, next(t, c)), func(x change) bool { return x.Kind == "keys" })
			if len(got) != 1 || got[0].sessionID() != ids[round] {
				t.Fatalf("socket %d, round %d: %+v", i, round, got)
			}
		}
	}
	if reads := d.srv.StateReads() - before; reads != 3 {
		t.Errorf("3 changes seen by 3 sockets read the store %d times, want 3", reads)
	}
}

// A key's socket never hears of another workspace: not its sessions, not its counts, not the workspace
// itself.
func TestKeySocketSeesItsOwnWorkspaceOnly(t *testing.T) {
	d := start(t, t.TempDir(), false)
	ws := defaultWorkspace(t, d)
	key := d.key("claude")
	other, err := d.st.CreateWorkspace("other", "")
	if err != nil {
		t.Fatal(err)
	}
	mine := fillSessions(t, d, ws, 3)
	theirs := fillSessions(t, d, other.ID, 3)
	keySock := stateSocket(t, d, key)
	owner := stateSocket(t, d, d.owner.Token())

	first := next(t, keySock)
	for _, id := range append(theirs, other.ID, other.Name) {
		if strings.Contains(string(first.State), id) {
			t.Errorf("the key's first state names %s", id)
		}
	}
	next(t, owner)

	// The other workspace changes: a session added, one changed, one closed.
	added := fillSessions(t, d, other.ID, 1)
	if err := d.st.SetPage(theirs[0], "https://other.example/", "Other"); err != nil {
		t.Fatal(err)
	}
	if err := d.st.SetState(theirs[1], store.StateClosed, "closed"); err != nil {
		t.Fatal(err)
	}
	d.srv.Changed()
	if got := changesOf(t, next(t, owner)); len(got) < 3 {
		t.Fatalf("the owner heard %+v", got)
	}
	// Then the key's own: the first message the key hears is that one.
	if err := d.st.SetPage(mine[0], "https://mine.example/", "Mine"); err != nil {
		t.Fatal(err)
	}
	d.srv.Changed()
	m := next(t, keySock)
	raw, _ := json.Marshal(m.Changes)
	for _, id := range append(append(theirs, added...), other.ID) {
		if strings.Contains(string(raw), id) {
			t.Errorf("the key's socket heard of %s: %s", id, raw)
		}
	}
	if got := changesOf(t, m); len(got) != 1 || got[0].sessionID() != mine[0] {
		t.Errorf("the key heard %s", raw)
	}
}

func TestSessionsArePaged(t *testing.T) {
	d := start(t, t.TempDir(), false)
	ws := defaultWorkspace(t, d)
	key := d.key("claude")
	other, err := d.st.CreateWorkspace("other", "")
	if err != nil {
		t.Fatal(err)
	}
	mine := fillSessions(t, d, ws, 120)
	fillSessions(t, d, other.ID, 5)
	if err := d.st.SetState(mine[7], store.StateFailed, "crashed"); err != nil {
		t.Fatal(err)
	}

	type page struct {
		Sessions []struct{ ID, WorkspaceID string }
		Next     string
	}
	walk := func(path, auth string) []string {
		t.Helper()
		var out []string
		cursor := ""
		for range 20 {
			var p page
			sep := "?"
			if strings.Contains(path, "?") {
				sep = "&"
			}
			if code := d.call("GET", path+sep+"limit=50&cursor="+cursor, auth, nil, &p); code != 200 {
				t.Fatalf("GET %s: %d", path, code)
			}
			for _, x := range p.Sessions {
				out = append(out, x.ID)
			}
			if p.Next == "" {
				return out
			}
			cursor = p.Next
		}
		t.Fatal("no last page")
		return nil
	}
	got := walk("/api/v1/workspaces/"+ws+"/sessions", d.owner.Token())
	if len(got) != 120 || got[0] != mine[119] || got[119] != mine[0] {
		t.Fatalf("the workspace's pages: %d sessions, first %v", len(got), got[:1])
	}
	seen := map[string]bool{}
	for _, id := range got {
		if seen[id] {
			t.Errorf("%s twice", id)
		}
		seen[id] = true
	}
	if all := walk("/api/v1/sessions", d.owner.Token()); len(all) != 125 {
		t.Errorf("the owner's pages of every workspace: %d", len(all))
	}
	if keys := walk("/api/v1/sessions", key); len(keys) != 120 {
		t.Errorf("a key's pages: %d sessions, want its own 120", len(keys))
	}
	if code := d.call("GET", "/api/v1/workspaces/"+other.ID+"/sessions", key, nil, nil); code != 404 {
		t.Errorf("a key paging another workspace: %d", code)
	}
	if failed := walk("/api/v1/sessions?state=failed", d.owner.Token()); len(failed) != 1 || failed[0] != mine[7] {
		t.Errorf("the failed sessions: %v", failed)
	}
	for _, q := range []string{"limit=0", "limit=x", "cursor=12", "cursor=x.s_a", "state=closed"} {
		if code := d.call("GET", "/api/v1/sessions?"+q, d.owner.Token(), nil, nil); code != 400 {
			t.Errorf("?%s: %d", q, code)
		}
	}
	var big page
	if code := d.call("GET", "/api/v1/sessions?limit=5000", d.owner.Token(), nil, &big); code != 200 || len(big.Sessions) != 125 {
		t.Errorf("a limit above 200: %d, %d sessions", code, len(big.Sessions))
	}
}

func TestACallsLastEventReachesTheSocket(t *testing.T) {
	d := start(t, t.TempDir(), false)
	var x struct{ ID string }
	if code := d.call("POST", "/api/v1/workspaces/default/sessions", d.owner.Token(), map[string]string{}, &x); code != 201 {
		t.Fatalf("open: %d", code)
	}
	c := stateSocket(t, d, d.owner.Token())
	next(t, c)
	for round := range 5 {
		tool := "browser_snapshot"
		if code := d.call("POST", "/api/v1/sessions/"+x.ID+"/tools/"+tool, d.owner.Token(), map[string]string{}, nil); code != 200 {
			t.Fatalf("call: %d", code)
		}
		var log struct{ Events []struct{ ID, Tool string } }
		d.call("GET", "/api/v1/sessions/"+x.ID+"/events?limit=1", d.owner.Token(), nil, &log)
		if len(log.Events) != 1 || log.Events[0].Tool != tool {
			t.Fatalf("round %d: the log %+v", round, log.Events)
		}
		want, got := log.Events[0].ID, ""
		// next fails after 5 s without a message: a line that never comes.
		for got != want {
			for _, ch := range changesOf(t, next(t, c)) {
				var e struct{ ID string }
				switch ch.Kind {
				case "session":
					var s struct {
						ID        string
						LastEvent *struct{ ID string }
					}
					_ = json.Unmarshal(ch.Session, &s)
					if s.ID == x.ID && s.LastEvent != nil {
						got = s.LastEvent.ID
					}
				case "lastEvent":
					if json.Unmarshal(ch.Event, &e) == nil {
						got = e.ID
					}
				}
			}
		}
	}
}

func TestRevokedKeyEndsItsSocket(t *testing.T) {
	d := start(t, t.TempDir(), false)
	var made struct {
		Key    struct{ ID string }
		Secret string
	}
	if code := d.call("POST", "/api/v1/workspaces/default/keys", d.owner.Token(), map[string]string{"name": "claude"}, &made); code != 201 {
		t.Fatalf("key: %d", code)
	}
	c := stateSocket(t, d, made.Secret)
	next(t, c)
	if code := d.call("DELETE", "/api/v1/keys/"+made.Key.ID, d.owner.Token(), nil, nil); code != 204 {
		t.Fatalf("revoke: %d", code)
	}
	fillSessions(t, d, defaultWorkspace(t, d), 1) // something the key would have seen
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, data, err := c.Read(ctx)
	if websocket.CloseStatus(err) != 4401 {
		t.Errorf("the socket of a revoked key: %v %s", err, data)
	}
	// A socket opened after the revoke is refused.
	if _, code, err := d.socket("/api/v1/state/socket", made.Secret); err == nil || code != 401 {
		t.Errorf("a revoked key's new socket: %d %v", code, err)
	}
}

func TestLongAddressAndTitleAreCut(t *testing.T) {
	d := start(t, t.TempDir(), false)
	ws := defaultWorkspace(t, d)
	ids := fillSessions(t, d, ws, 1)
	long := "https://shop.example/" + strings.Repeat("a", 100_000)
	title := strings.Repeat("ü", 10_000)
	if err := d.st.SetPage(ids[0], long, title); err != nil {
		t.Fatal(err)
	}
	d.srv.Changed()
	var st struct{ Sessions []struct{ URL, Title string } }
	if code := d.call("GET", "/api/v1/state", d.owner.Token(), nil, &st); code != 200 || len(st.Sessions) != 1 {
		t.Fatalf("state: %d", code)
	}
	u, ti := st.Sessions[0].URL, st.Sessions[0].Title
	if len(u) > 2048 || !strings.HasSuffix(u, "…") || !strings.HasPrefix(u, "https://shop.example/aaa") {
		t.Errorf("the address: %d bytes, ends %q", len(u), u[len(u)-8:])
	}
	if len(ti) > 300 || !strings.HasSuffix(ti, "…") || !utf8.ValidString(ti) {
		t.Errorf("the title: %d bytes, valid %v", len(ti), utf8.ValidString(ti))
	}
	c := stateSocket(t, d, d.owner.Token())
	if m := next(t, c); m.size > 8<<10 {
		t.Errorf("the state of one long session: %d bytes", m.size)
	}
}

// A login in a page's address (user:password@) is not in the state that every key of the workspace reads,
// however the row got it.
func TestStateHoldsNoLoginOfAnAddress(t *testing.T) {
	d := start(t, t.TempDir(), false)
	ws := defaultWorkspace(t, d)
	ids := fillSessions(t, d, ws, 1)
	if err := d.st.SetPage(ids[0], "https://name:fakepw-77@wiki.test/a?m=x@y", "Wiki"); err != nil {
		t.Fatal(err)
	}
	d.srv.Changed()
	var st struct{ Sessions []struct{ URL string } }
	if code := d.call("GET", "/api/v1/state", d.owner.Token(), nil, &st); code != 200 || len(st.Sessions) != 1 {
		t.Fatalf("state: %d", code)
	}
	if got := st.Sessions[0].URL; got != "https://wiki.test/a?m=x@y" {
		t.Errorf("the address in the state: %q", got)
	}
	c := stateSocket(t, d, d.owner.Token())
	if m := next(t, c); strings.Contains(string(m.State), "fakepw-77") {
		t.Errorf("the state socket carries the login")
	}
}

func TestFirstPageTieGoesByID(t *testing.T) {
	d := start(t, t.TempDir(), false)
	ws := defaultWorkspace(t, d)
	ids := fillSessions(t, d, ws, api.FirstPage+2)
	// Newest first, ids[2] is 50th and ids[1] 51st: give them one time.
	at := store.Now() - 1_000_000_000
	for _, id := range ids[1:3] {
		if err := d.st.Touch(id, at, "", store.Actor{}); err != nil {
			t.Fatal(err)
		}
	}
	// ids[0] is older still.
	if err := d.st.Touch(ids[0], at-1, "", store.Actor{}); err != nil {
		t.Fatal(err)
	}
	d.srv.Changed()
	first, second := min(ids[1], ids[2]), max(ids[1], ids[2])
	var st struct{ Sessions []struct{ ID string } }
	d.call("GET", "/api/v1/state", d.owner.Token(), nil, &st)
	if len(st.Sessions) != api.FirstPage || st.Sessions[api.FirstPage-1].ID != first {
		t.Fatalf("the 50th of the first page: %v, want %s", st.Sessions[len(st.Sessions)-1], first)
	}
	for _, x := range st.Sessions {
		if x.ID == second {
			t.Errorf("%s is in the first page too", second)
		}
	}
}
