package layout

import (
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// ibs is a run of adjacent inline-blocks of the given widths: its
// min-content width is the widest one, its max-content width their sum.
func ibs(ws ...int) string {
	var b strings.Builder
	for _, w := range ws {
		b.WriteString(`<span style="display:inline-block;height:4px;width:` + strconv.Itoa(w) + `px"></span>`)
	}
	return b.String()
}

// TestTableColumnsLikeQtWebKit checks the column widths of a 600px table
// with two 50% columns under a spanning cell against wkhtmltopdf. The
// spanning cell's min-content width is shared in proportion to the
// columns' max-content widths, and percentage columns that ask for more
// than the table has give it back from the last one.
func TestTableColumnsLikeQtWebKit(t *testing.T) {
	tests := []struct {
		name       string
		span       int
		col1, col2 []int
		want       float64 // x of the second column
	}{
		// mins 300 and 400 make the table 700px wide, all taken by the mins.
		{"span by max-content", 700, []int{300}, []int{100, 50, 50, 50, 50, 50, 50}, 300},
		// mins 440 and 110; 50% of 600 for the second column overflows and
		// is taken back from it.
		{"percent overflow", 550, []int{200, 200, 200, 200}, []int{100, 100}, 440},
		// no spanning cell: both columns get their 50%.
		{"plain percent", 0, []int{100}, []int{100}, 300},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			span := ""
			if tt.span > 0 {
				span = `<tr><td colspan="2">` + ibs(tt.span) + `</td></tr>`
			}
			r := run(t, reset+`<style>td{padding:0}</style><table width="600" cellspacing="0" cellpadding="0">`+span+
				`<tr><td width="50%">`+ibs(tt.col1...)+`</td><td width="50%">`+ibs(tt.col2...)+`<div>R</div></td></tr></table>`, 800, 0)
			assert.InDelta(t, tt.want, find(t, r, "R").X, 0.5)
		})
	}
}
