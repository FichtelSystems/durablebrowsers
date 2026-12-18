// Package pdftext reads the text of a PDF's pages, as untrusted data, with the standard library alone: the
// objects found by scanning the file (a broken cross-reference table does not matter), object streams,
// Flate, ASCIIHex, ASCII85 and RunLength streams, fonts with a ToUnicode map or a Latin encoding, and the
// text operators of each page and of the forms it draws. What it does not read: encrypted files, LZW
// streams, and fonts without a map whose codes are not Latin (most CJK files without ToUnicode).
package pdftext

import (
	"bytes"
	"compress/flate"
	"compress/zlib"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
)

const (
	MaxBytes     = 64 << 20
	maxObjects   = 500000
	maxStream    = 32 << 20  // one decoded stream
	maxDecoded   = 256 << 20 // every stream of a file, decoded
	maxPages     = 5000
	maxTextBytes = 8 << 20
)

var (
	ErrNotPDF    = errors.New("not a PDF")
	ErrEncrypted = errors.New("the PDF is encrypted: its text cannot be read here")
	ErrTooLarge  = fmt.Errorf("a PDF of more than %d MB is not read", MaxBytes>>20)
)

// Page is one page: its text, and its size in points.
type Page struct {
	Text          string
	Width, Height float64
	// Unread says that some of its text was in a font whose codes could not be read.
	Unread bool
}

type doc struct {
	b       []byte
	objs    map[int]any
	decoded int
	text    int
}

var objHead = regexp.MustCompile(`(\d+)\s+(\d+)\s+obj\b`)

// Pages reads the text of every page of a PDF.
func Pages(b []byte) (pages []Page, err error) {
	if len(b) > MaxBytes {
		return nil, ErrTooLarge
	}
	head := b[:min(len(b), 1024)]
	if !bytes.Contains(head, []byte("%PDF-")) {
		return nil, ErrNotPDF
	}
	defer func() {
		// The file is untrusted: a case the reader did not foresee ends in an error, never in a crash.
		if r := recover(); r != nil {
			pages, err = nil, fmt.Errorf("the PDF could not be read: %v", r)
		}
	}()
	d := &doc{b: b, objs: map[int]any{}}
	d.scan()
	if len(d.objs) == 0 {
		return nil, errors.New("the PDF has no objects that could be read")
	}
	if d.encrypted() {
		return nil, ErrEncrypted
	}
	return d.pages(), nil
}

// scan reads every "n g obj" of the file; a later one replaces an earlier, as an update of the file does. Then
// the objects of object streams that no plain object names.
func (d *doc) scan() {
	var streams []*stream
	for _, m := range objHead.FindAllSubmatchIndex(d.b, -1) {
		if len(d.objs) >= maxObjects {
			break
		}
		num, err := strconv.Atoi(string(d.b[m[2]:m[3]]))
		if err != nil {
			continue
		}
		l := &lexer{b: d.b, pos: m[1]}
		v, err := l.object(true)
		if err != nil {
			continue
		}
		if dd, ok := v.(dict); ok {
			l.skip()
			if bytes.HasPrefix(d.b[l.pos:], []byte("stream")) {
				start := l.pos + len("stream")
				if start < len(d.b) && d.b[start] == '\r' {
					start++
				}
				if start < len(d.b) && d.b[start] == '\n' {
					start++
				}
				s := &stream{d: dd, start: start}
				v = s
				if t, _ := dd["Type"].(name); t == "ObjStm" {
					streams = append(streams, s)
				}
			}
		}
		d.objs[num] = v
	}
	for _, s := range streams {
		d.objStream(s)
	}
}

