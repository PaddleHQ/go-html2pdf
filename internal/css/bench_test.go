package css_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/css"
	"github.com/PaddleHQ/go-html2pdf/internal/dom"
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

func benchDOM(n int) *dom.Node {
	var sb strings.Builder
	sb.WriteString("<html><body>")
	for i := range n {
		fmt.Fprintf(&sb, `<div class="c%d box" id="d%d" style="margin:1px"><p>text <b class="c%d">b</b> <a href="#">a</a></p>`, i%50, i, i%30)
		if i%10 == 0 {
			sb.WriteString(`<table><tr><td data-x="1">a<td>b</table><ul><li>1<li>2<li>3</ul>`)
		}
		sb.WriteString("</div>")
	}
	sb.WriteString("</body></html>")
	return dom.Parse(sb.String())
}

func BenchmarkParseSheet(b *testing.B) {
	src := benchSheet(5000)
	b.SetBytes(int64(len(src)))
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		css.Parse(src, css.Options{Media: "print", ViewportWidth: 800})
	}
}

// BenchmarkCompute resolves the cascade of every element of a 5,000-block
// document against the UA sheet and a 1,000-rule author sheet.
func BenchmarkCompute(b *testing.B) {
	doc := benchDOM(5000)
	cas := css.NewCascade()
	cas.Add(css.DefaultUA(), css.OriginUA)
	cas.Add(css.Parse(benchSheet(1000), css.Options{Media: "print", ViewportWidth: 800}), css.OriginAuthor)
	var els []*dom.Node
	doc.Walk(func(n *dom.Node) bool {
		if n.Type == dom.ElementNode {
			els = append(els, n)
		}
		return true
	})
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for _, n := range els {
			cas.Compute(n)
		}
	}
	b.ReportMetric(float64(len(els)), "elements")
}
