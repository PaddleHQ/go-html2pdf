package font

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// truncatedCmap4 is a format 4 subtable cut off after startCode, with a
// declared length of 20.
func truncatedCmap4() []byte {
	return []byte{
		0, 4, 0, 20, 0, 0, // format 4, length 20, language
		0, 2, 0, 2, 0, 0, 0, 0, // segCountX2 2, searchRange, entrySelector, rangeShift
		0xFF, 0xFF, // endCode[0]
		0, 0, // reservedPad
		0, 0x20, // startCode[0]
	}
}

// cmapWithSubtable wraps one subtable in a cmap table with a single
// platform 3, encoding 1 record.
func cmapWithSubtable(sub []byte) []byte {
	return append([]byte{
		0, 0, 0, 1, // version, numTables
		0, 3, 0, 1, 0, 0, 0, 12, // platform, encoding, offset
	}, sub...)
}

func TestCmap4TruncatedIsMissing(t *testing.T) {
	assert.Equal(t, uint16(0), cmap4Lookup(truncatedCmap4(), 0, 'A'))
}

func TestCmapSubtableBoundedByDeclaredLength(t *testing.T) {
	// The bytes after the declared subtable would read as idDelta and
	// idRangeOffset, mapping every character to glyph = code.
	table := cmapWithSubtable(append(truncatedCmap4(), make([]byte, 16)...))
	tt := &ttFont{cmap: table, numGlyphs: 1000}
	tt.pickCmap()
	require.Equal(t, 4, tt.cmapFormat)
	assert.Len(t, tt.cmap, 20)
	assert.Equal(t, uint16(0), tt.lookup('A'))
}

func TestCmapSubtableOverrunRejected(t *testing.T) {
	sub := truncatedCmap4()
	sub[3] = 200
	tt := &ttFont{cmap: cmapWithSubtable(sub), numGlyphs: 1000}
	tt.pickCmap()
	assert.Equal(t, 0, tt.cmapFormat)
	assert.Nil(t, tt.cmap)
	assert.Equal(t, uint16(0), tt.lookup('A'))
}

func TestCmap12TruncatedIsMissing(t *testing.T) {
	b := []byte{
		0, 12, 0, 0, 0, 0, 0, 28, 0, 0, 0, 0, // format, length, language
		0, 0, 0, 2, // two groups declared, none present
	}
	assert.Equal(t, uint16(0), cmap12Lookup(b, 0, 'A'))
}

func TestReaderStickyError(t *testing.T) {
	r := newReader([]byte{0x12, 0x34, 0x56})
	assert.Equal(t, uint16(0x1234), r.u16())
	require.NoError(t, r.err())
	assert.Equal(t, uint16(0), r.u16())
	assert.Equal(t, uint32(0), r.u32())
	require.ErrorIs(t, r.err(), errTruncated)
	assert.Equal(t, int16(0), r.i16())
}

func TestParseHeadersRejectShortTables(t *testing.T) {
	_, err := parseHead(make([]byte, 53))
	require.ErrorIs(t, err, errTruncated)
	_, err = parseHead(make([]byte, 54))
	require.NoError(t, err)
	_, err = parseHhea(make([]byte, 35))
	require.ErrorIs(t, err, errTruncated)
	_, err = parseHhea(make([]byte, 36))
	require.NoError(t, err)
	_, err = parseMaxp(make([]byte, 5))
	require.ErrorIs(t, err, errTruncated)
	_, err = parseMaxp(make([]byte, 6))
	require.NoError(t, err)
	_, err = parsePost(make([]byte, 11))
	require.ErrorIs(t, err, errTruncated)
	_, err = parsePost(make([]byte, 12))
	require.NoError(t, err)
}

func TestParseHeadFields(t *testing.T) {
	b := make([]byte, 54)
	b[18], b[19] = 0x08, 0x00 // unitsPerEm 2048
	b[36], b[37] = 0xFF, 0xFE // xMin -2
	b[43] = 9                 // yMax
	b[51] = 1                 // indexToLocFormat
	h, err := parseHead(b)
	require.NoError(t, err)
	assert.Equal(t, uint16(2048), h.unitsPerEm)
	assert.Equal(t, [4]int16{-2, 0, 0, 9}, h.bbox)
	assert.Equal(t, int16(1), h.locFormat)
	assert.Equal(t, uint16(0), h.macStyle)
}

func TestParseOS2Style(t *testing.T) {
	assert.False(t, parseOS2(make([]byte, 63)).hasStyle)

	b := make([]byte, 64)
	b[5], b[7], b[63] = 0x58, 5, 0x01 // weight 600+, width 5, fsSelection italic
	b[4] = 0x02
	o := parseOS2(b)
	assert.True(t, o.hasStyle)
	assert.Equal(t, uint16(0x258), o.weightClass)
	assert.Equal(t, uint16(5), o.widthClass)
	assert.Equal(t, uint16(1), o.fsSelection)
	assert.False(t, o.hasWin)
}

func TestParseOS2Lengths(t *testing.T) {
	assert.False(t, parseOS2(nil).hasWin)
	assert.False(t, parseOS2(make([]byte, 77)).hasWin)

	b := make([]byte, 78)
	b[75], b[77] = 7, 3
	o := parseOS2(b)
	assert.True(t, o.hasWin)
	assert.Equal(t, uint16(7), o.winAscent)
	assert.Equal(t, uint16(3), o.winDescent)
	assert.False(t, o.hasHeights)

	b = make([]byte, 90)
	b[1] = 1
	assert.False(t, parseOS2(b).hasHeights, "version 1 has no x-height")
	b[1] = 2
	b[87], b[89] = 5, 6
	o = parseOS2(b)
	assert.True(t, o.hasHeights)
	assert.Equal(t, int16(5), o.xHeight)
	assert.Equal(t, int16(6), o.capHeight)
}

func TestIsFont(t *testing.T) {
	for _, file := range []string{"rich.woff2", "rich.woff", "synth-cff.otf", "synth-kern.otf"} {
		data, err := os.ReadFile("testdata/" + file)
		require.NoError(t, err)
		assert.True(t, IsFont(data), file)
	}
	for _, data := range []string{"", "OTT", "<html>", "\x00\x01\x00"} {
		assert.False(t, IsFont([]byte(data)), "%q", data)
	}
	assert.True(t, IsFont([]byte("true")), "Apple TrueType signature")
	assert.True(t, IsFont([]byte("ttcf")), "collection signature")
}
