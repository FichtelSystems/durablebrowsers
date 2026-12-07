package page

import (
	"context"
	"fmt"
	"strconv"
	"strings"
)

// ReadOptions pages the Markdown of a page's main content.
type ReadOptions struct {
	// Page is the page to return, counted from 1.
	Page int
	// MaxChars is the size of a page in characters, 8000 when zero.
	MaxChars int
}

// Reading is one page of a page's main content as Markdown.
type Reading struct {
	Text string
	// Page is the page returned and Pages how many there are.
	Page, Pages int
	Source      string
}

// How the main content is found, in this order: the first that applies.
const (
	// SourceMain is the page's `main` landmark.
	SourceMain = "main landmark"
	// SourceArticle is the `article` with the most text, when no landmark main holds any.
	SourceArticle = "article"
	// SourceDensest is the block that holds most of the page's own text, found by going down from the root into the child that holds more than two thirds of it, as long as one does.
	SourceDensest = "densest text block"
	// SourceWhole is the page, when it has no text of its own to weigh.
	SourceWhole = "whole page"
)

const defaultReadChars = 8000

// Read writes the main content of the page as Markdown: headings, paragraphs, lists, links with their addresses, tables and code blocks, without navigation, banners, footers or sidebars.
func (p *Page) Read(ctx context.Context, o ReadOptions) (Reading, error) {
	if o.Page < 0 {
		return Reading{}, fmt.Errorf("page %d: pages count from 1", o.Page)
	}
	t, err := p.fetch(ctx)
	if err != nil {
		return Reading{}, err
	}
	root := link(t)
	if root == nil {
		return Reading{Text: "", Page: 1, Pages: 1, Source: SourceWhole}, nil
	}
	main, source := mainContent(root)
	var m md
	m.blocks(axKids(main), false)
	pages := pageBlocks(m.out, o.MaxChars)
	n := o.Page
	if n == 0 {
		n = 1
	}
	if n > len(pages) {
		return Reading{}, fmt.Errorf("page %d: the content has %d pages", n, len(pages))
	}
	return Reading{Text: pages[n-1], Page: n, Pages: len(pages), Source: source}, nil
}

// axKids are a node's children, and the document of a frame in place of the children of its element: what build does for a snapshot.
func axKids(n *axNode) []*axNode {
	if kids := n.kids; len(kids) > 0 || !isFrame(n.Role.text()) {
		return kids
	}
	key := strconv.FormatInt(n.Backend, 10)
	if sub := n.tree.Frames[key]; sub != nil {
		if sub.fr == nil {
			sub.fr = recorded(n.tree.fr, n.Backend, sub.Remote)
		}
		if root := link(sub); root != nil {
			return []*axNode{root}
		}
	}
	return nil
}

// Roles that are around a page, not in it.
var furniture = set("banner", "navigation", "contentinfo", "complementary", "search", "dialog", "alertdialog", "tablist", "menu", "menubar", "toolbar")

// Roles that hold text on their own: the search for the densest block stops at them.
var leaves = set("paragraph", "heading", "listitem", "cell", "gridcell", "columnheader", "rowheader", "Pre", "blockquote", "StaticText", "link", "code")

// mainContent finds the node that holds what a reader came for, as readability does: the main landmark, else the article, else the densest block of text.
func mainContent(root *axNode) (*axNode, string) {
	var mains, articles []*axNode
	var walk func(n *axNode)
	walk = func(n *axNode) {
		switch n.Role.text() {
		case "main":
			mains = append(mains, n)
			return // a main inside a main is part of it
		case "article":
			articles = append(articles, n)
		}
		for _, k := range axKids(n) {
			walk(k)
		}
	}
	walk(root)
	if n := heaviest(mains); n != nil {
		return n, SourceMain
	}
	if n := heaviest(articles); n != nil {
		return n, SourceArticle
	}
	n := root
	for {
		total := ownText(n)
		var next *axNode
		for _, k := range axKids(n) {
			if furniture[k.Role.text()] || leaves[k.Role.text()] {
				continue
			}
			if s := ownText(k); s*3 > total*2 {
				next = k
				break
			}
		}
		if next == nil {
			if total == 0 {
				return root, SourceWhole
			}
			return n, SourceDensest
		}
		n = next
	}
}

// heaviest is the node with most text of its own, the first of equals; nil when none has any.
func heaviest(nodes []*axNode) *axNode {
	var best *axNode
	most := 0
	for _, n := range nodes {
		if s := ownText(n); s > most {
			best, most = n, s
		}
	}
	return best
}

