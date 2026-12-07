package page

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/FichtelSystems/durablebrowsers/internal/fixture"
)

// The budget of the fixture's snapshots: testdata/budget.txt holds the size of each page's snapshot in each mode, in characters (four are about a token).
const (
	budgetFile = "testdata/budget.txt"
	treeDir    = "testdata/ax"
	// maxRecording is the biggest tree that is kept, in bytes.
	maxRecording = 64 << 10
)

var budgetModes = []string{ModeFull, ModeInteractive}

// budgetKey is a page and a mode, as a line of the budget names them.
func budgetKey(path, mode string) string { return path + " " + mode }

// treeName is the file of a page's tree: its path as the fixture names its files.
func treeName(path string) string {
	if path == "/" {
		return "index"
	}
	return strings.ReplaceAll(strings.Trim(path, "/"), "/", "-")
}

func readBudget() (map[string]int, error) {
	f, err := os.Open(budgetFile)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	out := map[string]int{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Fields(line)
		if len(f) != 3 {
			return nil, fmt.Errorf("%s: %q is not a path, a mode and a number", budgetFile, line)
		}
		n, err := strconv.Atoi(f[2])
		if err != nil {
			return nil, fmt.Errorf("%s: %q: %v", budgetFile, line, err)
		}
		out[budgetKey(f[0], f[1])] = n
	}
	return out, sc.Err()
}

func writeBudget(sizes map[string]int) error {
	var b strings.Builder
	b.WriteString("# The size of a snapshot of each page of the fixture site, in characters, in\n")
	b.WriteString("# each mode; four characters are about a token. A snapshot that grows fails\n")
	b.WriteString("# TestBudget: raise its number here and say why in the merge request.\n")
	b.WriteString("# Written by TestRealBudget with DURABLEBROWSERS_RECORD=1.\n")
	b.WriteString("# The modes read, find and snapshot at the end are what browser_read and\n")
	b.WriteString("# browser_find answer on the fixture, and what a snapshot of the long list\n")
	b.WriteString("# costs beside them; TestRealRead and TestRealFind write them.\n")
	for _, p := range fixture.Pages {
		for _, m := range budgetModes {
			k := budgetKey(p.Path, m)
			fmt.Fprintf(&b, "%s %d\n", k, sizes[k])
		}
	}
	// What browser_read and browser_find answer is recorded by their own tests (read_real_test.go): keep it.
	if old, err := os.ReadFile(budgetFile); err == nil {
		for _, l := range strings.Split(string(old), "\n") {
			if f := strings.Fields(l); len(f) == 3 && lookModes[f[1]] {
				b.WriteString(l + "\n")
			}
		}
	}
	return os.WriteFile(budgetFile, []byte(b.String()), 0o644)
}

// size is how long a snapshot of a tree is in a mode, unpaged, on a page that gave no refs yet.
func size(t *axTree, mode string) int {
	p := &Page{refs: map[refKey]int{}, nodes: map[int]node{}}
	n := 0
	for _, l := range render(view(p.items(t), mode)) {
		n += len(l) + 1
	}
	return n
}

// trim keeps of a tree what a snapshot reads, so that a recording stays small.
func trim(t *axTree) {
	nodes := t.Nodes[:0]
	for _, n := range t.Nodes {
		if n.Role.text() == "InlineTextBox" {
			continue // a snapshot leaves it out, with all under it
		}
		nodes = append(nodes, n)
	}
	t.Nodes = nodes
	for _, sub := range t.Frames {
		trim(sub)
	}
}

func loadTree(path string) (*axTree, error) {
	data, err := os.ReadFile(filepath.Join(treeDir, treeName(path)+".json"))
	if err != nil {
		return nil, err
	}
	var t axTree
	if err := json.Unmarshal(data, &t); err != nil {
		return nil, fmt.Errorf("%s: %v", treeName(path), err)
	}
	return &t, nil
}

// realSlack is how far a real Chrome's snapshot may be over its budget, for the drift between Chrome's versions: a share of it, and at least a few characters on a small page.
func realSlack(want int) int { return max(want/20, 20) }

