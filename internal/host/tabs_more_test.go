package host_test

import (
	"slices"
	"testing"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

func TestWakeFromARowSavedBeforeTabs(t *testing.T) {
	b := setup(t, 4)
	x := b.asleep("a", "gitlab")
	old := `{"url":"https://a.test/old","title":"Old","scrollY":42,"origin":"https://a.test","storage":[["token","t-123"]]}`
	if err := b.st.SaveTab(x.ID, store.SavedTab{Tab: old, SavedAt: 1}); err != nil {
		t.Fatal(err)
	}
	if seen := b.call(x.ID); !seen.Woke {
		t.Fatal("the call did not wake the session")
	}
	if got := b.tabsOf(x.ID, 1); !slices.Equal(got, []string{"t1* https://a.test/old"}) {
		t.Errorf("woke with %q", got)
	}
	var tab cdptest.Tab
	for _, c := range b.last().Tabs() {
		if c.URL == "https://a.test/old" {
			tab = c
		}
	}
	if tab.ScrollY != 42 || !slices.Equal(tab.Storage, token) {
		t.Errorf("the old row's tab: scroll %v storage %q", tab.ScrollY, tab.Storage)
	}
}

func TestWakeWithTheSelectedTabRefused(t *testing.T) {
	b := setupWith(t, 4, t.TempDir(), func(c *host.Config) { c.Addresses = refusing{} })
	x := b.open("a", "gitlab")
	b.navigate(x.ID, "https://a.test/inbox")
	fb := b.last()
	for _, u := range []string{"https://bad.test/x", "https://a.test/three"} {
		fb.OpenPopup("T0", u)
	}
	b.tabsOf(x.ID, 3)
	b.selectTab(x.ID, "t2")
	if err := b.h.Close(host.Everywhere(), x.ID, true, "paused"); err != nil {
		t.Fatal(err)
	}
	b.call(x.ID)
	want := []string{"t1 https://a.test/inbox", "t2* about:blank", "t3 https://a.test/three"}
	if got := b.tabsOf(x.ID, 3); !slices.Equal(got, want) {
		t.Errorf("woke with %q, want %q", got, want)
	}
}
