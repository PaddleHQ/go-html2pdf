package dom_test

import (
	"strings"
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/dom"

	"github.com/stretchr/testify/require"
)

// FuzzParse checks that the HTML parser never panics and terminates on any
// input, and that the tree it returns is consistent.
func FuzzParse(f *testing.F) {
	for _, s := range []string{
		"", "<", "<>", "</", "<!", "<!--", "<!-- x --", "<![CDATA[x]]>", "<?php ?>", "&", "&#", "&#x;", "&#xFFFFFFFF;", "&amp", "&nosuch;",
		`a</x>b</y>c<p>d</z>e</p>f<!--k-->g`,
		`<div id=main class="  a b-c  d "><p>one <b>two</b></p><p>three</p><!--c--></div><span>s</span>`,
		`<!DOCTYPE html><html><head><title>T</title><style>p{color:red}</style><script>if(a<b){}</script></head><body><p>x</body></html>`,
		`<table><tr><td rowspan=5 colspan=9>x<td>y<tr><th>h</table>`, "<ul><li>a<li>b<ol><li>c</ul>", "<p>a<p>b<div>c<p>d",
		`<a href="x" href="y" =bad "q" 'r' a=b=c>t</a>`, `<img src='a'alt="b"/><br/><input disabled value=x>`,
		"<textarea><b>raw</b></textarea><title>a<b>c</title><pre>\n\nx</pre>", "<svg><path d='M0 0'/><foreignObject><p>x</p></foreignObject></svg>",
		strings.Repeat("<div>", 300), strings.Repeat("<b><i>", 200) + "x", "\x00<p\x00a=\x00>\xff\xfe",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, src string) {
		doc := dom.Parse(src)
		require.NotNil(t, doc, "Parse returned nil")
		n := 0
		doc.Walk(func(c *dom.Node) bool {
			n++
			for _, k := range c.Children() {
				require.Same(t, c, k.Parent, "child of <%s> has wrong parent", c.Tag)
			}
			return true
		})
		_ = doc.Text()
		_ = doc.Find("body")
		_ = doc.FindAll("p")
	})
}
