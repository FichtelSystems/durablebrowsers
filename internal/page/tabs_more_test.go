package page

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp"
)

// A tab that is still attaching is never the one the selection falls back to: with no attached tab left the session is lost and the selected tab stays a page (never nil); with another attached, that one is chosen.
func TestFallbackSkipsATabThatIsAttaching(t *testing.T) {
	ctx, b, tabs := fakeTabs(t)
	first := tabs.Selected()
	b.Change(func() { b.SilentNewTabs = true })
	b.OpenPopup("T0", "https://shop.test/never")
	for i := 0; i < 200 && tabs.Count() < 2; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if !tabs.Lost("T0", "", "closed") {
		t.Fatal("the only attached tab lost, with one still attaching, is not the session lost")
	}
	if tabs.Selected() == nil || tabs.Selected() != first {
		t.Fatalf("selected %v after the loss: want the page that went, not nil", tabs.Selected())
	}
	b.Change(func() { b.SilentNewTabs = false })
	b.OpenPopup("T0", "https://shop.test/ok")
	for i := 0; i < 200 && tabs.Count() < 3; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	// Wait until the second pop-up is attached.
	for i := 0; i < 200; i++ {
		tabs.mu.Lock()
		ok := len(tabs.list) == 3 && tabs.list[2].p != nil
		tabs.mu.Unlock()
		if ok {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if tabs.Lost("T0", "", "closed") {
		t.Fatal("with another tab attached the session is not lost")
	}
	if p := tabs.Selected(); p == nil || p.TabID() != "t3" {
		t.Errorf("fell back to %v, want the attached t3", p)
	}
	if _, err := tabs.Close(ctx, "t3"); err == nil {
		t.Error("closed the only attached tab while another is still attaching")
	}
}

// The selected tab is saved first: a tab before it that never answers costs itself, not the save.
func TestSaveSelectedFirst(t *testing.T) {
	ctx, b, tabs := fakeTabs(t)
	if _, _, err := tabs.Open(ctx, "https://shop.test/two"); err != nil {
		t.Fatal(err)
	}
	three, _, err := tabs.Open(ctx, "https://shop.test/three")
	if err != nil {
		t.Fatal(err)
	}
	tab, _ := b.TabAt("https://shop.test/two")
	b.SilenceTab(tab.ID, true)
	sctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	began := time.Now()
	saved, err := tabs.Save(sctx)
	if err != nil || saved.URL != "https://shop.test/three" || saved.ID != three {
		t.Fatalf("saved %+v, %v", saved, err)
	}
	if len(saved.Others) != 1 || saved.Others[0].ID != "t1" || saved.Position != 1 {
		t.Errorf("the others (t2 did not answer): %+v at %d", saved.Others, saved.Position)
	}
	if d := time.Since(began); d > 4*time.Second {
		t.Errorf("the save took %v", d)
	}
}

// A wake gives the tabs their ids, gaps and all, and what the page opens meanwhile gets an id beyond them; an id that is taken is not given twice.
func TestRestoreKeepsIDs(t *testing.T) {
	ctx, b, tabs := fakeTabs(t)
	saved := Tab{URL: "https://shop.test/three", ID: "t3", Position: 1, Others: []Tab{
		{URL: "https://shop.test/start", ID: "t1"}, {URL: "https://shop.test/seven", ID: "t7"}}}
	if _, err := tabs.Restore(ctx, saved); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, i := range waitTabs(t, ctx, tabs, 3) {
		s := ""
		if i.Selected {
			s = "*"
		}
		got = append(got, i.ID+s)
	}
	if want := []string{"t1", "t3*", "t7"}; !slices.Equal(got, want) {
		t.Errorf("ids %q, want %q", got, want)
	}
	b.OpenPopup("T0", "https://shop.test/later")
	list := waitTabs(t, ctx, tabs, 4)
	if list[3].ID != "t8" {
		t.Errorf("a pop-up after the wake is %s, want t8", list[3].ID)
	}

	// A pop-up that came first took t2: the saved tab that had t2 gets another.
	ctx2, b2, tabs2 := fakeTabs(t)
	b2.OpenPopup("T0", "https://shop.test/early")
	waitTabs(t, ctx2, tabs2, 2)
	saved = Tab{URL: "https://shop.test/start", ID: "t1", Others: []Tab{
		{URL: "https://shop.test/a", ID: "t2"}, {URL: "https://shop.test/b", ID: "t3"}}}
	if _, err := tabs2.Restore(ctx2, saved); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, i := range waitTabs(t, ctx2, tabs2, 4) {
		if seen[i.ID] {
			t.Errorf("id %s twice in %+v", i.ID, tabs2.List(ctx2))
		}
		seen[i.ID] = true
	}
	if !seen["t3"] {
		t.Errorf("t3 was not kept: %v", seen)
	}
}

// A row saved before ids were kept gets them by place.
func TestRestoreOldRowGetsIDsByPlace(t *testing.T) {
	ctx, _, tabs := fakeTabs(t)
	saved := Tab{URL: "https://shop.test/two", Position: 1, Others: []Tab{
		{URL: "https://shop.test/start"}, {URL: "https://shop.test/three"}}}
	if _, err := tabs.Restore(ctx, saved); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, i := range waitTabs(t, ctx, tabs, 3) {
		got = append(got, i.ID+" "+i.URL[strings.LastIndex(i.URL, "/")+1:])
	}
	if want := []string{"t1 start", "t2 two", "t3 three"}; !slices.Equal(got, want) {
		t.Errorf("tabs %q, want %q", got, want)
	}
}

// A prerendered page is a page target and no tab.
func TestPrerenderIsNoTab(t *testing.T) {
	_, b, tabs := fakeTabs(t)
	b.OpenPrerender("T0", "https://shop.test/next")
	b.OpenPopup("T0", "https://shop.test/real")
	for i := 0; i < 200 && tabs.Count() < 2; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	if tabs.Count() != 2 {
		t.Errorf("%d tabs: the prerender was taken for one", tabs.Count())
	}
}

// A storm of pop-ups at once ends at the limit, one goroutine closes the extras, and the answer has one line with the count.
func TestPopupStorm(t *testing.T) {
	_, b, tabs := fakeTabs(t)
	for i := 0; i < 30; i++ {
		b.OpenPopup("T0", "https://shop.test/ad")
	}
	for i := 0; i < 300 && len(b.Tabs()) > MaxTabs; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if n := len(b.Tabs()); n != MaxTabs || tabs.Count() != MaxTabs {
		t.Errorf("the browser has %d tabs, the session %d", n, tabs.Count())
	}
	closed := 0
	for _, n := range notices(tabs.Selected()) {
		if strings.HasPrefix(n, "closed ") {
			closed++
			if n != "closed 21 new tabs: a session has at most 10 tabs" {
				t.Errorf("the line: %q", n)
			}
		}
	}
	if closed != 1 {
		t.Errorf("%d lines for the storm: %q", closed, notices(tabs.Selected()))
	}
}

// An error that is not a tab going away is answered at once.
func TestGoneAfterIsQuickForOtherErrors(t *testing.T) {
	ctx, b, tabs := fakeTabs(t)
	b.OpenPopup("T0", "https://shop.test/p")
	waitTabs(t, ctx, tabs, 2)
	began := time.Now()
	if tabs.Selected().GoneAfter(&cdp.Error{Message: "Could not compute box model."}) || time.Since(began) > 200*time.Millisecond {
		t.Errorf("another error: %v", time.Since(began))
	}
}

// A tab that crashed is closed by the daemon, and a background stop of a request is told on the selected tab.
func TestCrashedTabIsClosedAndStopsReachTheSelectedTab(t *testing.T) {
	ctx, b, tabs := fakeTabs(t)
	id, _ := b.OpenPopup("T0", "https://shop.test/p")
	waitTabs(t, ctx, tabs, 2)
	tabs.StoppedFrame(id, "no way")
	if got := tabs.Selected().TakeStops(); !strings.Contains(got, "no way") {
		t.Errorf("a stop in a background tab: %q", got)
	}
	tabs.Lost(id, "", "crashed")
	for i := 0; i < 200; i++ {
		if _, ok := b.TabAt("https://shop.test/p"); !ok {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Error("the crashed tab's target is still open")
}
