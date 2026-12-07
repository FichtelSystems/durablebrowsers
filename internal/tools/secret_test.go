package tools

import (
	"bytes"
	"context"
	"encoding/base32"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/secrets"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

// The value and the seed of the tests' secret.
const (
	fillValue = `Tr0ub4dor&3 "x" <y>`
	fillCode  = "081804" // RFC 6238's seed at 1111111085
)

var fillSeed = base32.StdEncoding.EncodeToString([]byte("12345678901234567890"))

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// secretRig is a rig whose registry keeps secrets, whose host logs into a buffer, and whose browsers setup
// prepares.
func secretRig(t *testing.T, setup func(*cdptest.Browser)) (*rig, *syncBuffer, string) {
	t.Helper()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "t.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	ws, err := st.CreateWorkspace("default", "")
	if err != nil {
		t.Fatal(err)
	}
	logs := &syncBuffer{}
	g := &rig{t: t, c: Caller{WorkspaceID: ws.ID, Client: "test", Tools: SetFull}}
	h, err := host.New(host.Config{Store: st, DataDir: dir, MaxLive: 4, Log: slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})), Launch: func(string) (host.Browser, error) {
		b := cdptest.New()
		// The fake page's field is a password field that asks for a one-time code: it takes both the value and the
		// code.
		b.Kinds[cdptest.NodeField] = "input:password:one-time-code"
		if setup != nil {
			setup(b)
		}
		g.mu.Lock()
		g.browsers = append(g.browsers, b)
		g.mu.Unlock()
		return b, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.Shutdown(); st.Close() })
	g.r = New(h, st)
	sealer, err := secrets.NewSealer(dir)
	if err != nil {
		t.Fatal(err)
	}
	g.r.Secrets = secrets.New(st, sealer)
	g.r.Secrets.Now = func() time.Time { return time.Unix(1111111085, 0) }
	sites, value, seed := []string{"shop.test"}, fillValue, fillSeed
	if _, _, err := g.r.Secrets.Set(ws.ID, "shop", secrets.Change{Sites: &sites, Value: &value, Seed: &seed}); err != nil {
		t.Fatal(err)
	}
	return g, logs, dbPath
}

// A fill of a secret types it, and nothing the daemon answers, logs or stores holds it afterwards: no answer
// of any tool (the page showing it in its title, its console and an address included), no event, not the
// daemon's log, not the database file, and no picture is taken.
func TestFillSecretLeavesNoTrace(t *testing.T) {
	g, logs, dbPath := secretRig(t, nil)
	var answers []string
	shown := false // a secret may be on screen
	call := func(tool, args string) *Result {
		t.Helper()
		res := g.call(tool, args)
		answers = append(answers, res.Text)
		if shown && (len(res.Image) > 0 || len(res.Images) > 0) {
			t.Errorf("%s answered with a picture while a secret shows", tool)
		}
		return res
	}
	call("browser_navigate", `{"url": "https://shop.test/start"}`)
	call("browser_console", `{}`) // starts recording
	call("browser_network", `{}`)
	shown = true
	res := call("browser_fill_secret", `{"ref": "e1", "secret": "shop"}`)
	if res.IsError || !strings.Contains(res.Text, `filled secret shop into textbox "Search"`) || !strings.Contains(res.Text, `textbox "Search" [ref=e1]: ••••`) {
		t.Fatalf("fill:\n%s", res.Text)
	}
	tab := g.tab()
	if tab.Field != fillValue {
		t.Fatalf("the field holds %q", tab.Field)
	}
	b := g.browser()
	// The title has the value across the 120 characters a head line keeps.
	b.Edit(tab.ID, func(t *cdptest.Tab) { t.Title = strings.Repeat("w", 115) + fillValue })
	b.Console(tab.ID, "log", "password is "+fillValue)
	b.NetGet(tab.ID, "r1", "https://shop.test/login?pw="+url.QueryEscape(fillValue), "XHR", 200, 10)
	call("browser_snapshot", `{}`)
	call("browser_find", `{"text": "Search"}`)
	call("browser_read", `{}`)
	for n := 1; n <= 3; n++ {
		call("browser_read", fmt.Sprintf(`{"maxChars": 3, "page": %d}`, n))
	}
	call("browser_console", `{}`)
	call("browser_network", `{}`)
	call("browser_tabs", `{}`)
	for _, tool := range []string{"browser_screenshot", "browser_evaluate", "browser_animation"} {
		args := `{}`
		switch tool {
		case "browser_evaluate":
			args = `{"expression": "document.querySelector('input').value"}`
		case "browser_animation":
			args = `{"ref": "e2"}`
		}
		if res := call(tool, args); !res.IsError || !strings.Contains(res.Text, "a secret was filled") {
			t.Errorf("%s while a secret shows:\n%s", tool, res.Text)
		}
	}
	// The one-time code: typed, and in no answer either.
	res = call("browser_fill_secret", `{"ref": "e1", "secret": "shop", "code": true}`)
	if res.IsError || !strings.Contains(res.Text, "filled the one-time code of shop") {
		t.Fatalf("code:\n%s", res.Text)
	}
	if got := g.tab().Field; got != fillCode {
		t.Fatalf("the field holds the code %q", got)
	}
	call("browser_snapshot", `{}`)
	// Another document: pictures again.
	shown = false
	call("browser_navigate", `{"url": "https://shop.test/next"}`)
	if res := call("browser_screenshot", `{}`); res.IsError {
		t.Errorf("a screenshot after a load: %s", res.Text)
	}
	call("browser_navigate", `{"url": "https://shop.test/account?u=`+url.QueryEscape(fillValue)+`"}`)
	g.browser().Edit(g.tab().ID, func(t *cdptest.Tab) { t.Title = "Hello " + fillValue })
	call("browser_tabs", `{}`)
	call("browser_close", `{}`)

	leaks := []string{fillValue, url.QueryEscape(fillValue), "Tr0ub4dor", fillCode, fillSeed, "12345678901234567890"}
	look := func(where, text string) {
		t.Helper()
		for _, l := range leaks {
			if strings.Contains(text, l) {
				t.Errorf("%s holds %q:\n%s", where, l, text)
			}
		}
	}
	for _, a := range answers {
		look("an answer", a)
	}
	events, err := g.r.store.EventsAfter(0, []string{g.c.WorkspaceID}, 1000)
	if err != nil || len(events) == 0 {
		t.Fatalf("events: %d %v", len(events), err)
	}
	for _, e := range events {
		look("an event", strings.Join([]string{e.Text, e.Args, e.Tool, e.Actor, e.Item, e.State}, "\n"))
		if e.Tool == "browser_fill_secret" && !strings.Contains(e.Args, "secret=••••") {
			t.Errorf("the secret's argument is not masked: %q", e.Args)
		}
	}
	look("the daemon's log", logs.String())
	for _, suffix := range []string{"", "-wal"} {
		data, err := os.ReadFile(dbPath + suffix)
		if err != nil && suffix == "" {
			t.Fatal(err)
		}
		for _, l := range leaks {
			if bytes.Contains(data, []byte(l)) {
				t.Errorf("the database file%s holds %q", suffix, l)
			}
		}
	}
	if list, _ := g.r.Secrets.List(g.c.WorkspaceID); list[0].Uses != 2 {
		t.Errorf("uses: %+v", list)
	}
}

