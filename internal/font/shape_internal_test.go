package font

import (
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNeedsShaping(t *testing.T) {
	for s, want := range map[string]bool{
		"":              false,
		"Hello, world":  false,
		"Москва 東京":     false,
		"กรุงเทพ":       true,
		"नई दिल्ली":     true,
		"ភ្នំពេញ":       true,
		"é":            true,  // a combining mark
		"שָׁלוֹם":       false, // right-to-left text reaches drawing in visual order
		"الرياض":        false,
		"ok 👍\ufe0f":    true,  // emoji presentation, which a color font may map
		"1\ufe0f\u20e3": true,  // a keycap ligature
		"🇬🇧":            true,  // a flag, a ligature of two letters
		"👍🏽":            true,  // a skin-tone modifier
		"🧑\u200d🎄":      true,  // a joiner
		"☺\ufe0e":       true,  // text presentation, hidden by shaping
		"ש\u0307לום":    false, // a mark inside a right-to-left word
		"Bangkok กรุง":  true,
	} {
		assert.Equal(t, want, NeedsShaping(s), "%q", s)
	}
}

// Words that need shaping are segments of their own; the text around them,
// spaces included, is drawn one glyph per character.
// Words end at spaces and after hyphens, where layout breaks them into
// pieces it measures apart.
func TestSegments(t *testing.T) {
	type seg struct {
		text   string
		shaped bool
	}
	for in, want := range map[string][]seg{
		"Hello world": {{"Hello world", false}},
		"กรุง Typewriter AV กรุง": {{"กรุง", true}, {" Typewriter AV ", false}, {"กรุง", true}},
		" नई दिल्ली ":             {{" ", false}, {"नई", true}, {" ", false}, {"दिल्ली", true}, {" ", false}},
		"Cafe\u0301 12":           {{"Cafe\u0301", true}, {" 12", false}},
		"Cafe\u0301-WAVY-AV":      {{"Cafe\u0301-", true}, {"WAVY-AV", false}},
		"AV-नई":                   {{"AV-", false}, {"नई", true}},
		"":                        nil,
	} {
		var got []seg
		for text, shaped := range Segments(in) {
			got = append(got, seg{text, shaped})
		}
		assert.Equal(t, want, got, "%q", in)
	}
}

func TestScriptRuns(t *testing.T) {
	type run struct{ start, end int }
	var got []run
	for start, end := range scriptRuns([]rune("ab กข 12 नई.")) {
		got = append(got, run{start, end})
	}
	// Common characters join the run before them; leading ones the first.
	assert.Equal(t, []run{{0, 3}, {3, 9}, {9, 12}}, got)
}

// Shaping a face without TrueType data draws each character with its own
// glyph at its own advance.
func TestShapeStandardFace(t *testing.T) {
	f := standardFor(stdHelvetica, false, false)
	got := f.Shape([]rune("ab"))
	require.Len(t, got, 2)
	assert.Equal(t, ShapedGlyph{ID: f.GlyphID('a'), Cluster: 0, Advance: f.Advance('a')}, got[0])
	assert.Equal(t, 1, got[1].Cluster)
}

// notoFile returns the path of a Noto font file, or skips the test. It
// fails instead when HTML2PDF_REQUIRE_HARFBUZZ=1, as the CI job that
// installs the fonts sets.
func notoFile(t *testing.T, name string) string {
	t.Helper()
	dirs := append(filepath.SplitList(os.Getenv("HTML2PDF_NOTO_DIR")), "/usr/share/fonts/truetype/noto", "/usr/share/fonts/opentype/noto", "/usr/share/fonts/noto")
	for _, dir := range dirs {
		if p := filepath.Join(dir, name); fileExists(p) {
			return p
		}
	}
	require.NotEqual(t, "1", os.Getenv("HTML2PDF_REQUIRE_HARFBUZZ"), "%s is missing", name)
	t.Skipf("%s is missing", name)
	return ""
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// With a Devanagari font installed, a conjunct takes fewer glyphs than it
// has characters and every glyph belongs to a cluster in order.
func TestShapeDevanagari(t *testing.T) {
	data, err := os.ReadFile(notoFile(t, "NotoSansDevanagari-Regular.ttf"))
	require.NoError(t, err)
	c := NewEmptyCollection()
	require.NoError(t, c.AddData(data, "Deva", 400, false))
	f := c.Match([]string{"Deva"}, 400, false)
	text := []rune("क्ष")
	got := f.Shape(text)
	require.NotEmpty(t, got)
	assert.Less(t, len(got), len(text))
	for i, g := range got {
		assert.NotZero(t, g.ID)
		if i > 0 {
			assert.GreaterOrEqual(t, g.Cluster, got[i-1].Cluster)
		}
	}
}

// A CJK face is never shaped, so a mark in its text does not keep the face's
// outlines in memory: about 20 MB for each of the ten faces of a collection.
func TestShapeCollectionFaceMemory(t *testing.T) {
	c := NewEmptyCollection()
	require.NoError(t, c.AddFile(notoFile(t, "NotoSansCJK-Regular.ttc")))
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	for _, family := range []string{"Noto Sans CJK JP", "Noto Sans CJK KR"} {
		f := c.Match([]string{family}, 400, false)
		require.NotNil(t, f)
		require.NotEmpty(t, f.Shape([]rune("か\u3099")))
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	runtime.KeepAlive(c)
	assert.Less(t, int64(after.HeapAlloc)-int64(before.HeapAlloc), int64(10<<20))
}

// Documents rendered at once share faces, so shaping must be safe to call
// concurrently; run with -race.
func TestShapeConcurrently(t *testing.T) {
	c := NewEmptyCollection()
	require.NoError(t, c.AddFile(filepath.Join("testdata", "synth-kern.otf")))
	f := c.Match([]string{"Synth Kern"}, 400, false)
	want := f.Shape([]rune("ÁB"))
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 50 {
				assert.Equal(t, want, f.Shape([]rune("ÁB")))
			}
		})
	}
	wg.Wait()
}
