package tools

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestAddress(t *testing.T) {
	g := newRig(t)
	r := g.r
	r.Self = []string{"127.0.0.1:4330"}
	for in, want := range map[string]string{
		"example.com":               "https://example.com",
		"example.com/a?b=c":         "https://example.com/a?b=c",
		"example.com:8443/a":        "https://example.com:8443/a",
		"http://example.com":        "http://example.com",
		"HTTPS://example.com":       "https://example.com",
		"localhost:3000":            "http://localhost:3000",
		"127.0.0.1:8080/x":          "http://127.0.0.1:8080/x",
		"about:blank":               "about:blank",
		" https://example.com/  ":   "https://example.com/",
		"http://127.0.0.1:4331/api": "http://127.0.0.1:4331/api",
		"127.1:8080":                "http://127.1:8080",
		"app.localhost:5173/x":      "http://app.localhost:5173/x",
		"http://1.2.3.4:4330/":      "http://1.2.3.4:4330/",
		// A private network's dev servers seldom have a certificate, as on this machine.
		"192.168.1.5:8080/x":      "http://192.168.1.5:8080/x",
		"devbox:3000":             "http://devbox:3000",
		"printer.local/":          "http://printer.local/",
		"wiki.internal":           "http://wiki.internal",
		"https://localhost:8443/": "https://localhost:8443/",
		"shop.example:8080":       "https://shop.example:8080",
	} {
		got, err := r.address(g.c.WorkspaceID, in)
		if err != nil || got != want {
			t.Errorf("address(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for in, want := range map[string]string{
		"":                               "empty",
		"file:///c:/secret.txt":          "refused",
		"chrome://settings":              "refused",
		"javascript:alert(1)":            "refused",
		"data:text/html,<h1>x</h1>":      "refused",
		"devtools://devtools/x":          "refused",
		"http://127.0.0.1:4330/":         "itself",
		"localhost:4330":                 "itself",
		"http://LOCALHOST:4330/mcp":      "itself",
		"http://[::1]:4330/api/v1/state": "itself",
		"127.0.0.1:4330/api/v1/state":    "itself",
		// Every way a browser reads this machine's name, not only the plain ones.
		"http://127.1:4330/":              "itself",
		"http://127.0.1:4330/":            "itself",
		"http://2130706433:4330/":         "itself",
		"http://0x7f000001:4330/":         "itself",
		"http://0x7f.0.0.1:4330/":         "itself",
		"http://017700000001:4330/":       "itself",
		"http://0177.0.0.01:4330/":        "itself",
		"http://0:4330/":                  "itself",
		"http://0.0.0.0:4330/":            "itself",
		"http://localhost.:4330/":         "itself",
		"http://127.0.0.1.:4330/":         "itself",
		"http://app.localhost:4330/":      "itself",
		"http://[::ffff:127.0.0.1]:4330/": "itself",
		"http://127.255.255.254:4330/":    "itself",
		"127.1:4330":                      "itself",
		"http://":                         "not an address",
		// A name on the daemon's port may resolve to this machine: the daemon resolves no name a page gave, so
		// every name there is refused.
		"https://4330.example:4330":    "may lead to durablebrowsers itself",
		"http://localtest.me:4330/":    "may lead to durablebrowsers itself",
		"http://127.0.0.1.nip.io:4330": "may lead to durablebrowsers itself",
	} {
		got, err := r.address(g.c.WorkspaceID, in)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("address(%q) = %q, %v; want an error with %q", in, got, err, want)
		}
	}
}

// One rule for a call and for the browser: what a page asks for is decided as what a caller names, and the
// browser stops only what the rule may refuse.
func TestAddressRule(t *testing.T) {
	r := &Registry{Self: []string{"127.0.0.1:4331"}}
	for in, want := range map[string]string{
		"http://localtest.me:4331/api/v1/state": maySelf,
		"http://127.1:4331/":                    isSelf,
		"http://[::1]:4331/mcp":                 isSelf,
		"http://1.2.3.4:4331/":                  "",
		"https://example.com/":                  "",
		"http://localhost:4330/":                "",
		"about:blank":                           "",
		"file:///C:/report.html":                "file: addresses are refused",
		"chrome://settings/":                    "chrome: addresses are refused",
		"devtools://devtools/bundled/x.html":    "devtools: addresses are refused",
		"chrome-extension://abc/x.html":         badScheme,
		"http://1.2.3.4:4331/%zzPAGE-TEXT":      unreadable,
		"PAGE-TEXT://x/":                        badScheme,
	} {
		got := r.Refused("", in)
		if (want == "") != (got == "") || !strings.HasPrefix(got, want) {
			t.Errorf("Refused(%q) = %q, want %q", in, got, want)
		}
		if strings.Contains(got, "PAGE-TEXT") || strings.Contains(got, "abc") {
			t.Errorf("Refused(%q) holds the address: %q", in, got)
		}
	}
	want := []string{"*:4331/*", "file:*", "chrome:*", "devtools:*", "http://*", "https://*", "ws://*", "wss://*"}
	if got := r.Patterns(); strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("patterns %q, want %q", got, want)
	}
	for port, own := range map[string]string{"80": "http://*", "443": "https://*"} {
		r.Self = []string{"127.0.0.1:" + port}
		got := strings.Join(r.Patterns(), " ")
		if !strings.Contains(got, "*:"+port+"/*") || !strings.Contains(got, own) {
			t.Errorf("on port %s the patterns are %q", port, got)
		}
	}
	r.Self = []string{"127.0.0.1:443"}
	if got := r.Refused("", "http://127.0.0.1:443/api/v1/state"); got != isSelf {
		t.Errorf("http on the daemon's port 443: %q", got)
	}
}

