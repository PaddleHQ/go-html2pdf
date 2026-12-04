package html2pdf

import (
	"encoding/base64"
	"os"
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/font"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestFontFaceCFF checks that an @font-face font with CFF outlines
// (format("opentype")) is used for text and embedded as a CIDFontType0.
func TestFontFaceCFF(t *testing.T) {
	for _, file := range []string{"synth-cff.otf", "synth-cid.otf"} {
		data, err := os.ReadFile("internal/font/testdata/" + file)
		require.NoError(t, err)
		d := New()
		d.AddHTML(`<style>
			@font-face {
				font-family: "Web CFF";
				src: url(data:font/otf;base64,` + base64.StdEncoding.EncodeToString(data) + `) format("opentype");
			}
			</style>
			<p style="font-family:'Web CFF', serif">ABCD</p>`)
		r := render(t, d)
		it := textItem(t, r.objs[0], "ABCD")
		ok := it.Face != nil && it.Face.Outlines() == font.OutlineCFF && it.Face.Family() == "Web CFF"
		assert.True(t, ok, "%s: text drawn with %+v, want the @font-face CFF font", file, it.Face)
		pdf, err := d.Bytes()
		require.NoError(t, err)
		for _, want := range []string{"/FontFile3", "/Subtype /CIDFontType0C", "/Subtype /CIDFontType0 "} {
			assert.Contains(t, string(pdf), want, "%s: PDF lacks %s", file, want)
		}
	}
}
