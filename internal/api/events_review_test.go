package api_test

import (
	"bufio"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/api"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

func TestRevokedAppWebhooksStop(t *testing.T) {
	d := start(t, t.TempDir(), false)
	d.srv.SetStreamTiming(time.Hour, time.Hour, 20*time.Millisecond)
	app := d.appKey("softpipe", nil)
	home := d.workspace(app.Secret, "apphome").ID
	d.allowPrivate(home, true)
	rc := newReceiver(t)
	h := d.hook(app.Secret, home, rc.URL)
	d.run()
	d.addEvent(home, store.Event{})
	waitFor(t, "the first send", func() bool { _, b := rc.sends(); return len(b) == 1 })
	if code := d.call("DELETE", "/api/v1/keys/"+app.Key.ID, d.owner.Token(), nil, nil); code != 204 {
		t.Fatalf("revoke: %d", code)
	}
	for range 3 {
		d.addEvent(home, store.Event{})
	}
	time.Sleep(300 * time.Millisecond)
	if _, b := rc.sends(); len(b) != 1 {
		t.Errorf("the revoked app got %d sends", len(b))
	}
	if st := d.hookState(home, h.Webhook.ID); st.ID != "" {
		t.Errorf("its webhook is still there: %+v", st)
	}
}

func TestLifecycleTextsAreKnown(t *testing.T) {
	dir := filepath.Join("..", "host")
	files, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	consts := map[string]string{}
	var parsed []*ast.File
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		parsed = append(parsed, file)
		for _, decl := range file.Decls {
			g, ok := decl.(*ast.GenDecl)
			if !ok || g.Tok != token.CONST {
				continue
			}
			for _, spec := range g.Specs {
				v := spec.(*ast.ValueSpec)
				for i, name := range v.Names {
					if i < len(v.Values) {
						if lit, ok := v.Values[i].(*ast.BasicLit); ok && lit.Kind == token.STRING {
							consts[name.Name], _ = strconv.Unquote(lit.Value)
						}
					}
				}
			}
		}
	}
	var lead func(e ast.Expr) string
	lead = func(e ast.Expr) string {
		switch e := e.(type) {
		case *ast.BinaryExpr:
			if e.Op == token.ADD {
				return lead(e.X)
			}
		case *ast.BasicLit:
			s, _ := strconv.Unquote(e.Value)
			return s
		case *ast.Ident:
			if c, ok := consts[e.Name]; ok {
				return c
			}
			return "ident " + e.Name
		case *ast.SelectorExpr:
			return "field " + e.Sel.Name
		}
		return fmt.Sprintf("expr %T", e)
	}
	found := 0
	for _, file := range parsed {
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil || fn.Name.Name == "eventBy" {
				continue // eventBy hands its text on to event
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok || (sel.Sel.Name != "event" && sel.Sel.Name != "eventBy") || len(call.Args) < 2 {
					return true
				}
				if x, ok := sel.X.(*ast.Ident); !ok || x.Name != "h" {
					return true
				}
				found++
				at := fset.Position(call.Pos())
				text := lead(call.Args[len(call.Args)-1])
				switch {
				case text == "field State":
					// "<state>: why": the state is the line's first word.
					for _, st := range []string{store.StateStarting, store.StateLive, store.StateHibernated, store.StateClosed, store.StateFailed} {
						if typ, got := api.EventType(store.Event{Kind: store.EventLifecycle, Text: st + ": why"}); typ != "session.state" || got != st {
							t.Errorf("%s: %q is %s %q", at, st+": why", typ, got)
						}
					}
				case text == "field Reason":
					if typ, got := api.EventType(store.Event{Kind: store.EventLifecycle, Text: "could not start a browser: x", State: store.StateFailed}); typ != "session.state" || got != store.StateFailed {
						t.Errorf("%s: a failed start is %s %q", at, typ, got)
					}
				case api.KnownLifecycle(text):
				default:
					t.Errorf("%s: the lifecycle line %q is not in the catalogue (lifecycleTexts in events.go)", at, text)
				}
				return true
			})
		}
	}
	if found < 10 {
		t.Fatalf("found %d lifecycle lines in the host: the scan reads nothing", found)
	}
	for text, want := range map[string]string{
		"woke in a new browser":                  "live",
		"recycled: the browser was 12h old":      "hibernated",
		"woke after 2m0s":                        "live",
		"woke on a blank page: the address it …": "live",
		"hibernated: idle":                       "hibernated",
	} {
		if typ, got := api.EventType(store.Event{Kind: store.EventLifecycle, Text: text, State: "starting"}); typ != "session.state" || got != want {
			t.Errorf("%q: %s %q, want %s", text, typ, got, want)
		}
	}
	if typ, got := api.EventType(store.Event{Kind: store.EventLifecycle, Text: "opened by owner", State: "starting"}); typ != "session.opened" || got != "starting" {
		t.Errorf("opened: %s %q", typ, got)
	}
}

