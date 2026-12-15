package layout

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/PaddleHQ/go-html2pdf/internal/css"
	"github.com/PaddleHQ/go-html2pdf/internal/dom"
	"github.com/PaddleHQ/go-html2pdf/internal/font"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A line measures a shaped word as shaping draws it, and the plain words
// beside it one glyph per character, unkerned unless asked, as the PDF
// writer draws them.
func TestMeasureShapedWordsBesidePlainText(t *testing.T) {
	c := font.NewEmptyCollection()
	require.NoError(t, c.AddFile(filepath.Join("..", "font", "testdata", "synth-kern.otf")))
	f := c.Match([]string{"Synth Kern"}, 400, false)
	st := &Style{FontSize: 10}

	want := 0.0
	for _, g := range f.Shape([]rune("A\u0301")) {
		want += g.Advance * st.FontSize / 1000
	}
	for _, r := range " ABAB" {
		want += font.FixedAdvance(f.Advance(r), st.FontSize)
	}
	assert.InDelta(t, want, measureText(st, f, "A\u0301 ABAB", false), 1e-9)
}

// runHTML lays out HTML with only the given fonts.
func runHTML(t *testing.T, fonts *font.Collection, html string) *Result {
	t.Helper()
	doc := dom.Parse(`<style>body{margin:0} p{margin:0}</style>` + html)
	cas := css.NewCascade()
	cas.Add(css.DefaultUA(), css.OriginUA)
	doc.Walk(func(n *dom.Node) bool {
		if n.Type == dom.ElementNode && n.Tag == "style" {
			cas.Add(css.Parse(n.Text(), css.Options{Media: "screen", ViewportWidth: 800}), css.OriginAuthor)
		}
		return true
	})
	return Layout(doc, Config{Width: 800, Fonts: fonts, Cascade: cas})
}

// break-all splits a shaped word only between the clusters shaping forms,
// never inside a conjunct, and each piece is as wide as it is drawn.
func TestBreakShapedWord(t *testing.T) {
	path := notoDevanagari(t)
	fonts := font.NewEmptyCollection()
	require.NoError(t, fonts.AddFile(path))
	const word = "क्षत्रियक्षत्रियक्षत्रियक्षत्रिय"
	r := runHTML(t, fonts, `<p style="font:20px 'Noto Sans Devanagari';word-break:break-all;width:60px">`+word+`</p>`)
	items := texts(r)
	require.Greater(t, len(items), 1, "the word did not break")
	f := items[0].Face
	starts := map[int]bool{len([]rune(word)): true}
	for _, g := range f.Shape([]rune(word)) {
		starts[g.Cluster] = true
	}
	at := 0
	for _, it := range items {
		assert.True(t, starts[at], "a piece starts inside a cluster: %q", it.Text)
		assert.InDelta(t, shapedWidth(&Style{FontSize: 20}, f, it.Text), it.W, 1e-6, "%q", it.Text)
		at += len([]rune(it.Text))
	}
}

// Breaking a long word that needs shaping takes about one line of shaping
// per line: it once reshaped the rest of the word for every line, which
// took about a minute for an 80,000-character word. The test compares two
// lengths instead of a time limit, so a slow or busy machine does not fail it.
func TestBreakLongShapedWordQuickly(t *testing.T) {
	fonts := font.NewEmptyCollection()
	require.NoError(t, fonts.AddFile(filepath.Join("..", "font", "testdata", "synth-kern.otf")))
	layOut := func(n int) time.Duration {
		word := strings.Repeat("A\u0301", n)
		start := time.Now()
		r := runHTML(t, fonts, `<p style="font:20px 'Synth Kern';word-break:break-all;width:200px">`+word+`</p>`)
		d := time.Since(start)
		got := ""
		for _, it := range texts(r) {
			got += it.Text
		}
		require.Equal(t, word, got)
		return d
	}
	short, long := layOut(5000), layOut(20000)
	// 4 times the length takes about 4 times as long; quadratic work takes 16.
	assert.Less(t, long, 10*short, "%d characters took %v, %d took %v", 10000, short, 40000, long)
}

