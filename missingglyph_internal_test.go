package html2pdf

import (
	"fmt"
	"log/slog"
	"os"
	"strings"
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/font"
	"github.com/PaddleHQ/go-html2pdf/internal/layout"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A character no font has is reported once per script, with a hint for CJK.
func TestMissingGlyphWarning(t *testing.T) {
	var h recorder
	r := &run{ctx: t.Context(), log: slog.New(&h)}
	for _, ch := range "中文字한\U000F0000\x01" {
		r.missingGlyph(ch)
	}
	scripts := h.attrs(missingGlyphMsg, logScript)
	if assert.Equal(t, []string{"Han", "Hangul"}, scripts) {
		assert.Contains(t, h.attrs(missingGlyphMsg, logInstall)[0], "fonts-noto-cjk")
	}
	// Through the document logger, with fonts that lack the glyphs.
	var dh recorder
	d := New(Logger(slog.New(&dh)))
	d.AddHTML("<p>\U000E01EF 中文 中文 \U000E01EE</p><p><b>中</b> \U0010FFFD</p>")
	_, err := d.Bytes()
	require.NoError(t, err)
	seen := map[string]int{}
	for _, s := range dh.attrs(missingGlyphMsg, logScript) {
		seen[s]++
	}
	assert.LessOrEqual(t, seen["Han"], 1, "warnings for the same script: %v", seen)
	assert.LessOrEqual(t, seen["Inherited"], 1, "warnings for the same script: %v", seen)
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
				if ch != ' ' && sys.Fallback(ch, 400, false) != nil {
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