func (d *doc) objStream(s *stream) {
	data := d.data(s)
	n, _ := d.resolve(s.d["N"]).(float64)
	first, _ := d.resolve(s.d["First"]).(float64)
	if data == nil || n <= 0 || first <= 0 || int(first) > len(data) {
		return
	}
	l := &lexer{b: data}
	type entry struct{ num, off int }
	var entries []entry
	for i := 0; i < int(n) && i < maxObjects; i++ {
		a, err1 := l.object(false)
		b, err2 := l.object(false)
		an, ok1 := a.(float64)
		bn, ok2 := b.(float64)
		if err1 != nil || err2 != nil || !ok1 || !ok2 {
			break
		}
		entries = append(entries, entry{int(an), int(bn)})
	}
	for _, e := range entries {
		if _, taken := d.objs[e.num]; taken || len(d.objs) >= maxObjects {
			continue
		}
		at := int(first) + e.off
		if e.off < 0 || at >= len(data) {
			continue
		}
		v, err := (&lexer{b: data, pos: at}).object(true)
		if err == nil {
			d.objs[e.num] = v
		}
	}
}

// resolve follows references, a few deep.
func (d *doc) resolve(v any) any {
	for i := 0; i < 16; i++ {
		r, ok := v.(ref)
		if !ok {
			return v
		}
		v = d.objs[r.num]
	}
	return nil
}

func (d *doc) dictOf(v any) dict {
	switch x := d.resolve(v).(type) {
	case dict:
		return x
	case *stream:
		return x.d
	}
	return nil
}

func (d *doc) num(v any) float64 {
	f, _ := d.resolve(v).(float64)
	return f
}

var (
	rootRef    = regexp.MustCompile(`/Root\s+(\d+)\s+\d+\s+R`)
	encryptRef = regexp.MustCompile(`/Encrypt\s*(\d+\s+\d+\s+R|<<)`)
)

// encrypted says whether a trailer, or the dictionary of a cross-reference stream, names an Encrypt.
func (d *doc) encrypted() bool {
	for _, i := range []int{bytes.LastIndex(d.b, []byte("trailer")), bytes.LastIndex(d.b, []byte("/XRef"))} {
		if i >= 0 && encryptRef.Match(d.b[i:min(len(d.b), i+4096)]) {
			return true
		}
	}
	return false
}

// root is the newest catalog the file names, or any catalog.
func (d *doc) root() dict {
	if ms := rootRef.FindAllSubmatch(d.b, -1); len(ms) > 0 {
		for i := len(ms) - 1; i >= 0; i-- {
			n, _ := strconv.Atoi(string(ms[i][1]))
			if c := d.dictOf(ref{n, 0}); c != nil {
				return c
			}
		}
	}
	for _, v := range d.objs {
		if c, ok := v.(dict); ok && c["Type"] == name("Catalog") {
			return c
		}
	}
	return nil
}

// data is a stream's bytes, decoded: nil when a filter is not one the reader knows or the limits are passed.
func (d *doc) data(s *stream) []byte {
	if s.data != nil {
		return s.data
	}
	raw := d.raw(s)
	filters, parms := d.resolve(s.d["Filter"]), d.resolve(s.d["DecodeParms"])
	var fs []any
	var ps []any
	switch f := filters.(type) {
	case name:
		fs, ps = []any{f}, []any{parms}
	case array:
		fs = f
		if p, ok := parms.(array); ok {
			ps = p
		}
	}
	out := raw
	for i, f := range fs {
		var p dict
		if i < len(ps) {
			p = d.dictOf(ps[i])
		}
		var err error
		if out, err = d.decode(d.resolve(f), p, out); err != nil {
			return nil
		}
	}
	d.decoded += len(out)
	if d.decoded > maxDecoded {
		return nil
	}
	s.data = out
	return out
}

var endstream = []byte("endstream")

// raw is a stream's bytes as the file has them: by its Length when that ends at "endstream", else up to it.
func (d *doc) raw(s *stream) []byte {
	if s.start > len(d.b) {
		return nil
	}
	rest := d.b[s.start:]
	if n := int(d.num(s.d["Length"])); n > 0 && n <= len(rest) {
		if after := bytes.TrimLeft(rest[n:min(len(rest), n+16)], " \r\n\t"); bytes.HasPrefix(after, endstream) {
			return rest[:n]
		}
	}
	end := bytes.Index(rest, endstream)
	if end < 0 {
		end = len(rest)
	}
	return bytes.TrimRight(rest[:end], "\r\n")
}

