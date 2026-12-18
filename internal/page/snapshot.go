package page

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// SnapshotOptions chooses what a snapshot shows and pages it.
type SnapshotOptions struct {
	// Mode is ModeFull, the default, or ModeInteractive.
	Mode string
	// Ref limits the snapshot to the element with this ref and what it holds.
	Ref string
	// MaxChars cuts the text at a line, 20000 when zero.
	MaxChars int
	// Offset is the first line to return.
	Offset int
}

// The modes of a snapshot.
const (
	// ModeFull is everything the page says: text, structure and what can be operated.
	ModeFull = "full"
	// ModeInteractive is what can be operated, with the headings and the landmarks around it, and no text.
	ModeInteractive = "interactive"
)

// Snapshot is a page as text.
type Snapshot struct {
	Text string
	// More is how many lines follow the last one returned, and Next the offset that continues.
	More, Next int
}

type axValue struct {
	Value json.RawMessage `json:"value,omitempty"`
}

type axNode struct {
	NodeID     string   `json:"nodeId"`
	Ignored    bool     `json:"ignored,omitempty"`
	Role       *axValue `json:"role,omitempty"`
	Name       *axValue `json:"name,omitempty"`
	Value      *axValue `json:"value,omitempty"`
	Properties []axProp `json:"properties,omitempty"`
	ParentID   string   `json:"parentId,omitempty"`
	ChildIDs   []string `json:"childIds,omitempty"`
	Backend    int64    `json:"backendDOMNodeId,omitempty"`
	kids       []*axNode
	tree       *axTree // the frame's tree the node is in
	// scrubbed: its value held a secret, which the scrub took out: the node is masked as a field that got one (a site that swaps the input for another on "show password").
	scrubbed bool
}

type axProp struct {
	Name  string  `json:"name"`
	Value axValue `json:"value"`
}

func (v *axValue) text() string {
	if v == nil || len(v.Value) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(v.Value, &s) == nil {
		return s
	}
	return string(v.Value)
}

func (n *axNode) prop(name string) string {
	for _, p := range n.Properties {
		if p.Name == name {
			return p.Value.text()
		}
	}
	return ""
}

// Roles that are left out with everything under them.
var skipped = set("InlineTextBox", "LineBreak", "ListMarker")

// Roles that say nothing themselves: their children take their place.
var transparent = set(
	"none", "generic", "GenericContainer", "presentation", "RootWebArea", "Section", "LabelText",
	"strong", "emphasis", "code", "mark", "superscript", "subscript", "Abbr", "time", "insertion", "deletion",
	"LayoutTable", "LayoutTableRow", "LayoutTableCell", "MenuListPopup", "Pre", "Ruby", "RubyAnnotation",
)

// Roles a caller operates: they get a ref.
var operable = set(
	"button", "link", "textbox", "searchbox", "combobox", "checkbox", "radio", "switch", "slider", "spinbutton",
	"menuitem", "menuitemcheckbox", "menuitemradio", "tab", "option", "treeitem", "summary",
	"iframe", // its ref names the frame for a snapshot of it alone
	"canvas", // a map or a chart is acted on at a point in it
)

// Chrome's own role names, where ARIA has a better known one.
var renamed = map[string]string{
	"StaticText": "text", "TextField": "textbox", "PopUpButton": "combobox", "TextFieldWithComboBox": "combobox",
	"MenuListOption": "option", "ListBoxOption": "option", "DisclosureTriangle": "summary",
	"Iframe": "iframe", "IframePresentational": "iframe", "Figcaption": "caption",
	"DescriptionList": "list", "DescriptionListTerm": "term", "DescriptionListDetail": "definition",
	"ColorWell": "textbox", "Date": "textbox", "DateTime": "textbox", "InputTime": "textbox",
	"Canvas": "canvas", "Video": "video", "Audio": "audio", "ToggleButton": "button",
}

func set(names ...string) map[string]bool {
	m := make(map[string]bool, len(names))
	for _, n := range names {
		m[n] = true
	}
	return m
}

// item is one line of the snapshot before it is written.
type item struct {
	role  string
	name  string
	value string
	attrs []string
	ref   int
	pre   string // the tab part of its ref, "t2" in t2e5; empty in the first tab
	text  bool   // a run of text; name holds it
	note  string
	kids  []*item
}

