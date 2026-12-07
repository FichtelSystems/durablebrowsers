package tools

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp"
	"github.com/FichtelSystems/durablebrowsers/internal/chrome"
	"github.com/FichtelSystems/durablebrowsers/internal/fixture"
	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

type realChrome struct{ *chrome.Process }

func (b realChrome) CDP() *cdp.Conn { return b.Process.Conn }

// A state exported from a session signed in on the fixture site makes an ephemeral session signed in when it
// is imported there, and its localStorage is there too, written before the site's own scripts by the script
// the import left in the tab.
func TestRealStateSignsAnotherSessionIn(t *testing.T) {
	if os.Getenv("DURABLEBROWSERS_REAL_CHROME") == "" {
		t.Skip("set DURABLEBROWSERS_REAL_CHROME=1 to start a real browser")
	}
	site := fixture.Start(t)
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
	g := &rig{t: t, r: New(h, st), c: Caller{WorkspaceID: ws.ID, Client: "test"}}

	a, b := g.open("a"), g.open("b")
	// A signs in, and the site's origin has localStorage.
	if text := g.ok("browser_navigate", `{"url": "`+site.URL+`/login/submit?user=dw", "session": "`+a+`"}`); !strings.Contains(text, "Signed in as dw") {
		t.Fatalf("the login:\n%s", text)
	}
	origin := strings.TrimRight(site.URL, "/")
	local := `{"origins": [{"origin": "` + origin + `", "localStorage": [{"name": "token", "value": "abc"}]}]}`
	g.ok("browser_state", `{"action": "import", "session": "`+a+`", "state": `+local+`}`)
	text := g.ok("browser_state", `{"action": "export", "session": "`+a+`"}`)
	name, path := g.exported(text)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		Cookies []struct{ Name, Value string }
		Origins []struct {
			Origin       string
			LocalStorage []struct{ Name, Value string }
		}
	}
	if err := json.Unmarshal(data, &out); err != nil || len(out.Cookies) != 1 || out.Cookies[0].Name != "user" || out.Cookies[0].Value != "dw" ||
		len(out.Origins) != 1 || out.Origins[0].Origin != origin || len(out.Origins[0].LocalStorage) != 1 || out.Origins[0].LocalStorage[0].Value != "abc" {
		t.Fatalf("the exported state (%v): %s", err, data)
	}

	// B is its own context: not signed in.
	if text := g.ok("browser_navigate", `{"url": "`+site.URL+`/account", "session": "`+b+`"}`); !strings.Contains(text, "Signed in as nobody") {
		t.Fatalf("b before the import:\n%s", text)
	}
	g.ok("browser_navigate", `{"url": "about:blank", "session": "`+b+`"}`)
	g.ok("browser_state", `{"action": "import", "session": "`+b+`", "file": `+jsonString(name)+`}`)
	if text := g.ok("browser_navigate", `{"url": "`+site.URL+`/account", "session": "`+b+`"}`); !strings.Contains(text, "Signed in as dw") {
		t.Errorf("b after the import is not signed in:\n%s", text)
	}
	if text := g.ok("browser_state", `{"action": "export", "inline": true, "session": "`+b+`"}`); !strings.Contains(text, `"token"`) || !strings.Contains(text, `"abc"`) {
		t.Errorf("b's localStorage after the import:\n%s", text)
	}
	// A cookie cleared in b signs it out again, and the other session stays in.
	g.ok("browser_cookies", `{"action": "clear", "site": "127.0.0.1", "session": "`+b+`"}`)
	if text := g.ok("browser_navigate", `{"url": "`+site.URL+`/account", "session": "`+b+`"}`); !strings.Contains(text, "Signed in as nobody") {
		t.Errorf("b after the clear:\n%s", text)
	}
	if text := g.ok("browser_navigate", `{"url": "`+site.URL+`/account", "session": "`+a+`"}`); !strings.Contains(text, "Signed in as dw") {
		t.Errorf("a after b's clear:\n%s", text)
	}

	// What Chrome refuses is told, not guessed: sameSite None without secure.
	if res := g.call("browser_cookies", `{"action": "set", "session": "`+a+`", "cookies": [{"name": "x", "value": "v", "domain": "shop.test", "sameSite": "None"}]}`); !res.IsError || !strings.Contains(res.Text, "sameSite None needs secure") {
		t.Errorf("sameSite None without secure: %+v", res)
	}

	g.ok("browser_cookies", `{"action": "set", "session": "`+a+`", "cookies": [
		{"name": "host", "value": "1", "domain": "shop.test", "path": "/x", "expires": 4102444800, "httpOnly": true, "secure": true, "sameSite": "Strict"},
		{"name": "dom", "value": "2", "domain": ".shop.test", "secure": true, "sameSite": "None"},
		{"name": "url", "value": "3", "url": "https://www.shop.test/app"}]}`)
	lines := func(session string) string {
		text := g.ok("browser_cookies", `{"site": "shop.test", "session": "`+session+`"}`)
		_, body, _ := strings.Cut(text, "\n")
		return body
	}
	want := lines(a)
	if strings.Count(want, "\n") != 3 {
		t.Fatalf("the cookies of a:\n%s", want)
	}
	again := g.ok("browser_state", `{"action": "export", "session": "`+a+`"}`)
	againName, _ := g.exported(again)
	c := g.open("c")
	g.ok("browser_state", `{"action": "import", "session": "`+c+`", "file": `+jsonString(againName)+`}`)
	if got := lines(c); got != want {
		t.Errorf("the cookies of c after the import:\n%s\nwant those of a:\n%s", got, want)
	}
}
