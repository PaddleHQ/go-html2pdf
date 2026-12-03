package css

import (
	"fmt"
	"strings"
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/dom"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestSiblingScanMemo checks that "~" matching through the cascade agrees
// with plain backtracking and scans each sibling once per rule part, not
// once per later sibling.
func TestSiblingScanMemo(t *testing.T) {
	const n = 2000
	var b strings.Builder
	b.WriteString("<div>")
	for i := range n {
		switch i {
		case 500:
			b.WriteString(`<h2 class=x></h2>`)
		case 1500:
			b.WriteString(`<p class=y></p>`)
		default:
			fmt.Fprintf(&b, "<p>%d</p> t <!--c-->", i)
		}
	}
	b.WriteString("</div>")
	doc := dom.Parse(b.String())
	for _, src := range []string{".nomatch ~ p", ".x ~ p", "h2 ~ .y ~ p", "div > .x ~ p"} {
		c := NewCascade()
		c.Add(Parse(src+" { color: red }", Options{}), OriginAuthor)
		sel, ok := parseSelector(src)
		require.True(t, ok, src)
		doc.Walk(func(e *dom.Node) bool {
			if e.Type == dom.ElementNode {
				want := sel.match(&matchCtx{}, e, 0)
				assert.Equal(t, want, c.Compute(e)["color"] == "red", "%s on <%s>", src, e.Tag)
			}
			return true
		})
		c.main.sibs.mu.Lock()
		memo := len(c.main.sibs.m)
		c.main.sibs.mu.Unlock()
		assert.LessOrEqual(t, memo, 2*(n+1), "%s: memo entries", src)
	}
}

// TestQuirksUA checks that in quirks mode a table does not inherit font
// settings, as in WebKit's quirks.css.
func TestQuirksUA(t *testing.T) {
	doc := dom.Parse(`<body style="font-size:11px; font-weight:bold"><table id=t><tr><td>x</table>`)
	require.True(t, doc.Quirks())
	c := NewCascade()
	c.Add(DefaultUA(), OriginUA)
	c.Add(QuirksUA(), OriginUA)
	got := c.Compute(doc.FindAll("table")[0])
	assert.Equal(t, "medium", got["font-size"])
	assert.Equal(t, "normal", got["font-weight"])
	assert.Equal(t, "normal", got["line-height"])
}

// TestRepeatedClassTestedOnce checks that a class named twice in a short
// class attribute matches its rules once.
func TestRepeatedClassTestedOnce(t *testing.T) {
	ix := newRuleIndex()
	sheet := Parse(".a { color: red } .a.b { color: blue }", Options{})
	for i, r := range sheet.rules {
		for _, s := range r.sels {
			ix.add(&entry{sel: s, decls: r.decls, origin: OriginAuthor, order: i})
		}
	}
	for _, class := range []string{"a a a", "a b a b", strings.TrimSpace(strings.Repeat("a ", 200))} {
		n := dom.Parse(`<p class="` + class + `">`).Find("p")
		got := ix.matches(n, ^uint64(0), nil)
		want := 1
		if strings.Contains(class, "b") {
			want = 2
		}
		assert.Len(t, got, want, "class=%q", class)
	}
}