// ownText is how much text a node holds that is not a link's and not furniture: a list of links is a menu, a run of sentences is content.
func ownText(n *axNode) int {
	switch role := n.Role.text(); {
	case skipped[role], furniture[role], role == "link":
		return 0
	case role == "StaticText":
		if n.Ignored {
			return 0
		}
		return len(strings.TrimSpace(n.Name.text()))
	}
	sum := 0
	for _, k := range axKids(n) {
		sum += ownText(k)
	}
	return sum
}

// md writes blocks of Markdown.
type md struct {
	out []string
}

func (m *md) add(s string) {
	if strings.TrimSpace(s) != "" {
		m.out = append(m.out, s)
	}
}

// blocks writes what nodes hold as blocks.
func (m *md) blocks(nodes []*axNode, inline bool) {
	var run strings.Builder
	m.walk(nodes, inline, &run)
	m.flush(&run)
}

func (m *md) flush(run *strings.Builder) {
	m.add(strings.Join(strings.Fields(run.String()), " "))
	run.Reset()
}

// text is what nodes say in a line: their inline Markdown.
func text(nodes []*axNode) string {
	var run strings.Builder
	var m md
	m.walk(nodes, true, &run)
	return strings.Join(strings.Fields(run.String()), " ")
}

func (m *md) walk(nodes []*axNode, inline bool, run *strings.Builder) {
	for _, n := range nodes {
		role := n.Role.text()
		switch {
		case skipped[role], furniture[role]:
			continue
		case role == "LineBreak":
			run.WriteString(" ")
		case role == "StaticText":
			if !n.Ignored {
				run.WriteString(n.Name.text())
			}
		case role == "link":
			run.WriteString(linkMd(n))
		case role == "strong":
			wrap(run, "**", text(axKids(n)))
		case role == "emphasis":
			wrap(run, "*", text(axKids(n)))
		case role == "code" && (inline || !strings.Contains(raw(n), "\n")):
			wrap(run, "`", raw(n))
		case role == "image":
			if name := strings.TrimSpace(n.Name.text()); name != "" {
				run.WriteString("[image: " + name + "]")
			}
		case controls[role]:
			continue
		case inline:
			// A block that is inside a line: its text, set off.
			run.WriteString(" ")
			m.walk(axKids(n), true, run)
			run.WriteString(" ")
		case role == "heading":
			m.flush(run)
			level, _ := strconv.Atoi(n.prop("level"))
			m.add(strings.Repeat("#", min(max(level, 1), 6)) + " " + described(n))
		case role == "paragraph":
			m.flush(run)
			m.add(described(n))
		case role == "list":
			m.flush(run)
			m.add(listMd(n))
		case role == "table", role == "grid", role == "treegrid":
			m.flush(run)
			m.add(tableMd(n))
		case role == "Pre", role == "code":
			m.flush(run)
			m.add(fenced(strings.Trim(raw(n), "\n")))
		case role == "blockquote":
			m.flush(run)
			var sub md
			sub.blocks(axKids(n), false)
			m.add(quote(strings.Join(sub.out, "\n\n")))
		case role == "separator":
			m.flush(run)
			m.add("---")
		case role == "listitem", role == "term", role == "definition", role == "caption":
			m.flush(run)
			m.add(text(axKids(n)))
		default:
			// A generic container, a section, a figure: a break around what it holds.
			m.flush(run)
			m.blocks(axKids(n), false)
		}
	}
}

// Roles that are for operating the page, not for reading it.
var controls = set("button", "textbox", "searchbox", "combobox", "checkbox", "radio", "switch", "slider",
	"spinbutton", "option", "menuitem", "tab", "summary", "TextField", "PopUpButton", "ListBox")

func wrap(run *strings.Builder, mark, s string) {
	if s = strings.TrimSpace(s); s != "" {
		run.WriteString(mark + s + mark)
	}
}

// raw is the text under a node as it is, with its line breaks: for code.
func raw(n *axNode) string {
	var b strings.Builder
	var walk func(n *axNode)
	walk = func(n *axNode) {
		switch role := n.Role.text(); role {
		case "StaticText":
			if !n.Ignored {
				b.WriteString(n.Name.text())
			}
		case "LineBreak":
			b.WriteString("\n")
		case "InlineTextBox", "ListMarker":
		default:
			for _, k := range axKids(n) {
				walk(k)
			}
		}
	}
	walk(n)
	return b.String()
}

// described is what a node holds as a line, or its name when it holds no text.
func described(n *axNode) string {
	if s := text(axKids(n)); s != "" {
		return s
	}
	return strings.Join(strings.Fields(n.Name.text()), " ")
}