const (
	maxName = 120
	maxText = 300
)

func clean(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > max {
		return string(r[:max]) + "…"
	}
	return s
}

// Snapshot reads the tab's accessibility tree as the browser computes it and writes it as short lines.
func (p *Page) Snapshot(ctx context.Context, o SnapshotOptions) (Snapshot, error) {
	if o.Mode != "" && o.Mode != ModeFull && o.Mode != ModeInteractive {
		return Snapshot{}, fmt.Errorf("mode %q is not known: it is %q or %q", o.Mode, ModeInteractive, ModeFull)
	}
	var part node
	if o.Ref != "" {
		var err error
		if part, err = p.node(o.Ref); err != nil {
			return Snapshot{}, err
		}
	}
	items, err := p.read(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	if o.Ref != "" {
		it := find(items, part.ref)
		if it == nil {
			return Snapshot{}, fmt.Errorf("%s (%s) is not on the page any more: a snapshot without ref shows what is", o.Ref, part.desc)
		}
		items = []*item{it}
	}
	return cut(render(view(items, o.Mode)), o), nil
}

// view is the items a mode shows.
func view(items []*item, mode string) []*item {
	if mode == ModeInteractive {
		return interactive(items)
	}
	return items
}

// Roles that hold what can be operated and say where it is: in the interactive mode they stay around what they hold.
var landmarks = set(
	"banner", "navigation", "main", "contentinfo", "complementary", "region", "search", "form",
	"dialog", "alertdialog", "iframe", "menu", "menubar", "listbox", "tablist", "toolbar", "tree", "radiogroup",
)

// interactive keeps what can be operated and the headings, and the landmarks that hold any of them.
func interactive(items []*item) []*item {
	var out []*item
	for _, it := range items {
		if it.text {
			continue
		}
		kids := interactive(it.kids)
		if it.ref != 0 || it.role == "heading" || (landmarks[it.role] && len(kids) > 0) {
			c := *it
			c.kids = kids
			out = append(out, &c)
			continue
		}
		out = append(out, kids...)
	}
	return out
}

// find is the item with a ref, wherever it is.
func find(items []*item, ref int) *item {
	for _, it := range items {
		if it.ref == ref {
			return it
		}
		if f := find(it.kids, ref); f != nil {
			return f
		}
	}
	return nil
}

// Changes takes a snapshot and answers with what changed since the last one of this document, as a tree (see diffItems).
func (p *Page) Changes(ctx context.Context) (Snapshot, error) {
	p.mu.Lock()
	old, seen := p.last, p.seen
	notes := p.notices
	p.notices, p.counted = nil, nil
	p.mu.Unlock()
	items, err := p.read(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	var b strings.Builder
	for _, n := range notes {
		b.WriteString(n + "\n")
	}
	if !seen {
		s := cut(render(items), SnapshotOptions{})
		s.Text = b.String() + s.Text
		return s, nil
	}
	if d := diffItems(old, items); d != "" {
		b.WriteString(d)
	} else if len(notes) == 0 {
		b.WriteString("nothing changed on the page\n")
	}
	return Snapshot{Text: b.String()}, nil
}

// Notice is the hook for what happens beside the page's own lines and that the next answer after an action mentions in one line: a new tab, a download, a file chooser, a dialog of the browser.
func (p *Page) Notice(line string) {
	line = clean(p.scrubText(line), 2*maxName)
	if line == "" {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.notices) < 5 {
		p.notices = append(p.notices, line)
	}
}

// countedNotice is a pending line that counts something.
type countedNotice struct {
	n    int
	line string
}

// countNotice is Notice for a line that counts something: until an answer says it, each further count takes the place of the line, so a storm is one line.
func (p *Page) countNotice(key string, format func(n int) string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.counted == nil {
		p.counted = map[string]*countedNotice{}
	}
	c := p.counted[key]
	if c == nil {
		c = &countedNotice{}
		p.counted[key] = c
	}
	c.n++
	line := clean(format(c.n), 2*maxName)
	for i, n := range p.notices {
		if c.line != "" && n == c.line {
			p.notices[i], c.line = line, line
			return
		}
	}
	c.line = line
	if len(p.notices) < 5 {
		p.notices = append(p.notices, line)
	} else {
		// A count is worth more than the line it takes the place of.
		p.notices[len(p.notices)-1] = line
	}
}

// TakeNotices says what happened since the last answer that no answer has said, and forgets it: for a call that does not read the page's changes.
func (p *Page) TakeNotices() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := p.notices
	p.notices, p.counted = nil, nil
	return n
}

// read reads the page as items, the whole of it, and remembers them for Changes.
func (p *Page) read(ctx context.Context) ([]*item, error) {
	// A page with a dialog open does not answer: the read ends at once.
	ctx, stop := p.dialogCancel(ctx)
	defer stop()
	t, err := p.fetch(ctx)
	if err != nil {
		return nil, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	items := p.items(t)
	p.last, p.seen = items, true
	if p.tabs != nil {
		// Whoever shows the refs reads their boxes on its own time.
		go p.tabs.snapshotted(p)
	}
	return items, nil
}

// items builds the items of a tree and the frames in it, and gives refs.
func (p *Page) items(t *axTree) []*item {
	root := link(t)
	if root == nil {
		return nil
	}
	return mergeText(p.build(root, ""))
}

// link joins a tree's nodes to their children and returns its root.
func link(t *axTree) *axNode {
	if t.fr == nil {
		t.fr = &frameCtx{}
	}
	byID := make(map[string]*axNode, len(t.Nodes))
	for _, n := range t.Nodes {
		byID[n.NodeID] = n
	}
	var root *axNode
	for _, n := range t.Nodes {
		n.tree = t
		n.kids = n.kids[:0]
		for _, id := range n.ChildIDs {
			if k := byID[id]; k != nil {
				n.kids = append(n.kids, k)
			}
		}
		if root == nil && n.ParentID == "" {
			root = n
		}
	}
	return root
}

// recorded is the place of a frame that was read from a recording, not from a browser: a frame of another process tells its ids apart by a key of its own.
func recorded(parent *frameCtx, owner int64, remote bool) *frameCtx {
	fc := &frameCtx{key: parent.key, parent: parent, owner: owner, remote: remote}
	if remote {
		fc.key = parent.key + "/" + strconv.FormatInt(owner, 10)
	}
	return fc
}

// render writes items as lines.
func render(items []*item) []string {
	lines := []string{}
	for _, it := range items {
		lines = write(lines, it, 0)
	}
	return lines
}

// build turns a node into the items it adds at the current depth. parentName is the name of the nearest written ancestor: text that only repeats it is left out.
func (p *Page) build(n *axNode, parentName string) []*item {
	role := n.Role.text()
	if skipped[role] {
		return nil
	}
	name := n.Name.text()
	if role == "StaticText" {
		// Text the browser ignores is text no one is shown (aria-hidden, and all that is under it): the daemon leaves it out as well.
		if n.Ignored {
			return nil
		}
		t := clean(name, maxText)
		if t == "" || (parentName != "" && strings.Contains(parentName, strings.TrimSuffix(t, "…"))) {
			return nil
		}
		return []*item{{text: true, name: t}}
	}
	focusable := n.prop("focusable") == "true" && role != "RootWebArea"
	if (n.Ignored || transparent[role] || (role == "image" && name == "")) && !focusable {
		var out []*item
		for _, k := range n.kids {
			out = append(out, p.build(k, parentName)...)
		}
		return out
	}

	it := &item{role: role, name: clean(name, maxName), value: clean(n.Value.text(), maxName)}
	if r, ok := renamed[role]; ok {
		it.role = r
	}
	for _, pr := range n.Properties {
		v := pr.Value.text()
		switch pr.Name {
		case "level":
			it.attrs = append(it.attrs, "level="+v)
		case "checked", "pressed":
			if v == "true" {
				it.attrs = append(it.attrs, pr.Name)
			} else if v != "false" {
				it.attrs = append(it.attrs, pr.Name+"="+v)
			}
		case "expanded":
			if v == "true" {
				it.attrs = append(it.attrs, "expanded")
			} else {
				it.attrs = append(it.attrs, "collapsed")
			}
		case "selected", "disabled", "required", "focused":
			if v == "true" {
				it.attrs = append(it.attrs, pr.Name)
			}
		case "invalid":
			if v != "false" && v != "" {
				it.attrs = append(it.attrs, "invalid")
			}
		}
	}
	// What can be operated has a ref, and so does an element an error named with one (what stood in the way of an action): it keeps it.
	key := refKey{frame: n.tree.fr.key, backend: n.Backend}
	// A field that got a secret shows a mask, whatever its value is now.
	masked := n.Backend != 0 && (p.maskedLocked(key) || n.scrubbed)
	if masked && !p.maskedLocked(key) {
		// The mask follows the value: the node takes no edit either.
		if p.secretFields == nil {
			p.secretFields = map[refKey]bool{}
		}
		p.secretFields[key] = true
	}
	if masked {
		it.value = Masked
	}
	if _, named := p.refs[key]; n.Backend != 0 && (operable[it.role] || focusable || named) {
		fr := n.tree.fr
		ref, ok := p.refs[key]
		if !ok {
			p.nextRef++
			ref = p.nextRef
			p.refs[key] = ref
		}
		it.ref, it.pre = ref, p.refPrefixLocked()
		desc := it.role
		if it.name != "" {
			desc += ` "` + it.name + `"`
		}
		p.nodes[ref] = node{ref: ref, backend: n.Backend, desc: desc, fr: fr}
	}
	kids := n.kids
	if isFrame(role) && len(kids) == 0 {
		// The frame's document, read on its own, or why it was not.
		key := strconv.FormatInt(n.Backend, 10)
		if why := n.tree.Unread[key]; why != "" {
			it.note = "not read: " + why
		}
		if sub := n.tree.Frames[key]; sub != nil {
			if sub.fr == nil {
				sub.fr = recorded(n.tree.fr, n.Backend, sub.Remote)
			}
			if root := link(sub); root != nil {
				kids = []*axNode{root}
			}
		}
	}
	for _, k := range kids {
		for _, kid := range p.build(k, it.name) {
			// A field's text is its value: say it once.
			if kid.text && masked {
				continue
			}
			if kid.text && it.value != "" && strings.Contains(it.value, strings.TrimSuffix(kid.name, "…")) {
				continue
			}
			it.kids = append(it.kids, kid)
		}
	}
	it.kids = mergeText(it.kids)
	if len(it.kids) == 0 && it.name == "" && it.value == "" && it.ref == 0 {
		return nil // structure around nothing
	}
	return []*item{it}
}

// mergeText joins neighbouring runs of text into one.
func mergeText(items []*item) []*item {
	out := items[:0]
	for _, it := range items {
		if it.text && len(out) > 0 && out[len(out)-1].text {
			out[len(out)-1].name = clean(out[len(out)-1].name+" "+it.name, maxText)
			continue
		}
		out = append(out, it)
	}
	return out
}

func write(lines []string, it *item, depth int) []string {
	var b strings.Builder
	b.WriteString(strings.Repeat("  ", depth))
	b.WriteString("- ")
	if it.text {
		b.WriteString("text: ")
		b.WriteString(it.name)
		return append(lines, b.String())
	}
	b.WriteString(it.role)
	if it.name != "" {
		b.WriteString(" " + quoted(it.name))
	}
	for _, a := range it.attrs {
		b.WriteString(" [" + a + "]")
	}
	if it.ref != 0 {
		fmt.Fprintf(&b, " [ref=%se%d]", it.pre, it.ref)
	}
	if it.note != "" {
		b.WriteString(" (" + it.note + ")")
	}
	switch {
	case it.value != "" && it.value != it.name:
		b.WriteString(": " + it.value)
	case len(it.kids) == 1 && it.kids[0].text:
		// A paragraph of plain text reads better on its own line.
		b.WriteString(": " + it.kids[0].name)
		return append(lines, b.String())
	}
	lines = append(lines, b.String())
	for _, k := range it.kids {
		lines = write(lines, k, depth+1)
	}
	return lines
}

func cut(lines []string, o SnapshotOptions) Snapshot {
	max := o.MaxChars
	if max <= 0 {
		max = 20000
	}
	start := o.Offset
	if start < 0 {
		start = 0
	}
	if start > len(lines) {
		start = len(lines)
	}
	var b strings.Builder
	end := start
	for end < len(lines) {
		if b.Len()+len(lines[end])+1 > max && end > start {
			break
		}
		b.WriteString(lines[end])
		b.WriteByte('\n')
		end++
	}
	return Snapshot{Text: b.String(), More: len(lines) - end, Next: end}
}