func TestHostWritesTheState(t *testing.T) {
	d := start(t, t.TempDir(), false)
	id := d.openIn(d.owner.Token(), "default", map[string]string{})
	if code := d.call("DELETE", "/api/v1/sessions/"+id, d.owner.Token(), nil, nil); code != 204 {
		t.Fatalf("close: %d", code)
	}
	var page struct{ Events []streamEvent }
	d.call("GET", "/api/v1/sessions/"+id+"/events", d.owner.Token(), nil, &page)
	types := map[string]string{}
	for _, e := range page.Events {
		if e.Kind != "lifecycle" {
			continue
		}
		types[e.Type] = e.State
		if e.Type != "session.taken" && e.State == "" {
			t.Errorf("no state: %+v", e)
		}
	}
	if types["session.opened"] == "" || types["session.state"] != "closed" {
		t.Errorf("%+v in %+v", types, page.Events)
	}
}

func TestStreamCaps(t *testing.T) {
	d := start(t, t.TempDir(), false)
	d.srv.SetStreamTiming(time.Hour, time.Hour, time.Second)
	status := func(auth string) int {
		t.Helper()
		res, recs := d.stream(auth, "", "")
		if res.StatusCode == 200 {
			<-recs // the cursor: it is counted
		}
		return res.StatusCode
	}
	app := d.appKey("softpipe", nil)
	home := d.workspace(app.Secret, "apphome").ID
	var k struct{ Secret string }
	d.call("POST", "/api/v1/workspaces/"+home+"/keys", app.Secret, map[string]string{"name": "worker"}, &k)
	for range 5 {
		if code := status(app.Secret); code != 200 {
			t.Fatalf("an app's stream: %d", code)
		}
	}
	for range 3 {
		if code := status(k.Secret); code != 200 {
			t.Fatalf("its key's stream: %d", code)
		}
	}
	if code := status(k.Secret); code != 503 {
		t.Errorf("a ninth stream of the app and its keys: %d", code)
	}
	if code := status(app.Secret); code != 503 {
		t.Errorf("a ninth stream of the app: %d", code)
	}
	for range 8 {
		if code := status(d.owner.Token()); code != 200 {
			t.Fatalf("the owner's stream: %d", code)
		}
	}
	if code := status(d.owner.Token()); code != 503 {
		t.Errorf("the owner's ninth: %d", code)
	}
	for range 6 { // 16 open; 6 keys of 8 make 64
		key := d.key("k")
		for range 8 {
			if code := status(key); code != 200 {
				t.Fatalf("a key's stream: %d (%d open)", code, d.srv.OpenStreams())
			}
		}
	}
	if n := d.srv.OpenStreams(); n != 64 {
		t.Fatalf("%d open", n)
	}
	if code := status(d.key("one more")); code != 503 {
		t.Errorf("the daemon's 65th: %d", code)
	}
}

