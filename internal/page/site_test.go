package page

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
)

// guarded is a fake browser with its guard, which refuses the origins given, and a new context.
func guarded(t *testing.T, refused ...string) (context.Context, *cdptest.Browser, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	b := cdptest.New()
	t.Cleanup(func() { b.Close(context.Background()) })
	err := Guard(ctx, b.CDP(), Rule{Refused: func(_ context.Context, _, url string) string {
		for _, r := range refused {
			if strings.HasPrefix(url, r) {
				return "refused"
			}
		}
		return ""
	}})
	if err != nil {
		t.Fatal(err)
	}
	var c struct {
		ID string `json:"browserContextId"`
	}
	if err := b.CDP().Browser().Call(ctx, "Target.createBrowserContext", map[string]any{}, &c); err != nil {
		t.Fatal(err)
	}
	return ctx, b, c.ID
}

// Saved sites go into a new context before it has a tab of the session: each origin's data only into an empty document of that origin, which the guard answers (no server is asked), in a tab that is closed after.
func TestRestoreSitesIntoANewContext(t *testing.T) {
	ctx, b, ctxID := guarded(t, "https://refused.test")
	dbs := json.RawMessage(`[{"name":"auth","version":2,"stores":[{"name":"tokens","keyPath":null,"autoIncrement":false,"indexes":[],"records":[[["s","k"],["s","v "]]]}]}]`)
	missed, err := RestoreSites(ctx, b.CDP(), ctxID, []SiteData{
		{Origin: "https://mail.test", LocalStorage: []Pair{{Name: "token", Value: "abc"}}, IndexedDB: dbs},
		{Origin: "https://empty.test"}, // nothing to write: not loaded at all
		{Origin: "https://refused.test", LocalStorage: []Pair{{Name: "x", Value: "y"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(missed) != 1 || missed[0] != "https://refused.test" {
		t.Errorf("missed: %v, want the refused origin only", missed)
	}
	if len(b.Fulfilled) != 1 || b.Fulfilled[0] != "https://mail.test"+BlankPath {
		t.Errorf("answered by the guard: %v", b.Fulfilled)
	}
	for _, tab := range b.Tabs() {
		if tab.Context == ctxID {
			t.Errorf("the restore's tab %s is still open", tab.ID)
		}
	}

	// The session's own tab, made after, in the same context.
	var tgt struct {
		TargetID string `json:"targetId"`
	}
	if err := b.CDP().Browser().Call(ctx, "Target.createTarget", map[string]any{"url": "about:blank", "browserContextId": ctxID}, &tgt); err != nil {
		t.Fatal(err)
	}
	p, err := Attach(ctx, b.CDP(), tgt.TargetID)
	if err != nil {
		t.Fatal(err)
	}
	p.SetContext(ctxID)
	tabs, err := NewTabs(ctx, b.CDP(), p, ctxID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tabs.Detach)
	if _, err := p.Navigate(ctx, "https://ads.test/frame"); err != nil {
		t.Fatal(err)
	}
	for _, tab := range b.Tabs() {
		for _, src := range tab.Scripts {
			if strings.Contains(src, "durablebrowsers site write") {
				t.Errorf("tab %s carries a site's data in a script", tab.ID)
			}
		}
		if got := tab.Local["https://ads.test"]; len(got) != 0 {
			t.Errorf("another origin got data: %v", got)
		}
	}
	// The empty document's path in a session's own tab is the site's: the request goes to the server, the guard does not answer it.
	if _, err := p.Navigate(ctx, "https://ads.test"+BlankPath); err != nil {
		t.Fatal(err)
	}
	if len(b.Fulfilled) != 1 {
		t.Errorf("the guard answered a session's own request for the path: %v", b.Fulfilled)
	}
	if _, ok := b.TabAt("https://ads.test" + BlankPath); !ok {
		t.Error("the session's request for the path did not load")
	}
	// A pop-up of the session on the restored origin finds its data.
	if _, ok := b.OpenPopup(tgt.TargetID, "https://mail.test/inbox"); !ok {
		t.Fatal("no pop-up")
	}
	waitTabs(t, ctx, tabs, 2)
	popup, _ := b.TabAt("https://mail.test/inbox")
	if got := popup.Local["https://mail.test"]; len(got) != 1 || got[0] != [2]string{"token", "abc"} {
		t.Errorf("the pop-up's localStorage: %v", got)
	}
	if got := string(popup.IDB["https://mail.test"]); !strings.Contains(got, `"auth"`) {
		t.Errorf("the pop-up's databases: %s", got)
	}
	if got := popup.Local["https://refused.test"]; len(got) != 0 {
		t.Errorf("a refused origin was written: %v", got)
	}
	// The read gives back what the page holds.
	if _, err := p.Navigate(ctx, "https://mail.test/"); err != nil {
		t.Fatal(err)
	}
	got := tabs.SiteData(ctx)
	if len(got) != 1 || got[0].Origin != "https://mail.test" || len(got[0].LocalStorage) != 1 || !strings.Contains(string(got[0].IndexedDB), `"tokens"`) {
		t.Fatalf("read: %+v", got)
	}
}

// A restore has one deadline for all its origins: those it does not reach are not restored, and say so.
func TestRestoreSitesHasOneDeadline(t *testing.T) {
	ctx, b, ctxID := guarded(t)
	was := RestoreAll
	RestoreAll = 0
	defer func() { RestoreAll = was }()
	missed, err := RestoreSites(ctx, b.CDP(), ctxID, []SiteData{
		{Origin: "https://one.test", LocalStorage: []Pair{{Name: "a", Value: "1"}}},
		{Origin: "https://two.test", LocalStorage: []Pair{{Name: "b", Value: "2"}}},
	})
	if err != nil || len(missed) != 2 {
		t.Fatalf("missed %v, %v: want both", missed, err)
	}
	if len(b.Fulfilled) != 0 {
		t.Errorf("loaded after the deadline: %v", b.Fulfilled)
	}
}

// What is not an origin is refused, and a database list that is not one is never put into a script; the guard answers only the empty document's path.
func TestSiteDataRefuses(t *testing.T) {
	ctx, b, ctxID := guarded(t)
	if _, err := RestoreSites(ctx, b.CDP(), ctxID, []SiteData{{Origin: "https://mail.test/path", LocalStorage: []Pair{{Name: "a", Value: "b"}}}}); err == nil {
		t.Error("an address with a path was taken for an origin")
	}
	if _, err := writeSite(SiteData{Origin: "https://mail.test", IndexedDB: json.RawMessage(`{"x":1}`)}); err == nil {
		t.Error("an object was taken for the list of databases")
	}
	if _, err := writeSite(SiteData{Origin: "https://mail.test", IndexedDB: json.RawMessage(`[1,`)}); err == nil {
		t.Error("broken JSON was taken")
	}
	for addr, want := range map[string]bool{
		"https://mail.test" + BlankPath:          true,
		"http://127.0.0.1:8080" + BlankPath:      true,
		"https://mail.test" + BlankPath + "?x=1": false,
		"https://mail.test" + BlankPath + "/x":   false,
		"file:///" + BlankPath:                   false,
	} {
		if IsBlank(addr) != want {
			t.Errorf("IsBlank(%q) = %v", addr, !want)
		}
	}
}
