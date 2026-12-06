package layout

import (
	"fmt"
	"strings"
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/css"
	"github.com/PaddleHQ/go-html2pdf/internal/dom"
	"github.com/PaddleHQ/go-html2pdf/internal/font"

	"github.com/stretchr/testify/require"
)

// benchLayoutDoc is a mixed document: paragraphs with inline markup, floats,
// a flex row, lists and a small table, repeated n times.
func benchLayoutDoc(n int) string {
	var sb strings.Builder
	sb.WriteString(`<style>body{font:11px/1.4 Helvetica} p{margin:0 0 6px} .f{float:left;width:60px;height:30px;background:#ccc}
.row{display:flex;gap:4px}.row>div{flex:1} td{border:1px solid #888;padding:2px}</style>`)
	for i := range n {
		fmt.Fprintf(&sb, `<div class="f"></div><p>Paragraph %d with <b>bold</b>, <i>italic</i> and <a href="#a%d">a link</a>, long enough to wrap over several lines of the page width.</p>`, i, i)
		if i%5 == 0 {
			sb.WriteString(`<div class="row"><div>one</div><div>two two two</div><div>three</div></div><ul><li>a<li>b</ul>`)
			sb.WriteString(`<table><tr><td>1<td>2<td>3<tr><td>4<td>5<td>6</table>`)
		}
	}
	return sb.String()
}

// BenchmarkLayout measures Layout alone: the document is parsed and its
// cascade built once outside the timed loop. Standard fonts only.
func BenchmarkLayout(b *testing.B) {
	doc := dom.Parse(benchLayoutDoc(3000))
	cas := css.NewCascade()
	cas.Add(css.DefaultUA(), css.OriginUA)
	doc.Walk(func(n *dom.Node) bool {
		if n.Type == dom.ElementNode && n.Tag == "style" {
			cas.Add(css.Parse(n.Text(), css.Options{Media: "print", ViewportWidth: 800}), css.OriginAuthor)
		}
		return true
	})
	cfg := Config{Width: 800, PageHeight: 1100, Fonts: font.NewEmptyCollection(), Cascade: cas}
	b.ReportAllocs()
	for b.Loop() {
		r := Layout(doc, cfg)
		require.NotEmpty(b, r.Items, "no items")
	}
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
	for b.Loop() {
		run(b, html, 600, 0)
	}
}

func BenchmarkTable5k(b *testing.B)  { benchTable(b, 5000) }
func BenchmarkTable20k(b *testing.B) { benchTable(b, 20000) }
func BenchmarkTable40k(b *testing.B) { benchTable(b, 40000) }
