package font

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	arialPath     = "/System/Library/Fonts/Supplemental/Arial.ttf"
	arialBoldPath = "/System/Library/Fonts/Supplemental/Arial Bold.ttf"
	timesPath     = "/System/Library/Fonts/Supplemental/Times New Roman.ttf"
	helveticaTTC  = "/System/Library/Fonts/Helvetica.ttc"
)

func needFile(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); err != nil {
		t.Skipf("font %s not available", path)
	}
}

// be assembles big-endian binary data from uint16/int16/uint32/string/[]byte
// values.
func be(vals ...any) []byte {
	var b []byte
	for _, v := range vals {
		switch v := v.(type) {
		case uint16:
			b = append(b, byte(v>>8), byte(v))
		case int16:
			b = append(b, byte(uint16(v)>>8), byte(v))
		case int:
			b = append(b, byte(uint16(v)>>8), byte(v))
		case uint32:
			b = append(b, byte(v>>24), byte(v>>16), byte(v>>8), byte(v))
		case string:
			b = append(b, v...)
		case []byte:
			b = append(b, v...)
		default:
			panic("be: unsupported type")
		}
	}
	return b
}

// testFont builds a tiny but complete TrueType font: glyph 1 ('A') is a
// triangle, glyph 2 ('B', and U+1F600 with a format 12 cmap) is a composite
// referencing glyph 1, glyph 3 ('C') is another triangle and glyph 4 ('D') is
// empty. Advances are 500, 600, 700, 800 and 800 font units at 1000 upem.
func testFont(cmapFormat int, family string, bold, italic bool) []byte {
	tri := be(1, 0, 0, 500, 700, 2, 0, []byte{1, 1, 1}, 0, 500, -250, 0, 0, 700) // 28 bytes
	comp := be(-1, 0, 0, 500, 700, 3, 1, 10, 20)                                 // 18 bytes
	pad := func(b []byte) []byte {
		for len(b)%4 != 0 {
			b = append(b, 0)
		}
		return b
	}
	glyphs := [][]byte{tri, tri, comp, tri, nil}
	glyf := make([]byte, 0, 32*len(glyphs))
	offs := make([]int, 1, 1+len(glyphs))
	for _, g := range glyphs {
		glyf = append(glyf, pad(g)...)
		offs = append(offs, len(glyf))
	}
	loca := make([]byte, 0, 2*len(offs))
	for _, o := range offs {
		loca = append(loca, be(o/2)...)
	}

	macStyle, fsSel, weight := 0, 0x40, 400
	sub := "Regular"
	if bold {
		macStyle, fsSel, weight, sub = 1, 0x20, 700, "Bold"
	}
	if italic {
		macStyle |= 2
		fsSel = fsSel&^0x40 | 1
		sub += " Italic"
	}

	head := be(uint32(0x00010000), uint32(0), uint32(0), uint32(0x5F0F3CF5), 0, 1000,
		uint32(0), uint32(0), uint32(0), uint32(0), -10, -200, 900, 800, macStyle, 8, 2, 0, 0)
	hhea := be(uint32(0x00010000), 800, -200, 90, 800, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0, 4)
	maxp := be(uint32(0x00010000), 5, make([]byte, 26))
	hmtx := be(500, 0, 600, 0, 700, 0, 800, 0, 0)
	os2 := make([]byte, 96)
	put16(os2, 0, 2)
	put16(os2, 4, uint16(weight))
	put16(os2, 6, 5)
	put16(os2, 62, uint16(fsSel))
	put16(os2, 74, 800)
	put16(os2, 76, 200)
	put16(os2, 86, 480)
	put16(os2, 88, 690)
	post := be(uint32(0x00030000), uint32(0), -120, 60, make([]byte, 20))
	if italic {
		v := int32(-12 * 65536)
		put32(post, 4, uint32(v))
	}

	var cmapSub []byte
	plat, enc := 3, 1
	switch cmapFormat {
	case 4:
		cmapSub = be(4, 32, 0, 4, 4, 1, 0,
			0x44, 0xFFFF, 0, 0x41, 0xFFFF, 1-0x41, 1, 0, 0)
	case 6:
		cmapSub = be(6, 18, 0, 0x41, 4, 1, 2, 3, 4)
		plat, enc = 0, 3
	case 12:
		cmapSub = be(12, 0, uint32(40), uint32(0), uint32(2),
			uint32(0x41), uint32(0x44), uint32(1),
			uint32(0x1F600), uint32(0x1F600), uint32(2))
		enc = 10
	}
	cmap := be(0, 1, plat, enc, uint32(12), cmapSub)

	var nameRecs, nameStr []byte
	addName := func(id int, s string) {
		u := make([]byte, 0, 2*len(s))
		for _, r := range s {
			u = append(u, 0, byte(r))
		}
		nameRecs = append(nameRecs, be(3, 1, 0x409, id, len(u), len(nameStr))...)
		nameStr = append(nameStr, u...)
	}
	addName(1, family)
	addName(2, sub)
	addName(6, family+"-"+sub)
	name := be(0, 3, 6+len(nameRecs), nameRecs, nameStr)

	return buildSFNT(map[string][]byte{
		"head": head, "hhea": hhea, "maxp": maxp, "hmtx": hmtx, "OS/2": os2, "post": post,
		"cmap": cmap, "name": name, "glyf": glyf, "loca": loca, tagCvt: {0, 1, 0, 2},
	})
}