// A secret is refused on a page of another site, over http, and in a frame of another site; the field gets
// nothing and the log says refused.
func TestFillSecretRefusedElsewhere(t *testing.T) {
	g, _, _ := secretRig(t, func(b *cdptest.Browser) {
		b.Frame = cdptest.LocalFrame
		b.FrameOrigin = "https://ads.test"
	})
	for _, addr := range []string{"https://evil.test/login", "http://shop.test/login", "https://shop.test.evil.test/"} {
		g.call("browser_navigate", `{"url": "`+addr+`"}`)
		res := g.call("browser_fill_secret", `{"ref": "e1", "secret": "shop"}`)
		if !res.IsError || !strings.Contains(res.Text, "the secret was not filled") || strings.Contains(res.Text, "evil") {
			t.Errorf("%s:\n%s", addr, res.Text)
		}
		if got := g.tab().Field; got != "" {
			t.Errorf("%s: the field got %q", addr, got)
		}
	}
	g.call("browser_navigate", `{"url": "https://shop.test/start"}`)
	s := g.call("browser_snapshot", `{}`).Text
	ref := ""
	for _, line := range strings.Split(s, "\n") {
		if strings.Contains(line, `textbox "Message"`) {
			_, after, _ := strings.Cut(line, "[ref=")
			ref, _, _ = strings.Cut(after, "]")
		}
	}
	if ref == "" {
		t.Fatalf("no field in the frame:\n%s", s)
	}
	res := g.call("browser_fill_secret", `{"ref": "`+ref+`", "secret": "shop"}`)
	if !res.IsError || !strings.Contains(res.Text, "not one of the secret's sites") {
		t.Errorf("a frame of another site:\n%s", res.Text)
	}
	if got := g.tab().FrameField; got != "" {
		t.Errorf("the frame got %q", got)
	}
	if res := g.call("browser_screenshot", `{}`); res.IsError {
		t.Errorf("a refused fill holds the pictures: %s", res.Text)
	}
	if res := g.call("browser_fill_secret", `{"ref": "e1", "secret": "nope"}`); !res.IsError || !strings.Contains(res.Text, "no secret nope") {
		t.Errorf("an unknown secret:\n%s", res.Text)
	}
	events, _ := g.r.store.EventsAfter(0, []string{g.c.WorkspaceID}, 1000)
	refused := 0
	for _, e := range events {
		if e.Tool == "browser_fill_secret" && e.Text == ReasonRefused {
			refused++
		}
	}
	if refused != 4 {
		t.Errorf("%d fills logged as refused, want 4", refused)
	}
	// A registry without a box says so.
	g.r.Secrets = nil
	if res, _ := g.r.Call(context.Background(), g.c, "browser_fill_secret", []byte(`{"ref": "e1", "secret": "shop"}`)); !res.IsError || !strings.Contains(res.Text, "keeps no secrets") {
		t.Errorf("no box: %s", res.Text)
	}
}
