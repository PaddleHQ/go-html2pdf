package font

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestWinAnsi(t *testing.T) {
	for r, want := range map[rune]byte{'A': 'A', '~': '~', 0xA0: 0xA0, 0xFF: 0xFF, 0x20AC: 0x80, 0x2019: 0x92, 0x2122: 0x99, 0x0178: 0x9F} {
		b, ok := WinAnsi(r)
		assert.True(t, ok, "WinAnsi(%U)", r)
		assert.Equal(t, want, b, "WinAnsi(%U)", r)
	}
	for _, r := range []rune{0, '\n', 0x7F, 0x81, 0x9F, 0x100, 0x4E2D, 0x1F600, -1} {
		_, ok := WinAnsi(r)
		assert.False(t, ok, "WinAnsi(%U) should not be encodable", r)
	}
	n := 0
	for r := range rune(0x3000) {
		if _, ok := WinAnsi(r); ok {
			n++
		}
	}
	assert.Equal(t, 95+96+27, n, "encodable runes")
}

func TestStandardWidthsPinned(t *testing.T) {
	h := sha256.New()
	for _, w := range []*[224]uint16{
		&widthsHelvetica, &widthsHelveticaBold, &widthsTimesRoman, &widthsTimesBold,
		&widthsTimesItalic, &widthsTimesBoldItalic, &widthsCourier,
	} {
		assert.NoError(t, binary.Write(h, binary.LittleEndian, w))
	}
	assert.Equal(t, "5690eadfb45f6a1b911328c39640d3e9f3655f8e6993643d5c47a8e6e86eea58", hex.EncodeToString(h.Sum(nil)))
}

// TestStandardMetricsAFM spot-checks values against the AFM files.
func TestStandardMetricsAFM(t *testing.T) {
	byName := map[string]*stdFont{}
	for _, f := range stdFonts {
		byName[f.name] = f
	}
	assert.Equal(t, uint16(667), byName["Helvetica"].widths['A'-32], "Helvetica A")
	assert.Equal(t, uint16(889), byName["Times-Roman"].widths['M'-32], "Times-Roman M")
	assert.Equal(t, uint16(600), byName["Courier-Bold"].widths['W'-32], "Courier-Bold W")
	assert.InDelta(t, 439, byName["Courier-Bold"].xHeight, 0, "Courier-Bold XHeight")
	assert.InDelta(t, 662, byName["Times-Roman"].capHeight, 0, "Times-Roman CapHeight")
	assert.InDelta(t, -15.5, byName["Times-Italic"].italicAngle, 0, "Times-Italic ItalicAngle")
}