func TestSyntheticFont(t *testing.T) {
	for _, format := range []int{4, 6, 12} {
		c := NewEmptyCollection()
		require.NoError(t, c.AddData(testFont(format, "Testy", false, false), "", 400, false), "format %d", format)
		f := c.Match([]string{"TESTY"}, 400, false)
		require.False(t, f.IsStandard(), "format %d: wrong face", format)
		require.Equal(t, "Testy", f.Family(), "format %d: wrong face", format)
		require.Equal(t, "Testy-Regular", f.PostScriptName(), "format %d: wrong face", format)
		require.False(t, f.Bold(), "format %d: wrong face", format)
		require.False(t, f.Italic(), "format %d: wrong face", format)
		for i, r := range "ABCD" {
			assert.Equal(t, uint16(i+1), f.GlyphID(r), "format %d: GlyphID(%q)", format, r)
		}
		for r, want := range map[rune]float64{'A': 600, 'B': 700, 'C': 800, 'D': 800, 'z': 500} {
			assert.InDelta(t, want, f.Advance(r), 1e-9, "format %d: Advance(%q)", format, r)
		}
		assert.False(t, f.Has('@'), "format %d: Has is wrong", format)
		assert.False(t, f.Has('E'), "format %d: Has is wrong", format)
		assert.False(t, f.Has(0xFFFF), "format %d: Has is wrong", format)
		assert.False(t, f.Has(-1), "format %d: Has is wrong", format)
		assert.True(t, f.Has('A'), "format %d: Has is wrong", format)
		assert.Equal(t, format == 12, f.Has(0x1F600), "format %d: Has(U+1F600)", format)
		assert.InDelta(t, 800, f.Ascent(), 1e-9, "format %d: ascent", format)
		assert.InDelta(t, 200, f.Descent(), 1e-9, "format %d: descent", format)
		assert.InDelta(t, 90, f.LineGap(), 1e-9, "format %d: line gap", format)
		assert.InDelta(t, 480, f.XHeight(), 1e-9, "format %d: x-height", format)
		assert.InDelta(t, 690, f.CapHeight(), 1e-9, "format %d: cap height", format)
		assert.InDelta(t, 120, f.UnderlinePosition(), 1e-9, "underline position")
		assert.InDelta(t, 60, f.UnderlineThickness(), 1e-9, "underline thickness")
		assert.Equal(t, [4]float64{-10, -200, 900, 800}, f.BBox(), "bbox")
	}
}

