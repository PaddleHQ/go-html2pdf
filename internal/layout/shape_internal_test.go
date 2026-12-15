package layout

import (
	"os"
	"path/filepath"
	"testing"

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

func notoDevanagari(t *testing.T) string {
	t.Helper()
	dirs := append(filepath.SplitList(os.Getenv("HTML2PDF_NOTO_DIR")), "/usr/share/fonts/truetype/noto", "/usr/share/fonts/noto")
	for _, dir := range dirs {
		p := filepath.Join(dir, "NotoSansDevanagari-Regular.ttf")
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	t.Skip("Noto Sans Devanagari is missing")
	return ""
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
