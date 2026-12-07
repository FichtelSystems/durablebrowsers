package page

import (
	"context"
	"fmt"
	"strings"
)

// A ref lives as long as its document.

// LocatorVersion is the version of the locators this package makes and reads.
const LocatorVersion = 1

// Locator is an element as it can be found again without a ref.
type Locator struct {
	// V is the version of the locator's form: LocatorVersion.
	V int `json:"v"`
	// Role is the element's role as a snapshot writes it: button, link, textbox.
	Role string `json:"role"`
	// Name is its accessible name as a snapshot writes it (spaces joined, cut at 120 characters with "…"), empty for an element without one.
	Name string `json:"name,omitempty"`
	// Nth is its place among its equals, from 1, in the order of the document: equals are the elements of the same frame with the same role and name that a snapshot gives a ref.
	Nth int `json:"nth"`
	// Of is how many equals there were when the locator was made, Nth included.
	Of int `json:"of"`
	// Near is what the element is under, for telling equals apart when their order changed: the last heading before it inside its innermost landmark, else that landmark itself.
	Near *Mark `json:"near,omitempty"`
	// Frames is the path of frames the element is in, the outermost first; empty in the tab's own document.
	Frames []FrameStep `json:"frames,omitempty"`
}

// Mark is a heading or a landmark that an element is under.
type Mark struct {
	// Role is heading, or a landmark's role: main, navigation, region, form, dialog, listbox and the like.
	Role string `json:"role"`
	// Name is its accessible name, as Locator.Name; empty for a landmark without one.
	Name string `json:"name,omitempty"`
}

// FrameStep is one frame of a locator's path: the frame's element in the document that holds it.
type FrameStep struct {
	// Name is the frame element's accessible name (its title).
	Name string `json:"name,omitempty"`
	// Nth is its place, from 1, among the frames of that name in the document that holds it.
	Nth int `json:"nth"`
}

// String is the locator as a line says it, for an answer or a log: button "Delete" (2 of 3) under heading "Row 2" in iframe "Shop".
func (l Locator) String() string {
	s := quotedEq(l)
	if l.Of > 1 {
		s += fmt.Sprintf(" (%d of %d)", l.Nth, l.Of)
	}
	if w := where(l.Near, l.Frames); w != "" {
		s += " " + w
	}
	return s
}

// where says what an element is under and the frames it is in.
func where(near *Mark, frames []FrameStep) string {
	var parts []string
	if near != nil {
		parts = append(parts, near.context())
	}
	for _, f := range frames {
		s := "in iframe"
		if f.Name != "" {
			s += " " + quoted(f.Name)
		}
		if f.Nth > 1 {
			s += fmt.Sprintf(" (%d)", f.Nth)
		}
		parts = append(parts, s)
	}
	return strings.Join(parts, " ")
}

func (l Locator) Check() error { return l.check() }

// check says what is wrong with a locator that was stored or sent.
func (l Locator) check() error {
	switch {
	case l.V == 0:
		return fmt.Errorf("the locator has no version (v): it is %d", LocatorVersion)
	case l.V > LocatorVersion:
		return fmt.Errorf("the locator is of version %d, newer than this daemon's %d", l.V, LocatorVersion)
	case l.Role == "":
		return fmt.Errorf("the locator has no role")
	case l.Nth < 1 || l.Of < l.Nth:
		return fmt.Errorf("the locator's place %d of %d is not one: nth counts from 1 and of is at least nth", l.Nth, l.Of)
	}
	for _, f := range l.Frames {
		if f.Nth < 1 {
			return fmt.Errorf("a frame of the locator has place %d: it counts from 1", f.Nth)
		}
	}
	return nil
}

func (m *Mark) same(o *Mark) bool {
	if m == nil || o == nil {
		return m == nil && o == nil
	}
	return m.Role == o.Role && m.Name == o.Name
}

// context is where a mark says an element is, as a line of Find says it.
func (m *Mark) context() string {
	if m == nil {
		return ""
	}
	if m.Role == "heading" {
		return "under heading " + quoted(m.Name)
	}
	s := "in " + m.Role
	if m.Name != "" {
		s += " " + quoted(m.Name)
	}
	return s
}

