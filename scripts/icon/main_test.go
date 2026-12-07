package main

import (
	"bytes"
	"encoding/binary"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

var madeICO = sync.OnceValues(func() ([]byte, error) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "packaging", "icon.svg"))
	if err != nil {
		return nil, err
	}
	m, err := parseSVG(raw)
	if err != nil {
		return nil, err
	}
	return encodeICO(m, sizes)
})

func loadMark(t *testing.T) *mark {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "packaging", "icon.svg"))
	if err != nil {
		t.Fatal(err)
	}
	m, err := parseSVG(raw)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestRenderPaintsTheMark(t *testing.T) {
	img := render(loadMark(t), 256)
	for _, c := range []struct {
		x, y int
		want color.NRGBA
		what string
	}{
		{0, 0, color.NRGBA{}, "outside the rounded corner"},
		{128, 4, color.NRGBA{0x15, 0x17, 0x1a, 255}, "the background"},
		{150, 44, color.NRGBA{0x6b, 0x72, 0x7c, 255}, "the back window's frame"},
		{44, 170, color.NRGBA{0xee, 0xf0, 0xf2, 255}, "the front window's frame"},
		{120, 136, color.NRGBA{0xee, 0xf0, 0xf2, 255}, "the front window's bar"},
		{120, 180, color.NRGBA{0x15, 0x17, 0x1a, 255}, "the front window's inside"},
		{150, 148, color.NRGBA{0x15, 0x17, 0x1a, 255}, "the front window over the back one"},
		{72, 116, color.NRGBA{0x3e, 0xcf, 0x8e, 255}, "the dot"},
	} {
		if got := img.NRGBAAt(c.x, c.y); got != c.want {
			t.Errorf("%s at %d,%d: %v, want %v", c.what, c.x, c.y, got, c.want)
		}
	}
	if a := img.NRGBAAt(16, 16).A; a == 0 || a == 255 {
		t.Errorf("the corner's edge is not antialiased: alpha %d", a)
	}
}

func TestICOHasEverySize(t *testing.T) {
	ico, err := madeICO()
	if err != nil {
		t.Fatal(err)
	}
	if binary.LittleEndian.Uint16(ico[2:]) != 1 || int(binary.LittleEndian.Uint16(ico[4:])) != len(sizes) {
		t.Fatalf("header: % x", ico[:6])
	}
	for n, s := range sizes {
		e := ico[6+16*n:]
		w := int(e[0])
		if w == 0 {
			w = 256
		}
		if w != s {
			t.Errorf("image %d is %d wide, want %d", n, w, s)
		}
		size, off := binary.LittleEndian.Uint32(e[8:]), binary.LittleEndian.Uint32(e[12:])
		img := ico[off : off+size]
		if s == 256 {
			p, err := png.Decode(bytes.NewReader(img))
			if err != nil || p.Bounds().Dx() != 256 {
				t.Errorf("the 256 image is not a PNG of 256: %v", err)
			}
			continue
		}
		if binary.LittleEndian.Uint32(img) != 40 || int(binary.LittleEndian.Uint32(img[8:])) != 2*s {
			t.Errorf("the %d image is not a bitmap of twice its height", s)
		}
	}
}

func TestCommittedIconIsCurrent(t *testing.T) {
	ico, err := madeICO()
	if err != nil {
		t.Fatal(err)
	}
	have, err := os.ReadFile(filepath.Join("..", "..", "packaging", "durablebrowsers.ico"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(have, ico) {
		t.Fatal("packaging/durablebrowsers.ico is not the mark of packaging/icon.svg: run `go run ./scripts/icon`, then `go run ./scripts/winres`")
	}
}

func TestRefusesWhatItDoesNotDraw(t *testing.T) {
	for _, svg := range []string{
		`<svg viewBox="0 0 10 10"><ellipse cx="1" cy="1" rx="1" ry="1"/></svg>`,
		`<svg viewBox="0 0 10 10"><rect width="1" height="1" transform="rotate(4)"/></svg>`,
		`<svg viewBox="0 0 10 10"><path d="M0 0C1 1 2 2 3 3"/></svg>`,
		`<svg viewBox="0 0 10 10"><path d="M0 0H3V4"/></svg>`,
		`<svg viewBox="0 0 10 10"><rect width="1" height="1" fill="red"/></svg>`,
	} {
		if _, err := parseSVG([]byte(svg)); err == nil {
			t.Errorf("accepted %s", svg)
		}
	}
}
