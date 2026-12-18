package pdftext

import (
	"bytes"
	"errors"
	"strconv"
)

// The objects of a PDF, as the lexer gives them.
type (
	name    string
	keyword string // an operator in a content stream, or a word like obj or R
	str     []byte
	array   []any
	dict    map[name]any
	ref     struct{ num, gen int }
	stream  struct {
		d     dict
		start int // where its bytes begin in the file
		data  []byte
	}
)

var errSyntax = errors.New("pdf: syntax")

const maxNesting = 64

type lexer struct {
	b     []byte
	pos   int
	depth int
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\n' || c == '\r' || c == '\t' || c == '\f' || c == 0
}

func isDelim(c byte) bool {
	switch c {
	case '(', ')', '<', '>', '[', ']', '{', '}', '/', '%':
		return true
	}
	return false
}

func (l *lexer) skip() {
	for l.pos < len(l.b) {
		c := l.b[l.pos]
		switch {
		case isSpace(c):
			l.pos++
		case c == '%':
			for l.pos < len(l.b) && l.b[l.pos] != '\n' && l.b[l.pos] != '\r' {
				l.pos++
			}
		default:
			return
		}
	}
}

func (l *lexer) word() []byte {
	start := l.pos
	for l.pos < len(l.b) && !isSpace(l.b[l.pos]) && !isDelim(l.b[l.pos]) {
		l.pos++
	}
	return l.b[start:l.pos]
}

// object reads the next object. refs says whether "1 0 R" is read as a reference, as it is outside content streams.
func (l *lexer) object(refs bool) (any, error) {
	l.skip()
	if l.pos >= len(l.b) {
		return nil, errSyntax
	}
	switch c := l.b[l.pos]; {
	case c == '/':
		l.pos++
		return name(unescapeName(l.word())), nil
	case c == '(':
		return l.literal()
	case c == '<' && l.pos+1 < len(l.b) && l.b[l.pos+1] == '<':
		l.pos += 2
		return l.dict(refs)
	case c == '<':
		return l.hex()
	case c == '[':
		l.pos++
		return l.array(refs)
	case c == ']' || c == '>' || c == ')' || c == '{' || c == '}':
		l.pos++
		return keyword(string(c)), nil
	case c == '+' || c == '-' || c == '.' || (c >= '0' && c <= '9'):
		w := l.word()
		f, err := strconv.ParseFloat(string(w), 64)
		if err != nil {
			return 0.0, nil // a broken number counts as zero, as readers do
		}
		if refs && f >= 0 && f == float64(int(f)) && bytes.IndexByte(w, '.') < 0 {
			if r, ok := l.reference(int(f)); ok {
				return r, nil
			}
		}
		return f, nil
	default:
		w := l.word()
		if len(w) == 0 {
			l.pos++
			return keyword(string(c)), nil
		}
		switch string(w) {
		case "true":
			return true, nil
		case "false":
			return false, nil
		case "null":
			return nil, nil
		}
		return keyword(w), nil
	}
}

// reference reads "gen R" after an object number, and leaves the position where it was when it is not there.
func (l *lexer) reference(num int) (ref, bool) {
	save := l.pos
	l.skip()
	gen := l.word()
	g, err := strconv.Atoi(string(gen))
	if err == nil && len(gen) > 0 {
		l.skip()
		if l.pos < len(l.b) && l.b[l.pos] == 'R' && (l.pos+1 == len(l.b) || isSpace(l.b[l.pos+1]) || isDelim(l.b[l.pos+1])) {
			l.pos++
			return ref{num, g}, true
		}
	}
	l.pos = save
	return ref{}, false
}

func (l *lexer) nest() error {
	l.depth++
	if l.depth > maxNesting {
		return errSyntax
	}
	return nil
}

func (l *lexer) array(refs bool) (array, error) {
	if err := l.nest(); err != nil {
		return nil, err
	}
	defer func() { l.depth-- }()
	var a array
	for {
		l.skip()
		if l.pos >= len(l.b) {
			return a, errSyntax
		}
		if l.b[l.pos] == ']' {
			l.pos++
			return a, nil
		}
		v, err := l.object(refs)
		if err != nil {
			return a, err
		}
		a = append(a, v)
	}
}

func (l *lexer) dict(refs bool) (dict, error) {
	if err := l.nest(); err != nil {
		return nil, err
	}
	defer func() { l.depth-- }()
	d := dict{}
	for {
		l.skip()
		if l.pos+1 < len(l.b) && l.b[l.pos] == '>' && l.b[l.pos+1] == '>' {
			l.pos += 2
			return d, nil
		}
		if l.pos >= len(l.b) {
			return d, errSyntax
		}
		k, err := l.object(refs)
		if err != nil {
			return d, err
		}
		key, ok := k.(name)
		if !ok {
			continue // a broken entry is passed over
		}
		v, err := l.object(refs)
		if err != nil {
			return d, err
		}
		d[key] = v
	}
}

func (l *lexer) literal() (str, error) {
	l.pos++ // (
	var out []byte
	depth := 1
	for l.pos < len(l.b) {
		c := l.b[l.pos]
		l.pos++
		switch c {
		case '(':
			depth++
		case ')':
			if depth--; depth == 0 {
				return out, nil
			}
		case '\\':
			if l.pos >= len(l.b) {
				return out, nil
			}
			e := l.b[l.pos]
			l.pos++
			switch e {
			case 'n':
				c = '\n'
			case 'r':
				c = '\r'
			case 't':
				c = '\t'
			case 'b':
				c = '\b'
			case 'f':
				c = '\f'
			case '\r':
				if l.pos < len(l.b) && l.b[l.pos] == '\n' {
					l.pos++
				}
				continue
			case '\n':
				continue
			default:
				if e >= '0' && e <= '7' {
					v := int(e - '0')
					for i := 0; i < 2 && l.pos < len(l.b) && l.b[l.pos] >= '0' && l.b[l.pos] <= '7'; i++ {
						v = v*8 + int(l.b[l.pos]-'0')
						l.pos++
					}
					c = byte(v)
				} else {
					c = e
				}
			}
		}
		out = append(out, c)
	}
	return out, nil
}

func (l *lexer) hex() (str, error) {
	l.pos++ // <
	var out []byte
	var hi byte
	half := false
	for l.pos < len(l.b) {
		c := l.b[l.pos]
		l.pos++
		if c == '>' {
			break
		}
		v, ok := hexDigit(c)
		if !ok {
			continue
		}
		if half {
			out = append(out, hi<<4|v)
		} else {
			hi = v
		}
		half = !half
	}
	if half {
		out = append(out, hi<<4)
	}
	return out, nil
}

func hexDigit(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	}
	return 0, false
}

func unescapeName(w []byte) string {
	if bytes.IndexByte(w, '#') < 0 {
		return string(w)
	}
	var out []byte
	for i := 0; i < len(w); i++ {
		if w[i] == '#' && i+2 < len(w) {
			h, ok1 := hexDigit(w[i+1])
			lo, ok2 := hexDigit(w[i+2])
			if ok1 && ok2 {
				out = append(out, h<<4|lo)
				i += 2
				continue
			}
		}
		out = append(out, w[i])
	}
	return string(out)
}
