package pdftext

// font turns a shown string's codes into text, and says how far each moves the pen (in thousandths of the size).
type font struct {
	toUnicode map[uint32]string
	// spans are the code lengths in bytes the font's codes have, by their first byte; nil for one byte each.
	spans  *[256]uint8
	twoDef bool // a composite font: two bytes a code unless the map says otherwise
	enc    *[256]rune
	widths map[uint32]float64
	defW   float64
	// unread says that a code had no text: neither a map nor a Latin encoding knew it.
	unread bool
}

type glyph struct {
	text  string
	width float64
	space bool // a single-byte code 32, which word spacing widens
}

func (d *doc) font(v any) *font {
	fd := d.dictOf(v)
	f := &font{defW: 500}
	if fd == nil {
		f.enc = &winAnsi
		return f
	}
	sub, _ := d.resolve(fd["Subtype"]).(name)
	if s, ok := d.resolve(fd["ToUnicode"]).(*stream); ok {
		f.toUnicode, f.spans = parseCMap(d.data(s))
	}
	if sub == "Type0" {
		f.twoDef, f.defW = true, 1000
		if kids, ok := d.resolve(fd["DescendantFonts"]).(array); ok && len(kids) > 0 {
			kid := d.dictOf(kids[0])
			if w := d.num(kid["DW"]); w > 0 {
				f.defW = w
			}
			f.widths = d.cidWidths(d.resolve(kid["W"]))
		}
		if f.spans == nil {
			// Identity-H and the other two-byte encodings; a one-byte CMap is rare enough to read as two.
			var two [256]uint8
			for i := range two {
				two[i] = 2
			}
			f.spans = &two
		}
		return f
	}
	f.enc = d.encoding(fd)
	f.widths = map[uint32]float64{}
	if ws, ok := d.resolve(fd["Widths"]).(array); ok {
		first := uint32(d.num(fd["FirstChar"]))
		for i, w := range ws {
			f.widths[first+uint32(i)] = d.num(w)
		}
	}
	if desc := d.dictOf(fd["FontDescriptor"]); desc != nil {
		if w := d.num(desc["MissingWidth"]); w > 0 {
			f.defW = w
		}
	}
	return f
}

func (d *doc) cidWidths(v any) map[uint32]float64 {
	a, _ := v.(array)
	m := map[uint32]float64{}
	for i := 0; i < len(a) && len(m) < 1<<16; {
		first := d.num(a[i])
		if i+1 >= len(a) {
			break
		}
		if list, ok := d.resolve(a[i+1]).(array); ok {
			for j, w := range list {
				m[uint32(first)+uint32(j)] = d.num(w)
			}
			i += 2
			continue
		}
		if i+2 >= len(a) {
			break
		}
		last, w := d.num(a[i+1]), d.num(a[i+2])
		if first >= 0 && last >= first && last-first < 1<<16 && last < 1<<31 {
			for c := uint32(first); c <= uint32(last); c++ {
				m[c] = w
			}
		}
		i += 3
	}
	return m
}

func (d *doc) encoding(fd dict) *[256]rune {
	enc := winAnsi
	var diffs array
	switch e := d.resolve(fd["Encoding"]).(type) {
	case name:
		enc = *baseEncoding(e)
	case dict:
		if b, ok := d.resolve(e["BaseEncoding"]).(name); ok {
			enc = *baseEncoding(b)
		}
		diffs, _ = d.resolve(e["Differences"]).(array)
	}
	code := 0
	for _, v := range diffs {
		switch x := d.resolve(v).(type) {
		case float64:
			code = int(x)
		case name:
			if code >= 0 && code < 256 {
				enc[code] = glyphRune(string(x))
			}
			code++
		}
	}
	return &enc
}

func baseEncoding(n name) *[256]rune {
	if n == "MacRomanEncoding" {
		return &macRoman
	}
	return &winAnsi
}

// glyphs splits a shown string into its codes.
func (f *font) glyphs(s []byte) []glyph {
	var out []glyph
	for i := 0; i < len(s); {
		n := 1
		if f.spans != nil {
			n = max(int(f.spans[s[i]]), 1)
		} else if f.twoDef {
			n = 2
		}
		n = min(n, len(s)-i)
		var code uint32
		for _, c := range s[i : i+n] {
			code = code<<8 | uint32(c)
		}
		i += n
		g := glyph{width: f.defW, space: n == 1 && code == 32}
		if w, ok := f.widths[code]; ok {
			g.width = w
		}
		if t, ok := f.toUnicode[code]; ok {
			g.text = t
		} else if f.enc != nil && code < 256 {
			if r := f.enc[code]; r != 0 {
				g.text = string(r)
			}
		}
		if g.text == "" && !(n == 1 && code < 32) {
			f.unread = true
		}
		out = append(out, g)
	}
	return out
}
