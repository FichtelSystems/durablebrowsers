package pdftext

import (
	"math"
	"strings"
)

const (
	maxFormDepth = 8
	maxOps       = 2_000_000 // operators of one page, its forms included
)

// pages walks the page tree from the catalog, with what a page inherits.
func (d *doc) pages() []Page {
	root := d.root()
	if root == nil {
		return nil
	}
	var out []Page
	seen := map[any]bool{}
	var walk func(v any, res any, box any, depth int)
	walk = func(v any, res any, box any, depth int) {
		if len(out) >= maxPages || depth > 64 {
			return
		}
		if r, ok := v.(ref); ok {
			if seen[r] {
				return
			}
			seen[r] = true
		}
		n := d.dictOf(v)
		if n == nil {
			return
		}
		if r, ok := n["Resources"]; ok {
			res = r
		}
		if b, ok := n["MediaBox"]; ok {
			box = b
		}
		if kids, ok := d.resolve(n["Kids"]).(array); ok {
			for _, k := range kids {
				walk(k, res, box, depth+1)
			}
			return
		}
		out = append(out, d.page(n, d.dictOf(res), box))
	}
	walk(root["Pages"], nil, nil, 0)
	return out
}

func (d *doc) page(n dict, res dict, box any) Page {
	p := Page{Width: 612, Height: 792}
	if b, ok := d.resolve(box).(array); ok && len(b) == 4 {
		p.Width, p.Height = math.Abs(d.num(b[2])-d.num(b[0])), math.Abs(d.num(b[3])-d.num(b[1]))
	}
	if rot := int(d.num(n["Rotate"])) % 360; rot == 90 || rot == 270 || rot == -90 || rot == -270 {
		p.Width, p.Height = p.Height, p.Width
	}
	var content []byte
	switch c := d.resolve(n["Contents"]).(type) {
	case *stream:
		content = d.data(c)
	case array:
		for _, part := range c {
			if s, ok := d.resolve(part).(*stream); ok {
				content = append(append(content, d.data(s)...), '\n')
			}
		}
	}
	w := &writer{}
	ops := 0
	d.run(content, res, w, 0, &ops)
	p.Text, p.Unread = w.text(), w.unread
	d.text += len(p.Text)
	if d.text > maxTextBytes {
		p.Text = ""
	}
	return p
}

// writer puts what a page shows into lines: a new line where the pen moved down or up, a space where it jumped.
type writer struct {
	b              strings.Builder
	have           bool
	endX, endY     float64
	unread         bool
	lastWasSpacing bool
}

func (w *writer) show(text string, x, y, endX, size float64) {
	if text == "" {
		return
	}
	if w.have {
		switch {
		case math.Abs(y-w.endY) > math.Max(size, 1)*0.5:
			w.b.WriteByte('\n')
		case x-w.endX > math.Max(size, 1)*0.2 && !w.lastWasSpacing && !strings.HasPrefix(text, " "):
			w.b.WriteByte(' ')
		}
	}
	w.b.WriteString(text)
	w.have, w.endX, w.endY = true, endX, y
	w.lastWasSpacing = strings.HasSuffix(text, " ")
}

