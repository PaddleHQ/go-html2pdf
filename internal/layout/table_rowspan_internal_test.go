package layout

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestTableRowspanAcrossRows(t *testing.T) {
	r := run(t, reset+`<style>td{padding:0}</style><table style="border-spacing:0"><tr><td rowspan="3" style="vertical-align:bottom">TALL</td><td>a</td></tr>
<tr><td>b</td></tr><tr><td>c</td><td rowspan="2">Z</td></tr><tr><td>d</td></tr></table>`, 400, 0)
	// rows are 20px each; the rowspan-3 cell covers the first three rows and
	// is bottom aligned, so its text sits on the third row.
	assert.InDelta(t, 40, find(t, r, "TALL").Y, 0.01, "TALL y")
	assert.InDelta(t, 40, find(t, r, "c").Y, 0.01, "c y")
	assert.InDelta(t, 60, find(t, r, "d").Y, 0.01, "d y")
}

func TestTableRowspanGrowsLastRow(t *testing.T) {
	// the spanning cell is taller than the two rows it covers, so the last
	// covered row must grow to fit it.
	r := run(t, reset+`<style>td{padding:0}</style><table style="border-spacing:0"><tr><td rowspan="2"><p>1</p><p>2</p><p>3</p><p>4</p></td><td>a</td></tr>
<tr><td>b</td></tr><tr><td>c</td><td>d</td></tr></table>`, 400, 0)
	assert.InDelta(t, 40, find(t, r, "b").Y, 0.01, "b y, want middle aligned in the grown row")
	assert.InDelta(t, 80, find(t, r, "c").Y, 0.01, "c y")
}

func benchTable(b *testing.B, rows int) {
	var sb strings.Builder
	sb.WriteString(reset + "<table>")
	for i := range rows {
		if i%3 == 0 {
			sb.WriteString(`<tr><td rowspan="3">x</td><td>y</td></tr>`)
		} else {
			sb.WriteString("<tr><td>a</td><td>b</td></tr>")
		}
	}
	sb.WriteString("</table>")
	html := sb.String()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		run(&testing.T{}, html, 600, 0)
	}
}

func BenchmarkTable5k(b *testing.B)  { benchTable(b, 5000) }
func BenchmarkTable20k(b *testing.B) { benchTable(b, 20000) }
func BenchmarkTable40k(b *testing.B) { benchTable(b, 40000) }
