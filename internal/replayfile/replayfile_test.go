package replayfile

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/FichtelSystems/durablebrowsers/internal/page"
)

const now = 1_800_000_000_000

func pic(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for x := 0; x < w; x++ {
		img.Set(x, x%h, color.RGBA{200, 30, 30, 255})
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func sample(t *testing.T) (Meta, fstest.MapFS) {
	t.Helper()
	p := pic(t, 64, 40)
	fsys := fstest.MapFS{
		"0001-b.jpg": {Data: p}, "0001-a.jpg": {Data: p}, "0001-c001.jpg": {Data: p}, "0001-c002.jpg": {Data: p}, "0002-a.jpg": {Data: p},
	}
	el := page.Element{Ref: "e4", Line: `textbox "Say \"hi\"" [ref=e4]`, Locator: &page.Locator{V: 1, Role: "textbox", Name: "Say \"hi\"", Nth: 1, Of: 1},
		Box: &page.Box{X: 1, Y: 2, Width: 30, Height: 10}, Password: true}
	return Meta{Name: "sign in", StartedAt: now - 5000, LastAt: now - 1000, Steps: []Step{
		{N: 1, Tool: "browser_type", Args: "ref=e4 submit=true text=••••", Elements: []page.Element{el}, URLBefore: "https://shop.test/login?user=••••", URLAfter: "https://shop.test/",
			At: now - 5000, Millis: 40, Width: 640, Height: 400, Before: "0001-b.jpg", After: "0001-a.jpg", Clip: 2},
		{N: 2, Tool: "browser_press", Args: "key=Enter", Elements: []page.Element{}, At: now - 1000, Width: 640, Height: 400, Before: "0001-a.jpg", After: "0002-a.jpg"},
	}}, fsys
}

func build(t *testing.T, meta Meta, fsys fstest.MapFS) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := Write(&b, meta, fsys, now); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func open(data []byte) (*Archive, error) {
	return Open(context.Background(), bytes.NewReader(data), int64(len(data)), now)
}

func rebuild(t *testing.T, entries ...[2]any) []byte {
	t.Helper()
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	for _, e := range entries {
		w, err := zw.Create(e[0].(string))
		if err != nil {
			t.Fatal(err)
		}
		w.Write(e[1].([]byte))
	}
	zw.Close()
	return b.Bytes()
}

func jsonOf(t *testing.T, m Meta) []byte {
	t.Helper()
	m.Format, m.Version = Format, Version
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestRoundTrip(t *testing.T) {
	meta, fsys := sample(t)
	a, err := open(build(t, meta, fsys))
	if err != nil {
		t.Fatal(err)
	}
	want, _ := json.Marshal(meta.Steps)
	got, _ := json.Marshal(a.Meta.Steps)
	if !bytes.Equal(want, got) || a.Meta.Name != "sign in" || a.Meta.ExportedAt != now || a.Meta.Version != Version {
		t.Errorf("steps:\n%s\n%s", want, got)
	}
	if len(a.files) != 5 || a.Bytes != int64(5*len(fsys["0001-b.jpg"].Data)) {
		t.Errorf("pictures: %d, %d bytes", len(a.files), a.Bytes)
	}
	dir := filepath.Join(t.TempDir(), "replays", "r_x")
	if err := a.Extract(dir); err != nil {
		t.Fatal(err)
	}
	for name, f := range fsys {
		if b, err := os.ReadFile(filepath.Join(dir, name)); err != nil || !bytes.Equal(b, f.Data) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := a.Extract(dir); err == nil {
		t.Error("extracted into a folder that was there")
	}
}

func TestWriteLeavesOutWhatIsGone(t *testing.T) {
	meta, fsys := sample(t)
	delete(fsys, "0001-c002.jpg")
	delete(fsys, "0001-b.jpg")
	a, err := open(build(t, meta, fsys))
	if err != nil {
		t.Fatal(err)
	}
	if s := a.Meta.Steps[0]; s.Before != "" || s.Clip != 1 || s.After != "0001-a.jpg" {
		t.Errorf("step 1: %+v", s)
	}
	big := Meta{Steps: make([]Step, MaxSteps+1)}
	if err := Write(&bytes.Buffer{}, big, fstest.MapFS{}, now); !errors.Is(err, ErrTooLarge) {
		t.Errorf("too many steps: %v", err)
	}
}

func TestOpenRefuses(t *testing.T) {
	jpg := pic(t, 64, 40)
	good := func() Meta { m, _ := sample(t); return m }
	files := func(names ...string) [][2]any {
		var out [][2]any
		for _, n := range names {
			out = append(out, [2]any{PicturesDir + n, jpg})
		}
		return out
	}
	all := []string{"0001-b.jpg", "0001-a.jpg", "0001-c001.jpg", "0001-c002.jpg", "0002-a.jpg"}
	with := func(edit func(m *Meta)) []byte {
		m := good()
		edit(&m)
		return rebuild(t, append([][2]any{{JSONName, jsonOf(t, m)}}, files(all...)...)...)
	}
	cases := map[string][]byte{
		"not a zip":              []byte("hello, this is not an archive at all, not even close"),
		"empty":                  {},
		"typed text in args":     with(func(m *Meta) { m.Steps[0].Args = "ref=e4 text=hunter2" }),
		"a typed key":            with(func(m *Meta) { m.Steps[1].Args = "key=hunter2" }),
		"an unlisted word":       with(func(m *Meta) { m.Steps[1].Args = "mode=whatever" }),
		"args of a newline":      with(func(m *Meta) { m.Steps[1].Args = "ref=e1\nref=e2" }),
		"a query value":          with(func(m *Meta) { m.Steps[0].URLBefore = "https://shop.test/login?pass=hunter2" }),
		"a login in an url":      with(func(m *Meta) { m.Steps[0].URLAfter = "https://bob:pw@shop.test/" }),
		"a fragment of values":   with(func(m *Meta) { m.Steps[0].URLAfter = "https://shop.test/#token=abc" }),
		"a value in a line":      with(func(m *Meta) { m.Steps[0].Elements[0].Line = `textbox "Say" [value=hunter2] [ref=e4]` }),
		"a free line":            with(func(m *Meta) { m.Steps[0].Elements[0].Line = `textbox "x" [ref=e4]: hunter2` }),
		"a bad locator":          with(func(m *Meta) { m.Steps[0].Elements[0].Locator.Nth = 0 }),
		"a tool never kept":      with(func(m *Meta) { m.Steps[0].Tool = "browser_snapshot" }),
		"a bad tab":              with(func(m *Meta) { m.Steps[0].Tab = "../t1" }),
		"held in other words":    with(func(m *Meta) { m.Steps[0].Held = "password is hunter2" }),
		"steps out of order":     with(func(m *Meta) { m.Steps[1].N = 1 }),
		"a picture path":         with(func(m *Meta) { m.Steps[0].Before = "../0001-b.jpg" }),
		"a picture dir":          with(func(m *Meta) { m.Steps[0].Before = "pictures/0001-b.jpg" }),
		"a picture not there":    with(func(m *Meta) { m.Steps[1].After = "0009-a.jpg" }),
		"a bad name":             with(func(m *Meta) { m.Name = "a\x00b" }),
		"a long name":            with(func(m *Meta) { m.Name = strings.Repeat("x", 81) }),
		"a time of 1970":         with(func(m *Meta) { m.StartedAt = 5 }),
		"no steps":               with(func(m *Meta) { m.Steps = nil }),
		"a clip too long":        with(func(m *Meta) { m.Steps[0].Clip = MaxClip + 1 }),
		"a wrong format":         rebuild(t, [2]any{JSONName, []byte(`{"format":"other","version":1}`)}),
		"a newer version":        rebuild(t, [2]any{JSONName, []byte(`{"format":"` + Format + `","version":2}`)}),
		"an unknown member":      rebuild(t, [2]any{JSONName, append(jsonOf(t, good())[:len(jsonOf(t, good()))-1], []byte(`,"run":"calc.exe"}`)...)}),
		"two documents":          rebuild(t, [2]any{JSONName, append(jsonOf(t, good()), jsonOf(t, good())...)}),
		"no replay.json":         rebuild(t, files(all...)...),
		"traversal":              rebuild(t, append([][2]any{{JSONName, jsonOf(t, good())}, {"../replay.json", []byte("x")}}, files(all...)...)...),
		"traversal in pictures":  rebuild(t, append([][2]any{{JSONName, jsonOf(t, good())}, {"pictures/../../x.jpg", jpg}}, files(all...)...)...),
		"absolute path":          rebuild(t, append([][2]any{{JSONName, jsonOf(t, good())}, {"/etc/passwd", []byte("x")}}, files(all...)...)...),
		"a backslash path":       rebuild(t, append([][2]any{{JSONName, jsonOf(t, good())}, {`pictures\0003-a.jpg`, jpg}}, files(all...)...)...),
		"a folder entry":         rebuild(t, append([][2]any{{JSONName, jsonOf(t, good())}, {"pictures/", []byte{}}}, files(all...)...)...),
		"a picture nobody names": rebuild(t, append(append([][2]any{{JSONName, jsonOf(t, good())}}, files(all...)...), [2]any{PicturesDir + "0007-a.jpg", jpg})...),
		"a picture twice":        rebuild(t, append(append([][2]any{{JSONName, jsonOf(t, good())}}, files(all...)...), [2]any{PicturesDir + "0002-a.jpg", jpg})...),
		"text as a picture":      rebuild(t, append([][2]any{{JSONName, jsonOf(t, good())}, {PicturesDir + "0001-b.jpg", []byte("<script>alert(1)</script>")}}, files(all[1:]...)...)...),
		"a cut picture":          rebuild(t, append([][2]any{{JSONName, jsonOf(t, good())}, {PicturesDir + "0001-b.jpg", jpg[:len(jpg)/2]}}, files(all[1:]...)...)...),
		"a huge picture":         rebuild(t, append([][2]any{{JSONName, jsonOf(t, good())}, {PicturesDir + "0001-b.jpg", pic(t, 4000, 3000)}}, files(all[1:]...)...)...),
	}
	for name, data := range cases {
		a, err := open(data)
		if err == nil {
			t.Errorf("%s: imported (%d steps)", name, len(a.Meta.Steps))
			continue
		}
		var inv *Invalid
		if !errors.As(err, &inv) && !errors.Is(err, ErrTooLarge) {
			t.Errorf("%s: %v is neither Invalid nor ErrTooLarge", name, err)
		}
	}
	if _, err := open(rebuild(t, append([][2]any{{JSONName, jsonOf(t, good())}}, files(all...)...)...)); err != nil {
		t.Errorf("the control file: %v", err)
	}
}

func TestOpenLimits(t *testing.T) {
	if _, err := Open(context.Background(), bytes.NewReader(nil), MaxFile+1, now); !errors.Is(err, ErrTooLarge) {
		t.Errorf("a file of %d bytes: %v", MaxFile+1, err)
	}
	m, _ := sample(t)
	big := make([]byte, MaxPicture+1)
	data := rebuild(t, [2]any{JSONName, jsonOf(t, m)}, [2]any{PicturesDir + "0001-b.jpg", big})
	if _, err := open(data); !errors.Is(err, ErrTooLarge) {
		t.Errorf("a picture of %d bytes: %v", len(big), err)
	}
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	w, _ := zw.Create(JSONName)
	w.Write(bytes.Repeat([]byte(" "), MaxJSON+10))
	zw.Close()
	if _, err := open(b.Bytes()); !errors.Is(err, ErrTooLarge) {
		t.Errorf("a replay.json of %d bytes: %v", MaxJSON+10, err)
	}
}
