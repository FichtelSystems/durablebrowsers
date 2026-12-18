package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
	"github.com/FichtelSystems/durablebrowsers/internal/chrome/cfttest"
	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/keys"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
	"github.com/FichtelSystems/durablebrowsers/internal/tools"
)

type description struct {
	OpenAPI    string                               `json:"openapi"`
	Paths      map[string]map[string]map[string]any `json:"paths"`
	Components struct {
		Schemas map[string]any `json:"schemas"`
	} `json:"components"`
}

func (d *daemon) description(auth string) description {
	d.t.Helper()
	var out description
	if code := d.call("GET", "/api/v1/openapi.json", auth, nil, &out); code != 200 {
		d.t.Fatalf("openapi.json: %d", code)
	}
	return out
}

// world is what a walk of the routes calls them on: an app with a workspace, its two keys, a profile with a
// live session, a view link, a secret, a webhook, an open hand-off, a project and a login; and the callers of
// another workspace, which must find none of it.
type world struct {
	ws, session, profile, project, login, view, webhook string
	workflow, note                                      string
	appID, appName, keyID, approval                     string
	callers                                             map[string]string // a caller's kind: its bearer
	ticket                                              string            // a login ticket, unused
	picture                                             string            // a picture of the session's replay
	shot                                                string            // the id of a picture a tool kept
	page                                                *ownerPage
}

var worlds atomic.Int64

// Callers of a walk, besides those of x-callers ("owner", "token", "app", "key", "view"): "login" (the
// owner's login), "none", and the other workspace's "otherKey" and "otherApp".
func (d *daemon) world() world {
	d.t.Helper()
	n := worlds.Add(1)
	owner := d.owner.Token()
	must := func(code, want int, what string) {
		d.t.Helper()
		if code != want {
			d.t.Fatalf("world: %s: %d, want %d", what, code, want)
		}
	}
	var made struct {
		Key    struct{ ID string } `json:"key"`
		Secret string              `json:"secret"`
	}
	w := world{callers: map[string]string{"owner": owner, "token": owner, "none": ""}}
	must(d.call("POST", "/api/v1/app-keys", owner, map[string]any{"name": fmt.Sprint("app", n), "cdp": true}, &made), 201, "app key")
	w.appID, w.appName, w.callers["app"] = made.Key.ID, fmt.Sprint("app", n), made.Secret
	var ws struct{ ID string }
	must(d.call("POST", "/api/v1/workspaces", w.callers["app"], map[string]any{"name": fmt.Sprint("walk", n)}, &ws), 201, "workspace")
	w.ws = ws.ID
	must(d.call("POST", "/api/v1/workspaces/"+w.ws+"/keys", w.callers["app"], map[string]any{"name": "control"}, &made), 201, "control key")
	w.keyID, w.callers["key"] = made.Key.ID, made.Secret
	// The owner grants the CDP door; an app may not.
	must(d.call("PATCH", "/api/v1/keys/"+w.keyID, owner, map[string]any{"cdp": true}, nil), 200, "cdp")
	must(d.call("POST", "/api/v1/workspaces/"+w.ws+"/keys", w.callers["app"], map[string]any{"name": "view", "role": "view"}, &made), 201, "view key")
	w.callers["view"] = made.Secret
	var p struct{ ID string }
	must(d.call("POST", "/api/v1/workspaces/"+w.ws+"/profiles", w.callers["app"], map[string]any{"name": "shop"}, &p), 201, "profile")
	w.profile = p.ID
	var x struct{ ID string }
	must(d.call("POST", "/api/v1/workspaces/"+w.ws+"/sessions", w.callers["app"], map[string]any{"profile": "shop"}, &x), 201, "session")
	w.session = x.ID
	var v struct{ View struct{ ID string } }
	must(d.call("POST", "/api/v1/sessions/"+w.session+"/views", w.callers["view"], map[string]any{}, &v), 201, "view link")
	w.view = v.View.ID
	must(d.call("PUT", "/api/v1/workspaces/"+w.ws+"/secrets/pw", owner, map[string]any{"sites": []string{"example.com"}, "value": "w4lk-Secret-value"}, nil), 201, "secret")
	must(d.call("PATCH", "/api/v1/workspaces/"+w.ws, owner, map[string]any{"settings": map[string]any{"webhooks": map[string]any{"allowPrivate": true}}}, nil), 200, "allowPrivate")
	var hook struct{ Webhook struct{ ID string } }
	must(d.call("POST", "/api/v1/workspaces/"+w.ws+"/webhooks", owner, map[string]any{"url": "http://127.0.0.1:9/hook"}, &hook), 201, "webhook")
	w.webhook = hook.Webhook.ID
	var wf struct{ Workflow struct{ ID string } }
	must(d.call("POST", "/api/v1/workspaces/"+w.ws+"/workflows", owner, map[string]any{"name": "sign-in", "steps": walkSteps}, &wf), 201, "workflow")
	w.workflow = wf.Workflow.ID
	var note struct{ ID string }
	must(d.call("POST", "/api/v1/workspaces/"+w.ws+"/sites/example.com/notes", owner, map[string]any{"text": "walk"}, &note), 201, "note")
	w.note = note.ID
	if _, err := d.h.RaiseHandoff(host.Everywhere(), w.session, "sign in", store.Actor{}); err != nil {
		d.t.Fatal(err)
	}
	waiting, stop := context.WithCancel(context.Background())
	d.t.Cleanup(stop)
	go func() {
		_, _ = d.h.RequestApproval(waiting, host.Everywhere(), w.session, host.Approval{Tool: "browser_click", Address: "https://shop.test/buy", Rule: "shop.test/buy"}, store.Actor{}, time.Minute)
	}()
	for deadline := time.Now().Add(5 * time.Second); len(d.h.Approvals()) == 0 && time.Now().Before(deadline); time.Sleep(2 * time.Millisecond) {
	}
	for _, a := range d.h.Approvals() {
		if a.SessionID == w.session {
			w.approval = a.ID
		}
	}
	pj, err := d.st.EnsureProject(w.ws, fmt.Sprint("/src/walk", n), "walk", "")
	if err != nil {
		d.t.Fatal(err)
	}
	w.project = pj.ID
	var t struct{ Ticket string }
	l := d.login()
	w.login, w.callers["login"] = l.Login.ID, l.Value
	w.page = newPage(d.t, d.page)
	w.page.login = l.Login.ID
	w.page.key = l.key
	must(d.call("POST", "/api/v1/owner/ticket", owner, nil, &t), 200, "ticket")
	w.ticket = t.Ticket
	cfttest.Put(d.t, d.dir, walkBuild)

	var other struct{ ID string }
	must(d.call("POST", "/api/v1/workspaces", owner, map[string]any{"name": fmt.Sprint("other", n)}, &other), 201, "other workspace")
	must(d.call("POST", "/api/v1/workspaces/"+other.ID+"/keys", owner, map[string]any{"name": "other"}, &made), 201, "other key")
	w.callers["otherKey"] = made.Secret
	must(d.call("POST", "/api/v1/app-keys", owner, map[string]any{"name": fmt.Sprint("other-app", n)}, &made), 201, "other app")
	w.callers["otherApp"] = made.Secret
	return w
}

