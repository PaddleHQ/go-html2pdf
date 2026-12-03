package html2pdf

import (
	"encoding/base64"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestFontFaceWOFF checks that @font-face fonts served as WOFF2 or WOFF are
// used for text and embedded, including when the woff2 source is listed
// before a TrueType one that does not load.
func TestFontFaceWOFF(t *testing.T) {
	for _, c := range []struct{ file, mime, format string }{
		{"internal/font/testdata/rich.woff2", "font/woff2", "woff2"},
		{"internal/font/testdata/rich.woff", "font/woff", "woff"},
	} {
		data, err := os.ReadFile(c.file)
		require.NoError(t, err)
		d := New()
		d.AddHTML(`<style>
			@font-face {
				font-family: "Web Rich";
				src: url(data:` + c.mime + `;base64,` + base64.StdEncoding.EncodeToString(data) + `) format("` + c.format + `"),
				     url(data:font/ttf;base64,AAAA) format("truetype");
			}
			</style>
			<p style="font-family:'Web Rich', serif">ABCABC</p>`)
		r := render(t, d)
		it := textItem(t, r.objs[0], "ABCABC")
		assert.True(t, it.Face != nil && !it.Face.IsStandard() && it.Face.Family() == "Web Rich", "%s: text drawn with %+v, want the @font-face font", c.format, it.Face)
		pdf, err := d.Bytes()
		require.NoError(t, err)
		assert.Contains(t, string(pdf), "/FontFile2", "%s: font not embedded in the PDF", c.format)
		assert.Contains(t, string(pdf), "Rich-Regular", "%s: font not embedded in the PDF", c.format)
	}
}
