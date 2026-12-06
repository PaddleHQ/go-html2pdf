package pdf

import (
	"bytes"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"testing"

	"github.com/stretchr/testify/require"
)

func fuzzImageSeeds(tb testing.TB) [][]byte {
	tb.Helper()
	var seeds [][]byte
	enc := func(img image.Image) {
		var b bytes.Buffer
		require.NoError(tb, png.Encode(&b, img))
		seeds = append(seeds, append([]byte(nil), b.Bytes()...))
		b.Reset()
		require.NoError(tb, jpeg.Encode(&b, img, nil))
		seeds = append(seeds, append([]byte(nil), b.Bytes()...))
		b.Reset()
		require.NoError(tb, gif.Encode(&b, img, nil))
		seeds = append(seeds, append([]byte(nil), b.Bytes()...))
	}
	rgba := image.NewNRGBA(image.Rect(0, 0, 5, 4))
	for i := range rgba.Pix {
		rgba.Pix[i] = byte(i * 13)
	}
	enc(rgba)
	gray := image.NewGray(image.Rect(0, 0, 8, 8))
	for i := range gray.Pix {
		gray.Pix[i] = byte(i * 4)
	}
	enc(gray)
	pal := image.NewPaletted(image.Rect(0, 0, 6, 6), color.Palette{color.Black, color.White, color.RGBA{255, 0, 0, 128}})
	for i := range pal.Pix {
		pal.Pix[i] = byte(i % 3)
	}
	enc(pal)
	g16 := image.NewGray16(image.Rect(0, 0, 3, 3))
	for i := range g16.Pix {
		g16.Pix[i] = byte(i * 29)
	}
	enc(g16)
	return seeds
}

// FuzzImage hands arbitrary bytes to the image entry points. Declared sizes
// are bounded by the library (DefaultMaxImagePixels), but a valid header followed by
// truncated data must still fail cleanly.
func FuzzImage(f *testing.F) {
	for _, s := range fuzzImageSeeds(f) {
		f.Add(s)
		for _, n := range []int{8, 20, len(s) / 2, len(s) - 1} {
			if n > 0 && n < len(s) {
				f.Add(append([]byte(nil), s[:n]...))
			}
		}
		for _, off := range []int{8, 16, 17, 20, 24, 25, 26, 27} {
			if off < len(s) {
				m := append([]byte(nil), s...)
				m[off] ^= 0x80
				f.Add(m)
			}
		}
	}
	f.Add([]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x40\x00\x00\x00\x40\x00\x08\x02\x00\x00\x00"))
	f.Add([]byte("GIF89a\xff\xff\xff\xff\x00\x00\x00"))
	f.Add([]byte("\xff\xd8\xff\xc0\x00\x11\x08\xff\xff\xff\xff\x03\x01\x22\x00\x02\x11\x01\x03\x11\x01"))
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 1<<20 {
			return
		}
		_, _, _ = ImageSize(data) // must not panic; most inputs are invalid
		for _, o := range []ImageOptions{{}, {Gray: true, JPEGQuality: 50, MaxWidth: 4, MaxHeight: 4}} {
			d := New()
			if img, err := d.AddImage(data, o); err == nil {
				p := d.AddPage(100, 100)
				p.DrawImage(img, 0, 0, 50, 50)
				var out bytes.Buffer
				_, err := d.WriteTo(&out)
				require.NoError(t, err, "WriteTo after AddImage succeeded")
			}
		}
	})
}