func (d *daemon) replayOf(w *world) {
	d.t.Helper()
	must := func(code, want int, what string) {
		d.t.Helper()
		if code != want {
			d.t.Fatalf("world: %s: %d, want %d", what, code, want)
		}
	}
	// A step of the key's makes the session's replay, and its pictures.
	must(d.call("POST", "/api/v1/sessions/"+w.session+"/tools/browser_navigate", w.callers["key"], map[string]any{"url": "https://example.com/"}, nil), 200, "a step")
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		var rp struct {
			Steps []struct{ Before, After string }
		}
		must(d.call("GET", "/api/v1/sessions/"+w.session+"/replay", d.owner.Token(), nil, &rp), 200, "replay")
		if len(rp.Steps) > 0 && rp.Steps[0].Before != "" && rp.Steps[0].After != "" {
			w.picture = rp.Steps[0].Before[strings.LastIndex(rp.Steps[0].Before, "/")+1:]
			break
		}
		if time.Now().After(deadline) {
			d.t.Fatalf("world: the replay has no pictures: %+v", rp)
		}
	}
}

// shotOf keeps a picture of the session, as a tool's answer does.
func (d *daemon) shotOf(w *world) {
	d.t.Helper()
	id, err := d.h.KeepShot(host.Everywhere(), w.session, cdptest.JPEG)
	if err != nil {
		d.t.Fatalf("world: a picture: %v", err)
	}
	w.shot = id
}

var walkSteps = []map[string]any{{"tool": "browser_navigate", "value": "https://example.com/"}}

// walkBuild is the Chrome for Testing build every world has; the walk installs another.
const walkBuild = "131.0.6778.85"

