package page

import (
	"fmt"
	"strings"
)

// What an answer after an action may hold of what changed: beyond either number the answer says that much changed and asks for a snapshot.
const (
	maxChangeLines = 30
	maxChangeChars = 2000
	// maxNamed is how many lines that went away are named; more are counted.
	maxNamed = 3
	// maxMatch bounds the table that matches the children of one line: a longer middle is not matched and counts as gone and new.
	maxMatch = 1 << 20
)

// diffItems is what changed between two snapshots, as a tree.
func diffItems(old, now []*item) string {
	d := &differ{oldSub: map[int]string{}, newSub: map[int]string{}}
	d.index(old, d.oldSub)
	d.index(now, d.newSub)
	d.children(old, now, nil, 0)
	var b strings.Builder
	for _, l := range d.dialogs {
		b.WriteString("a dialog opened: " + l + "\n")
	}
	gone := d.goneLines
	if len(d.out) > 0 || gone > 0 || d.moved > 0 {
		chars := 0
		for _, l := range d.out {
			chars += len(l) + 1
		}
		if d.changed > maxChangeLines || chars > maxChangeChars || len(d.out) > 2*maxChangeLines {
			fmt.Fprintf(&b, "much changed on the page (%d lines new or changed, %d went away): browser_snapshot shows it\n", d.changed, gone)
			return b.String()
		}
	}
	if len(d.out) > 0 {
		b.WriteString("changed:\n")
		for _, l := range d.out {
			b.WriteString(l + "\n")
		}
	}
	if gone > 0 {
		if gone <= maxNamed {
			b.WriteString("went away:\n")
			for _, l := range d.gone {
				b.WriteString("  " + l + "\n")
			}
		} else {
			fmt.Fprintf(&b, "%d lines went away\n", gone)
		}
	}
	if d.moved > 0 {
		fmt.Fprintf(&b, "%d lines moved\n", d.moved)
	}
	return b.String()
}

type differ struct {
	out       []string // the lines of the answer, marked
	changed   int      // lines that are new or changed
	goneLines int
	gone      []string // the lines that went away, while there are few
	moved     int
	dialogs   []string
	// oldSub and newSub are the text of each subtree that has a ref, by its ref: a subtree that is in both, whole, only moved.
	oldSub, newSub map[int]string
}

// index records the text of every subtree whose root has a ref.
func (d *differ) index(items []*item, into map[int]string) {
	for _, it := range items {
		if it.ref != 0 {
			into[it.ref] = strings.Join(write(nil, it, 0), "\n")
		}
		d.index(it.kids, into)
	}
}

// inline reports whether write puts the item's one text child on its own line: the child is then part of the line and not compared on its own.
func inline(it *item) bool {
	return !it.text && !(it.value != "" && it.value != it.name) && len(it.kids) == 1 && it.kids[0].text
}

// lineOf is the item's own line, at a depth.
func lineOf(it *item, depth int) string {
	return write(nil, it, depth)[0]
}

// key tells which item of two lists is the same one: its ref, or else its role and name.
func key(it *item) string {
	switch {
	case it.ref != 0:
		return fmt.Sprintf("e%d", it.ref)
	case it.text:
		return "text"
	}
	return it.role + "\x00" + it.name
}

func (d *differ) mark(plus bool, line string) {
	if plus {
		d.out = append(d.out, "+ "+line)
		d.changed++
		return
	}
	d.out = append(d.out, "  "+line)
}

// match pairs the items of two lists that are the same item, in order, and returns for each of the new ones the index of the old one or -1.
func match(old, now []*item) []int {
	pair := matchKeys(old, now)
	pairGaps(old, now, pair)
	return pair
}

// pairGaps pairs, between two matched items, the new items that nothing matched with the old ones of the same kind in the same stretch: a heading that got another name is a changed line, not one new and one gone.
func pairGaps(old, now []*item, pair []int) {
	taken := make([]bool, len(old))
	for _, o := range pair {
		if o >= 0 {
			taken[o] = true
		}
	}
	prev, j := -1, 0
	for {
		k := j
		for k < len(now) && pair[k] < 0 {
			k++
		}
		end := len(old)
		if k < len(now) {
			end = pair[k]
		}
		from := prev + 1
		for x := j; x < k; x++ {
			for y := from; y < end; y++ {
				if !taken[y] && old[y].role == now[x].role && old[y].text == now[x].text && (old[y].ref == 0) == (now[x].ref == 0) {
					pair[x], taken[y], from = y, true, y+1
					break
				}
			}
		}
		if k == len(now) {
			return
		}
		prev, j = pair[k], k+1
	}
}

