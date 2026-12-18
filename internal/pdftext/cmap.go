package pdftext

import (
	"strconv"
	"strings"
	"unicode/utf16"
)

// parseCMap reads a ToUnicode CMap: the code lengths by first byte, and the text of each code.
func parseCMap(b []byte) (map[uint32]string, *[256]uint8) {
	if b == nil {
		return nil, nil
	}
	m := map[uint32]string{}
	var spans *[256]uint8
	l := &lexer{b: b}
	mode := keyword("")
	var ops []any
	for n := 0; n < 1<<20 && len(m) < 1<<17; n++ {
		v, err := l.object(false)
		if err != nil {
			break
		}
		if k, ok := v.(keyword); ok {
			switch k {
			case "begincodespacerange", "beginbfchar", "beginbfrange":
				mode = k
			default:
				if strings.HasPrefix(string(k), "end") {
					mode = ""
				}
			}
			ops = ops[:0]
			continue
		}
		if mode == "" {
			continue
		}
		ops = append(ops, v)
		need := 2
		if mode == "beginbfrange" {
			need = 3
		}
		if len(ops) < need {
			continue
		}
		lo, _ := ops[0].(str)
		hi, _ := ops[1].(str)
		switch mode {
		case "begincodespacerange":
			if len(lo) > 0 && len(lo) <= 4 && len(hi) == len(lo) {
				if spans == nil {
					spans = &[256]uint8{}
				}
				for c := int(lo[0]); c <= int(hi[0]); c++ {
					spans[c] = uint8(len(lo))
				}
			}
		case "beginbfchar":
			if len(lo) > 0 && len(lo) <= 4 && hi != nil {
				m[codeOf(lo)] = utf16Text(hi)
			}
		case "beginbfrange":
			if len(lo) == 0 || len(lo) > 4 || len(hi) != len(lo) {
				break
			}
			a, z := codeOf(lo), codeOf(hi)
			if z < a || z-a > 1<<16 {
				break
			}
			switch t := ops[2].(type) {
			case str:
				base := []rune(utf16Text(t))
				for c := a; c <= z && len(base) > 0; c++ {
					r := append([]rune(nil), base...)
					r[len(r)-1] += rune(c - a)
					m[c] = string(r)
				}
			case array:
				for i, x := range t {
					if s, ok := x.(str); ok && a+uint32(i) <= z {
						m[a+uint32(i)] = utf16Text(s)
					}
				}
			}
		}
		ops = ops[:0]
	}
	return m, spans
}

func codeOf(b []byte) uint32 {
	var c uint32
	for _, x := range b {
		c = c<<8 | uint32(x)
	}
	return c
}

func utf16Text(b []byte) string {
	if len(b) == 1 {
		return string(rune(b[0]))
	}
	u := make([]uint16, 0, len(b)/2)
	for i := 0; i+1 < len(b); i += 2 {
		u = append(u, uint16(b[i])<<8|uint16(b[i+1]))
	}
	return string(utf16.Decode(u))
}

// glyphRune is the character a glyph name stands for: the names of the Latin encodings, uniXXXX and uXXXX[XX].
func glyphRune(n string) rune {
	if r, ok := glyphNames[n]; ok {
		return r
	}
	if base, _, ok := strings.Cut(n, "."); ok && base != "" {
		return glyphRune(base)
	}
	hex := ""
	switch {
	case strings.HasPrefix(n, "uni") && len(n) >= 7:
		hex = n[3:7]
	case strings.HasPrefix(n, "u") && len(n) >= 5 && len(n) <= 7:
		hex = n[1:]
	}
	if hex != "" {
		if v, err := strconv.ParseUint(hex, 16, 32); err == nil && v <= 0x10ffff {
			return rune(v)
		}
	}
	return 0
}