func (w world) path(pattern string) string {
	id := ""
	switch {
	case strings.HasPrefix(pattern, "/api/v1/owner/logins/"):
		id = w.login
	case strings.HasPrefix(pattern, "/api/v1/app-keys/"):
		id = w.appID
	case strings.HasPrefix(pattern, "/api/v1/keys/"):
		id = w.keyID
	case strings.HasPrefix(pattern, "/api/v1/profiles/"):
		id = w.profile
	case strings.HasPrefix(pattern, "/api/v1/sessions/"):
		id = w.session
	case strings.HasPrefix(pattern, "/api/v1/projects/"):
		id = w.project
	case strings.HasPrefix(pattern, "/api/v1/webhooks/"):
		id = w.webhook
	case strings.HasPrefix(pattern, "/api/v1/workflows/"):
		id = w.workflow
	case strings.HasPrefix(pattern, "/api/v1/site-notes/"):
		id = w.note
	case strings.HasPrefix(pattern, "/api/v1/pictures/"):
		id = w.shot
		if id == "" {
			id = w.session + "-p1" // a world that kept no picture: the route still answers
		}
	}
	name := "pw"
	if strings.Contains(pattern, "/replay/pictures/") {
		name = w.picture
	}
	return strings.NewReplacer("{target}", "wsl%3AUbuntu", "{id}", id, "{ws}", w.ws, "{site}", "example.com", "{name}", name, "{view}", w.view, "{pack}", "wikipedia", "{version}", walkBuild).Replace(pattern)
}

func (w world) body(method, pattern string) any {
	switch method + " " + pattern {
	case "POST /api/v1/owner/login":
		return map[string]any{"ticket": w.ticket, "publicKey": newPage(w.page.t, w.page.origin).publicKey()}
	case "POST /api/v1/owner/session":
		var n struct{ Nonce string }
		send(w.page.t, "POST", w.page.origin+"/api/v1/owner/challenge", "", "", nil, &n)
		return map[string]any{"login": w.page.login, "nonce": n.Nonce, "signature": w.page.sign(keys.SessionMessage(w.page.login, n.Nonce, w.page.addr()))}
	case "POST /api/v1/owner/socket-ticket":
		return map[string]any{"socket": "state"}
	case "PATCH /api/v1/daemon":
		return map[string]any{"embedOrigins": nil, "updateCheck": nil}
	case "POST /api/v1/browsers":
		return map[string]any{"version": "130"}
	case "POST /api/v1/workspaces":
		return map[string]any{"name": fmt.Sprint("made", worlds.Add(1))}
	case "PATCH /api/v1/workspaces/{ws}":
		return map[string]any{"name": fmt.Sprint("renamed", worlds.Add(1))}
	case "POST /api/v1/connect/{target}", "POST /api/v1/connect/{target}/key":
		return map[string]any{"workspace": w.ws}
	case "POST /api/v1/workspaces/{ws}/keys", "POST /api/v1/app-keys":
		return map[string]any{"name": "made"}
	case "PATCH /api/v1/app-keys/{id}":
		return map[string]any{"limits": map[string]any{"maxLive": 2}}
	case "PATCH /api/v1/keys/{id}":
		return map[string]any{"expiresAt": 0}
	case "POST /api/v1/workspaces/{ws}/profiles":
		return map[string]any{"name": "made"}
	case "PATCH /api/v1/profiles/{id}":
		return map[string]any{"name": "renamed"}
	case "POST /api/v1/profiles/{id}/clone":
		return map[string]any{"name": "copy"}
	case "PATCH /api/v1/sessions/{id}":
		return map[string]any{"control": "both"}
	case "POST /api/v1/sessions/{id}/approval/approve", "POST /api/v1/sessions/{id}/approval/refuse":
		return map[string]any{"id": w.approval}
	case "POST /api/v1/workspaces/{ws}/webhooks":
		return map[string]any{"url": "http://127.0.0.1:9/made"}
	case "PUT /api/v1/workspaces/{ws}/secrets/{name}":
		return map[string]any{"sites": []string{"example.com"}, "value": "w4lk-Other-value"}
	case "POST /api/v1/workspaces/{ws}/workflows":
		return map[string]any{"name": "made", "steps": walkSteps}
	case "POST /api/v1/workflows/{id}/run":
		return map[string]any{"session": w.session}
	case "POST /api/v1/workflows/{id}/versions":
		return map[string]any{"base": 1, "steps": walkSteps}
	case "PATCH /api/v1/sessions/{id}/replay":
		return map[string]any{"name": "a replay", "saved": true}
	case "PATCH /api/v1/workflows/{id}":
		return map[string]any{"name": "renamed"}
	case "PATCH /api/v1/workspaces/{ws}/sites/{site}":
		return map[string]any{"profile": "shop"}
	case "POST /api/v1/workspaces/{ws}/sites/{site}/notes":
		return map[string]any{"text": "made"}
	case "PATCH /api/v1/workspaces/{ws}/packs/{pack}":
		return map[string]any{"on": false}
	case "PATCH /api/v1/site-notes/{id}":
		return map[string]any{"text": "changed"}
	case "POST /api/v1/sessions/{id}/tools/browser_navigate":
		return map[string]any{"url": "https://example.com/"}
	case "POST /api/v1/sessions/{id}/tools/browser_tabs":
		return map[string]any{"action": "list"}
	}
	if method == "GET" || method == "DELETE" {
		return nil
	}
	return map[string]any{}
}

