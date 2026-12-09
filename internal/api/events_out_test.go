package api_test

import (
	"bufio"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

type sse struct{ id, data, comment string }

func (d *daemon) stream(auth, lastID, query string) (*http.Response, <-chan sse) {
	d.t.Helper()
	req, _ := http.NewRequest("GET", d.url+"/api/v1/events"+query, nil)
	req.Header.Set("Authorization", "Bearer "+auth)
	if lastID != "" {
		req.Header.Set("Last-Event-ID", lastID)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		d.t.Fatal(err)
	}
	// Before the daemon stops: its server waits for every open request.
	d.t.Cleanup(func() { res.Body.Close() })
	out := make(chan sse, 1024)
	go func() {
		defer close(out)
		sc := bufio.NewScanner(res.Body)
		sc.Buffer(make([]byte, 1<<20), 1<<20)
		var cur sse
		seen := false
		for sc.Scan() {
			line := sc.Text()
			switch {
			case line == "":
				if seen {
					out <- cur
				}
				cur, seen = sse{}, false
			case strings.HasPrefix(line, ":"):
				out <- sse{comment: strings.TrimSpace(line[1:])}
			case strings.HasPrefix(line, "id: "):
				cur.id, seen = line[4:], true
			case strings.HasPrefix(line, "data: "):
				cur.data, seen = line[6:], true
			}
		}
	}()
	return res, out
}

type streamEvent struct {
	ID, Type, State, Item, Kind, WorkspaceID, SessionID, Text, Rule string
}

func decodeEvent(t *testing.T, data string) streamEvent {
	t.Helper()
	var e streamEvent
	if err := json.Unmarshal([]byte(data), &e); err != nil {
		t.Fatalf("%v: %s", err, data)
	}
	return e
}

func readUntil(t *testing.T, recs <-chan sse, last int64) []streamEvent {
	t.Helper()
	var got []streamEvent
	deadline := time.After(10 * time.Second)
	for {
		select {
		case r, ok := <-recs:
			if !ok {
				t.Fatalf("the stream ended after %d events, before %d", len(got), last)
			}
			if r.data == "" {
				continue
			}
			e := decodeEvent(t, r.data)
			if e.ID != r.id {
				t.Fatalf("the SSE id %s is not the event's %s", r.id, e.ID)
			}
			got = append(got, e)
			if n, _ := strconv.ParseInt(e.ID, 10, 64); n >= last {
				return got
			}
		case <-deadline:
			t.Fatalf("no event %d within 10 s; got %d", last, len(got))
		}
	}
}

func (d *daemon) addEvent(ws string, e store.Event) int64 {
	d.t.Helper()
	e.WorkspaceID = ws
	if e.Kind == "" {
		e.Kind = store.EventCall
		e.Tool = "browser_click"
	}
	if err := d.st.AddEvent(e); err != nil {
		d.t.Fatal(err)
	}
	d.srv.Changed()
	id, _ := d.st.LastEventID()
	return id
}

func (d *daemon) wsID(name string) string {
	d.t.Helper()
	ws, err := d.st.Workspace(name)
	if err != nil {
		d.t.Fatal(err)
	}
	return ws.ID
}

func TestStreamReconnectMissesNothing(t *testing.T) {
	d := start(t, t.TempDir(), false)
	d.srv.SetStreamTiming(time.Hour, time.Hour, 20*time.Millisecond)
	ws := d.wsID("default")
	from, _ := d.st.LastEventID()

	const n = 600
	written := make(chan struct{})
	go func() {
		defer close(written)
		for i := range n {
			if err := d.st.AddEvent(store.Event{WorkspaceID: ws, Kind: store.EventCall, Tool: "browser_click"}); err != nil {
				t.Error(err)
				return
			}
			if i%10 == 0 {
				d.srv.Changed()
				time.Sleep(time.Millisecond)
			}
		}
	}()

	var got []int64
	last := strconv.FormatInt(from, 10)
	deadline := time.Now().Add(30 * time.Second)
	for len(got) < n && time.Now().Before(deadline) {
		res, recs := d.stream(d.owner.Token(), last, "")
		taken := 0
		for r := range recs {
			if r.data == "" {
				continue
			}
			e := decodeEvent(t, r.data)
			id, _ := strconv.ParseInt(e.ID, 10, 64)
			got = append(got, id)
			last = e.ID
			if taken++; taken == 37 || len(got) == n {
				break // went away in the middle
			}
		}
		res.Body.Close()
	}
	<-written
	var want []int64
	for cursor := from; ; {
		page, err := d.st.EventsAfter(cursor, nil, 200)
		if err != nil {
			t.Fatal(err)
		}
		if len(page) == 0 {
			break
		}
		for _, e := range page {
			want = append(want, e.ID)
			cursor = e.ID
		}
	}
	if len(got) != len(want) || len(want) != n {
		t.Fatalf("got %d events, the log has %d, %d were written", len(got), len(want), n)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("event %d is %d, want %d", i, got[i], want[i])
		}
	}
}

