package tools

import (
	"strings"
	"testing"
)

// An address with a login (user:password@) is shown and stored without it: in the head line, in the session's
// row, in the tab that is saved for a wake.
func TestAddressLoginIsNeitherShownNorStored(t *testing.T) {
	g := newRig(t)
	const secret = "fakepw-9f3"
	opened := g.call("browser_open", `{"profile": "intranet", "url": "https://agent:`+secret+`@wiki.test/start?mail=a@b.c"}`)
	if opened.IsError {
		t.Fatalf("open: %s", opened.Text)
	}
	head, _, _ := strings.Cut(opened.Text, "\n")
	if strings.Contains(opened.Text, secret) || strings.Contains(opened.Text, "agent:") || !strings.Contains(head, " · https://wiki.test/start?mail=a@b.c") {
		t.Errorf("the head line: %q", head)
	}
	id, _, _ := strings.Cut(opened.Text, " ")
	if res := g.call("browser_snapshot", `{}`); strings.Contains(res.Text, secret) {
		t.Errorf("a later head line: %q", res.Text)
	}
	x, err := g.r.store.Session(id)
	if err != nil || x.URL != "https://wiki.test/start?mail=a@b.c" {
		t.Errorf("the row: %q, %v", x.URL, err)
	}

	g.call("browser_close", `{"keep": true}`)
	x, err = g.r.store.Session(id)
	if err != nil || strings.Contains(x.URL, secret) {
		t.Errorf("the row after sleep: %q, %v", x.URL, err)
	}
	saved, err := g.r.store.SavedTab(id)
	if err != nil || strings.Contains(saved.Tab, secret) || !strings.Contains(saved.Tab, `"url":"https://wiki.test/start?mail=a@b.c"`) {
		t.Errorf("the saved tab: %q, %v", saved.Tab, err)
	}

	res := g.call("browser_snapshot", `{"session": "`+id+`"}`)
	if res.IsError || strings.Contains(res.Text, secret) {
		t.Errorf("the wake: %q", res.Text)
	}
	if _, ok := g.browser().TabAt("https://wiki.test/start?mail=a@b.c"); !ok {
		t.Error("the wake did not load the address without its login")
	}
}