func linkMd(n *axNode) string {
	label := text(axKids(n))
	if label == "" {
		label = strings.Join(strings.Fields(n.Name.text()), " ")
	}
	if label == "" {
		return ""
	}
	u := strings.TrimSpace(n.prop("url"))
	low := strings.ToLower(u)
	if u == "" || strings.HasPrefix(low, "javascript:") || strings.HasPrefix(low, "data:") {
		return label
	}
	label = strings.NewReplacer("[", `\[`, "]", `\]`).Replace(label)
	u = strings.NewReplacer(" ", "%20", "(", "%28", ")", "%29").Replace(u)
	return "[" + label + "](" + u + ")"
}

// fenced is a code block whose fence is longer than any run of backquotes inside it, so that code in a page cannot close it and write Markdown of its own after it.
func fenced(code string) string {
	fence, run := "```", 0
	for _, c := range code + " " {
		if c == '`' {
			run++
			continue
		}
		if run >= len(fence) {
			fence = strings.Repeat("`", run+1)
		}
		run = 0
	}
	return fence + "\n" + code + "\n" + fence
}

func quote(s string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight("> "+l, " ")
	}
	return strings.Join(lines, "\n")
}

// listMd is a list, its items numbered when the browser's markers are numbers.
func listMd(n *axNode) string {
	items := axKids(n)
	ordered, start := false, 1
	for _, it := range items {
		if it.Role.text() != "listitem" {
			continue
		}
		for _, k := range it.kids {
			if k.Role.text() == "ListMarker" {
				d := strings.TrimRight(strings.TrimSpace(k.Name.text()), ".)")
				if v, err := strconv.Atoi(d); err == nil {
					ordered, start = true, v
				}
			}
		}
		break
	}
	var lines []string
	i := start
	for _, it := range items {
		if it.Role.text() != "listitem" {
			continue
		}
		mark := "- "
		if ordered {
			mark = strconv.Itoa(i) + ". "
			i++
		}
		var sub md
		sub.blocks(axKids(it), false)
		if len(sub.out) == 0 {
			continue
		}
		pad := strings.Repeat(" ", len(mark))
		first := strings.ReplaceAll(sub.out[0], "\n", "\n"+pad)
		lines = append(lines, mark+first)
		for _, rest := range sub.out[1:] {
			lines = append(lines, pad+strings.ReplaceAll(rest, "\n", "\n"+pad))
		}
	}
	return strings.Join(lines, "\n")
}

// tableMd is a table as a Markdown table, its first row the header.
func tableMd(n *axNode) string {
	var rows [][]string
	var collect func(n *axNode)
	collect = func(n *axNode) {
		for _, k := range axKids(n) {
			switch role := k.Role.text(); role {
			case "row":
				var cells []string
				for _, c := range axKids(k) {
					switch c.Role.text() {
					case "cell", "gridcell", "columnheader", "rowheader":
						s := described(c)
						cells = append(cells, strings.ReplaceAll(s, "|", `\|`))
					}
				}
				rows = append(rows, cells)
			case "caption", "Figcaption":
			default:
				collect(k)
			}
		}
	}
	collect(n)
	width := 0
	for _, r := range rows {
		width = max(width, len(r))
	}
	if width == 0 {
		return ""
	}
	var b strings.Builder
	for i, r := range rows {
		for len(r) < width {
			r = append(r, "")
		}
		b.WriteString("| " + strings.Join(r, " | ") + " |\n")
		if i == 0 {
			b.WriteString("|" + strings.Repeat(" --- |", width) + "\n")
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

// pageBlocks sets blocks into pages of at most max characters, broken between blocks.
func pageBlocks(blocks []string, max int) []string {
	if max <= 0 {
		max = defaultReadChars
	}
	var pages []string
	var cur strings.Builder
	end := func() {
		if cur.Len() > 0 {
			pages = append(pages, cur.String())
			cur.Reset()
		}
	}
	for _, b := range blocks {
		if len(b) > max {
			end()
			pages = append(pages, chunks(b, max)...)
			continue
		}
		if cur.Len() > 0 && cur.Len()+2+len(b) > max {
			end()
		}
		if cur.Len() > 0 {
			cur.WriteString("\n\n")
		}
		cur.WriteString(b)
	}
	end()
	if len(pages) == 0 {
		pages = []string{""}
	}
	return pages
}

// chunks cuts s into pieces of at most max bytes, at a line end where it can, else at a space, else at a character.
func chunks(s string, max int) []string {
	var out []string
	for len(s) > max {
		cutAt := strings.LastIndexByte(s[:max], '\n')
		if cutAt <= 0 {
			cutAt = strings.LastIndexByte(s[:max], ' ')
		}
		if cutAt <= 0 {
			cutAt = max
			for cutAt > 0 && s[cutAt]&0xC0 == 0x80 {
				cutAt--
			}
		}
		out = append(out, strings.TrimRight(s[:cutAt], "\n "))
		s = strings.TrimLeft(s[cutAt:], "\n ")
	}
	if s != "" {
		out = append(out, s)
	}
	return out
}
