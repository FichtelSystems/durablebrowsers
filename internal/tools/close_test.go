package tools

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

func TestCloseLetsGoBeforeItSleeps(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	ws, err := st.CreateWorkspace("default", "")
	if err != nil {
		t.Fatal(err)
	}
	var h *host.Host
	var watching atomic.Value // the session to look at, once there is one
	var asleepAndCurrent atomic.Bool
	h, err = host.New(host.Config{Store: st, DataDir: dir, MaxLive: 4,
		Launch: func(string) (host.Browser, error) { return cdptest.New(), nil },
		OnChange: func() {
			id, _ := watching.Load().(string)
			if id == "" {
				return
			}
			x, err := st.Session(id)
			if err != nil || x.State != store.StateHibernated {
				return
			}
			if cur, err := h.Current(ws.ID, store.Actor{KeyID: "k", Client: "a"}); err == nil && cur.ID == id {
				asleepAndCurrent.Store(true)
			} else if err != nil && !errors.Is(err, store.ErrNotFound) {
				t.Errorf("current: %v", err)
			}
		}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.Shutdown(); st.Close() })
	r := New(h, st)
	c := Caller{WorkspaceID: ws.ID, KeyID: "k", Client: "a"}
	call := func(tool, args string) string {
		t.Helper()
		res, err := r.Call(context.Background(), c, tool, json.RawMessage(args))
		if err != nil || res.IsError {
			t.Fatalf("%s: %v %+v", tool, err, res)
		}
		return res.Text
	}
	opened := call("browser_open", `{"profile": "p"}`)
	id, _, _ := strings.Cut(opened, " ")
	watching.Store(id)
	call("browser_close", `{"keep": true}`)
	if asleepAndCurrent.Load() {
		t.Error("the session was asleep and still the client's current one")
	}
	if x, _ := st.Session(id); x.State != store.StateHibernated {
		t.Errorf("after the close: %s", x.State)
	}
}
