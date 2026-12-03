package font

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStandard(t *testing.T) {
	names := []string{
		"Helvetica", "Helvetica-Bold", "Helvetica-Oblique", "Helvetica-BoldOblique",
		"Times-Roman", "Times-Bold", "Times-Italic", "Times-BoldItalic",
		"Courier", "Courier-Bold", "Courier-Oblique", "Courier-BoldOblique",
	}
	for _, n := range names {
		f := Standard(n)
		require.NotNil(t, f, "Standard(%q)", n)
		assert.True(t, f.IsStandard(), "%s: bad standard face", n)
		assert.Equal(t, n, f.PostScriptName(), "%s: bad standard face", n)
		assert.Equal(t, uint16(0), f.GlyphID('A'), "%s: bad standard face", n)
		assert.Positive(t, f.Ascent(), "%s: bad metrics", n)
		assert.Positive(t, f.Descent(), "%s: bad metrics", n)
		assert.Positive(t, f.XHeight(), "%s: bad metrics", n)
		assert.Positive(t, f.CapHeight(), "%s: bad metrics", n)
		assert.Positive(t, f.UnderlineThickness(), "%s: bad metrics", n)
	}
	assert.Nil(t, Standard("Arial"), "unknown standard font returned")
	assert.Nil(t, Standard(""), "unknown standard font returned")
	checks := []struct {
		font string
		r    rune
		w    float64
	}{
		{"Helvetica", 'A', 667},
		{"Helvetica", 'W', 944},
		{"Helvetica", 'i', 222},
		{"Helvetica", ' ', 278},
		{"Helvetica", '@', 1015},
		{"Helvetica", 0x20AC, 556},
		{"Helvetica", 0xE9, 556},
		{"Helvetica", 0x2014, 1000},
		{"Helvetica", '\'', 191},
		{"Helvetica", '`', 333},
		{"Helvetica", 0x4E2D, 556}, // missing => '?'
		{"Helvetica-Oblique", 'W', 944},
		{"Helvetica-Bold", 'a', 556},
		{"Helvetica-Bold", 'b', 611},
		{"Helvetica-BoldOblique", 'b', 611},
		{"Times-Roman", 'A', 722},
		{"Times-Roman", 'a', 444},
		{"Times-Roman", 'M', 889},
		{"Times-Roman", ' ', 250},
		{"Times-Bold", 'a', 500},
		{"Times-Italic", 'A', 611},
		{"Times-BoldItalic", 'A', 667},
		{"Courier", 'i', 600},
		{"Courier-BoldOblique", 0x2122, 600},
	}
	for _, c := range checks {
		assert.InDelta(t, c.w, Standard(c.font).Advance(c.r), 1e-9, "%s Advance(%q)", c.font, c.r)
	}
	h := Standard("Helvetica")
	assert.InDelta(t, 905, h.Ascent(), 1e-9, "Helvetica line ascent")
	assert.InDelta(t, 212, h.Descent(), 1e-9, "Helvetica line descent")
	assert.InDelta(t, 33, h.LineGap(), 1e-9, "Helvetica line gap")
	assert.InDelta(t, 718, h.std.afmAscent, 1e-9, "Helvetica AFM ascent")
	assert.InDelta(t, 207, h.std.afmDescent, 1e-9, "Helvetica AFM descent")
	assert.InDelta(t, 718, h.CapHeight(), 1e-9, "Helvetica AFM cap height")
	assert.InDelta(t, 523, h.XHeight(), 1e-9, "Helvetica AFM x-height")
	assert.InDelta(t, 100, h.UnderlinePosition(), 1e-9, "Helvetica AFM underline position")
	assert.InDelta(t, 50, h.UnderlineThickness(), 1e-9, "Helvetica AFM underline thickness")
	assert.True(t, Standard("Times-Italic").Italic(), "style flags wrong")
	assert.True(t, Standard("Courier-Bold").Bold(), "style flags wrong")
	assert.InDelta(t, -15.5, Standard("Times-Italic").ItalicAngle(), 1e-9, "style flags wrong")
}

func TestStandardLineMetrics(t *testing.T) {
	for _, c := range []struct {
		family                string
		ascent, descent, line float64
	}{
		{"Helvetica", 905, 212, 33},
		{"Times", 891, 216, 42},
		{"Courier", 833, 300, 0},
	} {
		n := 0
		for _, s := range stdFonts {
			if s.family != c.family {
				continue
			}
			n++
			f := Standard(s.name)
			assert.InDelta(t, c.ascent, f.Ascent(), 1e-9, "%s Ascent", s.name)
			assert.InDelta(t, c.descent, f.Descent(), 1e-9, "%s Descent", s.name)
			assert.InDelta(t, c.line, f.LineGap(), 1e-9, "%s LineGap", s.name)
		}
		assert.Equal(t, 4, n, "%s faces", c.family)
	}
}

func TestUnloadedFace(t *testing.T) {
	f := &Face{src: &source{}}
	assert.Nil(t, f.load())
	assert.InDelta(t, unloaded.ascent, f.Ascent(), 1e-9)
	assert.InDelta(t, unloaded.descent, f.Descent(), 1e-9)
	assert.InDelta(t, unloadedAdvance, f.GlyphAdvance(1), 1e-9)
	assert.Equal(t, unloaded.bbox, f.BBox())
	require.ErrorIs(t, f.src.err, ErrNoTrueTypeData)
}

func TestWinAnsi(t *testing.T) {
	for r, want := range map[rune]byte{'A': 'A', '~': '~', 0xA0: 0xA0, 0xFF: 0xFF, 0x20AC: 0x80, 0x2019: 0x92, 0x2122: 0x99, 0x0178: 0x9F} {
		b, ok := WinAnsi(r)
		assert.True(t, ok, "WinAnsi(%U)", r)
		assert.Equal(t, want, b, "WinAnsi(%U)", r)
	}
	for _, r := range []rune{0, '\n', 0x7F, 0x81, 0x9F, 0x100, 0x4E2D, 0x1F600, -1} {
		_, ok := WinAnsi(r)
		assert.False(t, ok, "WinAnsi(%U) should not be encodable", r)
		assert.False(t, Standard("Helvetica").Has(r), "Has(%U)", r)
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
