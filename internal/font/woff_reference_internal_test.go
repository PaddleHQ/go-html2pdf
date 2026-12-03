package font

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// These vectors were worked out by hand from the WOFF2 specification and the
// reference decoder's formulas, not with this package's encoder.

func TestWOFF2TripletVectors(t *testing.T) {
	for _, tc := range []struct {
		flag   byte
		data   []byte
		dx, dy int
	}{
		{5, []byte{0x2A}, 0, 554},
		{0, []byte{0x09}, 0, -9},
		{15, []byte{0x03}, 515, 0},
		{20, []byte{0x00}, -1, -1},
		{30, []byte{0x5B}, -6, 44},
		{83, []byte{0xFF}, 64, 64},
		{84, []byte{0x00, 0x00}, -1, -1},
		{100, []byte{0x10, 0x07}, -273, -264},
		{119, []byte{0xFF, 0xFF}, 768, 768},
		{122, []byte{0x12, 0x34, 0x56}, -291, 1110},
		{126, []byte{0x01, 0x00, 0x00, 0x20}, -256, 32},
		{127, []byte{0xFF, 0xFF, 0xFF, 0xFF}, 65535, 65535},
	} {
		r := &woff2Reader{b: tc.data}
		dx, dy := tripletDecode(tc.flag, r)
		assert.Equal(t, tc.dx, dx, "flag %d: dx", tc.flag)
		assert.Equal(t, tc.dy, dy, "flag %d: dy", tc.flag)
		assert.NoError(t, r.err, "flag %d", tc.flag)
		assert.Equal(t, len(tc.data), r.pos, "flag %d: bytes consumed", tc.flag)
	}
}

// referenceGlyf is a transformed glyf table of two glyphs written out by
// hand: a simple glyph of one contour and seven points whose coordinates
// use every triplet size, then a composite glyph with instructions and an
// explicit bounding box.
func referenceGlyf() []byte {
	nContours := be(1, -1)
	nPoints := []byte{7}
	flags := []byte{0x05, 0x9E, 100, 122, 126, 15, 0} // 0x9E: index 30, off-curve
	glyphs := []byte{
		0x2A, 0x5B, 0x10, 0x07, 0x12, 0x34, 0x56, 0x01, 0x00, 0x00, 0x20, 0x03, 0x09,
		0x00, // glyph 0: instruction length
		0x02, // glyph 1: instruction length
	}
	composites := []byte{0x01, 0x02, 0x00, 0x00, 0x05, 0xFD} // glyph 0 at x 5, y -3, with instructions
	bboxes := append([]byte{0x40, 0, 0, 0}, be(-821, 331, 5, 1473)...)
	instrs := []byte{0xB0, 0x01}
	b := be(0, 0, 2, 1, uint32(len(nContours)), uint32(len(nPoints)), uint32(len(flags)), uint32(len(glyphs)),
		uint32(len(composites)), uint32(len(bboxes)), uint32(len(instrs)))
	for _, s := range [][]byte{nContours, nPoints, flags, glyphs, composites, bboxes, instrs} {
		b = append(b, s...)
	}
	return b
}

func TestWOFF2GlyfReference(t *testing.T) {
	glyf, loca, err := reconstructGlyf(referenceGlyf(), maxDecodedFont)
	require.NoError(t, err)
	require.Len(t, loca, 12, "long loca of two glyphs")
	g0 := glyf[u32(loca, 0):u32(loca, 4)]
	g1 := glyf[u32(loca, 4):u32(loca, 8)]

	o := parseOutline(t, g0)
	assert.Equal(t, 1, o.NContours)
	assert.Equal(t, [4]int{-826, 334, 0, 1476}, o.BBox, "bbox computed from the points")
	assert.Equal(t, []int{6}, o.Ends)
	assert.Empty(t, o.Instr)
	assert.Equal(t, []bool{true, false, true, true, true, true, true}, o.On)
	assert.Equal(t, []int{0, -6, -279, -570, -826, -311, -311}, o.X)
	assert.Equal(t, []int{554, 598, 334, 1444, 1476, 1476, 1467}, o.Y)

	want := []byte{
		0xFF, 0xFF, 0xFC, 0xCB, 0x01, 0x4B, 0x00, 0x05, 0x05, 0xC1, // composite header and bbox
		0x01, 0x02, 0x00, 0x00, 0x05, 0xFD, // component, copied
		0x00, 0x02, 0xB0, 0x01, // instruction length and instructions
	}
	assert.Equal(t, want, g1, "composite glyph")
}

func TestWOFF2HmtxReference(t *testing.T) {
	glyf, loca, err := reconstructGlyf(referenceGlyf(), maxDecodedFont)
	require.NoError(t, err)
	head, maxp := headTable{locFormat: 1}, maxpTable{numGlyphs: 2}

	// Flags 1: the left side bearings of the glyphs with a metric are xMin.
	got, err := reconstructHmtx([]byte{0x01, 0x02, 0x58, 0x02, 0xBC}, glyf, loca, head, hheaTable{numHMetrics: 2}, maxp)
	require.NoError(t, err)
	assert.Equal(t, be(600, -826, 700, -821), got)

	// Flags 3: also the bare left side bearings after the last metric.
	got, err = reconstructHmtx([]byte{0x03, 0x02, 0x58}, glyf, loca, head, hheaTable{numHMetrics: 1}, maxp)
	require.NoError(t, err)
	assert.Equal(t, be(600, -826, -821), got)

	// Flags 0 and bits above 1 are not valid.
	for _, flags := range []byte{0, 4} {
		_, err = reconstructHmtx([]byte{flags, 0x02, 0x58}, glyf, loca, head, hheaTable{numHMetrics: 1}, maxp)
		assert.ErrorIs(t, err, errWOFF2, "flags %d", flags)
	}
}

// A file a few bytes long that declares a huge table is refused before
// anything is decompressed.
func TestWOFF2CompressionRatio(t *testing.T) {
	const n = 50 << 20
	body := append([]byte{63}, "zzzz"...)
	body = append(body, base128(n)...)
	comp := make([]byte, 10)
	body = append(body, comp...)
	for (48+len(body))%4 != 0 {
		body = append(body, 0)
	}
	hdr := be("wOF2", uint32(0x00010000), uint32(48+len(body)), 1, 0, uint32(n+28),
		uint32(len(comp)), 1, 0, uint32(0), uint32(0), uint32(0), uint32(0), uint32(0))
	_, err := unwrapFont(append(hdr, body...))
	assert.ErrorIs(t, err, errLarge)
}

// Fonts the package writes carry the checksums sfnt readers check.
func TestAssembledFontsHaveValidChecksums(t *testing.T) {
	checkSFNT(t, testFont(4, "Sum", false, false))
	checkSFNT(t, cffFont())
	for _, name := range []string{"testdata/synth-cff.otf", "testdata/synth-cid.otf"} {
		b, err := os.ReadFile(name)
		require.NoError(t, err)
		checkSFNT(t, b)
	}

	// A head table handed in with a stale checkSumAdjustment is zeroed first.
	head := make([]byte, 54)
	put32(head, 8, 0xDEADBEEF)
	put16(head, 18, 1000)
	checkSFNT(t, assembleSFNT(0x00010000, []sfntTable{{tagHead, head}, {tagMaxp, make([]byte, 6)}}))

	c := NewEmptyCollection()
	require.NoError(t, c.AddData(testFont(4, "Sum", false, false), "", false, false))
	prog, err := c.Match([]string{"Sum"}, false, false).Subset([]uint16{1})
	require.NoError(t, err)
	checkSFNT(t, prog.Data)
}
