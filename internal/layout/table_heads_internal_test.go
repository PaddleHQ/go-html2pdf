package layout

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHeadOverlaysSplitRow(t *testing.T) {
	// A 30-line row runs from 20 to 620 on 300px pages: QtWebKit paints the
	// header over the top of pages 2 and 3 and leaves the lines in place.
	lines := strings.Repeat("x<br>", 29) + "last"
	r := run(t, reset+`<style>table{border-spacing:0} td,th{padding:0}</style><table>
		<thead><tr><th style="background:red">HEAD</th></tr></thead>
		<tbody><tr><td>`+lines+`</td></tr></tbody></table>`, 400, 300)
	assert.InDeltaSlice(t, []float64{0, 300, 600}, rectTops(r, red), 0.01, "header tops")
	last := find(t, r, "last")
	assert.InDelta(t, 600, last.Y, 6, "the row's lines do not move")
	// the repeated header comes after the content, so it is painted over it
	var lastAt, headAt int
	for i, it := range r.Items {
		switch {
		case it.Kind == IText && it.Text == "last":
			lastAt = i
		case it.Kind == IText && it.Text == "HEAD":
			headAt = i
		}
	}
	require.Positive(t, lastAt)
	assert.Greater(t, headAt, lastAt, "the last header is drawn after the row")
}

func TestHeadOverlayNeedsABodyRow(t *testing.T) {
	// a table of header rows only has nothing to repeat them over
	lines := strings.Repeat("x<br>", 29) + "last"
	r := run(t, reset+`<table><thead><tr><th style="background:red">`+lines+`</th></tr></thead></table>`, 400, 300)
	assert.Len(t, rects(r, red), 1, "header rows are not repeated over themselves")
}

func TestFootRepeatsAtPageBottom(t *testing.T) {
	// 20 rows of 20px on 300px pages: a row stays on the page only if the
	// 20px footer fits under it, and the footer closes each page.
	rows := strings.Repeat("<tr><td>r</td></tr>", 20)
	r := run(t, reset+`<style>table{border-spacing:0} td{padding:0}</style><table>
		<tfoot><tr><td style="background:red">FOOT</td></tr></tfoot><tbody>`+rows+`</tbody></table>`, 400, 300)
	assert.InDeltaSlice(t, []float64{280, 420}, rectTops(r, red), 0.01, "footer tops")
}

// rectTops returns the tops of the rectangles of color c, in paint order.
func rectTops(r *Result, c Color) []float64 {
	rs := rects(r, c)
	tops := make([]float64, len(rs))
	for i := range rs {
		tops[i] = rs[i].Y
	}
	return tops
}
