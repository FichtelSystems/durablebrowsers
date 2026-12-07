package tools

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/chrome"
	"github.com/FichtelSystems/durablebrowsers/internal/fixture"
	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

func realRig(t *testing.T) (*rig, func() []string) {
	t.Helper()
	dir := t.TempDir()
	var mu sync.Mutex
	var procs []*chrome.Process
	t.Cleanup(func() {
		mu.Lock()
		defer mu.Unlock()
		for _, p := range procs {
			select {
			case <-p.Exited():
			case <-time.After(10 * time.Second):
				p.Kill()
			}
		}
	})
	st, err := store.Open(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	ws, err := st.CreateWorkspace("default", "")
	if err != nil {
		t.Fatal(err)
	}
	h, err := host.New(host.Config{Store: st, DataDir: dir, MaxLive: 4, Launch: func(profile string) (host.Browser, error) {
		p, err := chrome.Launch(chrome.Options{UserDataDir: profile})
		if err != nil {
			return nil, err
		}
		mu.Lock()
		procs = append(procs, p)
		mu.Unlock()
		return realChrome{p}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.Shutdown(); st.Close() })
	subtypes := func() []string {
		mu.Lock()
		defer mu.Unlock()
		var out []string
		for _, p := range procs {
			var res struct {
				TargetInfos []struct {
					Type    string `json:"type"`
					Subtype string `json:"subtype"`
				} `json:"targetInfos"`
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			err := p.Conn.Browser().Call(ctx, "Target.getTargets", nil, &res)
			cancel()
			if err != nil {
				continue
			}
			for _, ti := range res.TargetInfos {
				if ti.Type == "page" && ti.Subtype != "" {
					out = append(out, ti.Subtype)
				}
			}
		}
		return out
	}
	return &rig{t: t, r: New(h, st), c: Caller{WorkspaceID: ws.ID, Client: "test", Tools: SetFull}}, subtypes
}

var refOf = regexp.MustCompile(`(button|link) "([^"]*)" \[ref=((?:t[0-9]+)?e[0-9]+)\]`)

func ref(t *testing.T, text, role, name string) string {
	t.Helper()
	for _, m := range refOf.FindAllStringSubmatch(text, -1) {
		if m[1] == role && m[2] == name {
			return m[3]
		}
	}
	t.Fatalf("no %s %q in:\n%s", role, name, text)
	return ""
}

func (g *rig) untilSays(tool, args, want string) string {
	g.t.Helper()
	var text string
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		text = g.ok(tool, args)
		if strings.Contains(text, want) {
			return text
		}
	}
	g.t.Fatalf("%s %s never said %q; the last answer:\n%s", tool, args, want, text)
	return ""
}

func TestRealTabs(t *testing.T) {
	if os.Getenv("DURABLEBROWSERS_REAL_CHROME") == "" {
		t.Skip("set DURABLEBROWSERS_REAL_CHROME=1 to start a real browser")
	}
	site := fixture.Start(t)
	g, subtypes := realRig(t)
	s := g.open("tabs")
	on := fmt.Sprintf(`"session": %q`, s)

	snap := g.ok("browser_navigate", `{"url": "`+site.URL+`/popup", `+on+`}`)
	click := g.ok("browser_click", `{"ref": "`+ref(t, snap, "button", "Open pop-up")+`", `+on+`}`)
	if !strings.Contains(click, "a new tab opened: t2") {
		t.Errorf("the click that opened a pop-up did not say so:\n%s", click)
	}
	list := g.untilSays("browser_tabs", `{`+on+`}`, "  t2 ")
	if !strings.Contains(list, "> t1 ") || !strings.Contains(list, "  t2 \"Pop-up child\" "+site.URL+"/popup/child") {
		t.Errorf("the list:\n%s", list)
	}

	sel := g.ok("browser_tabs", `{"action": "select", "tab": "t2", `+on+`}`)
	if !strings.Contains(sel, `heading "I am the pop-up"`) || !strings.Contains(sel, "tab t2 (2 open)") {
		t.Fatalf("select:\n%s", sel)
	}
	home := ref(t, snap, "button", "Open pop-up")
	if res := g.call("browser_click", `{"ref": "`+home+`", `+on+`}`); !res.IsError || !strings.Contains(res.Text, "is from tab t1") {
		t.Errorf("t1's %s in the pop-up: %+v", home, res)
	}
	closeRef := ref(t, sel, "button", "Close this window")
	g.ok("browser_click", `{"ref": "`+closeRef+`", `+on+`}`)
	back := g.untilSays("browser_tabs", `{`+on+`}`, "> t1 ")
	if strings.Contains(back, "  t2 ") {
		t.Errorf("the pop-up closed itself and is still listed:\n%s", back)
	}
	// The pop-up's ref does not act in the first tab.
	if again := g.call("browser_click", `{"ref": "`+closeRef+`", `+on+`}`); !again.IsError || !strings.Contains(again.Text, "is from tab t2") {
		t.Errorf("a ref of the closed pop-up in the first tab: %+v", again)
	}

	g.ok("browser_evaluate", `{"expression": "(() => { const s = document.createElement('script'); s.type = 'speculationrules'; s.textContent = JSON.stringify({prerender: [{source: 'list', urls: ['/popup/child']}]}); document.head.append(s); return 1 })()", `+on+`}`)
	time.Sleep(2 * time.Second)
	if st := subtypes(); len(st) == 0 {
		t.Log("headless Chrome made no prerender target: the prerender case proves nothing here")
	} else {
		t.Logf("Chrome made page targets with subtypes %v", st)
	}
	if after := g.ok("browser_tabs", `{`+on+`}`); strings.Contains(after, "  t") || !strings.Contains(after, "> t1 ") {
		t.Errorf("a prerender became a tab:\n%s", after)
	}

	// A link with target=_blank is a tab too; the tool closes it.
	snap = g.ok("browser_snapshot", `{`+on+`}`)
	g.ok("browser_click", `{"ref": "`+ref(t, snap, "link", "Open in a new tab")+`", `+on+`}`)
	g.untilSays("browser_tabs", `{`+on+`}`, "  t3 ")
	g.ok("browser_tabs", `{"action": "select", "tab": "t3", `+on+`}`)
	cl := g.ok("browser_tabs", `{"action": "close", "tab": "t3", `+on+`}`)
	if !strings.Contains(cl, "closed t3, back on t1") || !strings.Contains(cl, `heading "Pop-ups"`) {
		t.Errorf("close:\n%s", cl)
	}
	if strings.Contains(g.ok("browser_tabs", `{`+on+`}`), "t3") {
		t.Error("the closed tab is still listed")
	}

	// Sleep and wake keep every tab.
	res := g.call("browser_open", `{"profile": "tabs"}`)
	if res.IsError {
		t.Fatal(res.Text)
	}
	ps, _, _ := strings.Cut(res.Text, " ")
	pon := fmt.Sprintf(`"session": %q`, ps)
	snap = g.ok("browser_navigate", `{"url": "`+site.URL+`/popup", `+pon+`}`)
	g.ok("browser_click", `{"ref": "`+ref(t, snap, "link", "Open in a new tab")+`", `+pon+`}`)
	g.untilSays("browser_tabs", `{`+pon+`}`, "  t2 ")
	g.ok("browser_tabs", `{"action": "select", "tab": "t2", `+pon+`}`)
	g.ok("browser_close", `{"keep": true, `+pon+`}`)
	woke := g.ok("browser_tabs", `{`+pon+`}`)
	if !strings.Contains(woke, "> t2 ") || !strings.Contains(woke, "  t1 ") || !strings.Contains(woke, "/popup/child") {
		t.Errorf("after the sleep:\n%s", woke)
	}
}
