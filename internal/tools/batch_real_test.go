package tools

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/FichtelSystems/durablebrowsers/internal/fixture"
)

// The fixture's login in one call: the caller has the login page's snapshot, and one batch fills the fields
// and clicks "Sign in"; the answer is the page it ends on, signed in.
func TestRealBatchSignsIn(t *testing.T) {
	if os.Getenv("DURABLEBROWSERS_REAL_CHROME") == "" {
		t.Skip("set DURABLEBROWSERS_REAL_CHROME=1 to start a real browser")
	}
	site := fixture.Start(t)
	g, _ := realRig(t)
	textboxOf := func(snapshot, name string) string {
		t.Helper()
		m := regexp.MustCompile(`textbox "` + name + `" \[ref=(e[0-9]+)\]`).FindStringSubmatch(snapshot)
		if m == nil {
			t.Fatalf("no textbox %q in:\n%s", name, snapshot)
		}
		return m[1]
	}

	login := g.ok("browser_navigate", `{"url": "`+site.URL+`/login"}`)
	user, pass, button := textboxOf(login, "Username"), textboxOf(login, "Password"), ref(t, login, "button", "Sign in")

	// Navigation first, then refs: refused, with the page it reached.
	res := g.call("browser_batch", `{"steps": [
		{"tool": "navigate", "args": {"url": "`+site.URL+`/login"}},
		{"tool": "fill", "args": {"fields": [{"ref": "`+user+`", "value": "dw"}]}}]}`)
	if !res.IsError || !strings.Contains(res.Text, "2 fill · failed: a ref ends with the document") ||
		!strings.Contains(res.Text, `heading "Sign in"`) || !strings.Contains(res.Text, "step 1 ran") {
		t.Fatalf("a ref after a navigation:\n%s", res.Text)
	}
	// The same refs, taken again from the page the batch showed.
	login = res.Text
	user, pass, button = textboxOf(login, "Username"), textboxOf(login, "Password"), ref(t, login, "button", "Sign in")

	res = g.call("browser_batch", `{"steps": [
		{"tool": "fill", "args": {"fields": [{"ref": "`+user+`", "value": "dw"}, {"ref": "`+pass+`", "value": "pw"}]}},
		{"tool": "click", "args": {"ref": "`+button+`"}},
		{"tool": "wait", "args": {"text": "Signed in as dw", "timeout": 5}}]}`)
	if res.IsError {
		t.Fatalf("the login:\n%s", res.Text)
	}
	for _, want := range []string{"batch: 3 of 3 steps ran", "1 fill · filled 2 fields", "2 click", "(navigated)", `heading "Signed in as dw"`} {
		if !strings.Contains(res.Text, want) {
			t.Errorf("the answer lacks %q:\n%s", want, res.Text)
		}
	}
	// What the batch says is what the page is.
	if text := g.ok("browser_snapshot", `{}`); !strings.Contains(text, "Signed in as dw") {
		t.Errorf("the page after the batch:\n%s", text)
	}
}
