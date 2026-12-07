package host_test

import (
	"context"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/page"
)

func TestCallThatReturnsToTheEarlierAddressWritesIt(t *testing.T) {
	b := setup(t, 4)
	b.set(noIdle)
	x := b.open("a", "gitlab")
	b.navigate(x.ID, "https://a.test/one")
	b.last().Edit("T0", func(tab *cdptest.Tab) { tab.URL = "https://a.test/two" })
	b.later(2 * time.Hour)

	err := b.h.Do(context.Background(), host.Everywhere(), x.ID, "browser_navigate", func(ctx context.Context, p *page.Page, _ bool) error {
		if got := b.session(x.ID).URL; got != "https://a.test/two" {
			t.Errorf("the recycle saved %q, not the page the browser had moved to", got)
		}
		_, err := p.Navigate(ctx, "https://a.test/one")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := b.session(x.ID).URL; got != "https://a.test/one" {
		t.Errorf("the record says %q while the browser shows https://a.test/one", got)
	}
}
