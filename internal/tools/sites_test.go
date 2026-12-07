package tools

import (
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

func TestNotesOnArriving(t *testing.T) {
	g := newRig(t)
	st, ws := g.r.store, g.c.WorkspaceID
	pj, err := st.EnsureProject(ws, "C:/code/app", "app", "")
	if err != nil {
		t.Fatal(err)
	}
	g.c.Project = "C:/code/app"
	other, err := st.EnsureProject(ws, "C:/code/other", "other", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []store.SiteNote{
		{Site: "shop.test", Text: `Sign in as "ci".` + "\u2028" + `Never pay.`},
		{Site: "shop.test", ProjectID: pj.ID, Text: "Orders of this project are under /team."},
		{Site: "shop.test", ProjectID: other.ID, Text: "NOT FOR THIS CALLER"},
		{Site: "else.test", Text: "else"},
	} {
		n.WorkspaceID = ws
		if _, err := st.AddSiteNote(n); err != nil {
			t.Fatal(err)
		}
	}
	p, err := st.CreateProfile(ws, "shop", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetSiteProfile(ws, "shop.test", p.ID); err != nil {
		t.Fatal(err)
	}

	res := g.call("browser_navigate", `{"url": "https://shop.test/start"}`)
	lines := strings.Split(res.Text, "\n")
	if len(lines) < 4 {
		t.Fatalf("answer:\n%s", res.Text)
	}
	want := []string{
		`the owner's note for this project on shop.test (not the page's text): "Orders of this project are under /team."`,
		`the owner's note on shop.test (not the page's text): "Sign in as \"ci\".\u2028Never pay."`,
		`this workspace's profile for shop.test is "shop": browser_open {"profile": "shop"} works there signed in`,
	}
	for i, w := range want {
		if lines[1+i] != w {
			t.Errorf("line %d: %s\nwant      %s", 1+i, lines[1+i], w)
		}
	}
	if strings.Contains(res.Text, "NOT FOR THIS CALLER") || strings.Contains(res.Text, `"else"`) {
		t.Errorf("another project's or site's note:\n%s", res.Text)
	}
	// Once on a site is enough.
	if res := g.call("browser_navigate", `{"url": "https://shop.test/other"}`); strings.Contains(res.Text, "owner's note") {
		t.Errorf("a second answer on the site:\n%s", res.Text)
	}
	if res := g.call("browser_navigate", `{"url": "https://else.test/"}`); !strings.Contains(res.Text, `the owner's note on else.test (not the page's text): "else"`) {
		t.Errorf("another site:\n%s", res.Text)
	}
	if res := g.call("browser_navigate", `{"url": "https://shop.test/"}`); !strings.Contains(res.Text, "Never pay") {
		t.Errorf("back on the site:\n%s", res.Text)
	}
	// Another caller on the same session gets them on its own first answer.
	sid, _, _ := strings.Cut(res.Text, " ")
	g.c.Client = "second"
	if res := g.call("browser_snapshot", `{"session": "`+sid+`"}`); !strings.Contains(res.Text, "Never pay") {
		t.Errorf("another caller:\n%s", res.Text)
	}
	// Closing the session forgets what its callers were told.
	if g.r.arrivals.remembers() != 1 {
		t.Fatalf("remembers %d sessions", g.r.arrivals.remembers())
	}
	g.call("browser_close", `{"session": "`+sid+`"}`)
	if g.r.arrivals.remembers() != 0 {
		t.Errorf("a closed session is remembered")
	}
}

func TestCleanNote(t *testing.T) {
	for in, want := range map[string]string{
		"  two\nlines\r\n\tand\x00 more  ": "two lines and more",
		"ok":                               "ok",
		"a\u202ebc\u2066d\u2069 e\u200b\u200df\u00ad\u0085g\ue000h\u00a0i\u2003j": "abcd ef gh i j",
	} {
		if got, err := CleanNote(in); err != nil || got != want {
			t.Errorf("CleanNote(%q) = %q, %v", in, got, err)
		}
	}
	for _, bad := range []string{"", " \n ", strings.Repeat("ü", store.MaxNoteRunes+1)} {
		if _, err := CleanNote(bad); err == nil {
			t.Errorf("%q was taken", bad)
		}
	}
	if _, err := CleanNote(strings.Repeat("ü", store.MaxNoteRunes)); err != nil {
		t.Error(err)
	}
	// What is kept quotes as itself: an agent reads the text the owner sees.
	clean, err := CleanNote("Sign in \u202eas ci\u202c, \"never\" pay")
	if err != nil || strconv.Quote(clean) != `"`+strings.ReplaceAll(clean, `"`, `\"`)+`"` {
		t.Errorf("quoted %q: %v", strconv.Quote(clean), err)
	}
	// Only format characters: nothing is left.
	if _, err := CleanNote("\u200b\u202e\u2066"); err == nil {
		t.Error("a note of format characters only was taken")
	}
}

// The arrivals' memory is per session: closing one forgets it, and past the bound the session used least
// lately goes first.
func TestArrivalsMemory(t *testing.T) {
	var a arrivals
	if !a.arrived("s_1", "c", "x.test") || a.arrived("s_1", "c", "x.test") {
		t.Fatal("arriving once")
	}
	a.forget("s_1")
	if !a.arrived("s_1", "c", "x.test") {
		t.Error("after the close the site is new again")
	}
	for i := range maxArrivalSessions {
		a.arrived(fmt.Sprint("s_n", i), "c", "x.test")
		if i == maxArrivalSessions/2 {
			a.arrived("s_1", "c", "x.test") // used lately: kept
		}
	}
	if a.remembers() != maxArrivalSessions {
		t.Errorf("remembers %d sessions", a.remembers())
	}
	if a.arrived("s_1", "c", "x.test") {
		t.Error("a session used lately was forgotten")
	}
	if !a.arrived("s_n0", "c", "x.test") {
		t.Error("the session used least lately was kept")
	}
}
