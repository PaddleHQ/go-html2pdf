package font

import (
	"bytes"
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
	require.NoError(t, c.AddData(data, "", false, false))
	f := c.Match([]string{"Amp"}, false, false)
	sub, err := f.Subset(map[uint16]bool{2: true})
	require.NoError(t, err)
	assert.LessOrEqual(t, len(sub), 4*len(data), "subset of a %d-byte font is %d bytes", len(data), len(sub))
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
	require.NoError(t, c.AddData(data, "", false, false))
	f := c.Match([]string{"Clamp"}, false, false)
	require.Equal(t, "Clamp", f.Family())
	_, err = f.Subset(map[uint16]bool{f.GlyphID('A'): true})
	require.NoError(t, err)
}
