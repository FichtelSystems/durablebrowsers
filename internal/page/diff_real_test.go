package page

import (
	"strings"
	"testing"
	"time"
)

// On the single-page app a route change answers with the new part and the line above it, not with the navigation that did not change.
func TestRealChangesRouteChange(t *testing.T) {
	ctx, p, _, snap := at(t, "/spa")
	if _, _, err := p.Click(ctx, refOf(t, snap, `link "About"`)); err != nil {
		t.Fatal(err)
	}
	got, err := p.Changes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got.Text, `+   - heading "About" [level=1]`) || !strings.Contains(got.Text, "This app never reloads.") {
		t.Errorf("the new view is not in the answer:\n%s", got.Text)
	}
	for _, l := range strings.Split(got.Text, "\n") {
		for _, old := range []string{`"Settings"`, "Welcome to the app."} {
			if strings.Contains(l, old) {
				t.Errorf("%s is in the answer of a route change that did not change it:\n%s", old, got.Text)
			}
		}
	}
	checkLook(t, "/spa:route", modeChange, len(got.Text))
}

// Opening a menu answers with the menu, and its refs are the next call's.
func TestRealChangesMenuOpens(t *testing.T) {
	ctx, p, site, snap := at(t, "/menu")
	if _, _, err := p.Click(ctx, refOf(t, snap, `button "Options"`)); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond) // the transition
	got, err := p.Changes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`[expanded]`, `menuitem "Profile"`, `menuitem "Billing"`} {
		if !strings.Contains(got.Text, want) {
			t.Errorf("the answer lacks %q:\n%s", want, got.Text)
		}
	}
	if strings.Contains(got.Text, `heading "Menu"`) && !strings.Contains(got.Text, "\n    - heading") {
		t.Errorf("the heading is more than the line above:\n%s", got.Text)
	}
	checkLook(t, "/menu:open", modeChange, len(got.Text))
	// A ref of the answer acts.
	if _, _, err := p.Click(ctx, refOf(t, got, `menuitem "Billing"`)); err != nil {
		t.Fatal(err)
	}
	if url, _, err := p.Info(ctx); err != nil || url != site.URL+"/menu/billing" {
		t.Errorf("after the click on a ref of the answer: %q, %v", url, err)
	}
}

// A click that changes one line answers with that line and the one above.
func TestRealChangesClick(t *testing.T) {
	ctx, p, _, snap := at(t, "/form")
	if _, _, err := p.Click(ctx, refOf(t, snap, `checkbox`)); err != nil {
		t.Fatal(err)
	}
	got, err := p.Changes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(got.Text, "\n+ ") != 1 || !strings.Contains(got.Text, "[checked]") || strings.Count(got.Text, "\n") > 4 {
		t.Errorf("a click on a checkbox:\n%s", got.Text)
	}
	checkLook(t, "/form:click", modeChange, len(got.Text))
}

// A navigation answers with the new page, not with a difference.
func TestRealChangesNavigation(t *testing.T) {
	ctx, p, site, _ := at(t, "/spa")
	if _, err := p.Navigate(ctx, site.URL+"/menu"); err != nil {
		t.Fatal(err)
	}
	got, err := p.Changes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got.Text, "changed:") || !strings.Contains(got.Text, `button "Options"`) || !strings.Contains(got.Text, `heading "Menu"`) {
		t.Errorf("after a navigation:\n%s", got.Text)
	}
}
