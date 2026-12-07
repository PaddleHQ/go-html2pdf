package layout

import (
	"fmt"
	"strings"
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/css"
	"github.com/PaddleHQ/go-html2pdf/internal/dom"
	"github.com/PaddleHQ/go-html2pdf/internal/font"

	"github.com/stretchr/testify/assert"
)

// TestStrutChainLinear checks that a deep chain of first children moving to
// the next page together is laid out again once, not once per level.
func TestStrutChainLinear(t *testing.T) {
	const depth = 500
	doc := `<div style="height:90px"></div>` + strings.Repeat("<div>", depth) + "A<br>B" + strings.Repeat("</div>", depth)
	cas := css.NewCascade()
	cas.Add(css.DefaultUA(), css.OriginUA)
	cas.Add(css.Parse(`body{margin:0;font:10px/20px Helvetica}`, css.Options{Media: "screen", ViewportWidth: 400}), css.OriginAuthor)
	// Check runs once per checkEvery blocks laid out: its calls count the work.
	work := func(pageH float64) (int, *Result) {
		n := 0
		r := Layout(dom.Parse(doc), Config{
			Width: 400, PageHeight: pageH, Fonts: font.NewEmptyCollection(), Cascade: cas,
			Check: func(int) error { n++; return nil },
		})
		assert.NoError(t, r.Err)
		return n, r
	}
	flat, _ := work(0)
	paged, r := work(100)
	assert.InDelta(t, 100, find(t, r, "A").Y, 0.001, "the chain starts the next page")
	assert.LessOrEqual(t, paged, 3*flat+3, "the chain is laid out again once")
}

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
		{"a block starting the page moves by its glyphs above it", 100, `<div style="line-height:10px">A</div>`, "A", 101},
		{"glyphs above a block's top start the page", 101, `<p style="line-height:4px">A</p>`, "A", 104},
		{"a parent moves as far, its padding coming on top", 93, `<div style="padding-top:1px"><p style="line-height:4px">A</p></div>`, "A", 105},
		{"glyphs above the document cross no page", 0, `<p style="line-height:4px">A</p>`, "A", 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc := fmt.Sprintf(`%s<div style="height:%dpx"></div>%s`, reset, tc.spacer, tc.html)
			assert.InDelta(t, tc.want, find(t, run(t, doc, 400, 100), tc.marker).Y, 0.001)
		})
	}
}