func (d *doc) decode(f any, p dict, in []byte) ([]byte, error) {
	switch f {
	case name("FlateDecode"), name("Fl"):
		out, err := inflate(in)
		if err != nil {
			return nil, err
		}
		return d.predict(p, out)
	case name("ASCIIHexDecode"), name("AHx"):
		s, _ := (&lexer{b: append(append([]byte{'<'}, in...), '>')}).hex()
		return s, nil
	case name("ASCII85Decode"), name("A85"):
		return ascii85(in), nil
	case name("RunLengthDecode"), name("RL"):
		return runLength(in), nil
	}
	return nil, fmt.Errorf("pdf: filter %v is not read", f)
}

// inflate reads a zlib stream, or a bare deflate one; what a broken stream gave before it broke is kept.
func inflate(in []byte) ([]byte, error) {
	var r io.Reader
	if zr, err := zlib.NewReader(bytes.NewReader(in)); err == nil {
		r = zr
	} else {
		r = flate.NewReader(bytes.NewReader(in))
	}
	out, err := io.ReadAll(io.LimitReader(r, maxStream+1))
	if len(out) > maxStream {
		return nil, errors.New("pdf: a stream is too large")
	}
	if err != nil && len(out) == 0 {
		return nil, err
	}
	return out, nil
}

// predict undoes the PNG predictors of a Flate stream (what cross-reference and object streams use).
func (d *doc) predict(p dict, in []byte) ([]byte, error) {
	if p == nil || d.num(p["Predictor"]) < 10 {
		return in, nil
	}
	cols := int(d.num(p["Columns"]))
	if cols <= 0 {
		cols = 1
	}
	colors := max(int(d.num(p["Colors"])), 1)
	bpc := int(d.num(p["BitsPerComponent"]))
	if bpc <= 0 {
		bpc = 8
	}
	bpp := max((colors*bpc+7)/8, 1)
	row := (cols*colors*bpc + 7) / 8
	if row <= 0 || row > 1<<20 {
		return nil, errors.New("pdf: predictor")
	}
	var out []byte
	prev := make([]byte, row)
	for i := 0; i+1+row <= len(in); i += row + 1 {
		kind, cur := in[i], append([]byte(nil), in[i+1:i+1+row]...)
		for j := range cur {
			var left, up, ul byte
			if j >= bpp {
				left, ul = cur[j-bpp], prev[j-bpp]
			}
			up = prev[j]
			switch kind {
			case 1:
				cur[j] += left
			case 2:
				cur[j] += up
			case 3:
				cur[j] += byte((int(left) + int(up)) / 2)
			case 4:
				cur[j] += paeth(left, up, ul)
			}
		}
		out = append(out, cur...)
		prev = cur
	}
	return out, nil
}

func paeth(a, b, c byte) byte {
	p := int(a) + int(b) - int(c)
	pa, pb, pc := abs(p-int(a)), abs(p-int(b)), abs(p-int(c))
	switch {
	case pa <= pb && pa <= pc:
		return a
	case pb <= pc:
		return b
	}
	return c
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

func ascii85(in []byte) []byte {
	var out []byte
	var group [5]byte
	n := 0
	flush := func(count int) {
		var v uint32
		for i := 0; i < 5; i++ {
			c := byte('u')
			if i < count {
				c = group[i]
			}
			v = v*85 + uint32(c-'!')
		}
		b := []byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)}
		out = append(out, b[:count-1]...)
	}
	for _, c := range in {
		switch {
		case c == '~':
			if n > 1 {
				flush(n)
			}
			return out
		case c == 'z' && n == 0:
			out = append(out, 0, 0, 0, 0)
		case c >= '!' && c <= 'u':
			group[n] = c
			if n++; n == 5 {
				flush(5)
				n = 0
			}
		}
	}
	if n > 1 {
		flush(n)
	}
	return out
}

func runLength(in []byte) []byte {
	var out []byte
	for i := 0; i < len(in) && len(out) <= maxStream; {
		n := int(in[i])
		i++
		switch {
		case n < 128:
			end := min(i+n+1, len(in))
			out = append(out, in[i:end]...)
			i = end
		case n > 128:
			if i < len(in) {
				out = append(out, bytes.Repeat(in[i:i+1], 257-n)...)
			}
			i++
		default:
			return out
		}
	}
	return out
}
