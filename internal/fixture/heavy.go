package fixture

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/png"
	"math/rand"
	"net/http"
	"sync"
)

const HeavyImageSide = 1600

var (
	noiseOnce sync.Once
	noiseData []byte
)

func noisePNG() []byte {
	noiseOnce.Do(func() {
		img := image.NewNRGBA(image.Rect(0, 0, HeavyImageSide, HeavyImageSide))
		rand.New(rand.NewSource(55)).Read(img.Pix)
		for i := 3; i < len(img.Pix); i += 4 {
			img.Pix[i] = 255
		}
		var b bytes.Buffer
		_ = (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&b, img)
		noiseData = b.Bytes()
	})
	return noiseData
}

func silentWAV() []byte {
	const n = 2 * 8000 * 2
	var b bytes.Buffer
	b.WriteString("RIFF")
	_ = binary.Write(&b, binary.LittleEndian, uint32(36+n))
	b.WriteString("WAVEfmt ")
	_ = binary.Write(&b, binary.LittleEndian, struct {
		Size, Rate, Bytes uint32
		Format, Chans     uint16
		Align, Bits       uint16
	}{16, 8000, 16000, 1, 1, 2, 16})
	b.WriteString("data")
	_ = binary.Write(&b, binary.LittleEndian, uint32(n))
	b.Write(make([]byte, n))
	return b.Bytes()
}

func heavyRoutes() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"GET /heavy/image.png": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "image/png")
			w.Header().Set("Cache-Control", "no-store")
			_, _ = w.Write(noisePNG())
		},
		"GET /heavy/font.woff2": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "font/woff2")
			_, _ = w.Write(make([]byte, 64<<10))
		},
		"GET /heavy/sound.wav": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "audio/wav")
			_, _ = w.Write(silentWAV())
		},
	}
}
