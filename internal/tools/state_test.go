package tools

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
	"github.com/FichtelSystems/durablebrowsers/internal/page"
)

func (g *rig) open(name string) string {
	g.t.Helper()
	res := g.call("browser_open", fmt.Sprintf(`{"name": %q}`, name))
	if res.IsError {
		g.t.Fatal(res.Text)
	}
	id, _, _ := strings.Cut(res.Text, " ")
	return id
}

func (g *rig) tabAt(address string) cdptest.Tab {
	g.t.Helper()
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, b := range g.browsers {
		if t, ok := b.TabAt(address); ok {
			return t
		}
	}
	g.t.Fatalf("no tab shows %s", address)
	return cdptest.Tab{}
}

func (g *rig) ok(tool, args string) string {
	g.t.Helper()
	res := g.call(tool, args)
	if res.IsError {
		g.t.Fatalf("%s %s: %s", tool, args, res.Text)
	}
	return res.Text
}

func TestCookiesGetHidesValuesUntilAsked(t *testing.T) {
	g := newRig(t)
	g.ok("browser_cookies", `{"action": "set", "cookies": [
		{"name": "sid", "value": "hunter2", "domain": "shop.test", "httpOnly": true, "secure": true, "expires": 4102444800},
		{"name": "theme", "value": "dark", "url": "https://www.shop.test/app"},
		{"name": "other", "value": "x", "domain": "elsewhere.test"}]}`)
	text := g.ok("browser_cookies", `{}`)
	if strings.Contains(text, "hunter2") || strings.Contains(text, "dark") || strings.Contains(text, "value") {
		t.Errorf("a get shows values:\n%s", text)
	}
	for _, want := range []string{"3 cookies", "sid · shop.test/ · expires 2100-01-01 00:00 · httpOnly · secure", "theme · www.shop.test/ · session · secure", "other"} {
		if !strings.Contains(text, want) {
			t.Errorf("the answer lacks %q:\n%s", want, text)
		}
	}
	// A site: its cookies, its parent's and its subdomains'.
	text = g.ok("browser_cookies", `{"site": "https://www.shop.test/x", "values": true}`)
	if !strings.Contains(text, `value "hunter2"`) || !strings.Contains(text, `value "dark"`) || strings.Contains(text, "other") || !strings.Contains(text, "2 cookies") {
		t.Errorf("by site:\n%s", text)
	}
	text = g.ok("browser_cookies", `{"cookie": "theme"}`)
	if !strings.Contains(text, "1 cookie\n") || strings.Contains(text, "sid") {
		t.Errorf("by name:\n%s", text)
	}
}

func TestCookiesArePaged(t *testing.T) {
	g := newRig(t)
	var list []string
	for i := 0; i < 7; i++ {
		list = append(list, fmt.Sprintf(`{"name": "c%d", "value": "v", "domain": "shop.test"}`, i))
	}
	g.ok("browser_cookies", `{"action": "set", "cookies": [`+strings.Join(list, ",")+`]}`)
	text := g.ok("browser_cookies", `{"limit": 3}`)
	if !strings.Contains(text, "7 cookies, 1 to 3 shown") || !strings.Contains(text, "more: offset 3") || strings.Contains(text, "\nc3 ·") {
		t.Errorf("the first page:\n%s", text)
	}
	text = g.ok("browser_cookies", `{"limit": 3, "offset": 6}`)
	if !strings.Contains(text, "\nc6 ·") || strings.Contains(text, "more:") {
		t.Errorf("the last page:\n%s", text)
	}
}

func TestCookiesClear(t *testing.T) {
	g := newRig(t)
	g.ok("browser_cookies", `{"action": "set", "cookies": [
		{"name": "a", "value": "1", "domain": "shop.test"}, {"name": "b", "value": "2", "domain": "shop.test"},
		{"name": "c", "value": "3", "domain": "other.test"}]}`)
	if res := g.call("browser_cookies", `{"action": "clear"}`); !res.IsError || !strings.Contains(res.Text, "needs a site") {
		t.Errorf("a clear without a filter: %+v", res)
	}
	if text := g.ok("browser_cookies", `{"action": "clear", "site": "shop.test", "cookie": "a"}`); !strings.Contains(text, "cleared 1 cookie") {
		t.Error(text)
	}
	if text := g.ok("browser_cookies", `{}`); !strings.Contains(text, "2 cookies") || strings.Contains(text, "\na ·") {
		t.Errorf("after a clear by name:\n%s", text)
	}
	g.ok("browser_cookies", `{"action": "clear", "site": "shop.test"}`)
	if text := g.ok("browser_cookies", `{}`); !strings.Contains(text, "1 cookie") || !strings.Contains(text, "\nc ·") {
		t.Errorf("after a clear by site:\n%s", text)
	}
	g.ok("browser_cookies", `{"action": "clear", "all": true}`)
	if text := g.ok("browser_cookies", `{}`); !strings.Contains(text, "0 cookies") {
		t.Errorf("after clearing all:\n%s", text)
	}
}