// With kerning on, each piece of a word that needs shaping is as wide as the
// PDF writer draws it: pieces broken across lines, the pieces with no
// character to shape included, and the parts of a hyphenated word.
func TestBrokenShapedWordKerned(t *testing.T) {
	fonts := font.NewEmptyCollection()
	require.NoError(t, fonts.AddFile(filepath.Join("..", "font", "testdata", "synth-kern.otf")))
	cases := map[string]string{
		"pieces": `<p style="font:20px 'Synth Kern';font-kerning:normal;word-break:break-all;width:200px">` + strings.Repeat("AB", 20) + "A\u0301" + `</p>`,
		"hyphen": `<p style="font:20px 'Synth Kern';font-kerning:normal">` + "A\u0301-" + strings.Repeat("AB", 5) + `</p>`,
		"rest":   `<p style="font:20px 'Synth Kern';font-kerning:normal;word-break:break-all;width:200px">` + "A\u0301" + strings.Repeat("BA", 20) + `</p>`,
	}
	for name, html := range cases {
		t.Run(name, func(t *testing.T) {
			r := runHTML(t, fonts, html)
			for _, it := range texts(r) {
				st := &Style{FontSize: it.Size}
				assert.InDelta(t, measureText(st, it.Face, it.Text, it.Kern), it.W, 0.01, "%q", it.Text)
			}
		})
	}
}

func notoDevanagari(t *testing.T) string {
	t.Helper()
	return notoFont(t, "NotoSansDevanagari-Regular.ttf")
}

// notoFont returns the path of a Noto font file, or skips the test. It
// fails instead when HTML2PDF_REQUIRE_HARFBUZZ=1, as the CI job that
// installs the fonts sets.
func notoFont(t *testing.T, name string) string {
	t.Helper()
	dirs := append(filepath.SplitList(os.Getenv("HTML2PDF_NOTO_DIR")), "/usr/share/fonts/truetype/noto", "/usr/share/fonts/opentype/noto", "/usr/share/fonts/noto")
	for _, dir := range dirs {
		p := filepath.Join(dir, name)
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	require.NotEqual(t, "1", os.Getenv("HTML2PDF_REQUIRE_HARFBUZZ"), "%s is missing", name)
	t.Skipf("%s is missing", name)
	return ""
}

// A joiner draws in the face of the character before it when that face has
// it, so ශ්‍රී (Sri) shapes as one cluster even when a face earlier in
// font-family also has a ZWJ.
func TestJoinerKeepsFaceOfCharacterBefore(t *testing.T) {
	fonts := font.NewEmptyCollection()
	require.NoError(t, fonts.AddFile(notoDevanagari(t)))
	require.NoError(t, fonts.AddFile(notoFont(t, "NotoSansSinhala-Regular.ttf")))
	r := runHTML(t, fonts, `<p style="font:20px 'Noto Sans Devanagari','Noto Sans Sinhala'">`+"ශ්\u200dරී।"+`</p>`)
	items := texts(r)
	require.Len(t, items, 1)
	assert.Equal(t, "ශ්\u200dරී।", items[0].Text)
}

// A run followed on its line by a space in another face says so, for the
// PDF writer to keep the word break in the extracted text.
func TestSpaceAfterRun(t *testing.T) {
	fonts := font.NewEmptyCollection()
	require.NoError(t, fonts.AddFile(filepath.Join("..", "font", "testdata", "synth-kern.otf")))
	require.NoError(t, fonts.AddFile(notoDevanagari(t)))
	r := runHTML(t, fonts, `<p style="font:20px 'Synth Kern';text-decoration:underline">नई दिल्ली</p>`)
	got := map[string]bool{}
	for _, it := range texts(r) {
		got[it.Text] = it.SpaceAfter
	}
	assert.Equal(t, map[string]bool{"नई": true, "दिल्ली": false}, got)
}