func (w *writer) text() string {
	lines := strings.Split(w.b.String(), "\n")
	out := lines[:0]
	for _, l := range lines {
		l = strings.Join(strings.Fields(l), " ")
		if l != "" {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}

// state is the text state of a content stream, as far as the text's order needs it.
type state struct {
	tm, lm               [6]float64
	ctm                  [6]float64
	font                 *font
	size, tc, tw, th, tl float64
}

func identity() [6]float64 { return [6]float64{1, 0, 0, 1, 0, 0} }

func mul(a, b [6]float64) [6]float64 {
	return [6]float64{
		a[0]*b[0] + a[1]*b[2], a[0]*b[1] + a[1]*b[3],
		a[2]*b[0] + a[3]*b[2], a[2]*b[1] + a[3]*b[3],
		a[4]*b[0] + a[5]*b[2] + b[4], a[4]*b[1] + a[5]*b[3] + b[5],
	}
}

// run reads one content stream with its resources, and the forms it draws.
func (d *doc) run(content []byte, res dict, w *writer, depth int, ops *int) {
	if content == nil {
		return
	}
	fonts := map[name]*font{}
	fontDict := d.dictOf(res["Font"])
	xobjects := d.dictOf(res["XObject"])
	st := state{tm: identity(), lm: identity(), ctm: identity(), th: 1, size: 1}
	var stack []state
	l := &lexer{b: content}
	var args []any
	for *ops < maxOps {
		v, err := l.object(false)
		if err != nil {
			break
		}
		op, isOp := v.(keyword)
		if !isOp {
			if len(args) < 32 {
				args = append(args, v)
			}
			continue
		}
		*ops++
		f := func(i int) float64 {
			if i < len(args) {
				x, _ := args[i].(float64)
				return x
			}
			return 0
		}
		switch op {
		case "q":
			if len(stack) < 64 {
				stack = append(stack, st)
			}
		case "Q":
			if n := len(stack); n > 0 {
				st.ctm = stack[n-1].ctm
				stack = stack[:n-1]
			}
		case "cm":
			if len(args) == 6 {
				st.ctm = mul([6]float64{f(0), f(1), f(2), f(3), f(4), f(5)}, st.ctm)
			}
		case "BT":
			st.tm, st.lm = identity(), identity()
		case "Tf":
			if len(args) == 2 {
				n, _ := args[0].(name)
				if fonts[n] == nil {
					fonts[n] = d.font(fontDict[n])
				}
				st.font, st.size = fonts[n], f(1)
			}
		case "Tc":
			st.tc = f(0)
		case "Tw":
			st.tw = f(0)
		case "Tz":
			st.th = f(0) / 100
		case "TL":
			st.tl = f(0)
		case "Td", "TD":
			st.lm = mul([6]float64{1, 0, 0, 1, f(0), f(1)}, st.lm)
			st.tm = st.lm
			if op == "TD" {
				st.tl = -f(1)
			}
		case "Tm":
			if len(args) == 6 {
				st.lm = [6]float64{f(0), f(1), f(2), f(3), f(4), f(5)}
				st.tm = st.lm
			}
		case "T*":
			st.lm = mul([6]float64{1, 0, 0, 1, 0, -st.tl}, st.lm)
			st.tm = st.lm
		case "Tj", "'", "\"":
			if op != "Tj" {
				st.lm = mul([6]float64{1, 0, 0, 1, 0, -st.tl}, st.lm)
				st.tm = st.lm
			}
			if op == "\"" && len(args) == 3 {
				st.tw, st.tc = f(0), f(1)
			}
			if len(args) > 0 {
				if s, ok := args[len(args)-1].(str); ok {
					d.showText(&st, w, s)
				}
			}
		case "TJ":
			if len(args) > 0 {
				if a, ok := args[0].(array); ok {
					for _, x := range a {
						switch x := x.(type) {
						case str:
							d.showText(&st, w, x)
						case float64:
							dx := -x / 1000 * st.size * st.th
							if x < -200 {
								w.lastWasSpacing = false
								d.showSpace(&st, w)
							}
							st.tm = mul([6]float64{1, 0, 0, 1, dx, 0}, st.tm)
						}
					}
				}
			}
		case "Do":
			if len(args) == 1 && depth < maxFormDepth {
				n, _ := args[0].(name)
				if s, ok := d.resolve(xobjects[n]).(*stream); ok && s.d["Subtype"] == name("Form") {
					fres := d.dictOf(s.d["Resources"])
					if fres == nil {
						fres = res
					}
					d.run(d.data(s), fres, w, depth+1, ops)
				}
			}
		case "BI":
			// An inline image's bytes are not operators: skip to its EI.
			if i := strings.Index(string(content[l.pos:]), "ID"); i >= 0 {
				l.pos += i + 2
				for l.pos+2 < len(content) && !(isSpace(content[l.pos]) && content[l.pos+1] == 'E' && content[l.pos+2] == 'I') {
					l.pos++
				}
				l.pos += 3
			}
		}
		args = args[:0]
	}
}

// showSpace is a gap a TJ makes wide enough to be a space between words.
func (d *doc) showSpace(st *state, w *writer) {
	x, y := st.pos()
	w.show(" ", x, y, x, st.height())
}

func (st *state) pos() (x, y float64) {
	m := mul(st.tm, st.ctm)
	return m[4], m[5]
}

func (st *state) height() float64 {
	m := mul(st.tm, st.ctm)
	return st.size * math.Hypot(m[2], m[3])
}

func (d *doc) showText(st *state, w *writer, s str) {
	if st.font == nil {
		st.font = d.font(nil)
	}
	x, y := st.pos()
	var b strings.Builder
	for _, g := range st.font.glyphs(s) {
		b.WriteString(g.text)
		adv := g.width/1000*st.size + st.tc
		if g.space {
			adv += st.tw
		}
		st.tm = mul([6]float64{1, 0, 0, 1, adv * st.th, 0}, st.tm)
	}
	if st.font.unread {
		w.unread = true
	}
	endX, _ := st.pos()
	w.show(b.String(), x, y, endX, st.height())
}
