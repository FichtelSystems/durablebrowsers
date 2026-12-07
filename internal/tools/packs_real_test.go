package tools

import (
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/FichtelSystems/durablebrowsers/internal/fixture"
	"github.com/FichtelSystems/durablebrowsers/internal/secrets"
)

func TestRealPackWikipedia(t *testing.T) {
	if os.Getenv("DURABLEBROWSERS_REAL_CHROME") == "" {
		t.Skip("set DURABLEBROWSERS_REAL_CHROME=1 to start a real browser")
	}
	site := fixture.Start(t)
	g, _ := realRig(t)
	g.r.packs = []Pack{retarget(t, shippedPack(t, "wikipedia"), map[string]string{
		"https://en.wikipedia.org/wiki/Main_Page": site.URL + "/wikipedia",
		"https://en.wikipedia.org/":               site.URL + "/wikipedia/",
	})}
	u, _ := url.Parse(site.URL)

	arrived := g.ok("browser_navigate", `{"url": "`+site.URL+`/wikipedia"}`)
	if !strings.Contains(arrived, `workflows for `+u.Host+`: "search" (pack wikipedia); browser_workflow {"action": "list"} shows them`) {
		t.Errorf("arriving does not name the pack's search:\n%s", arrived)
	}
	if list := g.ok("browser_workflow", `{"action": "list"}`); !strings.Contains(list, `- "search" (query) · 2 steps · pack wikipedia v1`) {
		t.Errorf("the list:\n%s", list)
	}
	ran := g.ok("browser_workflow", `{"action": "run", "name": "search", "params": {"query": "Ada Lovelace"}}`)
	t.Logf("%s", ran)
	if !strings.Contains(ran, "ran search: 2 steps") {
		t.Fatalf("the run:\n%s", ran)
	}
	text := g.ok("browser_snapshot", `{}`)
	if !strings.Contains(text, `heading "Search results" [level=1]`) || !strings.Contains(text, `link "Ada Lovelace"`) || !strings.Contains(text, "/wikipedia/results?search=Ada+Lovelace") {
		t.Errorf("the run did not end on the results:\n%s", text)
	}
}

// TestRealPackNpm: the npm pack's search ends on the copy's results, and its sign-in fills the password by
// the default secret's name.
func TestRealPackNpm(t *testing.T) {
	if os.Getenv("DURABLEBROWSERS_REAL_CHROME") == "" {
		t.Skip("set DURABLEBROWSERS_REAL_CHROME=1 to start a real browser")
	}
	site := fixture.Start(t)
	g, _ := realRig(t)
	g.r.packs = []Pack{retarget(t, shippedPack(t, "npm"), map[string]string{
		"https://www.npmjs.com/":       site.URL + "/npm",
		"https://www.npmjs.com/search": site.URL + "/npm/search",
		"https://www.npmjs.com/login":  site.URL + "/npm/login",
	})}
	u, _ := url.Parse(site.URL)
	sealer, err := secrets.NewSealer(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	g.r.Secrets = secrets.New(g.r.store, sealer)
	const password = "Kettle-7731-npm-secret"
	sites, value := []string{u.Host}, password
	if _, _, err := g.r.Secrets.Set(g.c.WorkspaceID, "npm", secrets.Change{Sites: &sites, Value: &value}); err != nil {
		t.Fatal(err)
	}

	arrived := g.ok("browser_navigate", `{"url": "`+site.URL+`/npm"}`)
	if !strings.Contains(arrived, `workflows for `+u.Host+`: "search" (pack npm), "sign in" (pack npm);`) {
		t.Errorf("arriving does not name the pack's workflows:\n%s", arrived)
	}
	list := g.ok("browser_workflow", `{"action": "list"}`)
	for _, want := range []string{`- "search" (query) · 2 steps · pack npm v1`, `- "sign in" (password, username) · 4 steps · pack npm v1`} {
		if !strings.Contains(list, want) {
			t.Errorf("the list lacks %q:\n%s", want, list)
		}
	}
	ran := g.ok("browser_workflow", `{"action": "run", "name": "search", "params": {"query": "left-pad"}}`)
	t.Logf("%s", ran)
	if !strings.Contains(ran, "ran search: 2 steps") {
		t.Fatalf("the search:\n%s", ran)
	}
	if text := g.ok("browser_snapshot", `{}`); !strings.Contains(text, `heading "2 packages found"`) || !strings.Contains(text, "/npm/search?q=left-pad") {
		t.Errorf("the search did not end on the results:\n%s", text)
	}

	signed := g.ok("browser_workflow", `{"action": "run", "name": "sign in", "params": {"username": "alice"}}`)
	t.Logf("%s", signed)
	if !strings.Contains(signed, "ran sign in: 4 steps") {
		t.Fatalf("the sign-in:\n%s", signed)
	}
	text := g.ok("browser_snapshot", `{}`)
	if !strings.Contains(text, "Signed in as alice.") {
		t.Errorf("the run did not sign in:\n%s", text)
	}
	for _, s := range []string{arrived, list, ran, signed, text} {
		if strings.Contains(s, password) {
			t.Errorf("an answer holds the password:\n%s", s)
		}
	}
}
