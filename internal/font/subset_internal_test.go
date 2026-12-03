package font

import (
	"bytes"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ampFont builds a font whose long loca points every odd glyph at the whole
// glyf table: one composite that lists the even glyphs as its components.
func ampFont(t *testing.T, nGlyphs int) []byte {
	t.Helper()
	base := testFont(4, "Amp", false, false)
	r := bytes.NewReader(base)
	dir, err := readDir(r, 0)
	require.NoError(t, err)
	tables := map[string][]byte{}
	for tag := range dir {
		tables[tag] = dir.read(r, tag)
	}
	comp := be(-1, 0, 0, 500, 700)
	for g := 2; g < nGlyphs; g += 2 {
		comp = append(comp, be(0x0020, g, 0)...)
	}
	comp = append(comp, be(0, 0, 0)...)
	for len(comp) < 64<<10 {
		comp = append(comp, 0)
	}
	loca := make([]byte, 4*(nGlyphs+1))
	for i := 1; i <= nGlyphs; i += 2 {
		put32(loca, 4*i, uint32(len(comp)))
	}
	head := append([]byte(nil), tables[tagHead]...)
	put16(head, 50, 1)
	maxp := append([]byte(nil), tables[tagMaxp]...)
	put16(maxp, 4, uint16(nGlyphs))
	hhea := append([]byte(nil), tables[tagHhea]...)
	put16(hhea, 34, 1)
	tables[tagHead], tables[tagMaxp], tables[tagHhea] = head, maxp, hhea
	tables[tagHmtx] = make([]byte, 4+2*(nGlyphs-1))
	tables[tagGlyf], tables[tagLoca] = comp, loca
	return buildSFNT(tables)
}

func TestSubsetLocaAmplificationIsBounded(t *testing.T) {
	data := ampFont(t, 4001)
	c := NewEmptyCollection()
	require.NoError(t, c.AddData(data, "", 400, false))
	f := c.Match([]string{"Amp"}, 400, false)
	prog, err := f.Subset([]uint16{2})
	require.NoError(t, err)
	assert.LessOrEqual(t, len(prog.Data), 4*len(data), "subset of a %d-byte font is %d bytes", len(data), len(prog.Data))
}

// A face that loads must also subset: hhea may list more metrics than maxp
// has glyphs, which loading clamps.
func TestSubsetAcceptsWhatLoadAccepts(t *testing.T) {
	data := testFont(4, "Clamp", false, false)
	dir, err := readDir(bytes.NewReader(data), 0)
	require.NoError(t, err)
	maxp := int(dir[tagMaxp].offset)
	put16(data, maxp+4, u16(data, maxp+4)-1)

	c := NewEmptyCollection()
	require.NoError(t, c.AddData(data, "", 400, false))
	f := c.Match([]string{"Clamp"}, 400, false)
	require.Equal(t, "Clamp", f.Family())
	_, err = f.Subset([]uint16{f.GlyphID('A')})
	require.NoError(t, err)
}

// gidList returns the glyph ids of a set, in order.
func gidList(used map[uint16]bool) []uint16 {
	gids := make([]uint16, 0, len(used))
	for g, ok := range used {
		if ok {
			gids = append(gids, g)
		}
	}
	slices.Sort(gids)
	return gids
}

func TestNormalizeGlyphs(t *testing.T) {
	assert.Equal(t, []int{0, 1, 3, 4}, normalizeGlyphs([]uint16{4, 3, 4, 1, 3, 99}, 5))
	assert.Equal(t, []int{0}, normalizeGlyphs(nil, 5))
	assert.Equal(t, []int{0, 2}, normalizeGlyphs([]uint16{0, 2, 0}, 5))
}

func TestStandardFaceHasNoProgram(t *testing.T) {
	_, err := Standard("Helvetica").Subset([]uint16{1})
	require.ErrorIs(t, err, errStandardSubset)
	assert.Equal(t, OutlineTrueType, Standard("Helvetica").Outlines())
}
