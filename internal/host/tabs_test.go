package host_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/page"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

type refusing struct{ testRule }

func (refusing) Refused(_, url string) string {
	if strings.Contains(url, "bad.test") {
		return "bad.test is refused"
	}
	return ""
}

func TestWakeLeavesOutARefusedTab(t *testing.T) {
	b := setupWith(t, 4, t.TempDir(), func(c *host.Config) { c.Addresses = refusing{} })
	x := b.open("a", "gitlab")
	b.navigate(x.ID, "https://a.test/inbox")
	fb := b.last()
	for _, u := range []string{"https://bad.test/x", "https://a.test/three"} {
		fb.OpenPopup("T0", u)
	}
	b.tabsOf(x.ID, 3)
	if err := b.h.Close(host.Everywhere(), x.ID, true, "paused"); err != nil {
		t.Fatal(err)
	}
	b.call(x.ID)
	want := []string{"t1* https://a.test/inbox", "t3 https://a.test/three"}
	if got := b.tabsOf(x.ID, 2); !slices.Equal(got, want) {
		t.Errorf("woke with %q, want %q", got, want)
	}
}

func (b *bench) tabsOf(id string, want int) []string {
	b.t.Helper()
	var out []string
	waitFor(b.t, "the session's tabs", func() bool {
		out = nil
		err := b.h.Do(context.Background(), host.Everywhere(), id, "browser_tabs", func(ctx context.Context, p *page.Page, _ bool) error {
			if p.Tabs().Count() != want {
				return nil
			}
			for _, t := range p.Tabs().List(ctx) {
				s := ""
				if t.Selected {
					s = "*"
				}
				out = append(out, t.ID+s+" "+t.URL)
			}
			return nil
		})
		if err != nil {
			b.t.Fatal(err)
		}
		return len(out) == want
	})
	return out
}

func (b *bench) selectTab(id, tab string) {
	b.t.Helper()
	err := b.h.Do(context.Background(), host.Everywhere(), id, "browser_tabs", func(ctx context.Context, p *page.Page, _ bool) error {
		return p.Tabs().Select(ctx, tab)
	})
	if err != nil {
		b.t.Fatal(err)
	}
}

func TestSleepKeepsEveryTab(t *testing.T) {
	b := setup(t, 4)
	x := b.open("a", "gitlab")
	b.navigate(x.ID, "https://a.test/inbox")
	fb := b.last()
	fb.Edit("T0", func(tab *cdptest.Tab) { tab.Storage = token })
	for _, u := range []string{"https://a.test/two", "https://a.test/three"} {
		if _, ok := fb.OpenPopup("T0", u); !ok {
			t.Fatal("no opener")
		}
	}
	if got := b.tabsOf(x.ID, 3); !strings.HasPrefix(got[0], "t1*") {
		t.Fatalf("tabs: %q", got)
	}
	b.selectTab(x.ID, "t2")
	if err := b.h.Close(host.Everywhere(), x.ID, true, "paused"); err != nil {
		t.Fatal(err)
	}
	saved := b.saved(x.ID)
	if saved == nil || saved.URL != "https://a.test/two" || saved.Position != 1 || len(saved.Others) != 2 {
		t.Fatalf("the saved tabs: %+v", saved)
	}
	if !slices.Equal(saved.Others[0].Storage, token) || saved.Others[1].URL != "https://a.test/three" {
		t.Errorf("the saved others: %+v", saved.Others)
	}

	if seen := b.call(x.ID); !seen.Woke {
		t.Fatal("the call did not wake the session")
	}
	want := []string{"t1 https://a.test/inbox", "t2* https://a.test/two", "t3 https://a.test/three"}
	if got := b.tabsOf(x.ID, 3); !slices.Equal(got, want) {
		t.Errorf("woke with %q, want %q", got, want)
	}
	if b.saved(x.ID) != nil {
		t.Error("the saved tabs stayed after a wake that loaded")
	}
	var first cdptest.Tab
	for _, tab := range b.last().Tabs() {
		if tab.URL == "https://a.test/inbox" {
			first = tab
		}
	}
	if !slices.Equal(first.Storage, token) {
		t.Errorf("the first tab's sessionStorage after the wake: %q", first.Storage)
	}
}

func TestPopupStaysInTheSessionsContext(t *testing.T) {
	b := setup(t, 4)
	x := b.open("a", "")
	b.navigate(x.ID, "https://a.test/inbox")
	fb := b.last()
	var opener cdptest.Tab
	for _, tab := range fb.Tabs() {
		if tab.Context != "" {
			opener = tab
		}
	}
	id, _ := fb.OpenPopup(opener.ID, "https://a.test/pop")
	b.tabsOf(x.ID, 2)
	err := b.h.Do(context.Background(), host.Everywhere(), x.ID, "browser_tabs", func(ctx context.Context, p *page.Page, _ bool) error {
		_, _, err := p.Tabs().Open(ctx, "https://a.test/mine")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	mine, ok := fb.TabAt("https://a.test/mine")
	if !ok || mine.Context != opener.Context || mine.Context == "" {
		t.Errorf("the tab the daemon opened is in context %q, the session's is %q", mine.Context, opener.Context)
	}
	b.selectTab(x.ID, "t1")
	err = b.h.Do(context.Background(), host.Everywhere(), x.ID, "browser_tabs", func(ctx context.Context, p *page.Page, _ bool) error {
		_, err := p.Tabs().Close(ctx, "t3")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	b.tabsOf(x.ID, 2)
	_ = id
	y := b.open("b", "")
	b.navigate(y.ID, "https://b.test/")
	var other cdptest.Tab
	for _, tab := range fb.Tabs() {
		if tab.Context != "" && tab.Context != opener.Context {
			other = tab
		}
	}
	fb.OpenPopup(other.ID, "https://b.test/pop")
	b.tabsOf(y.ID, 2)
	b.tabsOf(x.ID, 2)

	fb.CloseTab(id)
	if got := b.tabsOf(x.ID, 1); got[0] != "t1* https://a.test/inbox" {
		t.Errorf("after the pop-up went: %q", got)
	}
	if state, _ := b.state(x.ID); state != store.StateLive {
		t.Errorf("a pop-up that went away left the session %s", state)
	}
	fb.CloseTab(opener.ID)
	waitFor(t, "the session to be lost", func() bool {
		s, _ := b.state(x.ID)
		return s != store.StateLive
	})
}