func TestSyntheticStyles(t *testing.T) {
	c := NewEmptyCollection()
	for _, st := range [][2]bool{{false, false}, {true, false}, {false, true}, {true, true}} {
		require.NoError(t, c.AddData(testFont(4, "Testy", st[0], st[1]), "", 400, false))
	}
	for _, st := range [][2]bool{{false, false}, {true, false}, {false, true}, {true, true}} {
		f := c.Match([]string{"nope", "testy"}, boldWeight(st[0]), st[1])
		assert.Equal(t, st[0], f.Bold(), "Match(%v) = %s", st, f.PostScriptName())
		assert.Equal(t, st[1], f.Italic(), "Match(%v) = %s", st, f.PostScriptName())
		assert.Equal(t, "Testy", f.Family(), "Match(%v) = %s", st, f.PostScriptName())
		if st[1] {
			assert.InDelta(t, -12, f.ItalicAngle(), 1e-9, "italic angle")
		}
		assert.Same(t, f, c.Fallback('A', boldWeight(st[0]), st[1]), "Fallback(%v)", st)
	}
	// Explicit family and style override the font's own.
	require.NoError(t, c.AddData(testFont(4, "Other", false, false), "Custom", 700, false))
	f := c.Match([]string{"custom"}, 400, false)
	assert.Equal(t, "Custom", f.Family(), "override")
	assert.True(t, f.Bold(), "override")
	// Nothing in the list matches: default to whatever sans-serif exists,
	// which in an empty collection is the standard Helvetica.
	assert.Same(t, Standard("Helvetica"), c.Match([]string{"missing"}, 400, false))
	assert.Nil(t, c.Fallback(0x4E2D, 400, false), "Fallback found a CJK glyph in an empty collection")
	assert.Same(t, Standard("Helvetica-Bold"), c.Fallback(0x20AC, 700, false), "Fallback(€)")
	assert.Error(t, c.AddData([]byte("not a font at all"), "", 400, false), "AddData accepted garbage")
	assert.Error(t, c.AddData(buildSFNT(map[string][]byte{tagCFF: {1}, "head": make([]byte, 54)}), "", 400, false), "AddData accepted a font without glyf")
}

func TestSyntheticSubset(t *testing.T) {
	data := testFont(4, "Testy", false, false)
	c := NewEmptyCollection()
	require.NoError(t, c.AddData(data, "", 400, false))
	f := c.Match([]string{"Testy"}, 400, false)
	prog, err := f.Subset([]uint16{2}) // composite 'B' pulls in glyph 1
	require.NoError(t, err)
	assert.Equal(t, OutlineTrueType, prog.Format)
	checkSubset(t, f, prog.Data, []uint16{0, 1, 2}, []uint16{})
	prog, err = f.Subset([]uint16{4, 1, 99})
	require.NoError(t, err)
	checkSubset(t, f, prog.Data, []uint16{0, 1}, []uint16{2, 3, 4})
}

// checkSubset re-parses a subset and verifies structure, checksums, advances
// and which glyphs kept their outlines.
func checkSubset(t *testing.T, f *Face, sub []byte, kept, empty []uint16) {
	t.Helper()
	r := bytes.NewReader(sub)
	assert.Equal(t, uint32(0xB1B0AFBA), tableChecksum(sub), "whole-file checksum")
	dir, err := readDir(r, 0)
	require.NoError(t, err)
	for tag, rec := range dir {
		assert.True(t, rec.offset%4 == 0 && int(rec.offset+rec.length) <= len(sub), "table %q badly placed", tag)
	}
	require.True(t, dir.has("head", "hhea", "maxp", "hmtx", "loca", "glyf"), "tables missing: %v", dir)
	for tag := range dir {
		switch tag {
		case "head", "hhea", "maxp", "hmtx", "loca", "glyf":
		default:
			assert.Failf(t, "unexpected table", "unexpected table %q", tag)
		}
	}
	tt, err := loadTT(r, 0)
	require.NoError(t, err, "subset does not re-parse")
	head := dir.read(r, "head")
	loca := dir.read(r, "loca")
	require.Equal(t, int16(1), i16(head, 50), "loca format")
	require.Len(t, loca, 4*(tt.numGlyphs+1), "loca: %d bytes for %d glyphs", len(loca), tt.numGlyphs)
	assert.Equal(t, dir["glyf"].length, u32(loca, 4*tt.numGlyphs), "last loca entry does not match glyf length")
	size := func(g uint16) uint32 { return u32(loca, 4*int(g)+4) - u32(loca, 4*int(g)) }
	for _, g := range kept {
		require.Less(t, int(g), tt.numGlyphs, "glyph %d beyond subset glyph count", g)
		assert.InDelta(t, f.GlyphAdvance(g), tt.advance(g), 1e-9, "glyph %d advance", g)
	}
	for _, g := range empty {
		if int(g) < tt.numGlyphs {
			assert.Zero(t, size(g), "unused glyph %d kept %d bytes", g, size(g))
		}
	}
	if f.src.path == "" {
		assert.NotZero(t, size(0), ".notdef lost its outline")
	}
	assert.InDelta(t, f.Ascent(), tt.ascent, 1e-9, "ascent changed in subset")
	assert.InDelta(t, f.Descent(), tt.descent, 1e-9, "descent changed in subset")
	assert.Equal(t, f.BBox(), tt.bbox, "bbox changed in subset")
}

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
		_, err := f.Subset(nil)
		assert.Error(t, err, "%s: Subset should fail", n)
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
	require.ErrorIs(t, f.src.err, errNoTrueTypeData)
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

