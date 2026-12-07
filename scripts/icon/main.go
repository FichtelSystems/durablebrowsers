package main

import (
	"bytes"
	"encoding/binary"
	"encoding/xml"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"strconv"
	"strings"
)

var sizes = []int{16, 20, 24, 32, 40, 48, 64, 256}

const samples = 16

func main() {
	src := flag.String("svg", "packaging/icon.svg", "the mark")
	out := flag.String("out", "packaging/durablebrowsers.ico", "the icon to write")
	flag.Parse()
	raw, err := os.ReadFile(*src)
	if err != nil {
		fail(err)
	}
	m, err := parseSVG(raw)
	if err != nil {
		fail(fmt.Errorf("%s: %w", *src, err))
	}
	ico, err := encodeICO(m, sizes)
	if err != nil {
		fail(err)
	}
	if err := os.WriteFile(*out, ico, 0o644); err != nil {
		fail(err)
	}
	fmt.Printf("wrote %s (%d bytes, sizes %v)\n", *out, len(ico), sizes)
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "icon:", err)
	os.Exit(1)
}

type mark struct {
	w, h   float64
	shapes []shape
}

type shape struct {
	fill, stroke     *color.NRGBA
	inFill, inStroke func(x, y float64) bool
}

type svgElem struct {
	XMLName xml.Name
	Attrs   []xml.Attr `xml:",any,attr"`
	Kids    []svgElem  `xml:",any"`
}

func (e svgElem) attr(name string) (string, bool) {
	for _, a := range e.Attrs {
		if a.Name.Local == name {
			return a.Value, true
		}
	}
	return "", false
}

func parseSVG(raw []byte) (*mark, error) {
	var root svgElem
	if err := xml.Unmarshal(raw, &root); err != nil {
		return nil, err
	}
	if root.XMLName.Local != "svg" {
		return nil, fmt.Errorf("not an svg: <%s>", root.XMLName.Local)
	}
	vb, ok := root.attr("viewBox")
	if !ok {
		return nil, fmt.Errorf("the svg has no viewBox")
	}
	f := strings.Fields(vb)
	if len(f) != 4 || f[0] != "0" || f[1] != "0" {
		return nil, fmt.Errorf("viewBox %q: only 0 0 W H", vb)
	}
	m := &mark{}
	var err error
	if m.w, err = strconv.ParseFloat(f[2], 64); err != nil {
		return nil, err
	}
	if m.h, err = strconv.ParseFloat(f[3], 64); err != nil {
		return nil, err
	}
	for _, e := range root.Kids {
		s, err := parseShape(e)
		if err != nil {
			return nil, fmt.Errorf("<%s>: %w", e.XMLName.Local, err)
		}
		m.shapes = append(m.shapes, s)
	}
	return m, nil
}

var known = map[string]map[string]bool{
	"rect":   {"x": true, "y": true, "width": true, "height": true, "rx": true, "fill": true, "stroke": true, "stroke-width": true},
	"circle": {"cx": true, "cy": true, "r": true, "fill": true, "stroke": true, "stroke-width": true},
	"path":   {"d": true, "fill": true, "stroke": true, "stroke-width": true},
}

