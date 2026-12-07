package api_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/page"
)

type handoffState struct {
	NeedsYou struct {
		Handoffs []struct {
			ID, WorkspaceID, SessionID, Client, Ask string
			CreatedAt, WaitEndsAt                   int64
		}
	}
}

func (d *daemon) waitHandoffs(n int) handoffState {
	d.t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(3 * time.Millisecond) {
		var s handoffState
		if code := d.call("GET", "/api/v1/state", d.owner.Token(), nil, &s); code != 200 {
			d.t.Fatalf("state: %d", code)
		}
		if len(s.NeedsYou.Handoffs) == n {
			return s
		}
	}
	d.t.Fatalf("the state never showed %d hand-offs", n)
	return handoffState{}
}

func handoffCall(cs *mcp.ClientSession, args map[string]any) <-chan string {
	out := make(chan string, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "browser_handoff", Arguments: args})
		if err != nil {
			out <- "error: " + err.Error()
			return
		}
		text := ""
		for _, c := range res.Content {
			if tc, ok := c.(*mcp.TextContent); ok {
				text += tc.Text
			}
		}
		out <- text
	}()
	return out
}

func handoffAnswer(t *testing.T, got <-chan string) string {
	t.Helper()
	select {
	case s := <-got:
		return s
	case <-time.After(15 * time.Second):
		t.Fatal("the call did not return")
		return ""
	}
}

func TestHandoffDoneOverREST(t *testing.T) {
	d := start(t, t.TempDir(), false)
	cs := d.agent(d.keyWith("claude", "full"), "worker-1")
	id := sessionOf(t, tool(t, cs, false, "browser_navigate", map[string]any{"url": "https://login.test/"}))
	tool(t, cs, false, "browser_snapshot", nil)

	got := handoffCall(cs, map[string]any{"reason": "Type the code from your phone"})
	s := d.waitHandoffs(1)
	hd := s.NeedsYou.Handoffs[0]
	if hd.SessionID != id || hd.Ask != "Type the code from your phone" || hd.Client != "worker-1" || !strings.HasPrefix(hd.ID, "h_") || hd.CreatedAt == 0 {
		t.Fatalf("the hand-off in the state: %+v", hd)
	}
	select {
	case s := <-got:
		t.Fatalf("the call returned before Done: %s", s)
	default:
	}

	// The owner works in the page through the host; the call holds no turn.
	d.mu.Lock()
	b := d.browsers[0]
	d.mu.Unlock()
	b.SetTree([]map[string]any{
		{"nodeId": "1", "ignored": false, "childIds": []string{"2"}, "backendDOMNodeId": 1,
			"role": map[string]any{"value": "RootWebArea"}, "name": map[string]any{"value": "Signed in"}},
		{"nodeId": "2", "ignored": false, "parentId": "1", "backendDOMNodeId": 2,
			"role": map[string]any{"value": "heading"}, "name": map[string]any{"value": "Welcome back"}},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := d.h.Hands(ctx, host.Everywhere(), id, "", func(context.Context, *page.Page) error { return nil }); err != nil {
		t.Fatalf("the owner's hands during the hand-off: %v", err)
	}

	// Not for a workspace key, not for a session that is not there.
	key := d.key("other")
	if code := d.call("POST", "/api/v1/sessions/"+id+"/handoff/done", key, nil, nil); code != 403 {
		t.Errorf("a workspace key said Done: %d", code)
	}
	if code := d.call("POST", "/api/v1/sessions/"+id+"/handoff/done", "", nil, nil); code != 401 {
		t.Errorf("nobody said Done: %d", code)
	}
	if code := d.call("POST", "/api/v1/sessions/s_nothing/handoff/done", d.owner.Token(), nil, nil); code != 404 {
		t.Errorf("Done on no session: %d", code)
	}
	if code := d.call("POST", "/api/v1/sessions/"+id+"/handoff/done", d.login().Value, nil, nil); code != 204 {
		t.Fatalf("Done: %d", code)
	}
	text := handoffAnswer(t, got)
	if !strings.HasPrefix(text, id+" ") || !strings.Contains(text, "the owner is done") || !strings.Contains(text, "Welcome back") {
		t.Errorf("the tool's answer:\n%s", text)
	}
	d.waitHandoffs(0)
	if code := d.call("POST", "/api/v1/sessions/"+id+"/handoff/done", d.owner.Token(), nil, nil); code != 404 {
		t.Errorf("Done twice: %d", code)
	}

	var raw json.RawMessage
	if code := d.call("GET", "/api/v1/sessions/"+id+"/events", d.owner.Token(), nil, &raw); code != 200 {
		t.Fatalf("events: %d", code)
	}
	if strings.Contains(string(raw), "Type the code") || !strings.Contains(string(raw), "needsyou.raised") || !strings.Contains(string(raw), "reason=••••") {
		t.Errorf("the log of the session:\n%s", raw)
	}
}

func TestHandoffCancelAndClose(t *testing.T) {
	d := start(t, t.TempDir(), false)
	cs := d.agent(d.keyWith("claude", "full"), "worker-1")
	id := sessionOf(t, tool(t, cs, false, "browser_navigate", map[string]any{"url": "https://login.test/"}))

	got := handoffCall(cs, map[string]any{"reason": "captcha"})
	d.waitHandoffs(1)
	if code := d.call("POST", "/api/v1/sessions/"+id+"/handoff/cancel", d.owner.Token(), nil, nil); code != 204 {
		t.Fatalf("cancel: %d", code)
	}
	if text := handoffAnswer(t, got); !strings.Contains(text, "cancelled") {
		t.Errorf("after the cancel: %s", text)
	}
	d.waitHandoffs(0)

	got = handoffCall(cs, map[string]any{"reason": "captcha again"})
	d.waitHandoffs(1)
	if code := d.call("DELETE", "/api/v1/sessions/"+id, d.owner.Token(), nil, nil); code != 204 {
		t.Fatalf("close: %d", code)
	}
	if text := handoffAnswer(t, got); !strings.Contains(text, "session ended") {
		t.Errorf("after the close: %s", text)
	}
	d.waitHandoffs(0)
}

func TestHandoffAppKey(t *testing.T) {
	d := start(t, t.TempDir(), false)
	cs := d.agent(d.keyWith("claude", "full"), "worker-1")
	id := sessionOf(t, tool(t, cs, false, "browser_navigate", map[string]any{"url": "https://login.test/"}))
	got := handoffCall(cs, map[string]any{"reason": "log in"})
	d.waitHandoffs(1)
	app := d.appKey("shop", nil)
	if code := d.call("POST", "/api/v1/sessions/"+id+"/handoff/done", app.Secret, nil, nil); code != 404 {
		t.Errorf("an app that does not manage the workspace: %d", code)
	}
	d.call("POST", "/api/v1/sessions/"+id+"/handoff/cancel", d.owner.Token(), nil, nil)
	handoffAnswer(t, got)
}
