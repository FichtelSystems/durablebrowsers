package page

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"strings"
)

// Frame is one picture of a sheet and the label that goes over it.
type Frame struct {
	Label string
	Width int
	JPEG  []byte
}

const (
	sheetMaxWidth  = 2400 // the sheet is scaled down to fit these
	sheetMaxHeight = 3000
	sheetGap       = 16
	sheetLabel     = 28 // the band over a frame, with its text
	glyphScale     = 2
)

// Sheet puts frames side by side in one JPEG, each under its label.
func Sheet(frames []Frame) ([]byte, error) {
	if len(frames) == 0 {
		return nil, errors.New("page: a sheet needs a frame")
	}
	pics := make([]image.Image, len(frames))
	heights := make([]int, len(frames)) // in CSS pixels, from the picture's own proportions
	totalW, maxH := 0, 0
	for i, fr := range frames {
		pic, err := jpeg.Decode(bytes.NewReader(fr.JPEG))
		if err != nil {
			return nil, err
		}
		pics[i] = pic
		heights[i] = max(1, fr.Width*pic.Bounds().Dy()/max(pic.Bounds().Dx(), 1))
		totalW += fr.Width
		maxH = max(maxH, heights[i])
	}
	f := min(1.0, float64(sheetMaxWidth-(len(frames)+1)*sheetGap)/float64(totalW), float64(sheetMaxHeight-sheetLabel-2*sheetGap)/float64(maxH))

	scaled := func(n int) int { return max(1, int(float64(n)*f)) }
	width, height := sheetGap, 0
	for i, fr := range frames {
		width += scaled(fr.Width) + sheetGap
		height = max(height, scaled(heights[i]))
	}
	sheet := image.NewRGBA(image.Rect(0, 0, width, height+sheetLabel+2*sheetGap))
	draw.Draw(sheet, sheet.Bounds(), image.NewUniform(color.RGBA{0xe6, 0xe6, 0xe6, 0xff}), image.Point{}, draw.Src)

	x := sheetGap
	for i, fr := range frames {
		w, h := scaled(fr.Width), scaled(heights[i])
		drawText(sheet, x, sheetGap+(sheetLabel-7*glyphScale)/2, fr.Label, w)
		draw.Draw(sheet, image.Rect(x, sheetGap+sheetLabel, x+w, sheetGap+sheetLabel+h), shrink(pics[i], w, h), image.Point{}, draw.Src)
		x += w + sheetGap
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, sheet, &jpeg.Options{Quality: 80}); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

const (
	gridMaxWidth  = 1568 // a contact sheet fits these: a client scales a larger picture down
	gridMaxHeight = 1568
)

// Grid puts frames in rows of cols, each under its label, in one JPEG: the contact sheet of a watch.
func Grid(frames []Frame, cols int) ([]byte, error) {
	if len(frames) == 0 {
		return nil, errors.New("page: a sheet needs a frame")
	}
	cols = min(max(cols, 1), len(frames))
	rows := (len(frames) + cols - 1) / cols
	pics := make([]image.Image, len(frames))
	heights := make([]int, len(frames))
	cellW, cellH := 1, 1
	for i, fr := range frames {
		pic, err := jpeg.Decode(bytes.NewReader(fr.JPEG))
		if err != nil {
			return nil, err
		}
		pics[i] = pic
		heights[i] = max(1, fr.Width*pic.Bounds().Dy()/max(pic.Bounds().Dx(), 1))
		cellW, cellH = max(cellW, fr.Width), max(cellH, heights[i])
	}
	f := min(1.0,
		float64(gridMaxWidth-(cols+1)*sheetGap)/float64(cols*cellW),
		float64(gridMaxHeight-sheetGap-rows*(sheetLabel+sheetGap))/float64(rows*cellH))
	scaled := func(n int) int { return max(1, int(float64(n)*f)) }
	cw, ch := scaled(cellW), scaled(cellH)
	width := sheetGap + cols*(cw+sheetGap)
	height := sheetGap + rows*(sheetLabel+ch+sheetGap)
	sheet := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.Draw(sheet, sheet.Bounds(), image.NewUniform(color.RGBA{0xe6, 0xe6, 0xe6, 0xff}), image.Point{}, draw.Src)
	for i, fr := range frames {
		x := sheetGap + (i%cols)*(cw+sheetGap)
		y := sheetGap + (i/cols)*(sheetLabel+ch+sheetGap)
		w, h := scaled(fr.Width), scaled(heights[i])
		drawText(sheet, x, y+(sheetLabel-7*glyphScale)/2, fr.Label, cw)
		draw.Draw(sheet, image.Rect(x, y+sheetLabel, x+w, y+sheetLabel+h), shrink(pics[i], w, h), image.Point{}, draw.Src)
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, sheet, &jpeg.Options{Quality: 80}); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// shrink resamples src to w by h by averaging the source pixels under each target pixel.
func shrink(src image.Image, w, h int) *image.RGBA {
	b := src.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		y0 := b.Min.Y + y*b.Dy()/h
		y1 := max(y0+1, b.Min.Y+(y+1)*b.Dy()/h)
		for x := 0; x < w; x++ {
			x0 := b.Min.X + x*b.Dx()/w
			x1 := max(x0+1, b.Min.X+(x+1)*b.Dx()/w)
			var r, g, bl, n uint32
			for sy := y0; sy < y1; sy++ {
				for sx := x0; sx < x1; sx++ {
					cr, cg, cb, _ := src.At(sx, sy).RGBA()
					r, g, bl, n = r+cr>>8, g+cg>>8, bl+cb>>8, n+1
				}
			}
			dst.SetRGBA(x, y, color.RGBA{uint8(r / n), uint8(g / n), uint8(bl / n), 0xff})
		}
	}
	return dst
}

// drawText writes text in dark pixels with the built-in font, as far as maxW.
func drawText(img *image.RGBA, x, y int, text string, maxW int) {
	ink := color.RGBA{0x20, 0x20, 0x20, 0xff}
	advance := 6 * glyphScale
	for _, r := range strings.ToUpper(text) {
		if maxW < 5*glyphScale {
			return
		}
		rows, ok := font[r]
		if !ok {
			rows = font['?']
		}
		for gy, row := range rows {
			for gx, c := range row {
				if c != '#' {
					continue
				}
				for dy := 0; dy < glyphScale; dy++ {
					for dx := 0; dx < glyphScale; dx++ {
						img.SetRGBA(x+gx*glyphScale+dx, y+gy*glyphScale+dy, ink)
					}
				}
			}
		}
		x += advance
		maxW -= advance
	}
}

// font is a 5 by 7 bitmap of what a label holds: letters (shown in capitals), digits and a few marks.
var font = map[rune][7]string{
	' ': {".....", ".....", ".....", ".....", ".....", ".....", "....."},
	'0': {".###.", "#...#", "#..##", "#.#.#", "##..#", "#...#", ".###."},
	'1': {"..#..", ".##..", "..#..", "..#..", "..#..", "..#..", ".###."},
	'2': {".###.", "#...#", "....#", "...#.", "..#..", ".#...", "#####"},
	'3': {".###.", "#...#", "....#", "..##.", "....#", "#...#", ".###."},
	'4': {"...#.", "..##.", ".#.#.", "#..#.", "#####", "...#.", "...#."},
	'5': {"#####", "#....", "####.", "....#", "....#", "#...#", ".###."},
	'6': {".###.", "#....", "#....", "####.", "#...#", "#...#", ".###."},
	'7': {"#####", "....#", "...#.", "..#..", ".#...", ".#...", ".#..."},
	'8': {".###.", "#...#", "#...#", ".###.", "#...#", "#...#", ".###."},
	'9': {".###.", "#...#", "#...#", ".####", "....#", "....#", ".###."},
	'A': {".###.", "#...#", "#...#", "#####", "#...#", "#...#", "#...#"},
	'B': {"####.", "#...#", "#...#", "####.", "#...#", "#...#", "####."},
	'C': {".###.", "#...#", "#....", "#....", "#....", "#...#", ".###."},
	'D': {"####.", "#...#", "#...#", "#...#", "#...#", "#...#", "####."},
	'E': {"#####", "#....", "#....", "####.", "#....", "#....", "#####"},
	'F': {"#####", "#....", "#....", "####.", "#....", "#....", "#...."},
	'G': {".###.", "#...#", "#....", "#.###", "#...#", "#...#", ".####"},
	'H': {"#...#", "#...#", "#...#", "#####", "#...#", "#...#", "#...#"},
	'I': {".###.", "..#..", "..#..", "..#..", "..#..", "..#..", ".###."},
	'J': {"..###", "...#.", "...#.", "...#.", "...#.", "#..#.", ".##.."},
	'K': {"#...#", "#..#.", "#.#..", "##...", "#.#..", "#..#.", "#...#"},
	'L': {"#....", "#....", "#....", "#....", "#....", "#....", "#####"},
	'M': {"#...#", "##.##", "#.#.#", "#.#.#", "#...#", "#...#", "#...#"},
	'N': {"#...#", "##..#", "#.#.#", "#..##", "#...#", "#...#", "#...#"},
	'O': {".###.", "#...#", "#...#", "#...#", "#...#", "#...#", ".###."},
	'P': {"####.", "#...#", "#...#", "####.", "#....", "#....", "#...."},
	'Q': {".###.", "#...#", "#...#", "#...#", "#.#.#", "#..#.", ".##.#"},
	'R': {"####.", "#...#", "#...#", "####.", "#.#..", "#..#.", "#...#"},
	'S': {".####", "#....", "#....", ".###.", "....#", "....#", "####."},
	'T': {"#####", "..#..", "..#..", "..#..", "..#..", "..#..", "..#.."},
	'U': {"#...#", "#...#", "#...#", "#...#", "#...#", "#...#", ".###."},
	'V': {"#...#", "#...#", "#...#", "#...#", "#...#", ".#.#.", "..#.."},
	'W': {"#...#", "#...#", "#...#", "#.#.#", "#.#.#", "##.##", "#...#"},
	'X': {"#...#", "#...#", ".#.#.", "..#..", ".#.#.", "#...#", "#...#"},
	'Y': {"#...#", "#...#", ".#.#.", "..#..", "..#..", "..#..", "..#.."},
	'Z': {"#####", "....#", "...#.", "..#..", ".#...", "#....", "#####"},
	'.': {".....", ".....", ".....", ".....", ".....", ".##..", ".##.."},
	',': {".....", ".....", ".....", ".....", ".##..", "..#..", ".#..."},
	'-': {".....", ".....", ".....", "#####", ".....", ".....", "....."},
	'+': {".....", "..#..", "..#..", "#####", "..#..", "..#..", "....."},
	'/': {"....#", "....#", "...#.", "..#..", ".#...", "#....", "#...."},
	'@': {".###.", "#...#", "#.###", "#.#.#", "#.###", "#....", ".###."},
	'(': {"...#.", "..#..", ".#...", ".#...", ".#...", "..#..", "...#."},
	')': {".#...", "..#..", "...#.", "...#.", "...#.", "..#..", ".#..."},
	':': {".....", ".##..", ".##..", ".....", ".##..", ".##..", "....."},
	'%': {"##..#", "##..#", "...#.", "..#..", ".#...", "#..##", "#..##"},
	'?': {".###.", "#...#", "....#", "...#.", "..#..", ".....", "..#.."},
}