func TestCookiesRefuseWhatIsWrong(t *testing.T) {
	g := newRig(t)
	for in, want := range map[string]string{
		`{"action": "set"}`: "needs cookies",
		`{"action": "set", "cookies": [{"name": "a", "value": "hunter2"}]}`:                                         "domain or a url",
		`{"action": "set", "cookies": [{"name": "a", "value": "hunter2", "url": "file:///etc"}]}`:                   "http or https",
		`{"action": "set", "cookies": [{"name": "a", "value": "hunter2", "url": "https://x.test", "domain": "x"}]}`: "not both",
		`{"action": "wipe"}`: "get, set or clear",
	} {
		res := g.call("browser_cookies", in)
		if !res.IsError || !strings.Contains(res.Text, want) || strings.Contains(res.Text, "hunter2") {
			t.Errorf("%s: %q, want %q", in, res.Text, want)
		}
	}
}

// A state exported from one session goes into another: its cookies at once and its localStorage into the
// pages of its origin, once.
func TestStateExportThenImport(t *testing.T) {
	g := newRig(t)
	a, b := g.open("a"), g.open("b")
	g.ok("browser_cookies", fmt.Sprintf(`{"action": "set", "session": %q, "cookies": [{"name": "sid", "value": "hunter2", "domain": "shop.test", "secure": true, "httpOnly": true}]}`, a))
	g.ok("browser_navigate", fmt.Sprintf(`{"url": "http://shop.test/", "session": %q}`, a))
	tab := g.tabAt("http://shop.test/")
	g.mu.Lock()
	br := g.browsers[0]
	g.mu.Unlock()
	br.Edit(tab.ID, func(t *cdptest.Tab) {
		t.Local = map[string][][2]string{"http://shop.test": {{"token", "abc"}, {"__proto__", "p"}}}
	})

	text := g.ok("browser_state", fmt.Sprintf(`{"action": "export", "session": %q}`, a))
	if strings.Contains(text, "hunter2") || strings.Contains(text, "abc") {
		t.Errorf("a file export shows secrets:\n%s", text)
	}
	if !strings.Contains(text, "1 cookie and 2 values of localStorage as state-") {
		t.Fatalf("the export:\n%s", text)
	}
	name, path := g.exported(text)
	if strings.Contains(text, filepath.Dir(path)) {
		t.Errorf("the answer shows a folder of the data folder:\n%s", text)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	st, err := page.ParseState(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Cookies) != 1 || st.Cookies[0].Value != "hunter2" || st.Cookies[0].SameSite != "Lax" || !st.Cookies[0].HTTPOnly ||
		len(st.Origins) != 1 || st.Origins[0].Origin != "http://shop.test" || len(st.Origins[0].LocalStorage) != 2 {
		t.Errorf("the file: %s", data)
	}
	var raw map[string][]map[string]any
	if json.Unmarshal(data, &raw) != nil || raw["cookies"][0]["httpOnly"] != true || raw["origins"][0]["localStorage"] == nil {
		t.Errorf("not Playwright's format: %s", data)
	}

	g.ok("browser_state", fmt.Sprintf(`{"action": "import", "file": %q, "session": %q}`, name, b))
	if text := g.ok("browser_cookies", fmt.Sprintf(`{"session": %q, "values": true}`, b)); !strings.Contains(text, `sid · shop.test/`) || !strings.Contains(text, "hunter2") {
		t.Errorf("session b after the import:\n%s", text)
	}
	// The localStorage is written into the next page of its origin, and the site's own changes to it are not
	// written over by a later load.
	g.ok("browser_navigate", fmt.Sprintf(`{"url": "http://shop.test/", "session": %q}`, b))
	got := g.ok("browser_state", fmt.Sprintf(`{"action": "export", "inline": true, "session": %q}`, b))
	if !strings.Contains(got, `"token"`) || !strings.Contains(got, `"abc"`) || !strings.Contains(got, `"__proto__"`) {
		t.Errorf("session b's state:\n%s", got)
	}
}

// An inline state is imported as it is, and a state of an origin the page is on is written at once.
func TestStateImportInline(t *testing.T) {
	g := newRig(t)
	g.ok("browser_navigate", `{"url": "http://shop.test/"}`)
	g.ok("browser_state", `{"action": "import", "state": {"cookies": [{"name": "sid", "value": "v", "domain": "shop.test", "path": "/", "expires": -1, "httpOnly": false, "secure": true, "sameSite": "None"}],
		"origins": [{"origin": "http://shop.test", "localStorage": [{"name": "k", "value": "v1"}]}]}}`)
	text := g.ok("browser_state", `{"action": "export", "inline": true}`)
	if !strings.Contains(text, `"k"`) || !strings.Contains(text, `"sid"`) {
		t.Errorf("after an inline import:\n%s", text)
	}
}

func TestStateImportRefuses(t *testing.T) {
	g := newRig(t)
	g.open("a")
	for in, want := range map[string]string{
		`{"action": "import"}`:                           "needs a file",
		`{"action": "import", "file": "x", "state": {}}`: "not both",
		`{"action": "import", "state": {"cookies": [{"name": "a", "value": "hunter2"}]}}`:                                         "needs a name and a domain",
		`{"action": "import", "state": {"cookies": [{"name": "a", "value": "hunter2", "domain": "x.test", "sameSite": "Wide"}]}}`: "sameSite is Strict, Lax or None",
		`{"action": "import", "state": {"cookies": [{"name": "a", "value": "hunter2", "domain": "x.test", "sameSite": "None"}]}}`: "sameSite None needs secure",
		`{"action": "import", "state": {"origins": [{"origin": "http://x.test/path", "localStorage": []}]}}`:                      "not scheme://host",
		`{"action": "import", "state": {"origins": [{"origin": "http://dw:hunter2@x.test", "localStorage": []}]}}`:                "not scheme://host",
		`{"action": "import", "state": {"origins": [{"origin": "file:///c", "localStorage": []}]}}`:                               "not scheme://host",
		`{"action": "import", "state": "hunter2"}`:                                                                                "not Playwright's",
		`{"action": "merge"}`: "export or import",
	} {
		res := g.call("browser_state", in)
		if !res.IsError || !strings.Contains(res.Text, want) || strings.Contains(res.Text, "hunter2") {
			t.Errorf("%s: %q, want %q", in, res.Text, want)
		}
	}
}

func jsonString(s string) string { b, _ := json.Marshal(s); return string(b) }

func TestCookieAndStateValuesAreInNoEvent(t *testing.T) {
	g := newRig(t)
	id := g.open("a")
	g.ok("browser_navigate", `{"url": "http://shop.test/"}`)
	calls := []struct{ tool, args string }{
		{"browser_cookies", `{"action": "set", "site": "hunter2.test", "cookie": "hunter2", "cookies": [{"name": "typed-by-hand", "value": "hunter2", "domain": "shop.test"}]}`},
		{"browser_cookies", `{"values": true, "site": "token=abc"}`},
		{"browser_cookies", `{"action": "clear", "site": "hunter2"}`},
		{"browser_cookies", `{"action": "set", "cookies": [{"name": "a", "value": "hunter2", "url": "javascript:hunter2"}]}`},
		{"browser_state", `{"action": "import", "state": {"cookies": [{"name": "typed-by-hand", "value": "hunter2", "domain": "shop.test"}], "origins": [{"origin": "http://shop.test", "localStorage": [{"name": "jsessionid", "value": "1A2B"}]}]}}`},
		{"browser_state", `{"action": "import", "state": {"cookies": [{"name": "a", "value": "hunter2"}]}}`},
		{"browser_state", `{"action": "import", "file": "pa/ss"}`},
		{"browser_state", `{"action": "export", "inline": true}`},
		{"browser_state", `{"action": "export"}`},
	}
	for _, c := range calls {
		g.call(c.tool, c.args)
	}
	events, err := g.r.store.Events(id, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) < len(calls) {
		t.Fatalf("%d events for %d calls", len(events), len(calls))
	}
	for _, e := range events {
		all := strings.Join([]string{e.Text, e.Args, e.Tool, e.Actor}, "\n")
		for _, secret := range leaks {
			if strings.Contains(all, secret) {
				t.Errorf("the event holds %q: %+v", secret, e)
			}
		}
	}
}

func TestCookieToolsAreFull(t *testing.T) {
	for _, tool := range base {
		if (tool.Name == "browser_cookies" || tool.Name == "browser_state") && !tool.Full {
			t.Errorf("%s is in the core set", tool.Name)
		}
	}
}
