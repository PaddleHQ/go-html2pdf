package pdf_test

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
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