// matchKeys pairs the items of two lists that have the same key.
func matchKeys(old, now []*item) []int {
	pair := make([]int, len(now))
	for i := range pair {
		pair[i] = -1
	}
	lo := 0
	for lo < len(old) && lo < len(now) && key(old[lo]) == key(now[lo]) {
		pair[lo] = lo
		lo++
	}
	oe, ne := len(old), len(now)
	for oe > lo && ne > lo && key(old[oe-1]) == key(now[ne-1]) {
		oe--
		ne--
		pair[ne] = oe
	}
	m, n := oe-lo, ne-lo
	if m == 0 || n == 0 || m*n > maxMatch {
		return pair
	}
	// The longest common run of keys of the middle.
	t := make([][]int32, m+1)
	for i := range t {
		t[i] = make([]int32, n+1)
	}
	for i := m - 1; i >= 0; i-- {
		for j := n - 1; j >= 0; j-- {
			switch {
			case key(old[lo+i]) == key(now[lo+j]):
				t[i][j] = t[i+1][j+1] + 1
			case t[i+1][j] >= t[i][j+1]:
				t[i][j] = t[i+1][j]
			default:
				t[i][j] = t[i][j+1]
			}
		}
	}
	for i, j := 0, 0; i < m && j < n; {
		switch {
		case key(old[lo+i]) == key(now[lo+j]):
			pair[lo+j] = lo + i
			i++
			j++
		case t[i+1][j] >= t[i][j+1]:
			i++
		default:
			j++
		}
	}
	return pair
}

// children compares the items under one parent.
func (d *differ) children(old, now []*item, parent *item, depth int) {
	pair := match(old, now)
	used := make([]bool, len(old))
	for _, o := range pair {
		if o >= 0 {
			used[o] = true
		}
	}
	// What went away: items of the old list that nothing matched, unless the same subtree is somewhere in the new page.
	for i, it := range old {
		if used[i] {
			continue
		}
		if it.ref != 0 && d.newSub[it.ref] == d.oldSub[it.ref] && d.newSub[it.ref] != "" {
			continue
		}
		lines := write(nil, it, 0)
		d.goneLines += len(lines)
		for _, l := range lines {
			if len(d.gone) < maxNamed {
				d.gone = append(d.gone, strings.TrimSpace(l))
			}
		}
	}
	shown := false // the line before is part of the answer
	for i, it := range now {
		o := pair[i]
		switch {
		case o < 0 && it.ref != 0 && d.oldSub[it.ref] != "" && d.oldSub[it.ref] == d.newSub[it.ref]:
			d.moved += len(write(nil, it, 0))
			shown = false
		case o < 0:
			d.place(now, i, parent, depth, &shown)
			lines := write(nil, it, depth)
			for _, l := range lines {
				if len(d.out) <= 2*maxChangeLines+1 {
					d.mark(true, l)
				} else {
					d.changed++
				}
			}
			if it.role == "dialog" || it.role == "alertdialog" {
				d.dialogs = append(d.dialogs, strings.TrimPrefix(lineOf(it, 0), "- "))
			}
		case lineOf(old[o], 0) != lineOf(it, 0):
			d.place(now, i, parent, depth, &shown)
			d.mark(true, lineOf(it, depth))
			if !inline(it) || !inline(old[o]) {
				d.children(old[o].kids, it.kids, it, depth+1)
			}
		default:
			if !inline(it) {
				d.children(old[o].kids, it.kids, it, depth+1)
			}
			shown = false
		}
	}
}

// place writes the line above the item at now[i] for its place, unless the line before it is already in the answer.
func (d *differ) place(now []*item, i int, parent *item, depth int, shown *bool) {
	if *shown {
		return
	}
	*shown = true
	switch {
	case i > 0:
		d.mark(false, lineOf(now[i-1], depth))
	case parent != nil:
		d.mark(false, lineOf(parent, depth-1))
	}
}
