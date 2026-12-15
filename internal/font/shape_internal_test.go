package font

import (
	"os"
	"path/filepath"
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
		"ok 👍\ufe0f":    false, // an emoji variation selector
		"1\ufe0f\u20e3": false, // a keycap
		"ש\u0307לום":    false, // a mark inside a right-to-left word
		"Bangkok กรุง":  true,
	} {
		assert.Equal(t, want, NeedsShaping(s), "%q", s)
	}
}

// Words that need shaping are segments of their own; the text around them,
// spaces included, is drawn one glyph per character.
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

// With a Devanagari font installed, a conjunct takes fewer glyphs than it
// has characters and every glyph belongs to a cluster in order.
func TestShapeDevanagari(t *testing.T) {
	path := "/usr/share/fonts/truetype/noto/NotoSansDevanagari-Regular.ttf"
	data, err := os.ReadFile(path)
	if err != nil {
		t.Skip("no Noto Sans Devanagari")
	}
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
