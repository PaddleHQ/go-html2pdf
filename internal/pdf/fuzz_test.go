package pdf_test

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"runtime"
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/pdf"

	"github.com/stretchr/testify/assert"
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

// TestHugeDeclaredPNG records a runaway allocation found while fuzzing: a
// ~70 byte PNG whose valid header declares 16384x16384 pixels made
// image.Decode allocate about 1 GiB before it noticed that there is no
// pixel data. Images above DefaultMaxImagePixels are now rejected from
// their header.
func TestHugeDeclaredPNG(t *testing.T) {
	var b bytes.Buffer
	require.NoError(t, png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 1, 1))))
	data := b.Bytes()
	binary.BigEndian.PutUint32(data[16:], 16384)
	binary.BigEndian.PutUint32(data[20:], 16384)
	binary.BigEndian.PutUint32(data[29:], crc32.ChecksumIEEE(data[12:29]))
	var m0, m1 runtime.MemStats
	runtime.ReadMemStats(&m0)
	_, err := pdf.New().AddImage(data, pdf.ImageOptions{})
	runtime.ReadMemStats(&m1)
	assert.Error(t, err, "16384x16384 PNG accepted")
	mb := (m1.TotalAlloc - m0.TotalAlloc) >> 20
	assert.LessOrEqual(t, mb, uint64(256), "a %d byte PNG allocated %d MiB", len(data), mb)
}

// TestGIFSmallerFrame is the regression test for a panic found by fuzzing: a
// GIF whose first frame is smaller than (or empty within) its logical screen
// made AddImage resample from the wrong dimensions.
func TestGIFSmallerFrame(t *testing.T) {
	var b bytes.Buffer
	pal := color.Palette{color.Black, color.White}
	fr := image.NewPaletted(image.Rect(0, 0, 3, 2), pal)
	g := &gif.GIF{Image: []*image.Paletted{fr}, Delay: []int{0}, Config: image.Config{ColorModel: pal, Width: 10, Height: 10}}
	require.NoError(t, gif.EncodeAll(&b, g))
	w, h, err := pdf.ImageSize(b.Bytes())
	require.NoError(t, err)
	require.True(t, w == 10 && h == 10, "ImageSize = %d %d, want the 10x10 screen", w, h)
	img, err := pdf.New().AddImage(b.Bytes(), pdf.ImageOptions{})
	require.NoError(t, err)
	assert.True(t, img.Width == 3 && img.Height == 2, "image is %dx%d, want the 3x2 frame", img.Width, img.Height)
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
		_, _, _ = pdf.ImageSize(data) // must not panic; most inputs are invalid
		for _, o := range []pdf.ImageOptions{{}, {Gray: true, JPEGQuality: 50, MaxWidth: 4, MaxHeight: 4}} {
			d := pdf.New()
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
