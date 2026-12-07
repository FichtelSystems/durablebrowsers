package replayfile

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"strings"
	"testing"

	"github.com/FichtelSystems/durablebrowsers/internal/page"
)

func zipOf(n int, count uint16, size, offset uint32) []byte {
	var b bytes.Buffer
	for i := 0; i < n; i++ {
		h := make([]byte, 46)
		binary.LittleEndian.PutUint32(h, 0x02014b50)
		binary.LittleEndian.PutUint16(h[4:], 20)
		binary.LittleEndian.PutUint16(h[6:], 20)
		binary.LittleEndian.PutUint16(h[28:], 1) // name length
		b.Write(h)
		b.WriteByte('a')
	}
	end := make([]byte, 22)
	binary.LittleEndian.PutUint32(end, 0x06054b50)
	binary.LittleEndian.PutUint16(end[8:], count)
	binary.LittleEndian.PutUint16(end[10:], count)
	binary.LittleEndian.PutUint32(end[12:], size)
	binary.LittleEndian.PutUint32(end[16:], offset)
	b.Write(end)
	return b.Bytes()
}

// A directory that lies about its count, its size or its place is refused before the parser keeps a record per entry it finds.
func TestOpenRefusesALyingDirectory(t *testing.T) {
	const entry = 47
	cases := map[string][]byte{
		"a count of 1 over 65537 entries (low 16 bits)": zipOf(65537, 1, 65537*entry, 0),
		"a count of 1 over 100 entries":                 zipOf(100, 1, 100*entry, 0),
		"a size that is not the directory's":            zipOf(100, 100, 50, 0),
		"an offset that is not where it ends":           zipOf(100, 100, 100*entry, 7),
		"zip64 markers":                                 zipOf(1, 1, 0xFFFFFFFF, 0xFFFFFFFF),
		"the count of zip64":                            zipOf(1, 0xFFFF, entry, 0),
		"a directory beyond the cap":                    zipOf(MaxPictures+10, MaxPictures+10, uint32((MaxPictures+10)*entry), 0),
	}
	for name, data := range cases {
		_, err := open(data)
		var inv *Invalid
		if err == nil || (!errors.As(err, &inv) && !errors.Is(err, ErrTooLarge)) {
			t.Errorf("%s: %v", name, err)
		}
	}
	good := zipOf(1, 1, entry, 0)
	if _, err := open(append(append([]byte{}, good...), "trailing"...)); err == nil {
		t.Error("bytes after the end record were taken")
	}
}

func TestWriteMakesFilesThatImport(t *testing.T) {
	meta, fsys := sample(t)
	long := "https://shop.test/" + strings.Repeat("a", 5000)
	many := make([]page.Element, 100)
	for i := range many {
		many[i] = page.Element{Ref: "e" + strings.Repeat("1", 1+i%5), Line: `textbox "F" [ref=e` + strings.Repeat("1", 1+i%5) + `]`}
	}
	meta.Steps[0].URLAfter = "https://shop.test/#••••" // a masked fragment, as recording writes it
	meta.Steps[0].URLBefore = long
	meta.Steps[0].Elements = many
	meta.Steps[0].Elements[1].Line = `textbox "F" [ref=e99]`   // another ref than its own: the line is left out
	meta.Steps[0].Elements[2].Line = "button \"x\" [selected]" // not a snapshot line: left out
	meta.Steps[1].Args = "url=chrome://settings"
	meta.Steps[1].Tool = "browser_navigate"
	a, err := open(build(t, meta, fsys))
	if err != nil {
		t.Fatalf("a file Write made does not import: %v", err)
	}
	s0, s1 := a.Meta.Steps[0], a.Meta.Steps[1]
	if s0.URLAfter != "https://shop.test/#••••" || s0.URLBefore != "" || len(s0.Elements) != MaxElements || s0.Elements[1].Line != "" || s0.Elements[2].Line != "" || s0.Elements[0].Line == "" {
		t.Errorf("step 1: %q %d elements, lines %q %q", s0.URLAfter, len(s0.Elements), s0.Elements[1].Line, s0.Elements[2].Line)
	}
	if s1.Args != "url=chrome://settings" {
		t.Errorf("step 2: %q", s1.Args)
	}
	// What cannot be mended is refused, not written.
	bad := meta
	bad.Steps = append([]Step(nil), meta.Steps...)
	bad.Steps[1].Args = "text=hunter2"
	var inv *Invalid
	if err := Write(&bytes.Buffer{}, bad, fsys, now); !errors.As(err, &inv) {
		t.Errorf("a typed text: %v", err)
	}
}

