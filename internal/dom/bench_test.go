package dom_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/dom"

	"github.com/stretchr/testify/require"
)

// benchDocument builds a deterministic document of about n block elements
// with nested inline markup, attributes, entities, a table and a list.
func benchDocument(n int) string {
	var sb strings.Builder
	sb.WriteString(`<!DOCTYPE html><html><head><title>Bench</title><style>p{color:red}</style></head><body>`)
	for i := range n {
		fmt.Fprintf(&sb, `<div class="c%d box" id="d%d"><p>Text &amp; <b>bold <i>both</i></b> &lt;x&gt; <a href="/x?a=1&b=2">link</a><br>more</p>`, i%7, i)
		if i%10 == 0 {
			sb.WriteString(`<table><tr><td>a<td>b<tr><td>c<td>d</table><ul><li>one<li>two</ul>`)
		}
		sb.WriteString(`</div>`)
	}
	sb.WriteString(`</body></html>`)
	return sb.String()
}

func BenchmarkParse(b *testing.B) {
	src := benchDocument(10000)
	b.SetBytes(int64(len(src)))
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		require.NotNil(b, dom.Parse(src), "nil document")
	}
}
