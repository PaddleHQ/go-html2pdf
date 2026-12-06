package layout

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Lines break between grapheme clusters, never before a combining mark, a
// variation selector or a zero-width joiner, nor after a joiner.
func TestBreaksKeepGraphemeClusters(t *testing.T) {
	cases := map[string]string{
		"combining marks":     `<p style="word-wrap:break-word">` + strings.Repeat("e\u0301\u0323", 30) + `</p>`,
		"variation selectors": `<p style="word-wrap:break-word">` + strings.Repeat("\u2764\ufe0f", 30) + `</p>`,
		"zwj sequences":       `<p style="word-wrap:break-word">` + strings.Repeat("\U0001F469\u200d\U0001F4BB", 30) + `</p>`,
		"after cjk":           `<p>` + strings.Repeat("\u304b\u3099", 30) + `</p>`,
		"after hyphen":        `<p>` + strings.Repeat("ab-\u0301cd-", 30) + `</p>`,
		"flags":               `<p style="word-wrap:break-word">` + strings.Repeat("\U0001F1EC\U0001F1E7\U0001F1EB\U0001F1F7", 15) + `</p>`,
		"skin tones":          `<p style="word-wrap:break-word">` + strings.Repeat("\U0001F44B\U0001F3FD", 30) + `</p>`,
		"emoji tags": `<p style="word-wrap:break-word">` +
			strings.Repeat("\U0001F3F4\U000E0067\U000E0062\U000E0065\U000E006E\U000E0067\U000E007F", 15) + `</p>`,
		"hangul jamo":     `<p style="word-wrap:break-word">` + strings.Repeat("\u1100\u1161\u11a8\u1102\u1162", 30) + `</p>`,
		"hangul syllable": `<p style="word-wrap:break-word">` + strings.Repeat("\uac00\u11a8\uac01\u11a8", 30) + `</p>`,
	}
	for name, html := range cases {
		t.Run(name, func(t *testing.T) {
			for width := 11.0; width < 40; width += 3 {
				items := texts(run(t, reset+html, width, 0))
				require.Greater(t, len(items), 1, "width %v: the text must wrap", width)
				var prev rune
				for i, it := range items {
					first, _ := utf8.DecodeRuneInString(it.Text)
					last, _ := utf8.DecodeLastRuneInString(it.Text)
					assert.False(t, joins(prev, first), "width %v: line %d starts inside a cluster: %+q", width, i, it.Text)
					assert.NotEqual(t, zwj, last, "width %v: line %d ends with a joiner: %+q", width, i, it.Text)
					assert.Zero(t, utf8.RuneCountInString(strings.Map(keepRegional, it.Text))%2,
						"width %v: line %d splits a flag: %+q", width, i, it.Text)
					prev = last
				}
			}
		})
	}
}

// keepRegional keeps only regional indicators, for counting them.
func keepRegional(r rune) rune {
	if isRegionalIndicator(r) {
		return r
	}
	return -1
}

// As in QtWebKit, a CJK line never starts with closing punctuation or a
// small kana, nor ends with an opening bracket.
func TestCJKLineBreakPunctuation(t *testing.T) {
	text := strings.Repeat("日本語の文章です。「引用」とキャッシュ、句点ー々。", 6)
	for width := 40.0; width < 200; width += 7 {
		lines := map[float64]string{}
		var ys []float64
		for _, it := range texts(run(t, reset+`<p>`+text+`</p>`, width, 0)) {
			if _, ok := lines[it.Y]; !ok {
				ys = append(ys, it.Y)
			}
			lines[it.Y] += it.Text
		}
		require.Greater(t, len(ys), 1, "width %v: the text must wrap", width)
		for i, y := range ys {
			l := lines[y]
			first, _ := utf8.DecodeRuneInString(l)
			last, _ := utf8.DecodeLastRuneInString(l)
			assert.NotContains(t, noLineStart, string(first), "width %v: line %d starts with %q: %q", width, i, first, l)
			assert.NotContains(t, noLineEnd, string(last), "width %v: line %d ends with %q: %q", width, i, last, l)
		}
	}
}