var markRoles = func() map[string]bool {
	m := map[string]bool{}
	for r := range landmarks {
		if r != "iframe" {
			m[r] = true
		}
	}
	return m
}()

// placed is an element with a ref as a locator sees it.
type placed struct {
	it     *item
	frames []FrameStep
	near   *Mark
	nth    int    // its place among its equals
	key    string // what its equals share: frames, role and name
}

func (e placed) ref() string { return fmt.Sprintf("%se%d", e.it.pre, e.it.ref) }

// line is the element as a candidate line says it.
func (e placed) line() string {
	s := quotedEq(Locator{Role: e.it.role, Name: e.it.name}) + " [ref=" + e.ref() + "]"
	if w := where(e.near, e.frames); w != "" {
		s += " (" + w + ")"
	}
	return s
}

func equalsKey(frames []FrameStep, role, name string) string {
	var b strings.Builder
	for _, f := range frames {
		fmt.Fprintf(&b, "%s\x01%d\x02", f.Name, f.Nth)
	}
	b.WriteString("\x00" + role + "\x00" + name)
	return b.String()
}

// scope is a landmark an element may be in, with the last heading in it so far.
type scope struct {
	mark    *Mark
	heading *Mark
}

// place walks items in the order of the document and gives every element with a ref its frames, its mark and its place among its equals. counts is how many equals each key has.
func place(items []*item) (all []placed, counts map[string]int) {
	counts = map[string]int{}
	var walk func(items []*item, frames []FrameStep, scopes []scope)
	walk = func(items []*item, frames []FrameStep, scopes []scope) {
		for _, it := range items {
			if it.text {
				continue
			}
			top := &scopes[len(scopes)-1]
			key := equalsKey(frames, it.role, it.name)
			if it.ref != 0 {
				counts[key]++
				near := top.heading
				if near == nil {
					near = top.mark
				}
				all = append(all, placed{it: it, frames: frames, near: near, nth: counts[key], key: key})
			}
			switch {
			case it.role == "iframe":
				n := counts[key]
				if it.ref == 0 {
					counts[key]++
					n = counts[key]
				}
				in := append(append([]FrameStep(nil), frames...), FrameStep{Name: it.name, Nth: n})
				// A frame's document starts with no landmark and no heading.
				walk(it.kids, in, []scope{{}})
				continue
			case it.role == "heading" && it.name != "":
				top.heading = &Mark{Role: "heading", Name: it.name}
			case markRoles[it.role]:
				walk(it.kids, frames, append(scopes, scope{mark: &Mark{Role: it.role, Name: it.name}}))
				continue
			}
			walk(it.kids, frames, scopes)
		}
	}
	walk(items, nil, []scope{{}})
	return all, counts
}

// locatorOf is the locator of the element with a ref among items.
func locatorOf(items []*item, ref int) (Locator, bool) {
	all, counts := place(items)
	for _, e := range all {
		if e.it.ref == ref {
			return Locator{
				V: LocatorVersion, Role: e.it.role, Name: e.it.name,
				Nth: e.nth, Of: counts[e.key], Near: e.near, Frames: e.frames,
			}, true
		}
	}
	return Locator{}, false
}

// LocatorOf is the locator of an element a snapshot gave a ref, read from the tab's accessibility tree as it is now.
func (p *Page) LocatorOf(ctx context.Context, ref string) (Locator, error) {
	nd, err := p.node(ref)
	if err != nil {
		return Locator{}, err
	}
	items, err := p.fresh(ctx)
	if err != nil {
		return Locator{}, err
	}
	l, ok := locatorOf(items, nd.ref)
	if !ok {
		return Locator{}, fmt.Errorf("%s (%s) is not on the page any more: a snapshot without ref shows what is", ref, nd.desc)
	}
	return l, nil
}

