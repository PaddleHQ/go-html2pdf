package layout

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestLinesPaginateByGlyphs checks how a line meets a page boundary, as
// measured from wkhtmltopdf 0.12.6 with the same geometry: QtWebKit tests
// and moves a line by its glyphs, not its line box, and moves a block whose
// first line crosses as a whole, with its first-child ancestors. The lines
// here are 20px tall with glyphs from 3px to 16px below their top, on 100px
// pages.
func TestLinesPaginateByGlyphs(t *testing.T) {
	cases := []struct {
		name   string
		spacer int // px above the content
		html   string
		marker string
		want   float64 // top of the marker's line
	}{
		{"line box crosses, glyphs do not", 63, `<p>A<br>B</p>`, "B", 83},
		{"glyphs cross and start the next page", 70, `<p>A<br>B</p>`, "B", 97},
		{"first line moves its block, padding and all", 76, `<div style="padding-top:10px">A<br>B</div>`, "A", 110},
		{"glyphs taller than the line", 75, `<div style="line-height:10px">A<br>B<br>C</div>`, "C", 101},
		{"a first child takes its parent along", 80, `<div style="padding-top:6px"><p>A<br>B</p></div>`, "A", 106},
		{"a later child moves alone", 76, `<div style="padding-top:6px"><div style="height:4px"></div><p>A<br>B</p></div>`, "A", 100},
		{"a block starting the page stays", 100, `<div style="line-height:10px">A</div>`, "A", 100},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc := fmt.Sprintf(`%s<div style="height:%dpx"></div>%s`, reset, tc.spacer, tc.html)
			assert.InDelta(t, tc.want, find(t, run(t, doc, 400, 100), tc.marker).Y, 0.001)
		})
	}
}
