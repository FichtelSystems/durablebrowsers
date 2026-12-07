package page

import (
	"strings"
	"testing"

	"github.com/FichtelSystems/durablebrowsers/internal/fixture"
)

// maxLocateCalls is how many elements of a page are looked for through Locate itself, one read of the page each; the rest of a long page is looked for on one read.
const maxLocateCalls = 40

// TestRealLocatorsAfterReload records the locator of every element a snapshot gives a ref, on every page of the fixture site, loads the page again (a new document, whose refs are new) and finds each element by its locator: the same element, at the same place in the page.
func TestRealLocatorsAfterReload(t *testing.T) {
	site := fixture.Start(t)
	ctx, p := realPage(t)
	total := 0
	for _, pg := range fixture.Pages {
		t.Run("page"+pg.Path, func(t *testing.T) {
			if _, err := p.Navigate(ctx, site.URL+pg.Path); err != nil {
				t.Fatal(err)
			}
			if _, err := p.Snapshot(ctx, SnapshotOptions{}); err != nil {
				t.Fatal(err)
			}
			items, err := p.fresh(ctx)
			if err != nil {
				t.Fatal(err)
			}
			before, _ := place(items)
			if len(before) == 0 {
				t.Skip("no element with a ref")
			}
			// Through LocatorOf for the first, from the same read for the rest.
			first, err := p.LocatorOf(ctx, before[0].ref())
			if err != nil {
				t.Fatal(err)
			}
			locs := make([]Locator, len(before))
			for i, e := range before {
				locs[i], _ = locatorOf(items, e.it.ref)
			}
			if first.String() != locs[0].String() {
				t.Errorf("LocatorOf %s, from the read %s", first, locs[0])
			}

			epoch := p.RefEpoch()
			if _, err := p.Navigate(ctx, site.URL+pg.Path); err != nil {
				t.Fatal(err)
			}
			if p.RefEpoch() == epoch {
				t.Fatal("the reload kept the refs: this test would prove nothing")
			}
			again, err := p.fresh(ctx)
			if err != nil {
				t.Fatal(err)
			}
			after, _ := place(again)
			index := map[string]int{}
			for i, e := range after {
				index[e.ref()] = i
			}
			for i, l := range locs {
				var f Located
				if i < maxLocateCalls {
					if f, err = p.Locate(ctx, l); err != nil {
						t.Fatal(err)
					}
				} else {
					f = locate(again, l)
				}
				total++
				if f.Ref == "" {
					t.Errorf("%s was not found after the reload:\n%s", l, f.Text())
					continue
				}
				j, ok := index[f.Ref]
				if !ok || j != i || stripRef(f.Line) != stripRef(before[i].line()) {
					t.Errorf("%s found %s at %d, it was %s at %d", l, f.Line, j, before[i].line(), i)
				}
			}
			t.Logf("%d elements found by their locators", len(locs))
		})
	}
	t.Logf("%d elements of %d pages found by their locators after a reload", total, len(fixture.Pages))
}

// stripRef is a candidate line without its ref, which a new document changes.
func stripRef(line string) string {
	i := strings.Index(line, " [ref=")
	if i < 0 {
		return line
	}
	j := strings.Index(line[i:], "]")
	return line[:i] + line[i+j+1:]
}
