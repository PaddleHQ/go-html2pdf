package font

import (
	"errors"
	"flag"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// subsetFont builds a TrueType font covering chars, the way a web font
// subset covers part of Unicode: the space is an empty glyph advancing
// 250, every other character a rectangle (or, with diamond, a diamond)
// advancing 500 + 20*(i%5) units for its index i in chars. psName is
// its PostScript name, which the PDF embeds; ascent and descent its hhea
// metrics at 1000 units per em.
func subsetFont(psName string, weight int, italic bool, chars []rune, ascent, descent int, diamond bool) []byte {
	chars = append([]rune(nil), chars...)
	slices.Sort(chars)
	pad := func(b []byte) []byte {
		for len(b)%4 != 0 {
			b = append(b, 0)
		}
		return b
	}
	var glyf, loca, hmtx []byte
	addGlyph := func(g []byte, adv int) {
		loca = append(loca, be(uint32(len(glyf)))...)
		glyf = append(glyf, pad(g)...)
		hmtx = append(hmtx, be(adv, 0)...)
	}
	addGlyph(nil, 500) // .notdef: empty
	for i, r := range chars {
		adv := 500 + 20*(i%5)
		if r == ' ' {
			addGlyph(nil, 250)
			continue
		}
		xs, ys := []int{50, 50, adv - 50, adv - 50}, []int{0, 700, 700, 0}
		if diamond {
			xs, ys = []int{50, adv / 2, adv - 50, adv / 2}, []int{350, 700, 350, 0}
		}
		addGlyph(encodeGlyph([4]int{50, 0, adv - 50, 700}, []int{3}, nil, []bool{true, true, true, true}, xs, ys, false), adv)
	}
	loca = append(loca, be(uint32(len(glyf)))...)
	n := len(chars) + 1

	// cmap format 4, a segment per character.
	segs := len(chars) + 1
	ends := make([]byte, 0, 2*segs)
	starts := make([]byte, 0, 2*segs)
	deltas := make([]byte, 0, 2*segs)
	offs := make([]byte, 0, 2*segs)
	for i, r := range chars {
		ends = append(ends, be(int(r))...)
		starts = append(starts, be(int(r))...)
		deltas = append(deltas, be(uint16(i+1-int(r)))...)
		offs = append(offs, be(0)...)
	}
	ends, starts, deltas, offs = append(ends, be(0xFFFF)...), append(starts, be(0xFFFF)...), append(deltas, be(1)...), append(offs, be(0)...)
	sub := be(4, 16+8*segs, 0, 2*segs, 0, 0, 0, ends, 0, starts, deltas, offs)
	cmap := be(0, 1, 3, 1, uint32(12), sub)

	macStyle, fsSel, subfamily := 0, 0x40, "Regular"
	if weight >= 600 {
		macStyle, fsSel, subfamily = 1, 0x20, "Bold"
	}
	if italic {
		macStyle |= 2
		fsSel = fsSel&^0x40 | 1
		subfamily = "Italic"
		if weight >= 600 {
			subfamily = "Bold Italic"
		}
	}
	head := be(uint32(0x00010000), uint32(0), uint32(0), uint32(0x5F0F3CF5), 0, 1000,
		uint32(0), uint32(0), uint32(0), uint32(0), 0, -descent, 1000, ascent, macStyle, 8, 2, 1, 0)
	hhea := be(uint32(0x00010000), ascent, -descent, 0, 1000, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0, n)
	maxp := be(uint32(0x00010000), n, make([]byte, 26))
	os2 := make([]byte, 96)
	put16(os2, 0, 2)
	put16(os2, 4, uint16(weight))
	put16(os2, 6, 5)
	put16(os2, 62, uint16(fsSel))
	put16(os2, 74, uint16(ascent))
	put16(os2, 76, uint16(descent))
	put16(os2, 86, 500)
	put16(os2, 88, 700)
	post := be(uint32(0x00030000), uint32(0), -100, 50, make([]byte, 20))
	var nameRecs, nameStr []byte
	addName := func(id int, s string) {
		u := make([]byte, 0, 2*len(s))
		for _, r := range s {
			u = append(u, 0, byte(r))
		}
		nameRecs = append(nameRecs, be(3, 1, 0x409, id, len(u), len(nameStr))...)
		nameStr = append(nameStr, u...)
	}
	addName(1, psName)
	addName(2, subfamily)
	addName(6, psName)
	name := be(0, 3, 6+len(nameRecs), nameRecs, nameStr)
	return buildSFNT(map[string][]byte{
		"head": head, "hhea": hhea, "maxp": maxp, "hmtx": hmtx, "OS/2": os2, "post": post,
		"cmap": cmap, "name": name, "glyf": glyf, "loca": loca,
	})
}

func runeRange(lo, hi rune) []rune {
	var out []rune
	for r := lo; r <= hi; r++ {
		out = append(out, r)
	}
	return out
}

// The two subsets of testdata/synth-latin.woff2 and synth-latinext.woff2,
// shaped like Google Fonts' "latin" and "latin-ext" subsets of one face.
// The latin-ext font also has a space and the letter A, which its
// unicode-range leaves to the latin face, and taller line metrics.
var (
	latinChars    = append(runeRange(' ', '~'), runeRange(0xA0, 0xFF)...)
	latinExtChars = append([]rune{' ', 'A'}, runeRange(0x100, 0x17F)...)
)

func latinSubset() []byte {
	return subsetFont("SynthLatin-Regular", 400, false, latinChars, 800, 200, false)
}

func latinExtSubset() []byte {
	return subsetFont("SynthLatinExt-Regular", 400, false, latinExtChars, 1100, 400, true)
}

var updateSubsets = flag.Bool("update-subsets", false, "regenerate testdata/synth-latin.woff2 and synth-latinext.woff2")

// TestSubsetFixtures checks testdata/synth-latin.woff2 and
// synth-latinext.woff2, which other packages' tests serve as @font-face
// subsets: latinSubset and latinExtSubset encoded as WOFF2 (with the glyf
// transform, and Brotli streams of stored blocks so that no encoder is
// needed). Regenerate them with
// `go test ./internal/font -run TestSubsetFixtures -update-subsets`.
func TestSubsetFixtures(t *testing.T) {
	for file, sfnt := range map[string][]byte{"synth-latin.woff2": latinSubset(), "synth-latinext.woff2": latinExtSubset()} {
		want := encodeWOFF2(t, sfnt, true, storedBrotli)
		path := filepath.Join("testdata", file)
		if *updateSubsets {
			require.NoError(t, os.WriteFile(path, want, 0o644))
		}
		got, err := os.ReadFile(path)
		require.NoError(t, err)
		assert.Equal(t, want, got, "%s is stale: run go test ./internal/font -run TestSubsetFixtures -update-subsets", path)
		dec, err := unwrapFont(got)
		require.NoError(t, err)
		compareFonts(t, sfnt, dec)
	}
}

func TestSubsetFont(t *testing.T) {
	f, err := decodeFace(latinExtSubset())
	require.NoError(t, err)
	assert.Equal(t, "SynthLatinExt-Regular", f.PostScriptName(), "face")
	assert.InDelta(t, 1100, f.Ascent(), 1e-9, "ascent")
	assert.InDelta(t, 400, f.Descent(), 1e-9, "descent")
	for _, r := range latinExtChars {
		assert.True(t, f.Has(r), "no glyph for %q", r)
	}
	assert.False(t, f.Has('B'), "Has('B')")
	assert.False(t, f.Has(0x180), "Has(U+0180)")
	assert.InDelta(t, 250, f.Advance(' '), 1e-9, "space advance")
}

// static returns a source of data at url that counts its loads.
func static(url string, data []byte, loads *atomic.Int32) Source {
	return Source{URL: url, Load: func() ([]byte, error) {
		if loads != nil {
			loads.Add(1)
		}
		return data, nil
	}}
}

var (
	latinRange = [][2]rune{{0, 0xFF}, {0x131, 0x131}, {0x2000, 0x206F}}
	extRange   = [][2]rune{{0x100, 0x24F}, {0x1E00, 0x1EFF}}
)

// googleSubsets is a collection with two subset rules: latin-ext
// declared first, then latin.
func googleSubsets(t *testing.T) (c *Collection, latinLoads, extLoads *atomic.Int32) {
	t.Helper()
	c = NewEmptyCollection()
	latinLoads, extLoads = new(atomic.Int32), new(atomic.Int32)
	c.AddRule(FaceRule{Family: "Lato", MinWeight: 400, MaxWeight: 400, Ranges: extRange}, static("ext", latinExtSubset(), extLoads))
	c.AddRule(FaceRule{Family: "Lato", MinWeight: 400, MaxWeight: 400, Ranges: latinRange}, static("latin", latinSubset(), latinLoads))
	return c, latinLoads, extLoads
}

func psName(f *Face) string {
	if f == nil {
		return "<nil>"
	}
	return f.PostScriptName()
}

// TestUnicodeRangeSelection checks that each character comes from the
// face whose unicode-range includes it, not from the first declared.
func TestUnicodeRangeSelection(t *testing.T) {
	c, latinLoads, extLoads := googleSubsets(t)
	s := c.Select([]string{"lato"}, 400, false)
	assert.Equal(t, "SynthLatin-Regular", psName(s.Primary()), "primary, want the latin face (its range has the space)")
	assert.InDelta(t, 800, s.Primary().Ascent(), 1e-9, "line metrics from %s", psName(s.Primary()))
	assert.InDelta(t, 200, s.Primary().Descent(), 1e-9, "line metrics from %s", psName(s.Primary()))
	assert.Zero(t, extLoads.Load(), "latin-ext loaded before a character in its range was needed")
	for _, tc := range []struct {
		r    rune
		want string
	}{
		{'T', "SynthLatin-Regular"},
		{'A', "SynthLatin-Regular"}, // also in the latin-ext font, outside its range
		{' ', "SynthLatin-Regular"},
		{'1', "SynthLatin-Regular"},
		{'ó', "SynthLatin-Regular"},
		{'Ł', "SynthLatinExt-Regular"},
		{'ź', "SynthLatinExt-Regular"},
		{'Ơ', "<nil>"}, // U+01A0: in the latin-ext range, not in the font, and no fallback
		{'中', "<nil>"}, // in no range
	} {
		assert.Equal(t, tc.want, psName(s.FaceFor(tc.r)), "FaceFor(%q)", tc.r)
	}
	assert.Equal(t, int32(1), latinLoads.Load(), "latin loads")
	assert.Equal(t, int32(1), extLoads.Load(), "latin-ext loads")
	// Match (the first available font) agrees.
	assert.Equal(t, "SynthLatin-Regular", psName(c.Match([]string{"Lato"}, 400, false)), "Match")
}

// Faces whose unicode-range does not cover a character in a document are
// never loaded.
func TestUnicodeRangeLazyLoad(t *testing.T) {
	c, latinLoads, extLoads := googleSubsets(t)
	s := c.Select([]string{"Lato"}, 400, false)
	for _, r := range "Tax invoice 12345" {
		s.FaceFor(r)
	}
	assert.Equal(t, int32(1), latinLoads.Load(), "latin loads")
	assert.Equal(t, int32(0), extLoads.Load(), "latin-ext loads")
	// A family the document does not use is not loaded at all.
	var other atomic.Int32
	c.AddRule(FaceRule{Family: "Unused"}, static("x", latinSubset(), &other))
	c.Select([]string{"Lato"}, 400, false).FaceFor('x')
	assert.Zero(t, other.Load(), "unused family loaded")
}

func TestPending(t *testing.T) {
	c, _, extLoads := googleSubsets(t)
	urls := func(text string) []string { return c.Pending([]string{"Lato", "serif"}, 400, false, text) }
	latinURL, extURL := "latin", "ext"
	assert.Equal(t, []string{latinURL}, urls("Tax"), "Pending(Tax), want the latin face only")
	assert.Equal(t, []string{latinURL, extURL}, urls("Łódź"), "Pending(Łódź), want both faces")
	assert.Zero(t, extLoads.Load(), "Pending loaded a face")
	// Loaded faces are not pending.
	c.Select([]string{"Lato"}, 400, false).FaceFor('Ł')
	assert.Empty(t, urls("Łódź"), "Pending after loading")
}

// Rules with the same descriptors that overlap: the later declared wins.
func TestUnicodeRangeLaterRuleWins(t *testing.T) {
	c := NewEmptyCollection()
	c.AddRule(FaceRule{Family: "F"}, static("x", latinSubset(), nil))
	c.AddRule(FaceRule{Family: "F", Ranges: [][2]rune{{'A', 'A'}, {0x100, 0x17F}}}, static("x", latinExtSubset(), nil))
	s := c.Select([]string{"f"}, 400, false)
	for r, want := range map[rune]string{'A': "SynthLatinExt-Regular", 'B': "SynthLatin-Regular", 'Ł': "SynthLatinExt-Regular", ' ': "SynthLatin-Regular"} {
		assert.Equal(t, want, psName(s.FaceFor(r)), "FaceFor(%q)", r)
	}
	assert.Equal(t, "SynthLatin-Regular", psName(s.Primary()), "primary")
}

// A family whose faces exclude the space is passed over for the first
// available font, but still draws the characters it covers.
func TestEarlierFamilyBeforePrimary(t *testing.T) {
	c := NewEmptyCollection()
	c.AddRule(FaceRule{Family: "Ext", Ranges: [][2]rune{{0x100, 0x17F}}}, static("ext", latinExtSubset(), nil))
	c.AddRule(FaceRule{Family: "Full"}, static("full", subsetFont("Full-Regular", 400, false, append(latinChars, latinExtChars...), 800, 200, false), nil))
	s := c.Select([]string{"Ext", "Full"}, 400, false)
	assert.Equal(t, "Full-Regular", psName(s.Primary()), "primary")
	for r, want := range map[rune]string{'Ł': "SynthLatinExt-Regular", 'A': "Full-Regular", 'ó': "Full-Regular"} {
		assert.Equal(t, want, psName(s.FaceFor(r)), "FaceFor(%q)", r)
	}
}

// A face whose range covers a character but whose font lacks the glyph
// gives way to the next face of the family, then to the next family, and
// only then to fallback fonts.
func TestFaceFallbackOrder(t *testing.T) {
	c := NewEmptyCollection()
	// Family A: latin face claiming all of U+0000-024F, then nothing else.
	c.AddRule(FaceRule{Family: "A", Ranges: [][2]rune{{0, 0x24F}}}, static("x", latinSubset(), nil))
	// Family A, bold: has Ł.
	c.AddRule(FaceRule{Family: "A", MinWeight: 700, MaxWeight: 700, Ranges: [][2]rune{{0x100, 0x17F}}}, static("x", subsetFont("SynthA-Bold", 700, false, latinExtChars, 800, 200, true), nil))
	// Family B: Ł and ź.
	c.AddRule(FaceRule{Family: "B"}, static("x", subsetFont("SynthB-Regular", 400, false, []rune{' ', 'Ł', 'ź'}, 800, 200, true), nil))
	s := c.Select([]string{"A", "B"}, 400, false)
	for r, want := range map[rune]string{
		'x': "SynthLatin-Regular",
		'Ł': "SynthA-Bold", // the family's other face before the next family
		'ƀ': "<nil>",       // U+0180: nobody has it; the standard fonts lack it
		'€': "Helvetica",   // U+20AC: only the standard fallback has it
		'ś': "SynthA-Bold", // the bold face covers U+0100-017F
		'ź': "SynthA-Bold", // likewise
		'ø': "SynthLatin-Regular",
	} {
		assert.Equal(t, want, psName(s.FaceFor(r)), "FaceFor(%q)", r)
	}
	// Without the bold face's range, B comes next.
	c2 := NewEmptyCollection()
	c2.AddRule(FaceRule{Family: "A", Ranges: [][2]rune{{0, 0x24F}}}, static("x", latinSubset(), nil))
	c2.AddRule(FaceRule{Family: "B"}, static("x", subsetFont("SynthB-Regular", 400, false, []rune{' ', 'Ł', 'ź'}, 800, 200, true), nil))
	s2 := c2.Select([]string{"A", "B"}, 400, false)
	assert.Equal(t, "SynthB-Regular", psName(s2.FaceFor('Ł')), "FaceFor(Ł), want the next family")
}

// Installed (added) families without any unicode-range follow the same
// order: a glyph missing from the first family comes from the next one in
// the list before any other font.
func TestNextFamilyBeforeFallback(t *testing.T) {
	c := NewEmptyCollection()
	for _, data := range [][]byte{
		subsetFont("Other-Regular", 400, false, []rune{' ', 'Ł'}, 800, 200, true), // added first: swept first by Fallback
		subsetFont("First-Regular", 400, false, runeRange(' ', '~'), 800, 200, false),
		subsetFont("Second-Regular", 400, false, []rune{' ', 'Ł'}, 800, 200, true),
	} {
		require.NoError(t, c.AddData(data, "", 400, false))
	}
	s := c.Select([]string{"First-Regular", "Second-Regular"}, 400, false)
	assert.Equal(t, "Second-Regular", psName(s.FaceFor('Ł')), "FaceFor(Ł), want the next family in the list")
	assert.Equal(t, "Other-Regular", psName(c.Select([]string{"First-Regular"}, 400, false).FaceFor('Ł')), "FaceFor(Ł) without a second family, want the fallback")
}

// Google Fonts declares Lato 300, 400 and 700, normal and italic, as
// separate rules; numeric weights pick the closest face by the CSS rules.
func TestFaceRuleWeights(t *testing.T) {
	c := NewEmptyCollection()
	for _, w := range []int{300, 400, 700} {
		for _, italic := range []bool{false, true} {
			ps := map[int]string{300: "Light", 400: "Regular", 700: "Bold"}[w]
			if italic {
				ps += "Italic"
			}
			c.AddRule(FaceRule{Family: "Lato", MinWeight: w, MaxWeight: w, Italic: italic, Ranges: latinRange},
				static("x", subsetFont("Lato-"+ps, w, italic, latinChars, 800, 200, false), nil))
		}
	}
	for _, tc := range []struct {
		weight int
		italic bool
		want   string
	}{
		{400, false, "Lato-Regular"},
		{300, false, "Lato-Light"},
		{700, false, "Lato-Bold"},
		{400, true, "Lato-RegularItalic"},
		{300, true, "Lato-LightItalic"},
		{700, true, "Lato-BoldItalic"},
		{100, false, "Lato-Light"},   // lighter first, then heavier
		{500, false, "Lato-Regular"}, // up to 500, then lighter
		{600, false, "Lato-Bold"},    // heavier first
		{900, false, "Lato-Bold"},    // then lighter
		{350, false, "Lato-Light"},
		{450, false, "Lato-Regular"},
	} {
		s := c.Select([]string{"Lato"}, tc.weight, tc.italic)
		assert.Equal(t, tc.want, psName(s.Primary()), "weight %d italic %v", tc.weight, tc.italic)
		f := s.Primary()
		assert.Equal(t, tc.want == "Lato-Bold" || tc.want == "Lato-BoldItalic", f.Bold(), "weight %d italic %v: Bold", tc.weight, tc.italic)
		assert.Equal(t, tc.italic, f.Italic(), "weight %d italic %v: Italic", tc.weight, tc.italic)
	}
	// A weight range covers the weights within it.
	c.AddRule(FaceRule{Family: "Var", MinWeight: 100, MaxWeight: 900}, static("x", latinSubset(), nil))
	f := c.Select([]string{"Var"}, 650, false).Primary()
	assert.Equal(t, "SynthLatin-Regular", psName(f), "variable face not used")
}

func TestWeightDistance(t *testing.T) {
	// Orders from the CSS Fonts examples.
	for _, tc := range []struct {
		w     int
		order []int
	}{
		{400, []int{400, 500, 300, 100, 600, 900}},
		{500, []int{500, 400, 300, 100, 600, 900}},
		{300, []int{300, 100, 400, 500, 600, 900}},
		{600, []int{600, 900, 500, 400, 300, 100}},
	} {
		got := []int{100, 300, 400, 500, 600, 900}
		sort.SliceStable(got, func(i, j int) bool {
			return weightDistance(got[i], got[i], tc.w) < weightDistance(got[j], got[j], tc.w)
		})
		assert.Equal(t, tc.order, got, "weight %d", tc.w)
	}
}

// A rule's sources are tried in order until one loads; failing all, the
// face is skipped.
func TestFaceRuleSources(t *testing.T) {
	c := NewEmptyCollection()
	var tried []string
	src := func(name string, data []byte, err error) Source {
		return Source{URL: name, Load: func() ([]byte, error) { tried = append(tried, name); return data, err }}
	}
	c.AddRule(FaceRule{Family: "F"}, src("a", nil, errors.New("404")), src("b", []byte("junk"), nil), src("c", latinSubset(), nil), src("d", latinSubset(), nil))
	c.AddRule(FaceRule{Family: "G"}, src("e", nil, errors.New("404")))
	assert.Equal(t, "SynthLatin-Regular", psName(c.Select([]string{"F"}, 400, false).Primary()), "F")
	assert.Equal(t, "Times-Roman", psName(c.Select([]string{"G", "serif"}, 400, false).Primary()), "G, want the next family")
	if assert.Len(t, tried, 4, "tried %v", tried) {
		assert.Equal(t, "c", tried[2], "tried %v", tried)
		assert.Equal(t, "e", tried[3], "tried %v", tried)
	}
}

// A source that gives no usable font reports why through Failed; the one
// that loads does not.
func TestFaceRuleSourceFailed(t *testing.T) {
	notFound := errors.New("404")
	errs := map[string]error{}
	src := func(name string, s Source) Source {
		s.URL = name
		s.Failed = func(err error) { errs[name] = err }
		return s
	}
	c := NewEmptyCollection()
	c.AddRule(FaceRule{Family: "F"},
		src("load", Source{Load: func() ([]byte, error) { return nil, notFound }}),
		src("junk", Source{Load: func() ([]byte, error) { return []byte("junk"), nil }}),
		src("decoded", Source{Decoded: func() (*Decoded, error) { return nil, notFound }}),
		src("good", Source{Load: func() ([]byte, error) { return latinSubset(), nil }}))
	assert.Equal(t, "SynthLatin-Regular", psName(c.Select([]string{"F"}, 400, false).Primary()))
	require.Len(t, errs, 3, "failures %v", errs)
	assert.ErrorIs(t, errs["load"], notFound)
	assert.Error(t, errs["junk"])
	assert.ErrorIs(t, errs["decoded"], notFound)
}

func TestFaceRuleConcurrent(t *testing.T) {
	c, latinLoads, extLoads := googleSubsets(t)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			s := c.Select([]string{"Lato"}, 400, false)
			for _, r := range "Tax invoice 12345 Łódź" {
				assert.NotNil(t, s.FaceFor(r), "no face for %q", r)
			}
			c.Pending([]string{"Lato"}, 400, false, "Łódź")
		})
	}
	wg.Wait()
	assert.Equal(t, int32(1), latinLoads.Load(), "latin loads")
	assert.Equal(t, int32(1), extLoads.Load(), "latin-ext loads")
}