func TestStreamScope(t *testing.T) {
	d := start(t, t.TempDir(), false)
	d.srv.SetStreamTiming(time.Hour, time.Hour, 20*time.Millisecond)
	app := d.appKey("softpipe", nil)
	home := d.workspace(app.Secret, "apphome").ID
	def := d.wsID("default")
	key := d.key("agent")
	_, ownerRecs := d.stream(d.owner.Token(), "", "?cursor=0")
	_, appRecs := d.stream(app.Secret, "", "?cursor=0")
	_, keyRecs := d.stream(key, "", "?cursor=0")
	var lastA, lastB int64
	for range 3 {
		lastA = d.addEvent(home, store.Event{})
		lastB = d.addEvent(def, store.Event{})
	}
	lastA = d.addEvent(home, store.Event{Kind: store.EventJanitor, Rule: "trashPurge", Text: "purged p_x"})
	check := func(name string, got []streamEvent, ws string, n int) {
		t.Helper()
		calls := 0
		for _, e := range got {
			if e.Type == "action.done" {
				calls++
			}
			if e.WorkspaceID != ws {
				t.Errorf("%s got an event of %s: %+v", name, e.WorkspaceID, e)
			}
		}
		if calls != n {
			t.Errorf("%s got %d calls, want %d", name, calls, n)
		}
	}
	appGot := readUntil(t, appRecs, lastA)
	check("the app", appGot, home, 3)
	if e := appGot[len(appGot)-1]; e.Type != "janitor.acted" || e.Rule != "trashPurge" {
		t.Errorf("the janitor's act: %+v", e)
	}
	check("the workspace key", readUntil(t, keyRecs, lastB), def, 3)
	all := readUntil(t, ownerRecs, lastA)
	if len(all) < 7 {
		t.Errorf("the owner got %d events", len(all))
	}
}

func TestStreamHeartbeatLifeAndRevoke(t *testing.T) {
	d := start(t, t.TempDir(), false)
	d.srv.SetStreamTiming(30*time.Millisecond, 500*time.Millisecond, 20*time.Millisecond)
	res, recs := d.stream(d.owner.Token(), "", "")
	if ct := res.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Errorf("content type %q", ct)
	}
	first, pings := sse{}, 0
	began := time.Now()
	for r := range recs {
		if first == (sse{}) {
			first = r
		}
		if r.comment == "ping" {
			pings++
		}
	}
	if took := time.Since(began); took > 5*time.Second {
		t.Errorf("the stream lasted %v", took)
	}
	if pings == 0 {
		t.Error("no heartbeat")
	}
	if want, _ := d.st.LastEventID(); first.id != strconv.FormatInt(want, 10) || first.data != "" {
		t.Errorf("the first record is the cursor alone: %+v (newest %d)", first, want)
	}

	d.srv.SetStreamTiming(time.Hour, time.Hour, 20*time.Millisecond)
	var k struct {
		Key    struct{ ID string }
		Secret string
	}
	d.call("POST", "/api/v1/workspaces/default/keys", d.owner.Token(), map[string]string{"name": "gone"}, &k)
	_, recs = d.stream(k.Secret, "", "")
	<-recs // the cursor
	if code := d.call("DELETE", "/api/v1/keys/"+k.Key.ID, d.owner.Token(), nil, nil); code != 204 {
		t.Fatalf("revoke: %d", code)
	}
	select {
	case <-drain(recs):
	case <-time.After(5 * time.Second):
		t.Error("the stream of a revoked key did not end")
	}
}

