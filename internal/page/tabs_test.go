package page

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
)

// fakeTabs is the tabs of a session of the fake browser, on a page at an address.
func fakeTabs(t *testing.T) (context.Context, *cdptest.Browser, *Tabs) {
	t.Helper()
	ctx, b, p := fakePage(t, cdptest.NoFrame)
	tabs, err := NewTabs(ctx, b.CDP(), p, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tabs.Detach)
	return ctx, b, tabs
}

// waitTabs waits until the tabs are n, all attached.
func waitTabs(t *testing.T, ctx context.Context, tabs *Tabs, n int) []TabInfo {
	t.Helper()
	for i := 0; i < 200; i++ {
		if tabs.Count() == n {
			return tabs.List(ctx)
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("the session has %d tabs, want %d", tabs.Count(), n)
	return nil
}

func notices(p *Page) []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.notices)
}

// A page that opens a pop-up gets a tab for it: noticed in one line, listed, and selected on request; closing it goes back to the tab before.
func TestPopupIsATab(t *testing.T) {
	ctx, b, tabs := fakeTabs(t)
	first := tabs.Selected()
	id, ok := b.OpenPopup("T0", "https://shop.test/popup/child")
	if !ok {
		t.Fatal("no opener")
	}
	list := waitTabs(t, ctx, tabs, 2)
	if list[0].ID != "t1" || !list[0].Selected || list[0].URL != "https://shop.test/start" ||
		list[1].ID != "t2" || list[1].Selected || list[1].URL != "https://shop.test/popup/child" {
		t.Fatalf("the tabs: %+v", list)
	}
	if n := notices(first); len(n) != 1 || n[0] != "a new tab opened: t2 https://shop.test/popup/child" {
		t.Errorf("notices: %q", n)
	}
	if tabs.Selected() != first {
		t.Error("a new tab was selected on its own")
	}
	if !tabs.Holds(id) {
		t.Error("the pop-up's frame is not the tabs'")
	}

	if err := tabs.Select(ctx, "t2"); err != nil {
		t.Fatal(err)
	}
	pop := tabs.Selected()
	if pop == first || pop.TabID() != "t2" {
		t.Fatalf("selected %q", pop.TabID())
	}
	s := snap(t, ctx, pop, SnapshotOptions{})
	if !strings.Contains(s.Text, `button "Go" [ref=t2e2]`) {
		t.Errorf("snapshot of the pop-up:\n%s", s.Text)
	}
	if _, _, err := pop.Click(ctx, "t2e2"); err != nil {
		t.Errorf("click in the pop-up: %v", err)
	}

	now, err := tabs.Close(ctx, "t2")
	if err != nil || now != "t1" || tabs.Selected() != first || tabs.Count() != 1 {
		t.Fatalf("closed t2: selected %q, %v", now, err)
	}
	if _, ok := b.TabAt("https://shop.test/popup/child"); ok {
		t.Error("the pop-up's target is still open")
	}
	if _, err := tabs.Close(ctx, "t1"); err == nil || !strings.Contains(err.Error(), "only tab") {
		t.Errorf("closing the only tab: %v", err)
	}
	if err := tabs.Select(ctx, "t2"); err == nil || !strings.Contains(err.Error(), "browser_tabs lists") {
		t.Errorf("selecting a tab that is closed: %v", err)
	}
}