// A workspace that allows file: opens it, by a call and in the browser; one that does not refuses it, and
// nothing allows javascript:.
func TestAllowSchemes(t *testing.T) {
	g := newRig(t)
	other, err := g.r.store.CreateWorkspace("other", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := g.r.store.UpdateWorkspace(g.c.WorkspaceID, "", func(string) (string, error) { return `{"allowSchemes":["file"]}`, nil }); err != nil {
		t.Fatal(err)
	}
	if got, err := g.r.address(g.c.WorkspaceID, "file:///C:/reports/a.html"); err != nil || got != "file:///C:/reports/a.html" {
		t.Errorf("allowed: %q, %v", got, err)
	}
	if why := g.r.Refused(g.c.WorkspaceID, "file:///C:/reports/a.html"); why != "" {
		t.Errorf("allowed in the browser: %q", why)
	}
	if _, err := g.r.address(other.ID, "file:///C:/reports/a.html"); err == nil || !strings.Contains(err.Error(), "allowSchemes") {
		t.Errorf("another workspace: %v", err)
	}
	if _, err := g.r.address(g.c.WorkspaceID, "chrome://settings"); err == nil {
		t.Error("chrome: opened where only file: is allowed")
	}
	if _, err := g.r.address(g.c.WorkspaceID, "javascript:alert(1)"); err == nil {
		t.Error("javascript: opened")
	}
	res := g.call("browser_navigate", `{"url": "file:///C:/reports/a.html"}`)
	if res.IsError || !strings.Contains(res.Text, "file:///C:/reports/a.html") {
		t.Errorf("navigate to an allowed file: %+v", res)
	}
}

// What a client sends about itself is cleaned in one place, and a remote's password never stays.
func TestRemoteKeepsNoSecret(t *testing.T) {
	for in, want := range map[string]string{
		"https://dw:tok@git.test/team/shop.git":            "https://git.test/team/shop.git",
		"https://git.test/team/shop.git?private_token=tok": "https://git.test/team/shop.git",
		"https://git.test/team/shop.git#tok":               "https://git.test/team/shop.git",
		"https://dw:tok@git.test:badport/x.git":            "https://git.test:badport/x.git",
		"https://dw:t%zzok@git.test/x.git":                 "https://git.test/x.git",
		"https://dw:tok%4@git.test/x.git":                  "https://git.test/x.git",
		"dw:tok@git.test/team/x.git":                       "git.test/team/x.git",
		"git@git.test:team/shop.git":                       "git.test:team/shop.git",
		"ghp_tok@github.com:team/x.git?a=tok":              "github.com:team/x.git",
		"/srv/git/shop.git":                                "/srv/git/shop.git",
	} {
		if got := Remote(in); got != want {
			t.Errorf("Remote(%q) = %q, want %q", in, got, want)
		}
	}
	long := "https://dw:tok%41%42@git.test/" + strings.Repeat("a", 500)
	if got := Remote(long); strings.Contains(got, "tok") || strings.Contains(got, "@") || len(got) > 400 {
		t.Errorf("a long remote: %q", got[:60])
	}
}

func TestCallerHeaders(t *testing.T) {
	h := http.Header{}
	h.Set(ClientHeader, "worker 1")
	h.Set(AgentHeader, "claude-code\n")
	h.Set(ProjectHeader, " /home/dw/src/shop/ ")
	h.Set(ProjectRemoteHeader, "https://dw:glpat-x@git.test/team/shop.git")
	var c Caller
	c.FromHeaders(h, "")
	if c.Client != "worker1" || c.Agent != "claude-code" || c.Project != "/home/dw/src/shop" || c.ProjectRemote != "https://git.test/team/shop.git" {
		t.Errorf("from the headers: %+v", c)
	}
	c.FromHeaders(h, "from-path")
	if c.Client != "from-path" {
		t.Errorf("the path's label: %q", c.Client)
	}
	for _, tc := range []struct{ path, remote, want string }{
		{"/home/dw/src/shop", "", "shop"},
		{`C:\src\shop`, "", "shop"},
		{"/home/dw/src/x", "git@git.test:team/shop.git", "shop"},
		{"/", "", "/"},
	} {
		if got := projectName(tc.path, tc.remote); got != tc.want {
			t.Errorf("projectName(%q, %q) = %q, want %q", tc.path, tc.remote, got, tc.want)
		}
	}
	if got := Label(strings.Repeat("ä", 50)); len(got) != 80 || !utf8.ValidString(got) {
		t.Errorf("a long label is cut inside a character: %d bytes", len(got))
	}
	for d, want := range map[time.Duration]string{12 * time.Second: "12 s", 4 * time.Minute: "4 min", 3 * time.Hour: "3 h", 72 * time.Hour: "3 d"} {
		if got := ago(d); got != want {
			t.Errorf("ago(%v) = %q, want %q", d, got, want)
		}
	}
}

// Four characters are about one token.
func TestToolListIsSmall(t *testing.T) {
	size := func(tool Tool) int { return len(tool.Name) + len(tool.Description) + len(tool.Schema) }
	chars, all := 0, 0
	for _, tool := range of(base, SetCore) {
		chars += size(tool)
	}
	for _, tool := range of(base, SetFull) {
		n := size(tool)
		all += n
		set := "full"
		if tool.In(SetCore) {
			set = "core"
		}
		t.Logf("%s (%s): %d characters, about %d tokens", tool.Name, set, n, n/4)
	}
	if chars >= 4*2600 { // under 2600 tokens, as the bench and the plan say
		t.Errorf("the core tool list is %d characters, about %d tokens: the budget is under 2600", chars, chars/4)
	}
	t.Logf("the core tool list: %d characters, about %d tokens; the full set adds about %d", chars, chars/4, (all-chars)/4)
}

// A set is "core", "full" or a list of tools, kept in the registry's order.
func TestSets(t *testing.T) {
	core, full := of(base, SetCore), of(base, SetFull)
	if len(core) == 0 || len(core) >= len(full) || len(full) != len(base) {
		t.Fatalf("core has %d tools, full %d, the registry %d", len(core), len(full), len(base))
	}
	for _, tool := range core {
		if tool.Full {
			t.Errorf("%s is marked full but in core", tool.Name)
		}
	}
	if got := of(base, ""); len(got) != len(core) {
		t.Errorf("an empty set has %d tools, want core's %d", len(got), len(core))
	}
	for raw, want := range map[string]string{
		`"core"`: "core",
		`"full"`: "full",
		`["browser_hover", "browser_open", "browser_hover"]`: "browser_open,browser_hover",
	} {
		got, err := ParseSet(json.RawMessage(raw))
		if err != nil || got != want {
			t.Errorf("ParseSet(%s) = %q, %v; want %q", raw, got, err, want)
		}
	}
	for _, raw := range []string{`"most"`, `[]`, `["browser_nope"]`, `3`, `{"a": 1}`} {
		if got, err := ParseSet(json.RawMessage(raw)); err == nil {
			t.Errorf("ParseSet(%s) = %q, want an error", raw, got)
		}
	}
	// What a UI review needs first is in core.
	for _, name := range []string{"browser_hover", "browser_scroll", "browser_viewport"} {
		if !slices.ContainsFunc(core, func(t Tool) bool { return t.Name == name }) {
			t.Errorf("%s is not in core", name)
		}
	}
	list := "browser_open,browser_drag"
	if names := of(base, list); len(names) != 2 || names[0].Name != "browser_open" || names[1].Name != "browser_drag" {
		t.Errorf("of(%q) = %v", list, names)
	}
	if got := Beyond(list, SetCore); !slices.Equal(got, []string{"browser_drag"}) {
		t.Errorf("Beyond(%q, core) = %v", list, got)
	}
	if got := Beyond(SetCore, SetFull); len(got) != 0 {
		t.Errorf("Beyond(core, full) = %v", got)
	}
	for _, c := range [][3]string{
		{SetCore, SetFull, SetCore},
		{SetFull, list, list},
		{list, SetCore, "browser_open"},
		{"browser_drag", SetCore, none},
		{SetCore, "browser_drag,browser_find", "browser_find"},
	} {
		if got := shared(c[0], c[1]); got != c[2] {
			t.Errorf("shared(%q, %q) = %q, want %q", c[0], c[1], got, c[2])
		}
	}
	if got := of(base, none); len(got) != 0 {
		t.Errorf("the empty set holds %d tools", len(got))
	}
	if got := SetJSON(list); !slices.Equal(got.([]string), []string{"browser_open", "browser_drag"}) {
		t.Errorf("SetJSON(%q) = %v", list, got)
	}
}

func TestEveryToolOnce(t *testing.T) {
	seen := map[string]bool{}
	for _, tool := range base {
		if seen[tool.Name] {
			t.Errorf("%s is in the registry twice", tool.Name)
		}
		seen[tool.Name] = true
	}
}