// checkBudget compares measured sizes with the budget. slack is how many characters a size may be over it.
func checkBudget(t *testing.T, budget map[string]int, key string, got int, slack func(want int) int) {
	t.Helper()
	want, ok := budget[key]
	switch {
	case !ok:
		t.Errorf("%s has no budget in %s: it is %d characters", key, budgetFile, got)
	case got > want+slack(want):
		t.Errorf("the snapshot of %s is %d characters (about %d tokens), over its budget of %d: if that is right, raise it in %s and say why",
			key, got, got/4, want, budgetFile)
	case got < want:
		t.Logf("the snapshot of %s is %d characters, under its budget of %d: lower it", key, got, want)
	default:
		t.Logf("%s: %d characters, about %d tokens", key, got, got/4)
	}
}

// TestBudget holds each recorded page of the fixture site to its budget.
func TestBudget(t *testing.T) {
	budget, err := readBudget()
	if errors.Is(err, fs.ErrNotExist) {
		t.Skip("no budget recorded yet: run TestRealBudget with DURABLEBROWSERS_RECORD=1")
	}
	if err != nil {
		t.Fatal(err)
	}
	for _, pg := range fixture.Pages {
		tree, err := loadTree(pg.Path)
		if errors.Is(err, fs.ErrNotExist) {
			t.Logf("%s has no recorded tree: TestRealBudget holds it to its budget", pg.Path)
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range budgetModes {
			checkBudget(t, budget, budgetKey(pg.Path, m), size(tree, m), func(int) int { return 0 })
		}
	}
}

func TestEveryFixturePageHasABudget(t *testing.T) {
	budget, err := readBudget()
	if err != nil {
		t.Fatal(err)
	}
	for _, pg := range fixture.Pages {
		for _, m := range budgetModes {
			if _, ok := budget[budgetKey(pg.Path, m)]; !ok {
				t.Errorf("%s %s has no line in %s: run TestRealBudget on a real Chrome (DURABLEBROWSERS_REAL_CHROME=1) and add the size it prints, or record them all with DURABLEBROWSERS_RECORD=1",
					pg.Path, m, budgetFile)
			}
		}
	}
}

// A recorded tree reads as the browser's: the same lines, frames included, with refs that tell apart equal node ids of two processes.
func TestRecordedTree(t *testing.T) {
	tree := &axTree{
		Nodes: []*axNode{
			axn("1", "", "RootWebArea", "Page", 1, "2", "3"),
			axn("2", "1", "button", "Go", 5),
			axn("3", "1", "Iframe", "Other site", 6),
		},
		Frames: map[string]*axTree{"6": {Remote: true, Nodes: []*axNode{
			axn("1", "", "RootWebArea", "Inner", 1, "2"),
			axn("2", "1", "button", "Send", 5),
		}}},
	}
	data, err := json.Marshal(tree)
	if err != nil {
		t.Fatal(err)
	}
	var back axTree
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatal(err)
	}
	p := &Page{refs: map[refKey]int{}, nodes: map[int]node{}}
	got := strings.Join(render(p.items(&back)), "\n")
	want := "- button \"Go\" [ref=e1]\n- iframe \"Other site\" [ref=e2]\n  - button \"Send\" [ref=e3]"
	if got != want {
		t.Errorf("recorded:\n%s\nwant:\n%s", got, want)
	}
	if n := size(&back, ModeFull); n != len(want)+1 {
		t.Errorf("size %d, want %d", n, len(want)+1)
	}
}

func axn(id, parent, role, name string, backend int64, kids ...string) *axNode {
	v := func(s string) *axValue { return &axValue{Value: json.RawMessage(strconv.Quote(s))} }
	return &axNode{NodeID: id, ParentID: parent, Role: v(role), Name: v(name), Backend: backend, ChildIDs: kids}
}

// record writes a page's tree, if it is small enough to keep, and returns its sizes as they are read back.
func record(t *testing.T, path string, tree *axTree) map[string]int {
	t.Helper()
	trim(tree)
	data, err := json.Marshal(tree)
	if err != nil {
		t.Fatal(err)
	}
	var back axTree
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(treeDir, treeName(path)+".json")
	if len(data) > maxRecording {
		t.Logf("%s: the tree is %d bytes, too big to keep: TestRealBudget alone holds it", path, len(data))
		os.Remove(file)
	} else {
		if err := os.MkdirAll(treeDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	sizes := map[string]int{}
	for _, m := range budgetModes {
		sizes[budgetKey(path, m)] = size(&back, m)
	}
	return sizes
}

// sortedKeys is for a log that reads the same each time.
func sortedKeys(m map[string]int) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