func TestEmptyCollectionStandardFallbacks(t *testing.T) {
	c := NewEmptyCollection()
	cases := []struct {
		families []string
		weight   int
		italic   bool
		want     string
	}{
		{nil, 400, false, "Helvetica"},
		{[]string{"Arial", "sans-serif"}, 700, false, "Helvetica-Bold"},
		{[]string{"Georgia", "serif"}, 400, false, "Times-Roman"},
		{[]string{"Times New Roman"}, 700, true, "Times-BoldItalic"},
		{[]string{"serif"}, 400, true, "Times-Italic"},
		{[]string{"Courier New", "monospace"}, 400, false, "Courier"},
		{[]string{"monospace"}, 700, true, "Courier-BoldOblique"},
		{[]string{"Comic Sans MS", "cursive"}, 400, true, "Helvetica-Oblique"},
		{[]string{"serif"}, 600, false, "Times-Bold"},
		{[]string{"serif"}, 500, false, "Times-Roman"},
	}
	for _, tc := range cases {
		assert.Equal(t, tc.want, c.Match(tc.families, tc.weight, tc.italic).PostScriptName(), "Match(%v, %d, %v)", tc.families, tc.weight, tc.italic)
	}
}

func TestArial(t *testing.T) {
	needFile(t, arialPath)
	c := NewEmptyCollection()
	require.NoError(t, c.AddFile(arialPath))
	f := c.Match([]string{"arial"}, 400, false)
	require.False(t, f.IsStandard(), "got %q / %q", f.Family(), f.PostScriptName())
	require.Equal(t, "Arial", f.Family(), "got %q / %q", f.Family(), f.PostScriptName())
	require.Equal(t, "ArialMT", f.PostScriptName(), "got %q / %q", f.Family(), f.PostScriptName())
	require.False(t, f.Bold(), "got %q / %q", f.Family(), f.PostScriptName())
	require.False(t, f.Italic(), "got %q / %q", f.Family(), f.PostScriptName())
	// Arial is metric-compatible with Helvetica.
	h := Standard("Helvetica")
	for _, r := range "AWi @abcxyz0123.,é" {
		assert.True(t, f.Has(r), "Arial lacks %q", r)
		assert.NotZero(t, f.GlyphID(r), "Arial lacks %q", r)
		assert.InDelta(t, h.Advance(r), f.Advance(r), 0.6, "Advance(%q)", r)
		assert.InDelta(t, f.GlyphAdvance(f.GlyphID(r)), f.Advance(r), 1e-9, "Advance and GlyphAdvance disagree for %q", r)
	}
	assert.True(t, f.Has(0x20AC), "cmap coverage wrong")
	assert.True(t, f.Has(0x416), "cmap coverage wrong")
	assert.False(t, f.Has(0x4E2D), "cmap coverage wrong")
	assert.Zero(t, f.GlyphID(0x4E2D), "cmap coverage wrong")
	assert.InDelta(t, f.GlyphAdvance(0), f.Advance(0x4E2D), 1e-9, "missing rune should have the .notdef advance")
	assert.NotZero(t, f.GlyphID(0xA0), "no glyph for NBSP")
	assert.InDelta(t, 905, f.Ascent(), 1, "line metrics")
	assert.InDelta(t, 212, f.Descent(), 1, "line metrics")
	assert.InDelta(t, 33, f.LineGap(), 1, "line metrics")
	assert.InDelta(t, 519, f.XHeight(), 2, "x-height")
	assert.InDelta(t, 716, f.CapHeight(), 2, "cap-height")
	assert.Positive(t, f.UnderlinePosition(), "underline position")
	assert.Positive(t, f.UnderlineThickness(), "underline thickness")
	assert.Zero(t, f.ItalicAngle(), "italic angle")
	bb := f.BBox()
	assert.Negative(t, bb[0], "bbox %v", bb)
	assert.Negative(t, bb[1], "bbox %v", bb)
	assert.GreaterOrEqual(t, bb[2], 1000.0, "bbox %v", bb)
	assert.GreaterOrEqual(t, bb[3], 900.0, "bbox %v", bb)

	// Aliases: Helvetica and Liberation Sans resolve to Arial when absent.
	for _, name := range []string{"Helvetica", "Liberation Sans", "Arimo", "sans-serif", "system-ui", "fantasy", "No Such Font"} {
		assert.Same(t, f, c.Match([]string{name}, 400, false), "Match(%q)", name)
	}
	// Only a regular face is present: other styles still resolve to it.
	assert.Same(t, f, c.Match([]string{"Arial"}, 700, true), "Match bold italic")
	assert.Same(t, f, c.Fallback(0x20AC, 700, false), "Fallback")

	needFile(t, arialBoldPath)
	require.NoError(t, c.AddFile(arialBoldPath))
	b := c.Match([]string{"Arial"}, 700, false)
	assert.True(t, b.Bold(), "bold match = %s", b.PostScriptName())
	assert.False(t, b.Italic(), "bold match = %s", b.PostScriptName())
	assert.Equal(t, "Arial", b.Family(), "bold match = %s", b.PostScriptName())
	assert.InDelta(t, 556, b.Advance('a'), 0.6, "Arial Bold advance of a")
	assert.InDelta(t, 611, b.Advance('b'), 0.6, "Arial Bold advance of b")
	assert.Same(t, f, c.Match([]string{"Arial"}, 400, true), "italic request should prefer the regular face over bold")
}

