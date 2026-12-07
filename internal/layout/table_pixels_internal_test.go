package layout

import (
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestTableColumnsInWholePixels checks column edges measured from
// wkhtmltopdf 0.12.6: QtWebKit's table layout works in whole pixels,
// truncating each percentage, the excess over 100% and every share of the
// space left over.
func TestTableColumnsInWholePixels(t *testing.T) {
	for _, tc := range []struct {
		width int
		cols  []string
		want  []float64
	}{
		{493, []string{"40%", "10%", "25%", "15%", "25%"}, []float64{0, 198, 247, 370, 443}},
		{555, []string{"40%", "10%", "25%", "15%", "25%"}, []float64{0, 223, 279, 417, 500}},
		{538, []string{"33%", "33%", "34%"}, []float64{0, 178, 356}},
		{517, []string{"17%", "23%", "50%"}, []float64{0, 97, 228}},
		{538, []string{"37%", "", "21%"}, []float64{0, 199, 426}},
		{538, []string{"", "", ""}, []float64{0, 179, 358}},
	} {
		var b strings.Builder
		for i, w := range tc.cols {
			attr := ""
			if w != "" {
				attr = ` width="` + w + `"`
			}
			b.WriteString(`<td` + attr + `>c` + strconv.Itoa(i) + `</td>`)
		}
		r := run(t, reset+`<table style="width:`+strconv.Itoa(tc.width)+`px;border-spacing:0" cellpadding="0"><tr>`+b.String()+`</tr></table>`, 700, 0)
		for i, want := range tc.want {
			assert.InDelta(t, want, find(t, r, "c"+strconv.Itoa(i)).X, 0.01, "%dpx %v: column %d", tc.width, tc.cols, i)
		}
	}
}
