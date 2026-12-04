package html2pdf_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/PaddleHQ/go-html2pdf"
	"github.com/stretchr/testify/require"
)

// reportHTML builds a table-heavy report of the shape that dominates real
// workloads: a styled data table with many rows followed by many paragraphs.
func reportHTML(rows, paras int) string {
	var sb strings.Builder
	sb.WriteString(`<!doctype html><html><head><style>
body { font-family: sans-serif; font-size: 12px; color: #222 }
h1 { font-size: 20px; border-bottom: 2px solid #448 }
table.data { width: 100%; border-collapse: collapse }
table.data th { background: #eef; text-align: left; padding: 4px 6px }
table.data td { padding: 3px 6px; border-bottom: 1px solid #ddd }
table.data tr:nth-child(even) td { background: #f8f8f8 }
td.num { text-align: right; font-variant-numeric: tabular-nums }
td.status .ok { color: green } td.status .bad { color: #a00; font-weight: bold }
p.note { margin: 6px 0; line-height: 1.4 } p.note em { color: #555 }
</style></head><body><h1>Quarterly report</h1>
<table class="data"><thead><tr><th>ID</th><th>Name</th><th>Region</th><th>Amount</th><th>Status</th></tr></thead><tbody>
`)
	for i := range rows {
		status := `<span class="ok">ok</span>`
		if i%7 == 0 {
			status = `<span class="bad">late</span>`
		}
		fmt.Fprintf(&sb, `<tr><td>%d</td><td>Customer %d</td><td>Region %d</td><td class="num">%d.%02d</td><td class="status">%s</td></tr>`+"\n",
			i, i, i%12, i*37%10000, i%100, status)
	}
	sb.WriteString("</tbody></table>\n")
	for i := range paras {
		fmt.Fprintf(&sb, `<p class="note">Note %d: the figures above are <em>provisional</em> and subject to revision once the period closes; see appendix %d.</p>`+"\n", i, i%9)
	}
	sb.WriteString("</body></html>")
	return sb.String()
}

func BenchmarkFromHTMLReport(b *testing.B) {
	html := reportHTML(5000, 1000)
	b.SetBytes(int64(len(html)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, err := html2pdf.FromHTML(b.Context(), html)
		require.NoError(b, err)
	}
}