func parseShape(e svgElem) (shape, error) {
	allowed, ok := known[e.XMLName.Local]
	if !ok {
		return shape{}, fmt.Errorf("not drawn by this generator")
	}
	if len(e.Kids) > 0 {
		return shape{}, fmt.Errorf("children are not drawn")
	}
	for _, a := range e.Attrs {
		if !allowed[a.Name.Local] {
			return shape{}, fmt.Errorf("attribute %s is not drawn", a.Name.Local)
		}
	}
	num := func(name string) (float64, error) {
		v, ok := e.attr(name)
		if !ok {
			return 0, nil
		}
		return strconv.ParseFloat(v, 64)
	}
	nums := func(names ...string) ([]float64, error) {
		out := make([]float64, len(names))
		for n, name := range names {
			v, err := num(name)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", name, err)
			}
			out[n] = v
		}
		return out, nil
	}
	var s shape
	fill := "black"
	if v, ok := e.attr("fill"); ok {
		fill = v
	}
	var err error
	if s.fill, err = paint(fill); err != nil {
		return shape{}, err
	}
	if v, ok := e.attr("stroke"); ok {
		if s.stroke, err = paint(v); err != nil {
			return shape{}, err
		}
	}
	sw := 1.0
	if _, ok := e.attr("stroke-width"); ok {
		if sw, err = num("stroke-width"); err != nil {
			return shape{}, err
		}
	}
	half := sw / 2

	switch e.XMLName.Local {
	case "rect":
		v, err := nums("x", "y", "width", "height", "rx")
		if err != nil {
			return shape{}, err
		}
		x, y, w, h, r := v[0], v[1], v[2], v[3], v[4]
		r = math.Min(r, math.Min(w, h)/2)
		cx, cy, hx, hy := x+w/2, y+h/2, w/2, h/2
		d := func(px, py float64) float64 { return roundBox(px-cx, py-cy, hx, hy, r) }
		s.inFill = func(px, py float64) bool { return d(px, py) <= 0 }
		s.inStroke = func(px, py float64) bool { return math.Abs(d(px, py)) <= half }
	case "circle":
		v, err := nums("cx", "cy", "r")
		if err != nil {
			return shape{}, err
		}
		cx, cy, r := v[0], v[1], v[2]
		d := func(px, py float64) float64 { return math.Hypot(px-cx, py-cy) - r }
		s.inFill = func(px, py float64) bool { return d(px, py) <= 0 }
		s.inStroke = func(px, py float64) bool { return math.Abs(d(px, py)) <= half }
	case "path":
		d, _ := e.attr("d")
		ax, ay, bx, by, err := line(d)
		if err != nil {
			return shape{}, err
		}
		s.fill = nil
		s.inStroke = func(px, py float64) bool { return inSegment(px, py, ax, ay, bx, by, half) }
	}
	return s, nil
}

func roundBox(px, py, hx, hy, r float64) float64 {
	qx := math.Abs(px) - hx + r
	qy := math.Abs(py) - hy + r
	out := math.Hypot(math.Max(qx, 0), math.Max(qy, 0))
	return out + math.Min(math.Max(qx, qy), 0) - r
}

func inSegment(px, py, ax, ay, bx, by, half float64) bool {
	dx, dy := bx-ax, by-ay
	l2 := dx*dx + dy*dy
	if l2 == 0 {
		return false
	}
	t := ((px-ax)*dx + (py-ay)*dy) / l2
	if t < 0 || t > 1 {
		return false
	}
	return math.Abs((px-ax)*dy-(py-ay)*dx)/math.Sqrt(l2) <= half
}

func line(d string) (ax, ay, bx, by float64, err error) {
	toks := pathTokens(d)
	vals := func(n int) ([]float64, error) {
		if len(toks) < n {
			return nil, fmt.Errorf("path %q: too few numbers", d)
		}
		out := make([]float64, n)
		for i := range n {
			if out[i], err = strconv.ParseFloat(toks[i], 64); err != nil {
				return nil, fmt.Errorf("path %q: %w", d, err)
			}
		}
		toks = toks[n:]
		return out, nil
	}
	cmd := func() string {
		if len(toks) == 0 {
			return ""
		}
		c := toks[0]
		toks = toks[1:]
		return c
	}
	if cmd() != "M" {
		return 0, 0, 0, 0, fmt.Errorf("path %q: must start with M", d)
	}
	v, err := vals(2)
	if err != nil {
		return 0, 0, 0, 0, err
	}
	ax, ay = v[0], v[1]
	bx, by = ax, ay
	switch c := cmd(); c {
	case "H":
		if v, err = vals(1); err != nil {
			return 0, 0, 0, 0, err
		}
		bx = v[0]
	case "V":
		if v, err = vals(1); err != nil {
			return 0, 0, 0, 0, err
		}
		by = v[0]
	case "L":
		if v, err = vals(2); err != nil {
			return 0, 0, 0, 0, err
		}
		bx, by = v[0], v[1]
	default:
		return 0, 0, 0, 0, fmt.Errorf("path %q: command %q is not drawn (only M then H, V or L)", d, c)
	}
	if len(toks) > 0 {
		return 0, 0, 0, 0, fmt.Errorf("path %q: only one line is drawn", d)
	}
	return ax, ay, bx, by, nil
}

