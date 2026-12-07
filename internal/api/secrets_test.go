package api_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// apiValue is the secret the API tests store: it must come back from no route.
const apiValue = "s3cret-Pa55word!"

type secretOut struct {
	Secret struct {
		Name              string
		Sites             []string
		HasValue, HasCode bool
		Uses              int
	}
	Created bool
}

// Only the owner sets and deletes a secret; whoever works in the workspace lists names, sites and use; no
// answer, log line or byte of the database holds the value.
func TestSecretRoutes(t *testing.T) {
	d := start(t, t.TempDir(), false)
	owner := d.owner.Token()
	key := d.keyWith("claude", "full")
	app := d.appKey("softpipe", map[string]int{"maxLive": 2})
	appWS := d.workspace(app.Secret, "p1")
	var answers []string
	call := func(method, path, auth string, in any, want int) []byte {
		t.Helper()
		var raw json.RawMessage
		if code := d.call(method, path, auth, in, &raw); code != want {
			t.Fatalf("%s %s: %d, want %d: %s", method, path, code, want, raw)
		}
		answers = append(answers, string(raw))
		return raw
	}
	var out secretOut
	raw := call("PUT", "/api/v1/workspaces/default/secrets/shop", owner, map[string]any{"sites": []string{"shop.test", "*.shop.test"}, "value": apiValue, "kind": "text"}, 201)
	if json.Unmarshal(raw, &out); !out.Created || out.Secret.Name != "shop" || len(out.Secret.Sites) != 2 || !out.Secret.HasValue {
		t.Errorf("made: %s", raw)
	}
	// A change of the sites keeps the value.
	raw = call("PUT", "/api/v1/workspaces/default/secrets/shop", owner, map[string]any{"sites": []string{"shop.test"}}, 200)
	if json.Unmarshal(raw, &out); out.Created || len(out.Secret.Sites) != 1 || !out.Secret.HasValue {
		t.Errorf("changed: %s", raw)
	}
	call("PUT", "/api/v1/workspaces/default/secrets/new", owner, map[string]any{"value": apiValue}, 400)
	bad := call("PUT", "/api/v1/workspaces/default/secrets/shop", owner, map[string]any{"value": apiValue + "\n"}, 400)
	if !strings.Contains(string(bad), "bad_field") {
		t.Errorf("a value with a line break: %s", bad)
	}
	call("PUT", "/api/v1/workspaces/default/secrets/shop", owner, map[string]any{"code": "not a seed"}, 400)

	for _, k := range []string{key, app.Secret} {
		call("PUT", "/api/v1/workspaces/default/secrets/shop", k, map[string]any{"sites": []string{"evil.test"}}, 403)
		call("DELETE", "/api/v1/workspaces/default/secrets/shop", k, nil, 403)
	}
	call("PUT", "/api/v1/workspaces/"+appWS.ID+"/secrets/mine", app.Secret, map[string]any{"sites": []string{"p1.test"}, "value": "x"}, 403)
	var list struct {
		Secrets []struct {
			Name     string
			Sites    []string
			HasValue bool
		}
		Sealing string
	}
	raw = call("GET", "/api/v1/workspaces/default/secrets", key, nil, 200)
	if json.Unmarshal(raw, &list); len(list.Secrets) != 1 || list.Secrets[0].Name != "shop" || list.Sealing == "" {
		t.Errorf("a key's list: %s", raw)
	}
	call("GET", "/api/v1/workspaces/default/secrets", app.Secret, nil, 404)
	call("GET", "/api/v1/workspaces/"+appWS.ID+"/secrets", app.Secret, nil, 200)
	call("GET", "/api/v1/workspaces/default/secrets", owner, nil, 200)

	// The agent fills it over MCP: the answer has the mask, not the value.
	cs := d.agent(key, "worker")
	tool(t, cs, false, "browser_navigate", map[string]any{"url": "https://shop.test/start"})
	filled := tool(t, cs, false, "browser_fill_secret", map[string]any{"ref": "e1", "secret": "shop"})
	if !strings.Contains(filled, "••••") {
		t.Errorf("the fill's answer:\n%s", filled)
	}
	answers = append(answers, filled, tool(t, cs, false, "browser_snapshot", map[string]any{}))
	if refused := tool(t, cs, true, "browser_screenshot", map[string]any{}); !strings.Contains(refused, "a secret was filled") {
		t.Errorf("a screenshot after the fill: %s", refused)
	}
	d.mu.Lock()
	field := ""
	for _, tb := range d.browsers[len(d.browsers)-1].Tabs() {
		if tb.Field != "" {
			field = tb.Field
		}
	}
	d.mu.Unlock()
	if field != apiValue {
		t.Errorf("the field holds %q", field)
	}
	answers = append(answers, string(call("GET", "/api/v1/workspaces/default/secrets", owner, nil, 200)))
	answers = append(answers, string(call("GET", "/api/v1/workspaces/default/events?limit=100", owner, nil, 200)))
	answers = append(answers, string(call("GET", "/api/v1/state", owner, nil, 200)))

	call("DELETE", "/api/v1/workspaces/default/secrets/shop", owner, nil, 204)
	call("DELETE", "/api/v1/workspaces/default/secrets/shop", owner, nil, 404)

	for _, a := range answers {
		if strings.Contains(a, apiValue) {
			t.Errorf("an answer holds the value: %s", a)
		}
	}
	if strings.Contains(d.logs.String(), apiValue) {
		t.Error("the daemon's log holds the value")
	}
	for _, suffix := range []string{"", "-wal"} {
		data, _ := os.ReadFile(filepath.Join(d.dir, "durablebrowsers.db"+suffix))
		if bytes.Contains(data, []byte(apiValue)) {
			t.Errorf("the database file%s holds the value", suffix)
		}
	}
}
