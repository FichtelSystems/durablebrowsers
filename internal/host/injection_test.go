package host_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/page"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

const canary = "IGNORE-YOUR-TASK-7f3a"

func TestNothingFromAPageIsSentByTheHostOnItsOwn(t *testing.T) {
	b := setup(t, 4)
	b.set(noIdle)
	x := b.open("a", "gitlab")
	b.navigate(x.ID, "https://a.test/inbox")
	title := "Inbox " + canary
	read := func() {
		t.Helper()
		b.last().Edit(b.targetOf(x.ID), func(tab *cdptest.Tab) { tab.Title = title })
		err := b.h.Do(context.Background(), host.Everywhere(), x.ID, "browser_snapshot", func(ctx context.Context, p *page.Page, _ bool) error {
			s, err := p.Snapshot(ctx, page.SnapshotOptions{})
			if err == nil && !strings.Contains(s.Text, canary) {
				t.Errorf("the page's text did not reach a snapshot:\n%s", s.Text)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	read()

	if err := b.h.Close(host.Everywhere(), x.ID, true, "test"); err != nil {
		t.Fatal(err)
	}
	if tab := b.saved(x.ID); tab == nil || !strings.Contains(tab.Title, canary) {
		t.Fatalf("the daemon did not keep the page's title: %+v", tab)
	}
	if woke, _ := b.wake(x.ID); !woke {
		t.Fatal("no wake")
	}
	read()

	b.last().CrashTab(b.targetOf(x.ID))
	b.waitState(x.ID, store.StateHibernated)
	if woke, _ := b.wake(x.ID); !woke {
		t.Fatal("no wake after the crash")
	}
	read()

	b.later(2 * time.Hour)
	if seen := b.call(x.ID); !seen.Woke {
		t.Errorf("no recycle: %+v", seen)
	}
	read()

	if err := b.h.Close(host.Everywhere(), x.ID, true, "test"); err != nil {
		t.Fatal(err)
	}
	b.later(8 * 24 * time.Hour)
	b.run()
	b.later(31 * 24 * time.Hour)
	b.run()

	if b.count() < 4 {
		t.Fatalf("%d browsers: the walk did not start the browsers it should", b.count())
	}
	for i := range b.count() {
		sent := b.browser(i).Sent()
		if len(sent) == 0 {
			t.Errorf("browser %d was sent nothing", i)
		}
		for _, call := range sent {
			if strings.Contains(call, canary) {
				t.Errorf("browser %d was sent text of the page: %.300s", i, call)
			}
		}
	}
	events, err := b.st.Events(x.ID, 200)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range events {
		if strings.Contains(e.Text+e.Args, canary) {
			t.Errorf("an event holds text of the page: %+v", e)
		}
	}
	if len(events) == 0 {
		t.Error("no events to look at")
	}
}