func TestTimesNewRoman(t *testing.T) {
	needFile(t, timesPath)
	c := NewEmptyCollection()
	require.NoError(t, c.AddFile(timesPath))
	f := c.Match([]string{"Times"}, 400, false) // alias
	require.Equal(t, "Times New Roman", f.Family())
	tr := Standard("Times-Roman")
	for _, r := range "AaM é€" {
		assert.True(t, f.Has(r), "Advance(%q)", r)
		assert.InDelta(t, tr.Advance(r), f.Advance(r), 0.6, "Advance(%q)", r)
	}
	assert.Same(t, f, c.Match([]string{"serif"}, 400, false), "serif")
	assert.Same(t, f, c.Match([]string{"Liberation Serif"}, 400, false), "alias")
}

func TestCollectionFile(t *testing.T) {
	needFile(t, helveticaTTC)
	faces, err := scanFile(helveticaTTC)
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(faces), 4, "only %d faces in Helvetica.ttc", len(faces))
	c := NewEmptyCollection()
	require.NoError(t, c.AddFile(helveticaTTC))
	for _, st := range [][2]bool{{false, false}, {true, false}, {false, true}, {true, true}} {
		f := c.Match([]string{"Helvetica"}, boldWeight(st[0]), st[1])
		assert.False(t, f.IsStandard(), "Match(Helvetica, %v) = %s (bold %v italic %v)", st, f.PostScriptName(), f.Bold(), f.Italic())
		assert.Equal(t, "Helvetica", f.Family(), "Match(Helvetica, %v) = %s (bold %v italic %v)", st, f.PostScriptName(), f.Bold(), f.Italic())
		assert.Equal(t, st[0], f.Bold(), "Match(Helvetica, %v) = %s (bold %v italic %v)", st, f.PostScriptName(), f.Bold(), f.Italic())
		assert.Equal(t, st[1], f.Italic(), "Match(Helvetica, %v) = %s (bold %v italic %v)", st, f.PostScriptName(), f.Bold(), f.Italic())
		assert.InDelta(t, Standard("Helvetica").Advance('A'), f.Advance('A'), 60, "%s: advance of A", f.PostScriptName())
		assert.True(t, f.Has(0xE9), "%s: lacks é", f.PostScriptName())
	}
	regular := c.Match([]string{"Helvetica"}, 400, false)
	assert.Equal(t, "Helvetica", regular.PostScriptName(), "regular")
	assert.InDelta(t, 667, regular.Advance('A'), 1, "regular: advance of A")
	// Arial aliases to Helvetica when absent.
	alias := c.Match([]string{"Arial"}, 700, false)
	assert.Equal(t, "Helvetica", alias.Family(), "alias = %s", alias.PostScriptName())
	assert.True(t, alias.Bold(), "alias = %s", alias.PostScriptName())
	// Subsetting a face inside a collection.
	f := c.Match([]string{"Helvetica"}, 700, false)
	used := map[uint16]bool{}
	for _, r := range "Héllo" {
		used[f.GlyphID(r)] = true
	}
	prog, err := f.Subset(gidList(used))
	require.NoError(t, err)
	kept := make([]uint16, 0, len(used))
	for g := range used {
		kept = append(kept, g)
	}
	checkSubset(t, f, prog.Data, kept, nil)
}

