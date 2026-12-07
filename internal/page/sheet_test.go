package page

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"testing"
)

func solid(t *testing.T, w, h int, c color.Color) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(img, img.Bounds(), image.NewUniform(c), image.Point{}, draw.Src)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestSheetPutsFramesSideBySideUnderLabels(t *testing.T) {
	red, blue := color.RGBA{0xff, 0, 0, 0xff}, color.RGBA{0, 0, 0xff, 0xff}
	// A desktop's picture at scale 1 and a phone's at scale 3: the sheet keeps the pages in proportion to each other, not the pictures' pixels.
	out, err := Sheet([]Frame{
		{Label: "Desktop 1440x900", Width: 1440, JPEG: solid(t, 1440, 900, red)},
		{Label: "iPhone 15 393x852", Width: 393, JPEG: solid(t, 393*3, 852*3, blue)},
	})
	if err != nil {
		t.Fatal(err)
	}
	img, err := jpeg.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	b := img.Bounds()
	if want := 3*sheetGap + 1440 + 393; b.Dx() != want {
		t.Errorf("the sheet is %d wide, want %d", b.Dx(), want)
	}
	if want := 2*sheetGap + sheetLabel + 900; b.Dy() != want {
		t.Errorf("the sheet is %d high, want %d", b.Dy(), want)
	}
	near := func(x, y int, want color.RGBA) bool {
		r, g, bl, _ := img.At(x, y).RGBA()
		d := func(a uint32, b uint8) bool { return int(a>>8)-int(b) < 40 && int(b)-int(a>>8) < 40 }
		return d(r, want.R) && d(g, want.G) && d(bl, want.B)
	}
	top := sheetGap + sheetLabel
	if !near(sheetGap+700, top+400, red) {
		t.Error("the desktop's frame is not where it belongs")
	}
	if !near(2*sheetGap+1440+200, top+400, blue) {
		t.Error("the phone's frame is not beside it")
	}
	// The label is dark pixels in the band over the frame.
	dark := 0
	for y := sheetGap; y < sheetGap+sheetLabel; y++ {
		for x := sheetGap; x < sheetGap+400; x++ {
			if r, _, _, _ := img.At(x, y).RGBA(); r>>8 < 100 {
				dark++
			}
		}
	}
	if dark < 100 {
		t.Errorf("only %d dark pixels in the label band", dark)
	}
}

func TestSheetFitsItsLimits(t *testing.T) {
	grey := color.Gray{0x80}
	var frames []Frame
	for i := 0; i < 6; i++ {
		frames = append(frames, Frame{Label: "Monitor", Width: 2560, JPEG: solid(t, 64, 36, grey)})
	}
	out, err := Sheet(frames)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Width > sheetMaxWidth || cfg.Height > sheetMaxHeight {
		t.Errorf("the sheet is %dx%d", cfg.Width, cfg.Height)
	}
	if _, err := Sheet(nil); err == nil {
		t.Error("an empty sheet")
	}
}

func TestEveryCharacterOfALabelHasAGlyph(t *testing.T) {
	for _, name := range []string{"Samsung Galaxy A51/71 412x914", "Dell XPS 13 (3456x2160) @2.625 +%:,-.", "Acer Extensa 15 1366x768"} {
		for _, r := range name {
			if r == ' ' {
				continue
			}
			u := r
			if u >= 'a' && u <= 'z' {
				u -= 32
			}
			if _, ok := font[u]; !ok {
				t.Errorf("no glyph for %q in %q", r, name)
			}
		}
	}
}
