package css_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/css"
)

// benchSheet builds a stylesheet of about n rules mixing simple, compound,
// descendant and structural selectors.
func benchSheet(n int) string {
	var sb strings.Builder
	sb.WriteString("@media print{.noprint{display:none}}@media (min-width:600px){.wide{width:50%}}\n")
	for i := range n {
		switch i % 5 {
		case 0:
			fmt.Fprintf(&sb, ".c%d{color:#%06x;margin:%dpx 4px}\n", i, i*977%0xffffff, i%20)
		case 1:
			fmt.Fprintf(&sb, "div.c%d > p{font:%dpx/1.4 Helvetica,sans-serif;text-align:left}\n", i, 8+i%10)
		case 2:
			fmt.Fprintf(&sb, "#d%d a:hover, .box .c%d b{font-weight:bold;border:1px solid rgba(0,0,0,.5)}\n", i, i)
		case 3:
			fmt.Fprintf(&sb, "li:nth-child(%dn+1){background:#eee url(i%d.png) no-repeat}\n", i%4+2, i)
		default:
			fmt.Fprintf(&sb, "td[data-x=\"%d\"] + td, p:first-child{padding:2px 3px !important}\n", i)
		}
	}
	return sb.String()
}

func BenchmarkParseSheet(b *testing.B) {
	src := benchSheet(5000)
	b.SetBytes(int64(len(src)))
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		css.Parse(src, css.Options{Media: "print", ViewportWidth: 800})
	}
}