func TestLimitsAgree(t *testing.T) {
	meta, fsys := sample(t)
	file := build(t, meta, fsys)

	defer func(f, p int64) { maxFile, maxTotalPixels = f, p }(maxFile, maxTotalPixels)
	maxFile = int64(len(file)) - 1
	if err := Write(&bytes.Buffer{}, meta, fsys, now); !errors.Is(err, ErrTooLarge) {
		t.Errorf("a replay whose file is over the file limit: %v", err)
	}
	if _, err := open(file); !errors.Is(err, ErrTooLarge) {
		t.Errorf("a file over the file limit: %v", err)
	}
	maxFile = MaxFile
	maxTotalPixels = 64 * 40 * 4 // four pictures of the five
	if err := Write(&bytes.Buffer{}, meta, fsys, now); !errors.Is(err, ErrTooLarge) {
		t.Errorf("a replay over the pixel budget: %v", err)
	}
	if _, err := open(file); !errors.Is(err, ErrTooLarge) {
		t.Errorf("a file over the pixel budget: %v", err)
	}
	maxTotalPixels = MaxTotalPixels
	if _, err := open(file); err != nil {
		t.Errorf("the file at the limits: %v", err)
	}
}

// A picture that is not baseline, or has many scans, is refused before the decoder spends time on it.
func TestPicturesAreBaselineAndTheContextEndsTheWork(t *testing.T) {
	p := pic(t, 64, 40)
	if err := scanMarkers(p); err != nil {
		t.Fatalf("a baseline picture: %v", err)
	}
	prog := append([]byte(nil), p...)
	for i := 2; i+1 < len(prog); i++ {
		if prog[i] == 0xFF && prog[i+1] == 0xC0 {
			prog[i+1] = 0xC2
			break
		}
	}
	if err := scanMarkers(prog); err == nil {
		t.Error("a progressive frame was taken")
	}
	var b bytes.Buffer
	b.Write([]byte{0xFF, 0xD8, 0xFF, 0xC0, 0, 11, 8, 0, 1, 0, 1, 1, 1, 0x11, 0})
	for i := 0; i < maxScans+1; i++ {
		b.Write([]byte{0xFF, 0xDA, 0, 8, 1, 1, 0, 0, 0x3F, 0, 0xAA, 0xFF, 0x00, 0xBB})
	}
	b.Write([]byte{0xFF, 0xD9})
	if err := scanMarkers(b.Bytes()); err == nil || !strings.Contains(err.Error(), "scans") {
		t.Errorf("%d scans: %v", maxScans+1, err)
	}
	for _, junk := range [][]byte{nil, {0xFF}, {0xFF, 0xD8}, {0xFF, 0xD8, 0xFF, 0xE0, 0xFF, 0xFF}, []byte("not a jpeg at all")} {
		if err := scanMarkers(junk); err == nil {
			t.Errorf("%x was taken", junk)
		}
	}

	meta, fsys := sample(t)
	file := build(t, meta, fsys)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Open(ctx, bytes.NewReader(file), int64(len(file)), now); !errors.Is(err, context.Canceled) {
		t.Errorf("an import whose context ended: %v", err)
	}
}

func TestElementLines(t *testing.T) {
	ok := func(line, ref string) error { return checkElement(page.Element{Ref: ref, Line: line}) }
	for _, line := range []string{`button "Go" [ref=e1]`, `heading "T" [level=2] [ref=e1]`, `checkbox "C" [checked] [disabled] [ref=e1]`, `checkbox "C" [checked=mixed] [ref=e1]`, `combobox "S" [expanded] [required] [ref=e1]`} {
		if err := ok(line, "e1"); err != nil {
			t.Errorf("%s: %v", line, err)
		}
	}
	for _, line := range []string{`textbox "x" [value=hunter2] [ref=e1]`, `textbox "x" [anything] [ref=e1]`, `textbox "x" [level=2000] [ref=e1]`, `textbox "x" [ref=e2]`, `textbox "x" [ref=e1] [ref=e1]`} {
		if err := ok(line, "e1"); err == nil {
			t.Errorf("%s was taken", line)
		}
	}
}
