package page

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
)

// A script that could not be taken away stops writing by itself after its deadline: a later load does not get the values of the wake.
func TestStorageScriptEnds(t *testing.T) {
	was := scriptGrace
	scriptGrace = -navigateWait - time.Minute // the deadline is passed at once
	t.Cleanup(func() { scriptGrace = was })
	ctx, b, p := fakePage(t, cdptest.NoFrame)
	b.Fail["Page.removeScriptToEvaluateOnNewDocument"] = "No script with given id found"
	if _, err := p.Restore(ctx, Tab{URL: "https://shop.test/again", Origin: "https://shop.test", Storage: [][2]string{{"token", "old"}}}); err != nil {
		t.Fatal(err)
	}
	tab, _ := b.TabAt("https://shop.test/again")
	if len(tab.Scripts) != 1 || len(tab.Storage) != 0 {
		t.Errorf("past its deadline the script wrote %q (%d scripts left)", tab.Storage, len(tab.Scripts))
	}
}

// A page with an origin keeps it, also with no sessionStorage: a tab without one is a page nobody wants back.
func TestSaveKeepsTheOrigin(t *testing.T) {
	ctx, _, p := fakePage(t, cdptest.NoFrame)
	saved, err := p.Save(ctx)
	if err != nil || saved.Origin != "https://shop.test" || saved.Storage != nil {
		t.Errorf("saved %+v, %v", saved, err)
	}
}

// A saved tab comes back in a fresh browser at its address, with its title, its scroll position and its sessionStorage, the latter written before the page loaded, and the script that wrote it is gone afterwards.
func TestSavedTabRoundTrip(t *testing.T) {
	ctx, b, p := fakePage(t, cdptest.NoFrame)
	storage := [][2]string{{"token", "abc" + string(rune(0x2028)) + "</script>"}, {"__proto__", "x"}, {"step", "2"}}
	b.Edit("T0", func(tab *cdptest.Tab) {
		tab.ScrollX, tab.ScrollY = 0, 1234.5
		tab.Storage = storage
	})
	saved, err := p.Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := Tab{URL: "https://shop.test/start", Title: "Fake page at shop.test", ScrollY: 1234.5, Origin: "https://shop.test", Storage: storage}
	if saved.URL != want.URL || saved.Title != want.Title || saved.ScrollY != want.ScrollY || saved.Origin != want.Origin || !slices.Equal(saved.Storage, storage) || saved.Unkept != 0 {
		t.Fatalf("saved %+v, want %+v", saved, want)
	}

	b2 := cdptest.New()
	t.Cleanup(func() { b2.Close(context.Background()) })
	p2, err := Attach(ctx, b2.CDP(), "T0")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p2.Restore(ctx, saved); err != nil {
		t.Fatal(err)
	}
	tab, _ := b2.TabAt(want.URL)
	if tab.Title != want.Title || tab.ScrollY != want.ScrollY || !slices.Equal(tab.Storage, storage) {
		t.Errorf("restored tab: title %q scroll %v storage %q", tab.Title, tab.ScrollY, tab.Storage)
	}
	if len(tab.Scripts) != 0 {
		t.Errorf("the script that put sessionStorage back is still there: %q", tab.Scripts)
	}
	again, err := p2.Save(ctx)
	if err != nil || again.URL != saved.URL || again.ScrollY != saved.ScrollY || !slices.Equal(again.Storage, storage) {
		t.Errorf("saved again: %+v, %v", again, err)
	}
}

// The values go into the script as JSON literals: nothing of them ends the script's string or line.
func TestStorageScriptKeepsValuesData(t *testing.T) {
	const quote = `"); alert(1); ("`
	sep := string(rune(0x2028)) // a line separator: it ends a line of a script
	src, err := storageScript("https://a.test", [][2]string{{"k", quote}, {"l", sep}, {"m", "</script>"}}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(src, `["k","\"); alert(1); (\""]`) {
		t.Errorf("the quotes of a value are not escaped:\n%s", src)
	}
	for _, bad := range []string{sep, "</script>"} {
		if strings.Contains(src, bad) {
			t.Errorf("the script holds %q as it is:\n%s", bad, src)
		}
	}
}

// Above the cap the largest values are left out and counted; the rest keep their order.
func TestStorageCap(t *testing.T) {
	big := strings.Repeat("x", MaxStorage)
	items := [][2]string{{"a", "1"}, {"cache", big}, {"b", "2"}, {"more", big[:MaxStorage/2]}}
	kept, unkept := capStorage(items, MaxStorage)
	if unkept != 1 || len(kept) != 3 || kept[0][0] != "a" || kept[1][0] != "b" || kept[2][0] != "more" {
		t.Errorf("kept %d pairs (%v...), left out %d", len(kept), kept[0], unkept)
	}
	if kept, unkept := capStorage(items[:1], MaxStorage); unkept != 0 || len(kept) != 1 {
		t.Errorf("a small storage: kept %d, left out %d", len(kept), unkept)
	}
}

// A page without an origin keeps its address and scroll, no storage.
func TestSaveWithoutOrigin(t *testing.T) {
	ctx, b, p := fakePage(t, cdptest.NoFrame)
	if _, err := p.Navigate(ctx, "about:blank"); err != nil {
		t.Fatal(err)
	}
	b.Edit("T0", func(tab *cdptest.Tab) { tab.Storage = [][2]string{{"a", "1"}} })
	saved, err := p.Save(ctx)
	if err != nil || saved.URL != "about:blank" || saved.Origin != "" || saved.Storage != nil {
		t.Errorf("saved %+v, %v", saved, err)
	}
}
