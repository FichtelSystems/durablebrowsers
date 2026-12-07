package page

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/fixture"
)

// TestRealFrames reads and operates the form inside the fixture's frame by ref: once in a frame of the same site, once in a frame of another site, which Chrome runs in a process of its own.
func TestRealFrames(t *testing.T) {
	site := fixture.Start(t)
	ctx, p := realPage(t)
	for _, tc := range []struct {
		path   string
		remote bool
	}{{"/frame", false}, {"/frame/cross", true}} {
		t.Run(strings.Trim(tc.path, "/"), func(t *testing.T) {
			if _, err := p.Navigate(ctx, site.URL+tc.path); err != nil {
				t.Fatal(err)
			}
			snap, err := p.Snapshot(ctx, SnapshotOptions{})
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("snapshot:\n%s", snap.Text)
			p.mu.Lock()
			targets := len(p.targets)
			p.mu.Unlock()
			if tc.remote && targets == 0 {
				t.Fatal("the frame of another site is not a target of its own: this test would prove nothing about other processes")
			}
			if !tc.remote && targets != 0 {
				t.Errorf("a frame of the same site was attached as %d targets", targets)
			}

			msg := refOf(t, snap, `textbox "Message"`)
			if _, _, err := p.Type(ctx, msg, "hello", false, false); err != nil {
				t.Fatal(err)
			}
			typed, err := p.Snapshot(ctx, SnapshotOptions{})
			if err != nil || !strings.Contains(typed.Text, `[ref=`+msg+`]: hello`) {
				t.Errorf("the text did not reach the frame, or its ref did not hold: %v\n%s", err, typed.Text)
			}
			frame := refOf(t, snap, `iframe "Contact form"`)
			part, err := p.Snapshot(ctx, SnapshotOptions{Ref: frame, Mode: ModeInteractive})
			if err != nil || strings.Contains(part.Text, "Page with a frame") || !strings.Contains(part.Text, `button "Send"`) {
				t.Errorf("the frame alone: %v\n%s", err, part.Text)
			}

			if _, _, err := p.Click(ctx, refOf(t, snap, `button "Send"`)); err != nil {
				t.Fatal(err)
			}
			// The frame goes to the answer; the page stays.
			deadline := time.Now().Add(10 * time.Second)
			var after Snapshot
			for time.Now().Before(deadline) {
				if after, err = p.Snapshot(ctx, SnapshotOptions{}); err == nil && strings.Contains(after.Text, "Message: hello") {
					break
				}
				time.Sleep(100 * time.Millisecond)
			}
			if !strings.Contains(after.Text, "Message: hello") || !slices.Contains(site.Hits(), "/frame/sent") {
				t.Errorf("the click did not send the frame's form: hits %v\n%s", site.Hits(), after.Text)
			}
			if _, title, _ := p.Info(ctx); title != "Frame" && title != "Frame across sites" {
				t.Errorf("the page went to %q", title)
			}
		})
	}
}

// TestRealModes reads the login in both modes: the interactive one keeps the controls with their refs and the heading, and leaves the text out.
func TestRealModes(t *testing.T) {
	site := fixture.Start(t)
	ctx, p := realPage(t)
	if _, err := p.Navigate(ctx, site.URL+"/login"); err != nil {
		t.Fatal(err)
	}
	full, err := p.Snapshot(ctx, SnapshotOptions{})
	if err != nil {
		t.Fatal(err)
	}
	inter, err := p.Snapshot(ctx, SnapshotOptions{Mode: ModeInteractive})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("full:\n%s\ninteractive:\n%s", full.Text, inter.Text)
	if !strings.Contains(full.Text, "Use your") || strings.Contains(inter.Text, "Use your") {
		t.Error("the text is not only in the full snapshot")
	}
	for _, line := range []string{`heading "Sign in" [level=1]`, `textbox "Username"`, `button "Sign in"`, `link "Forgot your password?"`} {
		if !strings.Contains(inter.Text, line) {
			t.Errorf("interactive lacks %q", line)
		}
	}
	if refOf(t, full, `button "Sign in"`) != refOf(t, inter, `button "Sign in"`) {
		t.Error("a ref differs between the modes")
	}
	if len(inter.Text) >= len(full.Text) {
		t.Errorf("interactive is %d characters, full %d", len(inter.Text), len(full.Text))
	}
}

// TestRealBudget holds every page of the fixture site to its budget on a real Chrome, the long list too.
func TestRealBudget(t *testing.T) {
	site := fixture.Start(t)
	ctx, p := realPage(t)
	recording := os.Getenv("DURABLEBROWSERS_RECORD") != ""
	budget, err := readBudget()
	if err != nil && !recording {
		t.Fatalf("%v: record the budget with DURABLEBROWSERS_RECORD=1", err)
	}
	sizes := map[string]int{}
	for _, pg := range fixture.Pages {
		if _, err := p.Navigate(ctx, site.URL+pg.Path); err != nil {
			t.Fatal(err)
		}
		live := map[string]int{}
		for _, m := range budgetModes {
			s, err := p.Snapshot(ctx, SnapshotOptions{Mode: m, MaxChars: 1 << 30})
			if err != nil {
				t.Fatal(err)
			}
			live[budgetKey(pg.Path, m)] = len(s.Text)
		}
		if !recording {
			// A real Chrome may move a little between versions: realSlack.
			for _, k := range sortedKeys(live) {
				checkBudget(t, budget, k, live[k], realSlack)
			}
			continue
		}
		tree, err := p.fetch(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for k, n := range record(t, pg.Path, tree) {
			sizes[k] = n
			if n != live[k] {
				t.Errorf("%s: the recorded tree reads %d characters, the page %d", k, n, live[k])
			}
		}
	}
	if recording {
		if err := writeBudget(sizes); err != nil {
			t.Fatal(err)
		}
		for _, k := range sortedKeys(sizes) {
			t.Logf("%s: %d characters, about %d tokens", k, sizes[k], sizes[k]/4)
		}
	}
}