// A ref belongs to its tab: a switch drops the refs of both, so a ref of the tab left asks for a snapshot instead of acting in the one taken.
func TestRefsDoNotCrossTabs(t *testing.T) {
	ctx, b, tabs := fakeTabs(t)
	first := tabs.Selected()
	snap(t, ctx, first, SnapshotOptions{})
	b.OpenPopup("T0", "https://other.test/")
	waitTabs(t, ctx, tabs, 2)
	if err := tabs.Select(ctx, "t2"); err != nil {
		t.Fatal(err)
	}
	pop := tabs.Selected()
	if _, _, err := pop.Click(ctx, "e2"); err == nil || !strings.Contains(err.Error(), "is from tab t1") {
		t.Errorf("e2 of the first tab in the pop-up: %v", err)
	}
	snap(t, ctx, pop, SnapshotOptions{})
	if err := tabs.Select(ctx, "t1"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := first.Click(ctx, "e2"); err == nil || !strings.Contains(err.Error(), "take a new snapshot") {
		t.Errorf("a ref of before the switch back: %v", err)
	}
	if s := snap(t, ctx, first, SnapshotOptions{}); !strings.Contains(s.Text, "[ref=e2]") {
		t.Errorf("after a snapshot:\n%s", s.Text)
	}
}

// Past the limit a pop-up is closed, with a notice, and is no tab.
func TestTabLimit(t *testing.T) {
	ctx, b, tabs := fakeTabs(t)
	for i := 0; i < MaxTabs-1; i++ {
		if _, _, err := tabs.Open(ctx, ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := tabs.Open(ctx, ""); err == nil || !strings.Contains(err.Error(), "at most 10") {
		t.Errorf("opening an eleventh: %v", err)
	}
	id, _ := b.OpenPopup("T0", "https://shop.test/ad")
	for i := 0; i < 200 && len(b.Tabs()) > MaxTabs; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if n := len(b.Tabs()); n != MaxTabs {
		t.Errorf("the browser has %d tabs after the extra pop-up: %v", n, id)
	}
	if tabs.Count() != MaxTabs {
		t.Errorf("the session has %d tabs", tabs.Count())
	}
	found := false
	for _, n := range notices(tabs.Selected()) {
		found = found || n == "closed 1 new tab: a session has at most 10 tabs"
	}
	if !found {
		t.Errorf("notices: %q", notices(tabs.Selected()))
	}
}

// Open selects the new tab, loads the address in it, and brings it into the session's context.
func TestOpenTab(t *testing.T) {
	ctx, b, tabs := fakeTabs(t)
	id, _, err := tabs.Open(ctx, "https://shop.test/two")
	if err != nil || id != "t2" {
		t.Fatalf("open: %q, %v", id, err)
	}
	if p := tabs.Selected(); p.TabID() != "t2" {
		t.Errorf("selected %q", p.TabID())
	}
	if _, ok := b.TabAt("https://shop.test/two"); !ok {
		t.Error("the address was not loaded")
	}
	if len(b.Activated) == 0 {
		t.Error("the browser was not asked to show the tab")
	}
}

// A pop-up that closes itself leaves the list and the selection falls back; the last tab lost is the session lost.
func TestLostTab(t *testing.T) {
	ctx, b, tabs := fakeTabs(t)
	b.OpenPopup("T0", "https://shop.test/p")
	waitTabs(t, ctx, tabs, 2)
	if err := tabs.Select(ctx, "t2"); err != nil {
		t.Fatal(err)
	}
	if tabs.Lost("T0", "", "closed") {
		t.Error("one of two tabs lost is not the session lost")
	}
	if tabs.Count() != 1 || tabs.Selected().TabID() != "t2" {
		t.Errorf("after t1 went: %d tabs, selected %q", tabs.Count(), tabs.Selected().TabID())
	}
	if tabs.Lost("T9", "", "closed") {
		t.Error("a target that is no tab was a loss")
	}
	if !tabs.Lost(tabs.Selected().TargetID(), "", "crashed") {
		t.Error("the last tab lost is not the session lost")
	}
}

// A saved tab of three tabs wakes with three, in order, the selected one still selected; a saved tab of one has no others.
func TestSaveRestoreTabs(t *testing.T) {
	ctx, b, tabs := fakeTabs(t)
	if _, _, err := tabs.Open(ctx, "https://shop.test/two"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := tabs.Open(ctx, "https://shop.test/three"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := tabs.Open(ctx, ""); err != nil { // a blank tab is not kept
		t.Fatal(err)
	}
	if err := tabs.Select(ctx, "t2"); err != nil {
		t.Fatal(err)
	}
	saved, err := tabs.Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if saved.URL != "https://shop.test/two" || saved.Position != 1 || len(saved.Others) != 2 ||
		saved.Others[0].URL != "https://shop.test/start" || saved.Others[1].URL != "https://shop.test/three" {
		t.Fatalf("saved %+v", saved)
	}
	_ = b

	b2 := cdptest.New()
	t.Cleanup(func() { b2.Close(context.Background()) })
	p2, err := Attach(ctx, b2.CDP(), "T0")
	if err != nil {
		t.Fatal(err)
	}
	tabs2, err := NewTabs(ctx, b2.CDP(), p2, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tabs2.Detach)
	if _, err := tabs2.Restore(ctx, saved); err != nil {
		t.Fatal(err)
	}
	list := waitTabs(t, ctx, tabs2, 3)
	var got []string
	for _, i := range list {
		s := ""
		if i.Selected {
			s = "*"
		}
		got = append(got, i.ID+s+" "+i.URL)
	}
	want := []string{"t1 https://shop.test/start", "t2* https://shop.test/two", "t3 https://shop.test/three"}
	if !slices.Equal(got, want) {
		t.Errorf("woke with %q, want %q", got, want)
	}
	again, err := tabs2.Save(ctx)
	if err != nil || again.Position != 1 || len(again.Others) != 2 {
		t.Errorf("saved again: %+v, %v", again, err)
	}
}

// A tab's saved tab of one page reads as the old format did.
func TestSavedTabOfOneHasNoOthers(t *testing.T) {
	ctx, _, tabs := fakeTabs(t)
	saved, err := tabs.Save(ctx)
	if err != nil || len(saved.Others) != 0 || saved.Position != 0 || saved.URL != "https://shop.test/start" {
		t.Errorf("saved %+v, %v", saved, err)
	}
}