func TestSubsetArial(t *testing.T) {
	needFile(t, arialPath)
	c := NewEmptyCollection()
	require.NoError(t, c.AddFile(arialPath))
	f := c.Match([]string{"Arial"}, 400, false)
	used := map[uint16]bool{}
	const text = "Hello, Wörld é € Ж"
	kept := make([]uint16, 0, len(text))
	for _, r := range text {
		g := f.GlyphID(r)
		require.NotZero(t, g, "no glyph for %q", r)
		used[g] = true
		kept = append(kept, g)
	}
	prog, err := f.Subset(gidList(used))
	require.NoError(t, err)
	sub := prog.Data
	orig, _ := os.ReadFile(arialPath)
	assert.LessOrEqual(t, len(sub), len(orig)/4, "subset is %d bytes of %d", len(sub), len(orig))
	t.Logf("Arial subset: %d of %d bytes", len(sub), len(orig))
	empty := make([]uint16, 0, 4)
	for _, r := range "QZqz" {
		empty = append(empty, f.GlyphID(r))
	}
	checkSubset(t, f, sub, kept, empty)

	// Glyph data must be the original without its hinting, and composite
	// glyphs (é is one in Arial) must bring their components along.
	r := bytes.NewReader(sub)
	dir, _ := readDir(r, 0)
	odir, _ := readDir(bytes.NewReader(orig), 0)
	ohead := odir.read(bytes.NewReader(orig), "head")
	composites := 0
	for _, g := range kept {
		s, e := glyphRange(dir, r, 1, int(g))
		oStart, oEnd := glyphRange(odir, bytes.NewReader(orig), int(i16(ohead, 50)), int(g))
		got := dir.readRange(r, "glyf", s, e-s)
		want := odir.readRange(bytes.NewReader(orig), "glyf", oStart, oEnd-oStart)
		assert.Equal(t, bytes.TrimRight(stripHinting(want), "\x00"), bytes.TrimRight(got, "\x00"), "glyph %d differs from the original", g)
		if len(got) >= 10 && i16(got, 0) < 0 {
			composites++
			comp := u16(got, 12)
			cs, ce := glyphRange(dir, r, 1, int(comp))
			assert.Greater(t, ce, cs, "component %d of composite %d was dropped", comp, g)
		}
	}
	if composites == 0 {
		t.Log("no composite glyphs among the test characters")
	}

	// The subset can itself be loaded as a font.
	c2 := NewEmptyCollection()
	require.NoError(t, c2.AddData(sub, "Subset", 400, false))
	f2 := c2.Match([]string{"Subset"}, 400, false)
	for _, g := range kept {
		assert.InDelta(t, f.GlyphAdvance(g), f2.GlyphAdvance(g), 1e-9, "glyph %d: advance", g)
	}
}

