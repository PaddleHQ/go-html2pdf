package layout

import (
	"strings"
	"testing"
)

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
	for b.Loop() {
		run(b, html, 600, 0)
	}
}

func BenchmarkTable5k(b *testing.B)  { benchTable(b, 5000) }
func BenchmarkTable20k(b *testing.B) { benchTable(b, 20000) }
func BenchmarkTable40k(b *testing.B) { benchTable(b, 40000) }