func pathTokens(d string) []string {
	var out []string
	var cur strings.Builder
	flush := func() {
		if cur.Len() > 0 {
			out = append(out, cur.String())
			cur.Reset()
		}
	}
	for _, r := range d {
		switch {
		case r == ' ' || r == ',' || r == '\t' || r == '\n' || r == '\r':
			flush()
		case (r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') && r != 'e' && r != 'E':
			flush()
			out = append(out, string(r))
		case r == '-' && cur.Len() > 0:
			flush()
			cur.WriteRune(r)
		default:
			cur.WriteRune(r)
		}
	}
	flush()
	return out
}

func paint(s string) (*color.NRGBA, error) {
	switch s = strings.TrimSpace(strings.ToLower(s)); {
	case s == "none":
		return nil, nil
	case s == "black":
		return &color.NRGBA{A: 255}, nil
	case len(s) == 4 && s[0] == '#':
		s = "#" + string([]byte{s[1], s[1], s[2], s[2], s[3], s[3]})
		fallthrough
	case len(s) == 7 && s[0] == '#':
		v, err := strconv.ParseUint(s[1:], 16, 32)
		if err != nil {
			return nil, fmt.Errorf("colour %q: %w", s, err)
		}
		return &color.NRGBA{R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v), A: 255}, nil
	}
	return nil, fmt.Errorf("colour %q: only none, black and #rrggbb", s)
}

func render(m *mark, size int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	sx, sy := m.w/float64(size), m.h/float64(size)
	for py := range size {
		for px := range size {
			var r, g, b, a float64 // premultiplied sums
			for j := range samples {
				for i := range samples {
					x := (float64(px) + (float64(i)+0.5)/samples) * sx
					y := (float64(py) + (float64(j)+0.5)/samples) * sy
					var c *color.NRGBA
					for _, s := range m.shapes {
						if s.fill != nil && s.inFill(x, y) {
							c = s.fill
						}
						if s.stroke != nil && s.inStroke(x, y) {
							c = s.stroke
						}
					}
					if c == nil {
						continue
					}
					r += float64(c.R)
					g += float64(c.G)
					b += float64(c.B)
					a += 255
				}
			}
			n := float64(samples * samples)
			if a == 0 {
				continue
			}
			cov := a / 255 // samples that were painted
			img.SetNRGBA(px, py, color.NRGBA{
				R: uint8(math.Round(r / cov)), G: uint8(math.Round(g / cov)), B: uint8(math.Round(b / cov)),
				A: uint8(math.Round(a / n)),
			})
		}
	}
	return img
}

// PNG for 256 (as Windows keeps its large images), a 32-bit bitmap with its AND mask for the others.
func encodeICO(m *mark, sizes []int) ([]byte, error) {
	var images [][]byte
	for _, s := range sizes {
		img := render(m, s)
		if s >= 256 {
			var b bytes.Buffer
			if err := png.Encode(&b, img); err != nil {
				return nil, err
			}
			images = append(images, b.Bytes())
			continue
		}
		images = append(images, dib(img))
	}
	var out bytes.Buffer
	le := func(v any) { _ = binary.Write(&out, binary.LittleEndian, v) }
	le(uint16(0))          // reserved
	le(uint16(1))          // an icon
	le(uint16(len(sizes))) // images
	offset := 6 + 16*len(sizes)
	for n, s := range sizes {
		dim := uint8(s)
		if s >= 256 {
			dim = 0 // 0 means 256
		}
		out.WriteByte(dim)
		out.WriteByte(dim)
		out.WriteByte(0) // no palette
		out.WriteByte(0)
		le(uint16(1))  // planes
		le(uint16(32)) // bits per pixel
		le(uint32(len(images[n])))
		le(uint32(offset))
		offset += len(images[n])
	}
	for _, img := range images {
		out.Write(img)
	}
	return out.Bytes(), nil
}

func dib(img *image.NRGBA) []byte {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	maskRow := (w + 31) / 32 * 4
	var out bytes.Buffer
	le := func(v any) { _ = binary.Write(&out, binary.LittleEndian, v) }
	le(uint32(40))
	le(int32(w))
	le(int32(2 * h))
	le(uint16(1))
	le(uint16(32))
	le(uint32(0)) // BI_RGB
	le(uint32(w*h*4 + maskRow*h))
	le(int32(0))
	le(int32(0))
	le(uint32(0))
	le(uint32(0))
	for y := h - 1; y >= 0; y-- {
		for x := range w {
			c := img.NRGBAAt(x, y)
			out.Write([]byte{c.B, c.G, c.R, c.A})
		}
	}
	for y := h - 1; y >= 0; y-- {
		row := make([]byte, maskRow)
		for x := range w {
			if img.NRGBAAt(x, y).A == 0 {
				row[x/8] |= 0x80 >> (x % 8)
			}
		}
		out.Write(row)
	}
	return out.Bytes()
}
