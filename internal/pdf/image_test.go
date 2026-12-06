package pdf_test

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"runtime"
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/pdf"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestImageLimits(t *testing.T) {
	// a PNG header declaring 16000x16000 pixels with no data behind it
	var b bytes.Buffer
	b.WriteString("\x89PNG\r\n\x1a\n")
	chunk := func(typ string, data []byte) {
		b.Write(binary.BigEndian.AppendUint32(nil, uint32(len(data))))
		b.WriteString(typ)
		b.Write(data)
		b.Write(binary.BigEndian.AppendUint32(nil, crc32.ChecksumIEEE(append([]byte(typ), data...))))
	}
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:], 16000)
	binary.BigEndian.PutUint32(ihdr[4:], 16000)
	ihdr[8], ihdr[9] = 8, 6
	chunk("IHDR", ihdr)
	chunk("IEND", nil)

	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := pdf.New().AddImage(b.Bytes(), pdf.ImageOptions{})
	runtime.ReadMemStats(&after)
	assert.Error(t, err, "16000x16000 image accepted")
	mb := (after.TotalAlloc - before.TotalAlloc) >> 20
	assert.LessOrEqual(t, mb, uint64(16), "rejecting a huge image header allocated %d MB", mb)

	small := func(w, h int) []byte {
		var b bytes.Buffer
		require.NoError(t, png.Encode(&b, image.NewGray(image.Rect(0, 0, w, h))))
		return b.Bytes()
	}
	d := pdf.New()
	d.SetImageLimits(100, 0)
	_, err = d.AddImage(small(10, 11), pdf.ImageOptions{})
	assert.Error(t, err, "image above the per-image limit accepted")
	d = pdf.New()
	d.SetImageLimits(0, 250)
	_, err = d.AddImage(small(10, 10), pdf.ImageOptions{})
	require.NoError(t, err)
	_, err = d.AddImage(small(10, 10), pdf.ImageOptions{})
	assert.NoError(t, err, "the same image again should be cached, not decoded")
	_, err = d.AddImage(small(10, 11), pdf.ImageOptions{})
	require.NoError(t, err)
	_, err = d.AddImage(small(10, 12), pdf.ImageOptions{})
	assert.ErrorIs(t, err, pdf.ErrImageBudget)
	assert.True(t, d.ImageBudgetExceeded())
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