func (d *daemon) answer(method, path, auth string, in any) (int, string, []byte) {
	d.t.Helper()
	var body io.Reader
	if in != nil {
		data, _ := json.Marshal(in)
		body = bytes.NewReader(data)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, method, d.url+path, body)
	if auth != "" {
		req.Header.Set("Authorization", "Bearer "+auth)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		d.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer res.Body.Close()
	media := res.Header.Get("Content-Type")
	if strings.HasPrefix(media, "text/event-stream") {
		return res.StatusCode, media, nil
	}
	data, _ := io.ReadAll(res.Body)
	return res.StatusCode, media, data
}

func (d *daemon) dial(path, auth string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	h := http.Header{}
	h.Set("Authorization", "Bearer "+auth)
	conn, res, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(d.url, "http")+path, &websocket.DialOptions{HTTPHeader: h})
	if err != nil {
		if res != nil {
			return fmt.Errorf("%d: %w", res.StatusCode, err)
		}
		return err
	}
	conn.Close(websocket.StatusNormalClosure, "")
	return nil
}

// closeAll closes every open session, so that a walk never waits for room.
func (d *daemon) closeAll() {
	var page struct{ Sessions []struct{ ID string } }
	d.call("GET", "/api/v1/sessions?limit=200", d.owner.Token(), nil, &page)
	for _, x := range page.Sessions {
		d.call("DELETE", "/api/v1/sessions/"+x.ID, d.owner.Token(), nil, nil)
	}
}

// refusedAs is what a caller who is not one of x-callers gets.
func refusedAs(kind string) int {
	if kind == "none" {
		return http.StatusUnauthorized
	}
	return http.StatusForbidden
}

func allowed(callers []string, kind string) bool {
	switch kind {
	case "owner":
		return slices.Contains(callers, "owner") || slices.Contains(callers, "token")
	case "login":
		return slices.Contains(callers, "owner")
	case "none":
		return false
	}
	return slices.Contains(callers, kind)
}