func TestSystemCollection(t *testing.T) {
	sys := installedFonts()
	t.Logf("system scan: %d faces in %d families", len(sys.faces), len(sys.families))
	if len(sys.faces) == 0 {
		t.Skip("no system fonts found")
	}

	c := NewCollection()
	// Whatever is installed, generic families resolve to an embeddable font.
	for _, g := range []string{"sans-serif", "serif", "monospace", "system-ui", "cursive"} {
		f := c.Match([]string{g}, 400, false)
		require.NotNil(t, f, "Match(%s)", g)
		t.Logf("%-10s => %s (%s)", g, f.PostScriptName(), f.Family())
		if !f.IsStandard() {
			assert.True(t, f.Has('A'), "%s: unusable face %s", g, f.PostScriptName())
			assert.Positive(t, f.Advance('A'), "%s: unusable face %s", g, f.PostScriptName())
		}
	}
	if _, ok := sys.byFamily["arial"]; ok {
		for _, st := range [][2]bool{{false, false}, {true, false}, {false, true}, {true, true}} {
			f := c.Match([]string{"Nonexistent Font", "ARIAL", "serif"}, boldWeight(st[0]), st[1])
			assert.Equal(t, "Arial", f.Family(), "Match(Arial, %v) = %s", st, f.PostScriptName())
			assert.Equal(t, st[0], f.Bold(), "Match(Arial, %v) = %s", st, f.PostScriptName())
			assert.Equal(t, st[1], f.Italic(), "Match(Arial, %v) = %s", st, f.PostScriptName())
		}
		assert.Equal(t, "Arial-BoldItalicMT", c.Match([]string{"Arial"}, 700, true).PostScriptName(), "bold italic")
		// sans-serif asks for Helvetica, which Arial stands in for.
		assert.Contains(t, []string{"Helvetica", "Arial"}, c.Match([]string{"sans-serif"}, 400, false).Family(), "sans-serif")
		alias := c.Match([]string{"Liberation Sans"}, 700, false)
		assert.Contains(t, []string{"Arial", "Helvetica"}, alias.Family(), "alias = %s", alias.PostScriptName())
	}
	if _, ok := sys.byFamily["times new roman"]; ok {
		// serif asks for Times, which Times New Roman stands in for.
		f := c.Match([]string{"serif"}, 400, true)
		assert.Contains(t, []string{"Times", "Times New Roman"}, f.Family(), "serif italic = %s", f.PostScriptName())
		assert.True(t, f.Italic(), "serif italic = %s", f.PostScriptName())
		assert.False(t, f.Bold(), "serif italic = %s", f.PostScriptName())
	}
	if _, ok := sys.byFamily["courier new"]; ok {
		f := c.Match([]string{"monospace"}, 700, false)
		assert.Equal(t, "Courier New", f.Family(), "monospace bold = %s", f.PostScriptName())
		assert.True(t, f.Bold(), "monospace bold = %s", f.PostScriptName())
	}
	// Added fonts shadow system fonts of the same family.
	require.NoError(t, c.AddData(testFont(4, "Arial", false, false), "", 400, false))
	assert.Equal(t, "Arial-Regular", c.Match([]string{"Arial"}, 400, false).PostScriptName(), "added font did not shadow the system one")

	for _, r := range []rune{0x4E2D, 0x3042, 0x416, 0x2603} {
		start := time.Now()
		f := NewCollection().Fallback(r, 400, false)
		if f == nil {
			t.Logf("no system font covers %U", r)
			continue
		}
		t.Logf("Fallback(%U) => %s in %v", r, f.PostScriptName(), time.Since(start))
		assert.True(t, f.Has(r), "Fallback(%U) returned %s, which lacks it", r, f.PostScriptName())
		assert.NotZero(t, f.GlyphID(r), "Fallback(%U) returned %s, which lacks it", r, f.PostScriptName())
		assert.Positive(t, f.Advance(r), "Fallback(%U) returned %s, which lacks it", r, f.PostScriptName())
	}
	start := time.Now()
	if f := c.Fallback(0x10FFFD, 400, false); f != nil {
		t.Logf("private-use rune covered by %s", f.PostScriptName())
	}
	t.Logf("full fallback sweep (every system font loaded): %v", time.Since(start))
}

