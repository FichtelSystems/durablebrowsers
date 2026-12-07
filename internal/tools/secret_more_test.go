package tools

import (
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
	"github.com/FichtelSystems/durablebrowsers/internal/secrets"
)

// setSecret stores another secret of the rig's workspace.
func setSecret(t *testing.T, g *rig, name, kind, value string) {
	t.Helper()
	sites := []string{"shop.test"}
	if _, _, err := g.r.Secrets.Set(g.c.WorkspaceID, name, secrets.Change{Sites: &sites, Value: &value, Kind: &kind}); err != nil {
		t.Fatal(err)
	}
}

func TestScrubParsesEventsFirst(t *testing.T) {
	g, _, _ := secretRig(t, func(b *cdptest.Browser) { b.Kinds[cdptest.NodeField] = "input:text" })
	setSecret(t, g, "typ", secrets.KindText, "type")
	setSecret(t, g, "uml", secrets.KindText, "pässwörd")
	g.call("browser_navigate", `{"url": "https://shop.test/start"}`)
	g.call("browser_console", `{}`)
	for _, name := range []string{"typ", "uml"} {
		if res := g.call("browser_fill_secret", `{"ref": "e1", "secret": "`+name+`"}`); res.IsError {
			t.Fatalf("fill %s: %s", name, res.Text)
		}
	}
	// The code of the rig's secret, 081804, inside a number the page logs.
	if res := g.call("browser_fill_secret", `{"ref": "e1", "secret": "shop", "code": true}`); res.IsError {
		t.Fatalf("fill the code: %s", res.Text)
	}
	b, tab := g.browser(), g.tab()
	b.Console(tab.ID, "log", "marker-one: the type is type")
	b.Console(tab.ID, "log", "marker-two", 1081804.5)
	b.Console(tab.ID, "log", "marker-three pässwörd")
	b.Console(tab.ID, "log", "marker-four", cdptest.Object{Description: "Object", Props: []map[string]any{
		{"name": "p", "type": "string", "value": strings.Repeat("x", 36) + "pässwörd"},
	}})
	// The events come on the tab's own time: read until all four are in.
	out := ""
	for i := 0; i < 100 && !strings.Contains(out, "marker-four"); i++ {
		out += g.call("browser_console", `{}`).Text
		time.Sleep(10 * time.Millisecond)
	}
	for _, marker := range []string{"marker-one", "marker-two", "marker-three", "marker-four"} {
		if !strings.Contains(out, marker) {
			t.Errorf("the event of %s was lost:\n%s", marker, out)
		}
	}
	for _, leak := range []string{"is type", "081804", "pässwörd", "päss", "pä"} {
		if strings.Contains(out, leak) {
			t.Errorf("the console holds %q:\n%s", leak, out)
		}
	}
}

// A secret equal to a part of the host does not turn the site check into another host; a value that shows in
// another node masks that node too, and a session that ran a script takes no secret.
func TestSecretSiteCheckAndFollowingMask(t *testing.T) {
	g, _, _ := secretRig(t, func(b *cdptest.Browser) { b.Kinds[cdptest.NodeField] = "input:text" })
	setSecret(t, g, "host", secrets.KindText, "shop")
	g.call("browser_navigate", `{"url": "https://shop.test/start"}`)
	if res := g.call("browser_fill_secret", `{"ref": "e1", "secret": "host"}`); res.IsError {
		t.Fatalf("a value that is a label of the host: %s", res.Text)
	}
	if res := g.call("browser_fill_secret", `{"ref": "e1", "secret": "host"}`); res.IsError {
		t.Fatalf("again: %s", res.Text)
	}

	// A new input shows the value (a "show password" swap): it is masked and takes no key.
	b := g.browser()
	tree := []map[string]any{
		{"nodeId": "1", "role": map[string]any{"type": "role", "value": "RootWebArea"}, "name": map[string]any{"type": "computedString", "value": "Login"}, "childIds": []string{"2"}, "backendDOMNodeId": 1},
		{"nodeId": "2", "parentId": "1", "role": map[string]any{"type": "role", "value": "textbox"}, "name": map[string]any{"type": "computedString", "value": "Shown"},
			"value": map[string]any{"type": "string", "value": "shop"}, "backendDOMNodeId": 77, "properties": []map[string]any{{"name": "focusable", "value": map[string]any{"type": "booleanOrUndefined", "value": true}}}},
	}
	b.SetTree(tree)
	s := g.call("browser_snapshot", `{}`).Text
	if !strings.Contains(s, `textbox "Shown" [ref=e`) || !strings.Contains(s, ": ••••") {
		t.Fatalf("the swapped field:\n%s", s)
	}
	ref := s[strings.Index(s, "[ref=")+5:]
	ref = ref[:strings.Index(ref, "]")]
	if res := g.call("browser_type", `{"ref": "`+ref+`", "text": "x"}`); !res.IsError || !strings.Contains(res.Text, "holds a secret") {
		t.Errorf("an edit of the swapped field:\n%s", res.Text)
	}
}

// A script in the session, in any tab, before a fill: no secret goes in until the session sleeps or closes.
func TestNoSecretAfterAScriptInTheSession(t *testing.T) {
	g, _, _ := secretRig(t, func(b *cdptest.Browser) { b.Script["1"] = cdptest.Script{Value: 1} })
	g.call("browser_navigate", `{"url": "https://shop.test/start"}`)
	g.call("browser_evaluate", `{"expression": "1"}`)
	g.call("browser_navigate", `{"url": "https://shop.test/login"}`)
	res := g.call("browser_fill_secret", `{"ref": "e1", "secret": "shop"}`)
	if !res.IsError || !strings.Contains(res.Text, "a script ran in this session") {
		t.Errorf("a fill after a script, in the next document:\n%s", res.Text)
	}
	if got := g.tab().Field; got != "" {
		t.Errorf("typed %q", got)
	}
	g.call("browser_close", `{}`)
	g.call("browser_navigate", `{"url": "https://shop.test/login"}`)
	if res := g.call("browser_fill_secret", `{"ref": "e1", "secret": "shop"}`); res.IsError {
		t.Errorf("a fill in a new session: %s", res.Text)
	}
}
