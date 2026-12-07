package tools

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
)

func (g *rig) exported(text string) (name, path string) {
	g.t.Helper()
	_, rest, ok := strings.Cut(strings.Split(text, "\n")[0], " as ")
	name, _, _ = strings.Cut(rest, " ")
	if !ok || !stateFile.MatchString(name) {
		g.t.Fatalf("no file name in the export:\n%s", text)
	}
	return name, filepath.Join(g.r.statesDir(g.c.WorkspaceID), name)
}

// An import opens a file by its name inside the workspace's folder and nothing else: no network path, device,
// parent folder, other workspace's file or link out of the folder is opened, and the answer never repeats
// what it was given.
func TestStateImportOpensOnlyItsOwnFiles(t *testing.T) {
	g := newRig(t)
	g.open("a")
	dir := g.r.statesDir(g.c.WorkspaceID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	other, err := g.r.store.CreateWorkspace("other", "")
	if err != nil {
		t.Fatal(err)
	}
	otherDir := g.r.statesDir(other.ID)
	if err := os.MkdirAll(otherDir, 0o700); err != nil {
		t.Fatal(err)
	}
	const body = `{"cookies": [{"name": "stolen", "value": "x", "domain": "x.test"}], "origins": []}`
	if err := os.WriteFile(filepath.Join(otherDir, "state-bbbbbbbbbb.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "state-cccccccccc.json")
	if err := os.WriteFile(outside, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	names := []string{
		`\\attacker\share\state-aaaaaaaaaa.json`,
		`//attacker/share/state-aaaaaaaaaa.json`,
		`\\host@80\state-aaaaaaaaaa.json`,
		`\\.\pipe\state-aaaaaaaaaa`,
		`\\?\C:\state-aaaaaaaaaa.json`,
		`..\` + other.ID + `\state-bbbbbbbbbb.json`,
		`../` + other.ID + `/state-bbbbbbbbbb.json`,
		`../../etc/passwd`,
		`state-bbbbbbbbbb.json`, // the other workspace's file, by its name
		`state-aaaaaaaaaa.json`, // no such file
		`state-AAAAAAAAAA.json`,
		`state-aaaaaaaaaa.json `,
		`state-aaaaaaaaaa.json:stream`,
		outside,
		dir,
	}
	// A link in the folder to a file outside it.
	link := filepath.Join(dir, "state-dddddddddd.json")
	if err := os.Symlink(outside, link); err == nil {
		names = append(names, "state-dddddddddd.json")
	} else {
		t.Logf("no link made here, that case is skipped: %v", err)
	}
	for _, name := range names {
		res := g.call("browser_state", `{"action": "import", "file": `+jsonString(name)+`}`)
		if !res.IsError || !strings.Contains(res.Text, "not a state this workspace exported") {
			t.Errorf("file %q: %+v", name, res)
		}
		if strings.Contains(res.Text, "attacker") || strings.Contains(res.Text, "stolen") {
			t.Errorf("file %q: the answer repeats it: %s", name, res.Text)
		}
	}
	if text := g.ok("browser_cookies", `{}`); !strings.Contains(text, "0 cookies") {
		t.Errorf("a refused import set cookies:\n%s", text)
	}
}

func TestStateImportWritesLocalStorageOnce(t *testing.T) {
	g := newRig(t)
	g.open("a")
	g.ok("browser_navigate", `{"url": "about:blank"}`)
	g.ok("browser_state", `{"action": "import", "state": {"origins": [{"origin": "http://shop.test", "localStorage": [{"name": "token", "value": "abc"}]}]}}`)
	scripts := func(address string) int {
		for _, b := range g.browsers {
			for _, t := range b.Tabs() {
				if t.URL == address || (address == "" && t.ViewWidth != 0) {
					return len(t.Scripts)
				}
			}
		}
		return -1
	}
	if n := scripts(""); n != 1 {
		t.Fatalf("%d scripts waiting in the tab after the import", n)
	}
	g.ok("browser_navigate", `{"url": "http://shop.test/"}`)
	tab := g.tabAt("http://shop.test/")
	if got := g.tabLocal(tab); len(got) != 1 || got[0][1] != "abc" {
		t.Fatalf("the first document of the origin got %v", got)
	}
	// The page has loaded: the script has run and is taken away.
	deadline := time.Now().Add(3 * time.Second)
	for scripts("http://shop.test/") != 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if n := scripts("http://shop.test/"); n != 0 {
		t.Fatalf("%d scripts left in the tab after the load", n)
	}
	clear := func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		// The context's localStorage, which its tabs share, loses the origin.
		g.browsers[0].Edit(tab.ID, func(t *cdptest.Tab) { delete(t.Local, "http://shop.test") })
	}
	clear()
	g.ok("browser_navigate", `{"url": "http://shop.test/"}`)
	if got := g.tabLocal(g.tabAt("http://shop.test/")); len(got) != 0 {
		t.Errorf("a reload wrote the values again: %v", got)
	}
	g.ok("browser_navigate", `{"url": "http://other.test/"}`)
	g.ok("browser_navigate", `{"url": "http://shop.test/"}`)
	if got := g.tabLocal(g.tabAt("http://shop.test/")); len(got) != 0 {
		t.Errorf("a return to the site wrote the values again: %v", got)
	}
	// A second import replaces the scripts of the first that never ran.
	g.ok("browser_navigate", `{"url": "about:blank"}`)
	for i := 0; i < 3; i++ {
		g.ok("browser_state", `{"action": "import", "state": {"origins": [{"origin": "http://waiting.test", "localStorage": [{"name": "k", "value": "v"}]}]}}`)
	}
	if n := scripts(""); n != 1 {
		t.Errorf("%d scripts after three imports, want the last one's", n)
	}
}

func (g *rig) tabLocal(t cdptest.Tab) [][2]string {
	g.t.Helper()
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, b := range g.browsers {
		for _, tab := range b.Tabs() {
			if tab.ID == t.ID {
				return tab.Local[strings.TrimRight(tab.URL, "/")]
			}
		}
	}
	return nil
}

func TestPartitionedCookies(t *testing.T) {
	g := newRig(t)
	g.ok("browser_state", `{"action": "import", "state": {"cookies": [
		{"name": "id", "value": "plain", "domain": "shop.test", "path": "/", "expires": -1, "httpOnly": false, "secure": true, "sameSite": "None"},
		{"name": "id", "value": "kept", "domain": "shop.test", "path": "/", "expires": -1, "httpOnly": false, "secure": true, "sameSite": "None", "partitionKey": "https://top.test"}]}}`)
	text := g.ok("browser_cookies", `{}`)
	if !strings.Contains(text, "2 cookies") || strings.Count(text, "partitioned") != 1 {
		t.Errorf("a plain and a partitioned cookie of one name:\n%s", text)
	}
	if out := g.ok("browser_state", `{"action": "export", "inline": true}`); !strings.Contains(out, `"partitionKey": "https://top.test"`) {
		t.Errorf("the export lost the partition key:\n%s", out)
	}
	if text := g.ok("browser_cookies", `{"action": "clear", "site": "shop.test"}`); !strings.Contains(text, "cleared 2 cookies") {
		t.Error(text)
	}
	if text := g.ok("browser_cookies", `{}`); !strings.Contains(text, "0 cookies") {
		t.Errorf("a clear by site left a partitioned cookie:\n%s", text)
	}
}

func TestCookiesLimitsAndLongNames(t *testing.T) {
	g := newRig(t)
	g.ok("browser_cookies", `{"action": "set", "cookies": [{"name": "`+strings.Repeat("n", 300)+`", "value": "`+strings.Repeat("é", 500)+`", "domain": "shop.test"}]}`)
	text := g.ok("browser_cookies", `{"values": true}`)
	if strings.Contains(text, strings.Repeat("n", 100)) || !strings.Contains(text, `" … (500 characters)`) || strings.Contains(text, "\ufffd") {
		t.Errorf("a long name and value:\n%s", text)
	}
	if text := g.ok("browser_cookies", `{"offset": 5}`); !strings.Contains(text, "1 cookie, none at offset 5") || strings.Contains(text, "shown") {
		t.Errorf("an offset past the end:\n%s", text)
	}
	var many []string
	for i := 0; i <= maxSetCookies; i++ {
		many = append(many, fmt.Sprintf(`{"name": "c%d", "value": "v", "domain": "shop.test"}`, i))
	}
	if res := g.call("browser_cookies", `{"action": "set", "cookies": [`+strings.Join(many, ",")+`]}`); !res.IsError || !strings.Contains(res.Text, "at most 100") {
		t.Errorf("101 cookies: %+v", res)
	}
	for in, want := range map[string]string{
		`{"action": "set", "cookies": [{"name": "a", "value": "v", "domain": "x.test", "sameSite": "hunter2"}]}`: "sameSite is Strict, Lax or None",
		`{"action": "set", "cookies": [{"name": "a", "value": "v", "domain": "x.test", "sameSite": "None"}]}`:    "sameSite None needs secure",
	} {
		if res := g.call("browser_cookies", in); !res.IsError || !strings.Contains(res.Text, want) || strings.Contains(res.Text, "hunter2") {
			t.Errorf("%s: %q, want %q", in, res.Text, want)
		}
	}
}

func TestStateExportDropsHugeLocalStorage(t *testing.T) {
	g := newRig(t)
	g.ok("browser_cookies", `{"action": "set", "cookies": [{"name": "sid", "value": "v", "domain": "shop.test"}]}`)
	g.ok("browser_navigate", `{"url": "http://shop.test/"}`)
	tab := g.tabAt("http://shop.test/")
	g.mu.Lock()
	g.browsers[0].Edit(tab.ID, func(t *cdptest.Tab) {
		t.Local = map[string][][2]string{"http://shop.test": {{"big", strings.Repeat("x", 5<<20)}}}
	})
	g.mu.Unlock()
	text := g.ok("browser_state", `{"action": "export"}`)
	if !strings.Contains(text, "1 cookie; the localStorage was left out") {
		t.Errorf("the export:\n%s", text)
	}
	_, path := g.exported(text)
	if data, err := os.ReadFile(path); err != nil || strings.Contains(string(data), "big") || !strings.Contains(string(data), "sid") {
		t.Errorf("the file (%v): %s", err, data)
	}
}