func drain(recs <-chan sse) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		for range recs {
		}
		close(done)
	}()
	return done
}

// A stream takes types, and refuses a cursor or a type it does not know.
func TestStreamTypesAndBadInput(t *testing.T) {
	d := start(t, t.TempDir(), false)
	d.srv.SetStreamTiming(time.Hour, time.Hour, 20*time.Millisecond)
	for _, q := range []string{"?cursor=-1", "?cursor=x", "?types=nope", "?types=action.done,"} {
		req, _ := http.NewRequest("GET", d.url+"/api/v1/events"+q, nil)
		req.Header.Set("Authorization", "Bearer "+d.owner.Token())
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 400 {
			t.Errorf("%s: %d", q, res.StatusCode)
		}
	}
	ws := d.wsID("default")
	_, recs := d.stream(d.owner.Token(), "", "?types=session.state,needsyou.raised")
	<-recs
	d.addEvent(ws, store.Event{})
	d.addEvent(ws, store.Event{Kind: store.EventLifecycle, SessionID: "s_a", Text: "hibernated: idle"})
	d.addEvent(ws, store.Event{Kind: store.EventLifecycle, SessionID: "s_a", Text: "opened by owner"})
	last := d.addEvent(ws, store.Event{Kind: store.EventNeedsYou, Item: "q_disk_" + ws, Text: "retention.diskQuota reached: 2GB of 1GB"})
	got := readUntil(t, recs, last)
	if len(got) != 2 || got[0].Type != "session.state" || got[0].State != "hibernated" || got[1].Type != "needsyou.raised" || got[1].Item != "q_disk_"+ws {
		t.Errorf("%+v", got)
	}
}

type receiver struct {
	*httptest.Server
	mu     sync.Mutex
	got    []http.Header
	bodies [][]byte
	answer func(w http.ResponseWriter)
}

func newReceiver(t *testing.T) *receiver {
	rc := &receiver{answer: func(w http.ResponseWriter) { w.WriteHeader(204) }}
	rc.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		rc.mu.Lock()
		rc.got = append(rc.got, r.Header.Clone())
		rc.bodies = append(rc.bodies, body)
		answer := rc.answer
		rc.mu.Unlock()
		answer(w)
	}))
	t.Cleanup(rc.Close)
	return rc
}

func (rc *receiver) sends() ([]http.Header, [][]byte) {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	return append([]http.Header(nil), rc.got...), append([][]byte(nil), rc.bodies...)
}

func (rc *receiver) setAnswer(f func(w http.ResponseWriter)) {
	rc.mu.Lock()
	rc.answer = f
	rc.mu.Unlock()
}

// verify checks a send's signature as a receiver in any language would: HMAC-SHA256 under the SHA-256 of the
// secret, over the domain, the time, a dot and the body.
func verify(secret, header string, body []byte) bool {
	var at, sig string
	for _, part := range strings.Split(header, ",") {
		k, v, _ := strings.Cut(part, "=")
		switch k {
		case "t":
			at = v
		case "v1":
			sig = v
		}
	}
	key := sha256.Sum256([]byte(secret))
	m := hmac.New(sha256.New, key[:])
	m.Write([]byte("durablebrowsers webhook v1\x00" + at + "."))
	m.Write(body)
	want := hex.EncodeToString(m.Sum(nil))
	return at != "" && hmac.Equal([]byte(sig), []byte(want))
}

func (d *daemon) run() {
	d.startRun()
}

func (d *daemon) startRun() func() {
	ctx, cancel := context.WithCancel(context.Background())
	done := d.srv.Start(ctx)
	stop := func() { cancel(); <-done }
	d.t.Cleanup(stop)
	return stop
}

type webhookOut struct {
	Webhook struct {
		ID, URL, Cursor, LastError, CreatedBy string
		Failures                              int
		PausedAt                              int64
	}
	Secret string
}

func (d *daemon) allowPrivate(ws string, allow bool) {
	d.t.Helper()
	if code := d.call("PATCH", "/api/v1/workspaces/"+ws, d.owner.Token(), map[string]any{"settings": map[string]any{"webhooks": map[string]any{"allowPrivate": allow}}}, nil); code != 200 {
		d.t.Fatalf("allowPrivate: %d", code)
	}
}