func TestScanIgnoresJunk(t *testing.T) {
	dir := t.TempDir()
	files := []struct {
		name string
		data []byte
	}{
		{"junk.ttf", []byte("this is not a font")},
		{"empty.ttc", nil},
		{"trunc.ttf", testFont(4, "Trunc", false, false)[:40]},
		{"readme.txt", []byte("hi")},
	}
	for _, f := range files {
		require.NoError(t, os.WriteFile(filepath.Join(dir, f.name), f.data, 0o644))
	}
	require.NoError(t, os.Mkdir(filepath.Join(dir, "sub"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "sub", "ok.TTF"), testFont(12, "Nested", true, true), 0o644))
	set := scanDirs([]string{dir, filepath.Join(dir, "does-not-exist"), ""})
	require.Len(t, set.faces, 1, "scan found %d faces", len(set.faces))
	require.Equal(t, "Nested", set.faces[0].Family())
	require.True(t, set.faces[0].Bold())
	require.True(t, set.faces[0].Italic())
	assert.Nil(t, set.faces[0].src.tt, "scan should not fully parse faces")
	assert.True(t, set.faces[0].Has(0x1F600), "lazily loaded face lacks its glyph")
	c := NewEmptyCollection()
	assert.Error(t, c.AddFile(filepath.Join(dir, "junk.ttf")), "AddFile accepted junk")
	assert.Error(t, c.AddFile(filepath.Join(dir, "missing.ttf")), "AddFile accepted a missing file")
}

func TestNameDecoding(t *testing.T) {
	assert.Equal(t, "Café €", decodeMacRoman([]byte{'C', 'a', 'f', 0x8E, ' ', 0xDB}), "mac roman")
	assert.Equal(t, "ÄÿıˇÌ", decodeMacRoman([]byte{0x80, 0xD8, 0xF5, 0xFF, 0xED}), "mac roman high half")
	assert.Equal(t, "A\U0001F600", decodeUTF16BE([]byte{0, 'A', 0xD8, 0x3D, 0xDE, 0x00}), "utf16")
}

func TestConcurrentUse(t *testing.T) {
	c := NewCollection()
	require.NoError(t, c.AddData(testFont(12, "Testy", false, false), "", 400, false))
	done := make(chan bool)
	for i := range 8 {
		go func(i int) {
			defer func() { done <- true }()
			for j := range 50 {
				f := c.Match([]string{"Testy", "sans-serif"}, boldWeight(j%2 == 0), i%2 == 0)
				assert.InDelta(t, 600, f.Advance('A'), 1e-9, "Advance")
				c.Match([]string{"serif"}, 400, false).Advance('x')
				fb := c.Fallback(0x1F600, 400, false)
				if assert.NotNil(t, fb, "fallback failed") {
					assert.True(t, fb.Has(0x1F600), "fallback failed")
				}
				c.Fallback(rune(0x4E00+j), 400, false)
				if i == 0 && j == 10 {
					assert.NoError(t, c.AddData(testFont(4, "Late", true, false), "", 400, false))
				}
			}
		}(i)
	}
	for range 8 {
		<-done
	}
}

// boldWeight returns the CSS weight of bold or normal text.
func boldWeight(bold bool) int {
	if bold {
		return 700
	}
	return 400
}

// buildSFNT serializes tables into a TrueType sfnt.
func buildSFNT(tables map[string][]byte) []byte {
	list := make([]sfntTable, 0, len(tables))
	for tag, data := range tables {
		list = append(list, sfntTable{tag, data})
	}
	return assembleSFNT(sigTrueType, list)
}
