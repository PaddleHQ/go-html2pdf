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
				assert.Equal(t, want, c.Compute(e).strs()["color"] == "red", "%s on <%s>", src, e.Tag)
			}
			return true
		})
		memo := len(c.main.sibs.m)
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
	got := c.Compute(doc.FindAll("table")[0]).strs()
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

// TestSiblingPseudosMixed checks structural pseudo-classes against a brute
// force scan on sibling lists with text, comments and mixed tags.
func TestSiblingPseudosMixed(t *testing.T) {
	doc := dom.Parse(`<body><div id=r>x<p id=a>1</p> t <!--c--><span id=b></span>y<p id=c></p><p id=d></p><em id=e></em><span id=f></span>
	<p id=g></p>z</div><div id=s><b id=only></b>text</div><div id=u>text only</div></body>`)
	sels := []string{
		"p:first-child", "p:last-child", "span:only-child", "b:only-child", "b:only-of-type",
		"p:first-of-type", "p:last-of-type", "em:only-of-type", "span:first-of-type", "span:last-of-type",
		"p:nth-child(odd)", "*:nth-child(3)", "*:nth-last-child(2)", "p:nth-of-type(2)", "p:nth-last-of-type(2)",
		"span:nth-of-type(n+2)", ":nth-child(-n+2)", "p:not(:nth-child(2))",
	}
	matched := 0
	for _, sel := range sels {
		c := NewCascade()
		c.Add(Parse(sel+" { -x-test: yes }", Options{}), OriginAuthor)
		doc.Walk(func(n *dom.Node) bool {
			if n.Type != dom.ElementNode || n.Parent.Type != dom.ElementNode {
				return true
			}
			got := c.Compute(n).strs()["-x-test"] == "yes"
			if got {
				matched++
			}
			assert.Equal(t, bruteMatch(sel, n), got, "%s on #%s", sel, n.Attr("id"))
			return true
		})
	}
	assert.GreaterOrEqual(t, matched, 20, "test is not exercising anything")
}

// bruteMatch evaluates the supported test selectors with plain scans.
func bruteMatch(sel string, n *dom.Node) bool {
	tag, pseudo, _ := strings.Cut(sel, ":")
	if strings.HasPrefix(sel, "p:not(") {
		return n.Tag == "p" && !bruteMatch(":nth-child(2)", n)
	}
	if tag != "" && tag != "*" && tag != n.Tag {
		return false
	}
	var sibs, same []*dom.Node
	for c := n.Parent.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == dom.ElementNode {
			sibs = append(sibs, c)
			if c.Tag == n.Tag {
				same = append(same, c)
			}
		}
	}
	idx := func(l []*dom.Node) int {
		for i, s := range l {
			if s == n {
				return i + 1
			}
		}
		return 0
	}
	ci, ti := idx(sibs), idx(same)
	cl, tl := len(sibs)-ci+1, len(same)-ti+1
	nth := func(expr string, pos int) bool {
		switch expr {
		case "odd":
			return pos%2 == 1
		case "3", "2":
			return fmt.Sprint(pos) == expr
		case "n+2":
			return pos >= 2
		case "-n+2":
			return pos <= 2
		}
		panic(expr)
	}
	switch pseudo {
	case "first-child":
		return ci == 1
	case "last-child":
		return cl == 1
	case "only-child":
		return ci == 1 && cl == 1
	case "first-of-type":
		return ti == 1
	case "last-of-type":
		return tl == 1
	case "only-of-type":
		return ti == 1 && tl == 1
	}
	name, arg, _ := strings.Cut(pseudo, "(")
	arg = strings.TrimSuffix(arg, ")")
	switch name {
	case "nth-child":
		return nth(arg, ci)
	case "nth-last-child":
		return nth(arg, cl)
	case "nth-of-type":
		return nth(arg, ti)
	case "nth-last-of-type":
		return nth(arg, tl)
	}
	panic(sel)
}
