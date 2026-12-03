package html2pdf

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/font"
	"github.com/PaddleHQ/go-html2pdf/internal/layout"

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

func TestMissingGlyphWarning(t *testing.T) {
	var log []string
	r := &run{logf: func(_ int, format string, args ...any) { log = append(log, fmt.Sprintf(format, args...)) }}
	for _, ch := range "中文字한\U000F0000\x01" {
		r.missingGlyph(ch)
	}
	if assert.Len(t, log, 2, "warnings: %q", log) {
		assert.Contains(t, log[0], "Han script")
		assert.Contains(t, log[0], "fonts-noto-cjk")
		assert.Contains(t, log[1], "Hangul")
	}
	// Through the document logger, with fonts that lack the glyphs.
	var buf bytes.Buffer
	d := New(Logger(&buf), LogLevel("warn"))
	d.AddHTML("<p>\U000E01EF 中文 中文 \U000E01EE</p><p><b>中</b> \U0010FFFD</p>")
	_, err := d.Bytes()
	require.NoError(t, err)
	assert.LessOrEqual(t, strings.Count(buf.String(), "Han script"), 1, "warnings for the same script:\n%s", buf.String())
	assert.LessOrEqual(t, strings.Count(buf.String(), "Inherited script"), 1, "warnings for the same script:\n%s", buf.String())
}

// TestCJKFallback renders text in many scripts with a Latin font-family and
// checks every character is drawn with a font that has it, consistently,
// with the bold style kept where the fallback font has a bold face. It
// skips scripts no installed font covers. With HTML2PDF_CJK_OUT set the PDF
// is written there for visual inspection.
func TestCJKFallback(t *testing.T) {
	samples := []string{"中文简体字", "日本語のひらがなとカタカナ", "한국어 텍스트", "Кириллица", "Ελληνικά", "ภาษาไทย", "עברית", "∑ → ★ ☃"}
	var html strings.Builder
	html.WriteString(`<body style="font-family: Arial, sans-serif; font-size: 20px">`)
	for _, s := range samples {
		fmt.Fprintf(&html, "<p>%s</p><p><b>%s</b></p>", s, s)
	}
	faces := map[string]string{}
	sys := font.NewCollection()
	for run := range 2 {
		d := New()
		d.AddHTML(html.String())
		r := render(t, d)
		for _, it := range r.objs[0].res.Items {
			if it.Kind != layout.IText || it.Face == nil {
				continue
			}
			for _, ch := range it.Text {
				if ch != ' ' && sys.Fallback(ch, false, false) != nil {
					assert.True(t, it.Face.Has(ch), "%U %q drawn with %s, which lacks it", ch, ch, it.Face.PostScriptName())
				}
			}
			key := fmt.Sprintf("%s bold=%v", it.Text, it.Face.Bold())
			if prev, ok := faces[key]; ok {
				assert.Equal(t, prev, it.Face.PostScriptName(), "%s", key)
			}
			faces[key] = it.Face.PostScriptName()
		}
		if out := os.Getenv("HTML2PDF_CJK_OUT"); out != "" && run == 0 {
			require.NoError(t, d.WriteFile(out))
		}
	}
	for k, v := range faces {
		t.Logf("%s => %s", k, v)
	}
}