func TestStreamSlowReaderEnded(t *testing.T) {
	d := start(t, t.TempDir(), false)
	d.srv.SetStreamTiming(time.Hour, time.Hour, 20*time.Millisecond)
	d.srv.SetStreamWrite(200 * time.Millisecond)
	ws := d.wsID("default")
	big := strings.Repeat("x", 8<<10)
	for range 1500 { // 12 MB: more than every buffer between the two
		if err := d.st.AddEvent(store.Event{WorkspaceID: ws, Kind: store.EventCall, Tool: "browser_click", Args: big}); err != nil {
			t.Fatal(err)
		}
	}
	conn, err := net.Dial("tcp", strings.TrimPrefix(d.url, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	// The test server hands a request of Go's client to the daemon as it is.
	fmt.Fprintf(conn, "GET /api/v1/events?cursor=0 HTTP/1.1\r\nHost: %s\r\nUser-Agent: Go-http-client/1.1\r\nAuthorization: Bearer %s\r\n\r\n", strings.TrimPrefix(d.url, "http://"), d.owner.Token())
	if line, err := bufio.NewReader(conn).ReadString('\n'); err != nil || !strings.Contains(line, "200") {
		t.Fatalf("%q %v", line, err)
	}
	waitFor(t, "the stream ended", func() bool { return d.srv.OpenStreams() == 0 })
}

func TestStreamsEndOnStopAndAppRevoke(t *testing.T) {
	d := start(t, t.TempDir(), false)
	d.srv.SetStreamTiming(time.Hour, time.Hour, 20*time.Millisecond)
	stop := d.startRun()
	app := d.appKey("softpipe", nil)
	_, appRecs := d.stream(app.Secret, "", "")
	<-appRecs
	if code := d.call("DELETE", "/api/v1/keys/"+app.Key.ID, d.owner.Token(), nil, nil); code != 204 {
		t.Fatalf("revoke: %d", code)
	}
	select {
	case <-drain(appRecs):
	case <-time.After(5 * time.Second):
		t.Error("the revoked app's stream did not end")
	}
	_, recs := d.stream(d.owner.Token(), "", "")
	<-recs
	stop()
	select {
	case <-drain(recs):
	case <-time.After(5 * time.Second):
		t.Error("the stream did not end with the daemon")
	}
	req, _ := http.NewRequest("GET", d.url+"/api/v1/events", nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 401 {
		t.Errorf("without a key: %d", res.StatusCode)
	}
}

func TestWebhookTLSChecksTheName(t *testing.T) {
	d := start(t, t.TempDir(), false)
	d.allowPrivate("default", true)
	var sni []string
	tlsRC := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sni = append(sni, r.TLS.ServerName)
		w.WriteHeader(204)
	}))
	defer tlsRC.Close()
	roots := tlsRC.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs
	d.srv.SetWebhookRoots(roots)
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(tlsRC.URL, "https://"))
	// The test certificate is for example.com and 127.0.0.1.
	d.srv.Resolver = fakeResolver{"example.com": {"127.0.0.1"}, "other.test": {"127.0.0.1"}}
	test := func(url string) (ok bool, why string) {
		h := d.hook(d.owner.Token(), "default", url)
		var out struct {
			OK    bool
			Error string
		}
		d.call("POST", "/api/v1/webhooks/"+h.Webhook.ID+"/test", d.owner.Token(), nil, &out)
		return out.OK, out.Error
	}
	if ok, why := test("https://example.com:" + port + "/hook"); !ok {
		t.Fatalf("the name of the certificate: %s", why)
	}
	if len(sni) != 1 || sni[0] != "example.com" {
		t.Errorf("SNI %q", sni)
	}
	if ok, _ := test("https://other.test:" + port + "/hook"); ok {
		t.Error("a certificate of another name was taken")
	}
	if len(sni) != 1 {
		t.Errorf("the receiver answered a name its certificate is not for: %q", sni)
	}
}

func TestStoppedRequestEventHasItsType(t *testing.T) {
	if typ, st := api.EventType(store.Event{Kind: store.EventStopped, Text: "x (bad.test)"}); typ != "request.stopped" || st != "" {
		t.Errorf("type %q state %q", typ, st)
	}
}
