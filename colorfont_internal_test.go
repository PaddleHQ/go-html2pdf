package html2pdf

import (
	"strings"
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/font"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A COLR color font added with AddFont draws emoji as forms, and the text
// they stand for stays extractable.
func TestAddFontColorEmoji(t *testing.T) {
	d := New(NoPDFCompression(true))
	d.newFonts = font.NewEmptyCollection
	d.AddFont("internal/font/testdata/noto-colrv1-subset.ttf")
	require.NoError(t, d.Err())
	d.AddHTML(`<p style="font:24px sans-serif">Crown 👑 and 🇬🇧 and 1️⃣</p>`)
	data, err := d.Bytes()
	require.NoError(t, err)
	pdf := string(data)

	assert.Contains(t, pdf, "/Subtype /Form")
	assert.GreaterOrEqual(t, strings.Count(pdf, "/Subtype /Form /FormType 1"), 3, "a form for each color glyph")
	assert.Contains(t, pdf, " 3 Tr ", "color glyphs are shown invisibly")
	assert.Regexp(t, `\n/\w+ Do\n`, pdf)

	fonts := pdfFonts(t, pdf)
	emoji := fonts["NotoColorEmoji"]
	require.NotEmpty(t, emoji, "fonts: %v", fonts)
	assert.Contains(t, emoji, "👑")
	assert.Contains(t, emoji, "🇬🇧")
	assert.Contains(t, emoji, "1")
}
