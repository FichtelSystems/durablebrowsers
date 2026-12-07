package page

import (
	"bufio"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/FichtelSystems/durablebrowsers/internal/fixture"
)

// The sizes of what browser_read and browser_find answer on the fixture go into the budget file next to the snapshots', under the modes below.
const (
	modeRead     = "read"
	modeFind     = "find"
	modeSnapshot = "snapshot"
	// modeChange is what an answer after an action holds: the case is in the path, as "/spa:route".
	modeChange = "change"
)

var lookModes = map[string]bool{modeRead: true, modeFind: true, modeSnapshot: true, modeChange: true}

// recordLook sets a line of the budget file, keeping the others.
func recordLook(t *testing.T, path, mode string, n int) {
	t.Helper()
	data, err := os.ReadFile(budgetFile)
	if err != nil {
		t.Fatal(err)
	}
	key := path + " " + mode + " "
	var lines []string
	done := false
	sc := bufio.NewScanner(strings.NewReader(string(data)))
	for sc.Scan() {
		l := sc.Text()
		if strings.HasPrefix(l, key) {
			l, done = key+strconv.Itoa(n), true
		}
		lines = append(lines, l)
	}
	if !done {
		lines = append(lines, key+strconv.Itoa(n))
	}
	if err := os.WriteFile(budgetFile, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// lookBudget is the budget of one measure, or a failure that says how to record it.
func lookBudget(t *testing.T, path, mode string) int {
	t.Helper()
	budget, err := readBudget()
	if err != nil {
		t.Fatal(err)
	}
	n, ok := budget[budgetKey(path, mode)]
	if !ok {
		t.Fatalf("%s %s has no budget in %s: record it with DURABLEBROWSERS_RECORD=1", path, mode, budgetFile)
	}
	return n
}

// checkLook records a size, or holds it to its budget.
func checkLook(t *testing.T, path, mode string, got int) {
	t.Helper()
	if os.Getenv("DURABLEBROWSERS_RECORD") != "" {
		recordLook(t, path, mode, got)
		t.Logf("%s %s: %d characters, about %d tokens", path, mode, got, got/4)
		return
	}
	checkBudget(t, map[string]int{budgetKey(path, mode): lookBudget(t, path, mode)}, budgetKey(path, mode), got, realSlack)
}

// On the long list a find answers in a few lines where a snapshot has thousands of characters, and its refs are the snapshot's.
func TestRealFind(t *testing.T) {
	site := fixture.Start(t)
	ctx, p := realPage(t)
	if _, err := p.Navigate(ctx, site.URL+"/list"); err != nil {
		t.Fatal(err)
	}
	snap, err := p.Snapshot(ctx, SnapshotOptions{MaxChars: 1 << 30})
	if err != nil {
		t.Fatal(err)
	}
	// Many fit: the default limit shows ten and says how many more.
	many, err := p.Find(ctx, FindOptions{Text: "item 14", Role: "link"})
	if err != nil {
		t.Fatal(err)
	}
	answer := many.Text()
	t.Logf("find:\n%s", answer)
	if len(many.Lines) != 10 || many.Total != 111 {
		t.Errorf("%d lines of %d", len(many.Lines), many.Total)
	}
	if len(answer) >= 300 {
		t.Errorf("a find answers in %d characters, want under 300", len(answer))
	}
	if len(snap.Text) < 5000 || len(snap.Text) < 20*len(answer) {
		t.Errorf("the snapshot is %d characters against the find's %d", len(snap.Text), len(answer))
	}
	// One fits, and its ref is the snapshot's.
	one, err := p.Find(ctx, FindOptions{Text: "Item 1499"})
	if err != nil || len(one.Lines) != 1 {
		t.Fatalf("find one: %v %q", err, one.Lines)
	}
	if !strings.Contains(snap.Text, "- "+one.Lines[0]) {
		t.Errorf("the snapshot has no line %q", one.Lines[0])
	}
	// Its ref acts: a click goes to the item's page.
	ref := one.Lines[0][strings.Index(one.Lines[0], "[ref=")+5 : len(one.Lines[0])-1]
	if _, _, err := p.Click(ctx, ref); err != nil {
		t.Fatal(err)
	}
	if url, _, _ := p.Info(ctx); !strings.HasSuffix(url, "/list/1499") {
		t.Errorf("the click went to %s", url)
	}
	checkLook(t, "/list", modeFind, len(answer))
	checkLook(t, "/list", modeSnapshot, len(snap.Text))
}

// On the article fixture a read keeps the article: the header, the menu, the aside and the footer are not in it.
func TestRealRead(t *testing.T) {
	site := fixture.Start(t)
	ctx, p := realPage(t)
	if _, err := p.Navigate(ctx, site.URL+"/article"); err != nil {
		t.Fatal(err)
	}
	r, err := p.Read(ctx, ReadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("source %s:\n%s", r.Source, r.Text)
	if r.Source != SourceArticle || r.Pages != 1 {
		t.Errorf("source %q, %d pages", r.Source, r.Pages)
	}
	for _, want := range []string{
		"# Why builds are slow",
		"A build is **slow** when it does the same work twice. Read [the first item](" + site.URL + "/list/1) for the long version",
		"## What to measure",
		"- wall time\n- cache hits\n  - local\n  - remote",
		"1. measure\n2. change one thing",
		"| Step | Seconds |\n| --- | --- |\n| compile | 41 |\n| test | 112 |",
		"```\ngo build ./...\ngo test -race ./...\n```",
		"Pass `-count=1` to skip the test cache.",
	} {
		if !strings.Contains(r.Text, want) {
			t.Errorf("the reading lacks %q", want)
		}
	}
	for _, gone := range []string{"Gazette", "Front page", "Subscribe", "Advertisement", "faster disk", "Copyright", "Contact"} {
		if strings.Contains(r.Text, gone) {
			t.Errorf("the reading holds %q", gone)
		}
	}
	checkLook(t, "/article", modeRead, len(r.Text))

	// Paged: small pages cover all of it, none over its size.
	var all []string
	for i := 1; ; i++ {
		pg, err := p.Read(ctx, ReadOptions{Page: i, MaxChars: 200})
		if err != nil {
			t.Fatal(err)
		}
		if len(pg.Text) > 200 {
			t.Errorf("page %d is %d characters", i, len(pg.Text))
		}
		all = append(all, pg.Text)
		if i == pg.Pages {
			if i < 3 {
				t.Errorf("%d pages of 200 characters for %d", i, len(r.Text))
			}
			break
		}
	}
	for _, want := range []string{"# Why builds are slow", "| compile | 41 |", "go test -race ./...", "skip the test cache"} {
		if !strings.Contains(strings.Join(all, "\n"), want) {
			t.Errorf("the pages lack %q", want)
		}
	}
}
