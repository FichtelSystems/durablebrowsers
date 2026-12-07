package tools

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

func TestKeySetOfAStoreThatFails(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	r := &Registry{store: st, tools: base}
	k := store.Key{Kind: store.KeyWorkspace, WorkspaceID: "ws_gone", Tools: SetFull}
	if set, err := r.KeySet(k); err != nil || set != none {
		t.Errorf("a key of a workspace that is not there: %q %v", set, err)
	}
	if set, err := r.KeySet(store.Key{Kind: store.KeyApp, Tools: SetFull}); err != nil || set != SetFull {
		t.Errorf("an app key: %q %v", set, err)
	}
	st.Close()
	if set, err := r.KeySet(k); err == nil {
		t.Errorf("a store that fails gave %q", set)
	}
}

// A caller without a key is the owner: it calls every tool whatever its Tools says, so a test or a route that
// builds an owner's caller cannot be held to core by a forgotten field.
func TestOwnerCallsEveryToolAKeyOnlyItsSet(t *testing.T) {
	g := newRig(t)
	g.c.Tools = ""
	if _, err := g.r.Call(context.Background(), g.c, "browser_cookies", json.RawMessage(`{}`)); errors.Is(err, ErrNotInSet) {
		t.Errorf("the owner was refused a full tool: %v", err)
	}
	g.c.KeyID = "k_test"
	if _, err := g.r.Call(context.Background(), g.c, "browser_cookies", json.RawMessage(`{}`)); !errors.Is(err, ErrNotInSet) {
		t.Errorf("a key without a set called a full tool: %v", err)
	}
}

func TestAnswerNamesTheSetOfAToolOutsideIt(t *testing.T) {
	g := newRig(t)
	// The key's browser is opened with the full set it will not have below.
	g.c.KeyID = "k_core"
	g.call("browser_navigate", `{"url": "https://shop.test/start"}`)
	g.call("browser_snapshot", `{}`)
	g.browser().Change(func() { g.browser().Kinds[cdptest.NodeLink] = "file" })
	fill := `{"fields": [{"ref": "e3", "value": "x"}]}`
	const hint = "browser_upload is in the full tool set; this key has "

	g.c.Tools = SetCore
	res := g.call("browser_fill", fill)
	if !res.IsError || !strings.Contains(res.Text, "use browser_upload") {
		t.Fatalf("a file input filled: %+v", res)
	}
	if want := "\n" + hint + "core (the owner can add it: durablebrowsers key tools)"; !strings.HasSuffix(res.Text, want) || strings.Count(res.Text, hint) != 1 {
		t.Errorf("a core key: %q", res.Text)
	}
	g.c.Tools = "browser_fill"
	if res := g.call("browser_fill", fill); !strings.Contains(res.Text, hint+"a list (") {
		t.Errorf("a key with a list: %q", res.Text)
	}
	g.c.Tools = SetFull
	if res := g.call("browser_fill", fill); !res.IsError || strings.Contains(res.Text, "tool set") {
		t.Errorf("a full key: %+v", res)
	}
	g.c.KeyID, g.c.Tools = "", SetCore
	g.call("browser_navigate", `{"url": "https://shop.test/start"}`)
	g.call("browser_snapshot", `{}`)
	g.browser().Change(func() { g.browser().Kinds[cdptest.NodeLink] = "file" })
	if res := g.call("browser_fill", fill); !res.IsError || !strings.Contains(res.Text, "use browser_upload") || strings.Contains(res.Text, "tool set") {
		t.Errorf("the owner: %+v", res)
	}
}

// A key of the view role is refused every tool before the tool runs, and writes nothing to the log; its set
// is none whatever it stores.
func TestViewKeyCallsNoTool(t *testing.T) {
	g := newRig(t)
	g.c.KeyID, g.c.View = "k_view", true
	before, _ := g.r.store.LastEventID()
	for _, name := range []string{"browser_navigate", "browser_snapshot", "browser_cookies"} {
		if res, err := g.r.Call(context.Background(), g.c, name, json.RawMessage(`{"url":"https://example.com"}`)); !errors.Is(err, ErrViewRole) || res != nil {
			t.Errorf("%s for a view key: %v %v", name, res, err)
		}
	}
	if after, _ := g.r.store.LastEventID(); after != before {
		t.Error("a refused call of a view key was written to the log")
	}
	if len(g.browsers) != 0 {
		t.Error("a view key's call started a browser")
	}
	if set, err := g.r.KeySet(store.Key{Kind: store.KeyWorkspace, WorkspaceID: g.c.WorkspaceID, Role: store.RoleView, Tools: SetFull}); err != nil || set != none || len(g.r.Of(set)) != 0 {
		t.Errorf("a view key's set: %q %v", set, err)
	}
}