// fresh reads the tab's items, giving refs, without moving what Changes compares with.
func (p *Page) fresh(ctx context.Context) ([]*item, error) {
	t, err := p.fetch(ctx)
	if err != nil {
		return nil, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.items(t), nil
}

// maxCandidates bounds the elements an answer that did not decide names.
const maxCandidates = 5

// Located is what looking for a locator found.
type Located struct {
	// Ref is the element's ref on the document as it is now, when exactly one element is the locator's; empty when none or several could be.
	Ref string
	// Line is that element as a line says it, with its ref.
	Line string
	// Why says, when Ref is empty, why no element was taken.
	Why string
	// Candidates are, when Ref is empty, the elements that came closest, at most five, each a line with its ref and where it is; Total is how many there were.
	Candidates []string
	Total      int
}

// Text is the answer as a caller reads it.
func (f Located) Text() string {
	if f.Ref != "" {
		return "found " + f.Line + "\n"
	}
	var b strings.Builder
	b.WriteString("not found: " + f.Why + "\n")
	for _, c := range f.Candidates {
		b.WriteString("- " + c + "\n")
	}
	if f.Total > len(f.Candidates) {
		fmt.Fprintf(&b, "… %d more\n", f.Total-len(f.Candidates))
	}
	return b.String()
}

// Locate looks for a locator's element on the tab's document as it is now, and acts on nothing: it is also how a locator is tested against a page on its own.
func (p *Page) Locate(ctx context.Context, l Locator) (Located, error) {
	if err := l.check(); err != nil {
		return Located{}, err
	}
	items, err := p.fresh(ctx)
	if err != nil {
		return Located{}, err
	}
	return locate(items, l), nil
}

// Present says whether any element is the locator's equal on the tab's document as it is now: the same frames, role and name, whatever its place.
func (p *Page) Present(ctx context.Context, l Locator) (bool, error) {
	if err := l.check(); err != nil {
		return false, err
	}
	items, err := p.fresh(ctx)
	if err != nil {
		return false, err
	}
	all, _ := place(items)
	key := equalsKey(l.Frames, l.Role, l.Name)
	for _, e := range all {
		if e.key == key {
			return true, nil
		}
	}
	return false, nil
}

// locate applies Locate's rule to items.
func locate(items []*item, l Locator) Located {
	all, _ := place(items)
	key := equalsKey(l.Frames, l.Role, l.Name)
	var equals, near []placed
	for _, e := range all {
		if e.key != key {
			continue
		}
		equals = append(equals, e)
		if e.near.same(l.Near) {
			near = append(near, e)
		}
	}
	found := func(e placed) Located { return Located{Ref: e.ref(), Line: e.line()} }
	switch {
	case len(equals) == 0:
		var named, roled []placed
		for _, e := range all {
			switch {
			case e.it.name == l.Name && l.Name != "":
				named = append(named, e)
			case e.it.role == l.Role:
				roled = append(roled, e)
			}
		}
		return refused("no element is "+l.String(), append(named, roled...))
	case len(equals) == 1 && l.Of == 1:
		return found(equals[0])
	case len(near) == 1:
		return found(near[0])
	case len(equals) == l.Of && equals[l.Nth-1].near.same(l.Near):
		return found(equals[l.Nth-1])
	}
	why := fmt.Sprintf("%d elements are %s", len(equals), quotedEq(l))
	if len(equals) != l.Of {
		why += fmt.Sprintf(" where %d were, so the place %d of %d does not decide", l.Of, l.Nth, l.Of)
	}
	switch {
	case l.Near == nil:
		why += ", and no mark tells them apart"
	case len(near) == 0:
		why += ", and none is " + l.Near.context()
	default:
		why += fmt.Sprintf(", and %d are %s", len(near), l.Near.context())
	}
	return refused(why, equals)
}

// quotedEq is what equals share, as a line says it: role and name.
func quotedEq(l Locator) string {
	s := l.Role
	if l.Name != "" {
		s += " " + quoted(l.Name)
	}
	return s
}

func refused(why string, cands []placed) Located {
	f := Located{Why: why, Total: len(cands)}
	for i, e := range cands {
		if i == maxCandidates {
			break
		}
		f.Candidates = append(f.Candidates, e.line())
	}
	return f
}