func (d *daemon) hook(auth, ws, url string) webhookOut {
	d.t.Helper()
	var out webhookOut
	if code := d.call("POST", "/api/v1/workspaces/"+ws+"/webhooks", auth, map[string]any{"url": url}, &out); code != 201 {
		d.t.Fatalf("a webhook to %s: %d", url, code)
	}
	return out
}

func (d *daemon) hookState(ws, id string) (out struct {
	ID, Cursor, LastError string
	Failures              int
	PausedAt              int64
}) {
	d.t.Helper()
	var list struct {
		Webhooks []struct {
			ID, Cursor, LastError string
			Failures              int
			PausedAt              int64
		}
	}
	d.call("GET", "/api/v1/workspaces/"+ws+"/webhooks", d.owner.Token(), nil, &list)
	for _, h := range list.Webhooks {
		if h.ID == id {
			out = h
		}
	}
	return out
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("%s: not within 10 s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// A webhook gets its workspace's events in order, signed with its secret, which the receiver checks; the
// secret is shown once.
func TestWebhookSignedAndDelivered(t *testing.T) {
	d := start(t, t.TempDir(), false)
	d.srv.SetStreamTiming(time.Hour, time.Hour, 20*time.Millisecond)
	d.allowPrivate("default", true)
	rc := newReceiver(t)
	h := d.hook(d.owner.Token(), "default", rc.URL+"/hook?token=abc#frag")
	if !strings.HasPrefix(h.Secret, "dbw_") || h.Webhook.URL != rc.URL+"/hook?token=abc" || h.Webhook.CreatedBy != "" {
		t.Fatalf("%+v", h)
	}
	d.run()
	ws := d.wsID("default")
	var ids []string
	for range 3 {
		ids = append(ids, strconv.FormatInt(d.addEvent(ws, store.Event{Args: "ref=e1"}), 10))
	}
	var got []string
	waitFor(t, "three events", func() bool {
		heads, bodies := rc.sends()
		got = nil
		for i, b := range bodies {
			if !verify(h.Secret, heads[i].Get("Durable-Signature"), b) {
				t.Fatalf("send %d does not check: %s %s", i, heads[i].Get("Durable-Signature"), b)
			}
			if heads[i].Get("Durable-Webhook") != h.Webhook.ID {
				t.Errorf("Durable-Webhook %q", heads[i].Get("Durable-Webhook"))
			}
			var in struct {
				Webhook, WorkspaceID string
				Events               []streamEvent
			}
			if err := json.Unmarshal(b, &in); err != nil || in.Webhook != h.Webhook.ID || in.WorkspaceID != ws {
				t.Fatalf("%v %s", err, b)
			}
			for _, e := range in.Events {
				got = append(got, e.ID)
				if e.Type != "action.done" {
					t.Errorf("%+v", e)
				}
			}
		}
		return len(got) >= 3
	})
	if strings.Join(got, ",") != strings.Join(ids, ",") {
		t.Errorf("got %v, want %v", got, ids)
	}
	_, bodies := rc.sends()
	for _, b := range bodies {
		if strings.Contains(string(b), h.Secret) || strings.Contains(string(b), strings.Split(h.Secret, "_")[2]) {
			t.Error("a send holds the secret")
		}
	}
	waitFor(t, "the cursor", func() bool { return d.hookState("default", h.Webhook.ID).Cursor == ids[2] })
	var raw map[string]any
	d.call("GET", "/api/v1/workspaces/default/webhooks", d.owner.Token(), nil, &raw)
	if data, _ := json.Marshal(raw); strings.Contains(string(data), "secret") || strings.Contains(string(data), "dbw_") {
		t.Errorf("the list shows a secret: %s", data)
	}

	var test struct {
		OK    bool
		Error string
	}
	if code := d.call("POST", "/api/v1/webhooks/"+h.Webhook.ID+"/test", d.owner.Token(), nil, &test); code != 200 || !test.OK {
		t.Fatalf("test: %d %+v", code, test)
	}
	heads, bodies := rc.sends()
	last := bodies[len(bodies)-1]
	if !strings.Contains(string(last), `"type":"webhook.test"`) || !verify(h.Secret, heads[len(heads)-1].Get("Durable-Signature"), last) {
		t.Errorf("the test send: %s", last)
	}
	if code := d.call("DELETE", "/api/v1/webhooks/"+h.Webhook.ID, d.owner.Token(), nil, nil); code != 204 {
		t.Errorf("delete: %d", code)
	}
	if code := d.call("POST", "/api/v1/webhooks/"+h.Webhook.ID+"/test", d.owner.Token(), nil, nil); code != 404 {
		t.Errorf("test of a deleted webhook: %d", code)
	}
}

func TestWebhookRetriesAndPauses(t *testing.T) {
	d := start(t, t.TempDir(), false)
	d.srv.SetStreamTiming(time.Hour, time.Hour, 20*time.Millisecond)
	d.srv.SetRetries(20*time.Millisecond, 3)
	d.allowPrivate("default", true)
	rc := newReceiver(t)
	rc.setAnswer(func(w http.ResponseWriter) { w.WriteHeader(500) })
	h := d.hook(d.owner.Token(), "default", rc.URL)
	d.run()
	ws := d.wsID("default")
	d.addEvent(ws, store.Event{})
	waitFor(t, "paused", func() bool { return d.hookState("default", h.Webhook.ID).PausedAt != 0 })
	if _, bodies := rc.sends(); len(bodies) != 3 {
		t.Errorf("%d tries, want 3", len(bodies))
	}
	st := d.hookState("default", h.Webhook.ID)
	if st.Failures != 3 || st.LastError != "status 500" {
		t.Errorf("%+v", st)
	}
	var state struct {
		NeedsYou struct {
			Webhooks []struct {
				ID, WorkspaceID, LastError string
				Failures                   int
			}
		}
	}
	d.call("GET", "/api/v1/state", d.owner.Token(), nil, &state)
	if w := state.NeedsYou.Webhooks; len(w) != 1 || w[0].ID != h.Webhook.ID || w[0].Failures != 3 {
		t.Errorf("Needs you: %+v", state.NeedsYou)
	}
	var page struct{ Events []streamEvent }
	d.call("GET", "/api/v1/workspaces/default/events", d.owner.Token(), nil, &page)
	if e := page.Events[0]; e.Type != "needsyou.raised" || e.Item != h.Webhook.ID || e.Kind != "needsyou" || strings.Contains(e.Text, rc.URL) {
		t.Errorf("the log: %+v", e)
	}
	// Paused: no more tries.
	time.Sleep(200 * time.Millisecond)
	if _, bodies := rc.sends(); len(bodies) != 3 {
		t.Errorf("a paused webhook was tried: %d", len(bodies))
	}
	rc.setAnswer(func(w http.ResponseWriter) { w.WriteHeader(200) })
	var test struct{ OK bool }
	d.call("POST", "/api/v1/webhooks/"+h.Webhook.ID+"/test", d.owner.Token(), nil, &test)
	if !test.OK {
		t.Fatal("the test was not taken")
	}
	want := page.Events[0].ID // the newest: the backlog ends with it
	waitFor(t, "the backlog", func() bool { return d.hookState("default", h.Webhook.ID).Cursor == want })
	if st := d.hookState("default", h.Webhook.ID); st.PausedAt != 0 || st.Failures != 0 {
		t.Errorf("resumed: %+v", st)
	}
	d.call("GET", "/api/v1/state", d.owner.Token(), nil, &state)
	if len(state.NeedsYou.Webhooks) != 0 {
		t.Errorf("still in Needs you: %+v", state.NeedsYou)
	}
}

func (e streamEvent) idNum() int64 {
	n, _ := strconv.ParseInt(e.ID, 10, 64)
	return n
}

func TestWebhookRedirectNotFollowed(t *testing.T) {
	d := start(t, t.TempDir(), false)
	d.srv.SetStreamTiming(time.Hour, time.Hour, 20*time.Millisecond)
	d.srv.SetRetries(time.Hour, 3)
	d.allowPrivate("default", true)
	target := newReceiver(t)
	rc := newReceiver(t)
	rc.setAnswer(func(w http.ResponseWriter) {
		w.Header().Set("Location", target.URL+"/stolen")
		w.WriteHeader(307)
	})
	h := d.hook(d.owner.Token(), "default", rc.URL)
	d.run()
	d.addEvent(d.wsID("default"), store.Event{})
	waitFor(t, "a failure", func() bool { return d.hookState("default", h.Webhook.ID).Failures == 1 })
	if st := d.hookState("default", h.Webhook.ID); st.LastError != "redirect not followed: status 307" {
		t.Errorf("%+v", st)
	}
	if heads, _ := target.sends(); len(heads) != 0 {
		t.Errorf("the redirect was followed: %d", len(heads))
	}
}

type fakeResolver map[string][]string

func (f fakeResolver) LookupIPAddr(_ context.Context, host string) ([]net.IPAddr, error) {
	ips, ok := f[host]
	if !ok {
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	var out []net.IPAddr
	for _, ip := range ips {
		out = append(out, net.IPAddr{IP: net.ParseIP(ip)})
	}
	return out, nil
}

// The address rule: loopback, private networks and names of this machine only where the owner allows them,
// the daemon's own port never, a name resolved at each send and every address it resolves to checked.
func TestWebhookAddressRules(t *testing.T) {
	d := start(t, t.TempDir(), false)
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(d.url, "http://"))
	rc := newReceiver(t)
	_, rport, _ := net.SplitHostPort(strings.TrimPrefix(rc.URL, "http://"))
	d.srv.Resolver = fakeResolver{
		"rebind.test":  {"127.0.0.1"},
		"mixed.test":   {"93.184.215.14", "127.0.0.1"},
		"private.test": {"10.1.2.3"},
	}
	refused := func(url, want string) {
		t.Helper()
		var out struct {
			Error struct{ Code, Field, Message string }
		}
		if code := d.call("POST", "/api/v1/workspaces/default/webhooks", d.owner.Token(), map[string]any{"url": url}, &out); code != 400 || out.Error.Field != "url" || !strings.Contains(out.Error.Message, want) {
			t.Errorf("%s: %d %+v", url, code, out.Error)
		}
	}
	for _, url := range []string{"http://127.0.0.1:" + rport + "/x", "http://localhost:9/x", "http://[::1]:9/", "http://10.0.0.1/",
		"http://169.254.1.1/", "http://100.64.1.1/", "http://[::ffff:127.0.0.1]:9/", "http://[64:ff9b::7f00:1]/", "http://[fd00::1]/",
		"http://[::127.0.0.1]:9/", "http://[::10.0.0.1]/", "http://[64:ff9b:1::5db8:d70e]/", "http://[2001:0:4136:e378:8000:63bf:3fff:fdd2]/", "http://[2002:a00:1::]/"} {
		refused(url, "loopback or private")
	}
	refused("http://2130706433:9/", "written short")
	refused("http://0x7f.1/", "written short")
	refused("http://0.0.0.0:9/", "no webhook sends to")
	refused("http://dw:hunter2@hooks.example/", "without a user")
	refused("ftp://hooks.example/", "only http and https")
	refused("javascript:alert(1)", "only http and https")
	d.allowPrivate("default", true)
	// The address beyond loopback (serve --listen) too, in any form of it.
	d.srv.Tools.Self = append(d.srv.Tools.Self, "100.64.0.5:4432")
	for _, url := range []string{"http://127.0.0.1:" + port + "/api/v1/health", "http://localhost:" + port + "/", "http://[::1]:" + port + "/", "http://0.0.0.0:" + port + "/",
		"https://100.64.0.5:4432/", "https://[::ffff:100.64.0.5]:4432/", "https://[64:ff9b::6440:5]:4432/"} {
		refused(url, "durablebrowsers itself")
	}
	// The cloud's metadata, whatever the owner allows.
	for _, url := range []string{"http://169.254.169.254/latest/meta-data/", "http://[fd00:ec2::254]/", "http://[::ffff:169.254.169.254]/"} {
		refused(url, "cloud metadata")
	}
	// Names are resolved at the send: a name that resolves to this machine is refused then, also when one of its
	// addresses is public.
	d.allowPrivate("default", false)
	test := func(url, want string) {
		t.Helper()
		h := d.hook(d.owner.Token(), "default", url)
		var out struct {
			OK    bool
			Error string
		}
		if code := d.call("POST", "/api/v1/webhooks/"+h.Webhook.ID+"/test", d.owner.Token(), nil, &out); code != 200 || out.OK || !strings.Contains(out.Error, want) {
			t.Errorf("%s: %d %+v", url, code, out)
		}
		d.call("DELETE", "/api/v1/webhooks/"+h.Webhook.ID, d.owner.Token(), nil, nil)
	}
	test("http://rebind.test:"+rport+"/", "loopback or private")
	test("http://mixed.test:"+rport+"/", "loopback or private")
	test("http://private.test/", "loopback or private")
	test("http://nowhere.test/", "did not resolve")
	d.allowPrivate("default", true)
	test("http://rebind.test:"+port+"/", "durablebrowsers itself")
	if heads, _ := rc.sends(); len(heads) != 0 {
		t.Errorf("the receiver on loopback got %d sends", len(heads))
	}
	h := d.hook(d.owner.Token(), "default", "http://rebind.test:"+rport+"/")
	var out struct{ OK bool }
	if d.call("POST", "/api/v1/webhooks/"+h.Webhook.ID+"/test", d.owner.Token(), nil, &out); !out.OK {
		t.Error("an allowed name did not reach its receiver")
	}
	if heads, _ := rc.sends(); len(heads) != 1 {
		t.Errorf("the receiver got %d sends", len(heads))
	}
}

func TestAppWebhooksOnlyItsWorkspaces(t *testing.T) {
	d := start(t, t.TempDir(), false)
	d.srv.SetStreamTiming(time.Hour, time.Hour, 20*time.Millisecond)
	app := d.appKey("softpipe", nil)
	home := d.workspace(app.Secret, "apphome").ID
	def := d.wsID("default")
	var denied struct {
		Error struct{ Code, Message string }
	}
	if code := d.call("PATCH", "/api/v1/workspaces/"+home, app.Secret, map[string]any{"settings": map[string]any{"webhooks": map[string]any{"allowPrivate": true}}}, &denied); code != 403 || !strings.Contains(denied.Error.Message, "settings.webhooks.allowPrivate") {
		t.Errorf("an app allowed private addresses: %d %+v", code, denied)
	}
	d.allowPrivate(home, true) // the owner may
	d.allowPrivate("default", true)
	rc := newReceiver(t)
	mine := d.hook(app.Secret, home, rc.URL+"/app")
	if mine.Webhook.CreatedBy != app.Key.ID {
		t.Errorf("createdBy %q", mine.Webhook.CreatedBy)
	}
	owners := d.hook(d.owner.Token(), "default", newReceiver(t).URL)
	for _, c := range []struct{ method, path string }{
		{"POST", "/api/v1/workspaces/default/webhooks"},
		{"GET", "/api/v1/workspaces/default/webhooks"},
		{"DELETE", "/api/v1/webhooks/" + owners.Webhook.ID},
		{"POST", "/api/v1/webhooks/" + owners.Webhook.ID + "/test"},
	} {
		if code := d.call(c.method, c.path, app.Secret, map[string]any{"url": rc.URL}, nil); code != 404 {
			t.Errorf("the app: %s %s: %d", c.method, c.path, code)
		}
	}
	key := d.key("agent")
	if code := d.call("GET", "/api/v1/workspaces/default/webhooks", key, nil, nil); code != 403 {
		t.Errorf("a workspace key lists webhooks: %d", code)
	}
	d.run()
	d.addEvent(home, store.Event{})
	d.addEvent(def, store.Event{})
	last := d.addEvent(home, store.Event{})
	var got []streamEvent
	waitFor(t, "the app's events", func() bool {
		_, bodies := rc.sends()
		got = nil
		for _, b := range bodies {
			var in struct{ Events []streamEvent }
			_ = json.Unmarshal(b, &in)
			got = append(got, in.Events...)
		}
		return len(got) > 0 && got[len(got)-1].idNum() == last
	})
	for _, e := range got {
		if e.WorkspaceID != home {
			t.Errorf("the app's webhook got an event of %s", e.WorkspaceID)
		}
	}
	if len(got) != 2 {
		t.Errorf("%d events, want 2", len(got))
	}
}