func TestWalkTheDescription(t *testing.T) {
	d := start(t, t.TempDir(), false)
	desc := d.description(d.owner.Token())
	if desc.OpenAPI != "3.1.0" {
		t.Errorf("openapi: %q", desc.OpenAPI)
	}
	// Any caller reads it, a view key too; nobody without one.
	w := d.world()
	for _, kind := range []string{"app", "key", "view", "login"} {
		d.description(w.callers[kind])
	}
	if code := d.call("GET", "/api/v1/openapi.json", "", nil, nil); code != 401 {
		t.Errorf("openapi.json without a caller: %d, want 401", code)
	}

	for _, tool := range d.srv.Tools.Of(tools.SetFull) {
		op := desc.Paths["/api/v1/sessions/{id}/tools/"+tool.Name]["post"]
		if op == nil {
			t.Errorf("no path for %s", tool.Name)
			continue
		}
		schema, _ := json.Marshal(op["requestBody"].(map[string]any)["content"].(map[string]any)["application/json"].(map[string]any)["schema"])
		var want, got any
		_ = json.Unmarshal(tool.Schema, &want)
		_ = json.Unmarshal(schema, &got)
		if !jsonEqual(want, got) {
			t.Errorf("%s: its schema is not the registry's", tool.Name)
		}
	}
	if desc.Paths["/api/v1/sessions/{id}/tools/{name}"] != nil {
		t.Error("the path of {name} is described: each tool has its own")
	}

	type operation struct {
		method, pattern string
		op              map[string]any
	}
	var ops []operation
	for pattern, item := range desc.Paths {
		for method, op := range item {
			ops = append(ops, operation{strings.ToUpper(method), pattern, op})
		}
	}
	slices.SortFunc(ops, func(a, b operation) int { return strings.Compare(a.pattern+a.method, b.pattern+b.method) })
	for _, want := range []string{
		"GET /api/v1/openapi.json", "GET /api/v1/workspaces", "GET /api/v1/workspaces/{ws}/keys", "GET /api/v1/app-keys",
		"GET /api/v1/sessions/{id}", "POST /api/v1/sessions/{id}/wake", "DELETE /api/v1/sessions/{id}",
		"POST /api/v1/sessions/{id}/tools/browser_snapshot", "GET /api/v1/events", "GET /api/v1/workspaces/{ws}/secrets",
	} {
		if !slices.ContainsFunc(ops, func(o operation) bool { return o.method+" "+o.pattern == want }) {
			t.Errorf("the description has no %s", want)
		}
	}

	// The tools a walk calls; the others are only refused.
	called := []string{"browser_snapshot", "browser_navigate", "browser_tabs"}
	td := start(t, t.TempDir(), false)
	tw := td.world()
	routes, done := 0, 0
	for _, o := range ops {
		var callers []string
		for _, c := range o.op["x-callers"].([]any) {
			callers = append(callers, c.(string))
		}
		tool, isTool := o.op["x-tool"].(string)
		socket := o.op["x-websocket"] == true
		if isTool {
			t.Run(o.method+" "+o.pattern, func(t *testing.T) {
				td.t = t
				for kind, want := range map[string]int{"none": 401, "view": 403, "otherKey": 404, "otherApp": 404} {
					if code, _, data := td.answer(o.method, tw.path(o.pattern), tw.callers[kind], tw.body(o.method, o.pattern)); code != want {
						t.Errorf("as %s: %d %s, want %d", kind, code, data, want)
					}
				}
				if slices.Contains(called, tool) {
					for _, kind := range []string{"key", "app", "owner"} {
						code, _, data := td.answer(o.method, tw.path(o.pattern), tw.callers[kind], tw.body(o.method, o.pattern))
						if code != 200 {
							t.Errorf("as %s: %d %s", kind, code, data)
							continue
						}
						checkAnswer(t, desc, o.op, code, data)
					}
				}
			})
			continue
		}
		routes++
		t.Run(o.method+" "+o.pattern, func(t *testing.T) {
			d := start(t, t.TempDir(), false)
			w := d.world()
			replay := strings.Contains(o.pattern, "/replay")
			if replay {
				d.replayOf(&w)
			}
			shot := strings.HasPrefix(o.pattern, "/api/v1/pictures/")
			if shot {
				d.shotOf(&w)
			}
			for _, kind := range []string{"none", "owner", "login", "app", "key", "view"} {
				if allowed(callers, kind) || (o.op["security"] != nil && len(o.op["security"].([]any)) == 0) {
					continue
				}
				code, _, data := d.answer(o.method, w.path(o.pattern), w.callers[kind], w.body(o.method, o.pattern))
				if want := refusedAs(kind); code != want {
					t.Errorf("as %s, whom x-callers %v does not name: %d %s, want %d", kind, callers, code, data, want)
				}
			}
			if strings.Contains(o.pattern, "{") && !socket {
				for _, kind := range []string{"otherKey", "otherApp"} {
					if !allowed(callers, strings.TrimPrefix(strings.ToLower(kind), "other")) {
						continue
					}
					code, _, data := d.answer(o.method, w.path(o.pattern), w.callers[kind], w.body(o.method, o.pattern))
					if code != http.StatusNotFound {
						t.Errorf("as %s of another workspace: %d %s, want 404", kind, code, data)
					}
				}
			}
			kinds := []string{"view", "key", "app", "owner"}
			if len(callers) == 0 {
				kinds = []string{"none"}
			}
			for _, kind := range kinds {
				if kind != "none" && !allowed(callers, kind) {
					continue
				}
				w := w
				if kind != kinds[0] {
					d.closeAll()
					w = d.world()
					if replay {
						d.replayOf(&w)
					}
					if shot {
						d.shotOf(&w)
					}
				}
				if socket {
					if err := d.dial(w.path(o.pattern), w.callers[kind]); err != nil {
						t.Errorf("as %s: the socket did not open: %v", kind, err)
					}
					continue
				}
				code, media, data := d.answer(o.method, w.path(o.pattern), w.callers[kind], w.body(o.method, o.pattern))
				if code < 300 {
					done++
				}
				switch {
				case code == 401 || code == 403 || code == 404 || code == 405 || code >= 500:
					t.Errorf("as %s, whom x-callers %v names: %d %s", kind, callers, code, data)
				case code < 300 && strings.HasPrefix(media, "application/json"):
					checkAnswer(t, desc, o.op, code, data)
				}
			}
		})
	}
	if routes < 60 {
		t.Errorf("the walk called %d routes: the description lost some", routes)
	}
	// The walk is of answers, not of refusals: nearly every call of a caller x-callers names succeeds (a clone
	// or a reset of a profile in use is 409).
	if done < 100 {
		t.Errorf("%d calls of a caller x-callers names succeeded, want 100 or more", done)
	}
}

