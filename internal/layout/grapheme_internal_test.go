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
	}
	for name, html := range cases {
		t.Run(name, func(t *testing.T) {
			for width := 11.0; width < 40; width += 3 {
				items := texts(run(t, reset+html, width, 0))
				require.Greater(t, len(items), 1, "width %v: the text must wrap", width)
				for i, it := range items {
					first, _ := utf8.DecodeRuneInString(it.Text)
					last, _ := utf8.DecodeLastRuneInString(it.Text)
					assert.False(t, joins(0, first), "width %v: line %d starts inside a cluster: %+q", width, i, it.Text)
					assert.NotEqual(t, zwj, last, "width %v: line %d ends with a joiner: %+q", width, i, it.Text)
				}
			}
		})
	}
}
