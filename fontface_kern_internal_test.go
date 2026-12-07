package html2pdf

import (
	"encoding/base64"
	"fmt"
	"math"
	"os"
	"strings"
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/font"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// kernTJ returns the TJ array drawing the glyphs of a and b with the
// kerning between them, as the PDF writer formats it.
func kernTJ(f *font.Face, a, b rune) string {
	ga, gb := f.GlyphID(a), f.GlyphID(b)
	adj := strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.3f", -f.Kern(ga, gb)), "0"), ".")
	return fmt.Sprintf("[<%04X> %s <%04X>] TJ", ga, adj, gb)
}

// checkKerning renders "AV" (or another pair) in a family with and
// without kerning, and checks the laid-out widths and the TJ adjustment.
func checkKerning(t *testing.T, head, family string, a, b rune) {
	t.Helper()
	html := func(style string) string {
		return head + fmt.Sprintf(`<p style="font-family:'%s';font-size:20px;%s">%c%c</p>`, family, style, a, b)
	}
	pair := string([]rune{a, b})
	var unkerned float64
	for _, tc := range []struct {
		style string
		kern  bool
	}{
		{"", false},
		{"text-rendering:optimizeSpeed", false},
		{"font-kerning:none;text-rendering:optimizeLegibility", false},
		{"text-rendering:optimizeLegibility", true},
		{"text-rendering:geometricPrecision", true},
		{"font-kerning:normal", true},
		{"-webkit-font-kerning:normal", true},
	} {
		d := New(NoPDFCompression(true))
		d.AddHTML(html(tc.style))
		it := textItem(t, render(t, d).objs[0], pair)
		f := it.Face
		require.False(t, f.IsStandard() || f.Family() != family, "%s drawn in %s", family, f.PostScriptName())
		sum := (f.Advance(a) + f.Advance(b)) * 20 / 1000
		k := f.Kern(f.GlyphID(a), f.GlyphID(b)) * 20 / 1000
		require.Negative(t, k, "%s has no %s kerning", family, pair)
		// Unkerned text is laid out word by word in whole pixels.
		want := math.Round(font.FixedAdvance(f.Advance(a), 20) + font.FixedAdvance(f.Advance(b), 20))
		if tc.kern {
			want = sum + k
		}
		assert.True(t, near(it.W, want), "%s, %q: width %v, want %v (advances %v)", family, tc.style, it.W, want, sum)
		assert.Equal(t, tc.kern, it.Kern, "%s, %q", family, tc.style)
		if tc.style == "" {
			unkerned = it.W
		} else if tc.kern {
			assert.Less(t, it.W, unkerned, "%s, %q: kerned width", family, tc.style)
		}
		data, err := d.Bytes()
		require.NoError(t, err)
		tj := kernTJ(f, a, b)
		assert.Equal(t, tc.kern, strings.Contains(string(data), tj), "%s, %q: content stream has %s", family, tc.style, tj)
	}
}

// TestKerningSystemFont checks kerning end to end with an installed font
// that kerns A-V (skipped when there is none).
func TestKerningSystemFont(t *testing.T) {
	c := font.NewCollection()
	for _, family := range []string{"Arial", "Liberation Sans", "DejaVu Sans", "Times New Roman", "Helvetica"} {
		f := c.Match([]string{family}, 400, false)
		if f.IsStandard() || f.Family() != family || f.Kern(f.GlyphID('A'), f.GlyphID('V')) >= 0 {
			continue
		}
		checkKerning(t, "", family, 'A', 'V')
		return
	}
	t.Skip("no installed font with A-V kerning")
}

// TestKerningFontFace checks kerning end to end with the synthetic kerned
// CFF font as a web font, on every platform.
func TestKerningFontFace(t *testing.T) {
	data, err := os.ReadFile("internal/font/testdata/synth-kern.otf")
	require.NoError(t, err)
	head := `<style>@font-face { font-family: "Web Kern"; src: url(data:font/otf;base64,` +
		base64.StdEncoding.EncodeToString(data) + `) format("opentype") }</style>`
	checkKerning(t, head, "Web Kern", 'A', 'B')
}