// A Local rule's family is drawn with the installed family of that name,
// matched by weight as usual, or else with the default sans-serif rather
// than the next family in the list; its sources are never loaded.
func TestFaceRuleLocal(t *testing.T) {
	c := NewEmptyCollection()
	// Installed faces: subsetFont names the family after its PostScript name.
	for _, f := range []struct {
		family string
		weight int
	}{{"Lato", 400}, {"Lato", 700}, {"Arial", 400}, {"Times New Roman", 400}} {
		require.NoError(t, c.AddData(subsetFont(f.family, f.weight, false, latinChars, 800, 200, false), "", 400, false))
	}
	var loads atomic.Int32
	for _, fam := range []string{"Lato", "Absent"} {
		c.AddRule(FaceRule{Family: fam, Local: true}, static("https://fonts.example/"+fam, latinSubset(), &loads))
	}
	for _, tc := range []struct {
		family string
		weight int
		want   string
		bold   bool
	}{
		{"Lato", 400, "Lato", false},
		{"Lato", 700, "Lato", true},
		{"Absent", 400, "Arial", false},
	} {
		s := c.Select([]string{tc.family, "serif"}, tc.weight, false)
		for _, f := range []*Face{s.Primary(), s.FaceFor('A')} {
			assert.Equal(t, tc.want, psName(f), "%s %d", tc.family, tc.weight)
			assert.Equal(t, tc.bold, f.Bold(), "%s %d: Bold", tc.family, tc.weight)
		}
	}
	assert.Empty(t, c.Pending([]string{"Lato", "Absent"}, 400, false, "Tax"))
	assert.Zero(t, loads.Load(), "sources of Local rules loaded")
	// Without an installed sans-serif the standard sans stands in.
	e := NewEmptyCollection()
	e.AddRule(FaceRule{Family: "Absent", Local: true})
	assert.Equal(t, "Helvetica", psName(e.Select([]string{"Absent", "serif"}, 400, false).Primary()))
}
