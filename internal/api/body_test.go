package api_test

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestToolBodyTakesAnUpload(t *testing.T) {
	d := start(t, t.TempDir(), false)
	app := d.appKey("softpipe", nil)
	ws := d.workspace(app.Secret, "p1")
	x := d.openIn(app.Secret, ws.ID, map[string]string{})
	data := base64.StdEncoding.EncodeToString(make([]byte, 3<<20))
	var res struct {
		Text    string
		IsError bool
	}
	body := map[string]any{"ref": "e3", "files": []map[string]any{{"name": "a.bin", "data": data}}}
	if code := d.call("POST", "/api/v1/sessions/"+x+"/tools/browser_upload", app.Secret, body, &res); code != 200 || strings.Contains(res.Text, "body") {
		t.Errorf("a 4 MB body: %d %+v", code, res)
	}
	var refused struct {
		Error struct{ Code, Message string }
	}
	if code := d.call("POST", "/api/v1/sessions/"+x+"/tools/browser_navigate", app.Secret, map[string]any{"url": data}, &refused); code != 413 || refused.Error.Code != "too_large" {
		t.Errorf("a 4 MB body of another tool: %d %+v", code, refused)
	}
	big := map[string]any{"name": strings.Repeat("x", 2<<20)}
	if code := d.call("POST", "/api/v1/workspaces", app.Secret, big, &refused); code != 413 || !strings.Contains(refused.Error.Message, "at most 1024 KB") {
		t.Errorf("a 2 MB body on another route: %d %+v", code, refused)
	}
}

func TestMCPBodyTakesAnUpload(t *testing.T) {
	d := start(t, t.TempDir(), false)
	key := d.keyWith("claude", "full")
	cs := d.agent(key, "worker-1")
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	data := base64.StdEncoding.EncodeToString(make([]byte, 6<<20))
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "browser_upload", Arguments: map[string]any{"ref": "e3", "files": []map[string]any{{"name": "a.bin", "data": data}}}})
	if err != nil {
		t.Fatalf("an 8 MB upload: %v", err)
	}
	_ = res // the fake page has no ref e3: the tool answers with an error, after the body got through
	if _, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "browser_navigate", Arguments: map[string]any{"url": data}}); err == nil {
		t.Error("an 8 MB call of another tool got through")
	}
}
