package layout

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// lineTexts joins the text items of each line, in order.
func lineTexts(t *testing.T, html string, width float64) []string {
	t.Helper()
	var ys []float64
	lines := map[float64]string{}
	items := texts(run(t, reset+html, width, 0))
	for i := range items {
		it := &items[i]
		if _, ok := lines[it.Y]; !ok {
			ys = append(ys, it.Y)
		}
		lines[it.Y] += it.Text
	}
	out := make([]string, len(ys))
	for i, y := range ys {
		out[i] = lines[y]
	}
	return out
}

// As in QtWebKit, word-break: break-all breaks any word that overflows the
// rest of the line; break-word moves a word that fits a whole line to the
// next one and breaks only a longer word. A space after the last piece stays.
func TestWordBreak(t *testing.T) {
	const text = "abcdef abcdefghij abcdefghijklmnopqrstuvwxyz qr"
	cases := map[string][]string{
		"word-break:break-all":     {"abcdef abcd", "efghij abcdef", "ghijklmnopqr", "stuvwxyz qr"},
		"word-break:break-word":    {"abcdef", "abcdefghij ab", "cdefghijklmn", "opqrstuvwxy", "z qr"},
		"overflow-wrap:break-word": {"abcdef", "abcdefghij ab", "cdefghijklmn", "opqrstuvwxy", "z qr"},
		"word-break:normal":        {"abcdef", "abcdefghij", "abcdefghijklmnopqrstuvwxyz", "qr"},
	}
	for style, want := range cases {
		t.Run(style, func(t *testing.T) {
			assert.Equal(t, want, lineTexts(t, `<p style="`+style+`">`+text+`</p>`, 60))
		})
	}
}

// QtWebKit breaks simple text on QFontMetrics widths, each glyph rounded to a
// whole pixel: ten 10px Helvetica "i"s sum to 22.19 in 26.6 advances but 20 rounded, so 21px holds ten.
func TestWordBreakGlyphRounding(t *testing.T) {
	text := strings.Repeat("i", 20)
	want := []string{strings.Repeat("i", 10), strings.Repeat("i", 10)}
	for _, style := range []string{"word-break:break-all", "word-break:break-word", "overflow-wrap:break-word"} {
		t.Run(style, func(t *testing.T) {
			assert.Equal(t, want, lineTexts(t, `<p style="`+style+`">`+text+`</p>`, 21))
		})
	}
}