func checkAnswer(t *testing.T, desc description, op map[string]any, code int, data []byte) {
	t.Helper()
	res, _ := op["responses"].(map[string]any)[fmt.Sprint(code)].(map[string]any)
	if res == nil {
		// One route has two: a secret made (201) or changed (200).
		if code == 201 || code == 200 {
			for _, alt := range []string{"200", "201"} {
				if r, ok := op["responses"].(map[string]any)[alt].(map[string]any); ok {
					res = r
				}
			}
		}
		if res == nil {
			t.Errorf("answered %d, which the description does not name", code)
			return
		}
	}
	content, _ := res["content"].(map[string]any)
	if content == nil {
		if len(bytes.TrimSpace(data)) > 0 {
			t.Errorf("answered a body the description has none for: %s", data)
		}
		return
	}
	media, _ := content["application/json"].(map[string]any)
	if media == nil || media["schema"] == nil {
		return
	}
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		t.Errorf("not JSON: %v", err)
		return
	}
	for _, p := range conforms(desc, media["schema"].(map[string]any), v, "answer") {
		t.Error(p)
	}
}

func conforms(desc description, s map[string]any, v any, at string) []string {
	if ref, ok := s["$ref"].(string); ok {
		name := strings.TrimPrefix(ref, "#/components/schemas/")
		def, ok := desc.Components.Schemas[name].(map[string]any)
		if !ok {
			return []string{at + ": no schema " + name}
		}
		return conforms(desc, def, v, at)
	}
	if alts, ok := s["anyOf"].([]any); ok {
		var all []string
		for _, alt := range alts {
			p := conforms(desc, alt.(map[string]any), v, at)
			if len(p) == 0 {
				return nil
			}
			all = append(all, p...)
		}
		return all
	}
	if all, ok := s["allOf"].([]any); ok {
		var out []string
		for _, one := range all {
			out = append(out, conforms(desc, one.(map[string]any), v, at)...)
		}
		return out
	}
	typ, _ := s["type"].(string)
	switch typ {
	case "":
		return nil
	case "null":
		if v != nil {
			return []string{fmt.Sprintf("%s: %v, want null", at, v)}
		}
	case "string":
		if _, ok := v.(string); !ok {
			return []string{fmt.Sprintf("%s: %v, want a string", at, v)}
		}
	case "boolean":
		if _, ok := v.(bool); !ok {
			return []string{fmt.Sprintf("%s: %v, want a boolean", at, v)}
		}
	case "integer", "number":
		f, ok := v.(float64)
		if !ok || (typ == "integer" && f != math.Trunc(f)) {
			return []string{fmt.Sprintf("%s: %v, want %s", at, v, typ)}
		}
	case "array":
		list, ok := v.([]any)
		if !ok {
			return []string{fmt.Sprintf("%s: %v, want an array", at, v)}
		}
		var out []string
		for i, item := range list {
			out = append(out, conforms(desc, s["items"].(map[string]any), item, fmt.Sprintf("%s[%d]", at, i))...)
		}
		return out
	case "object":
		obj, ok := v.(map[string]any)
		if !ok {
			return []string{fmt.Sprintf("%s: %v, want an object", at, v)}
		}
		var out []string
		props, closed := s["properties"].(map[string]any)
		extra, _ := s["additionalProperties"].(map[string]any)
		for k, member := range obj {
			switch p, ok := props[k].(map[string]any); {
			case ok:
				out = append(out, conforms(desc, p, member, at+"."+k)...)
			case extra != nil:
				out = append(out, conforms(desc, extra, member, at+"."+k)...)
			case closed:
				out = append(out, at+"."+k+": a member the description does not name")
			}
		}
		return out
	}
	return nil
}

func jsonEqual(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return bytes.Equal(x, y)
}
