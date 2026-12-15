package pdf

import (
	"path/filepath"
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/font"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Only words that need shaping are shaped: the plain words beside them keep
// one glyph per character, unkerned unless asked, as layout measures them.
func TestShapedWordsBesidePlainText(t *testing.T) {
	c := font.NewEmptyCollection()
	require.NoError(t, c.AddFile(filepath.Join("..", "font", "testdata", "synth-kern.otf")))
	f := c.Match([]string{"Synth Kern"}, 400, false)
	require.NotNil(t, f)
	const s = "Á ABAB"

	want := 0.0
	for _, g := range f.Shape([]rune("Á")) {
		want += g.Advance
	}
	for _, r := range " ABAB" {
		want += f.Advance(r)
	}
	d := New()
	d.AddPage(5000, 1000).DrawTextWith(f, 1000, 0, 0, s, TextOptions{})
	_, end := glyphPositions(t, f, pageContents(t, d)[0])
	assert.InDelta(t, want, end, 1e-6)
}
