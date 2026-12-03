package css_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/css"
	"github.com/PaddleHQ/go-html2pdf/internal/dom"
)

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
		c := css.NewCascade()
		c.Add(css.Parse(sel+" { -x-test: yes }", css.Options{}), css.OriginAuthor)
		doc.Walk(func(n *dom.Node) bool {
			if n.Type != dom.ElementNode || n.Parent.Type != dom.ElementNode {
				return true
			}
			got := c.Compute(n)["-x-test"] == "yes"
			if got {
				matched++
			}
			if want := bruteMatch(sel, n); got != want {
				t.Errorf("%s on #%s: got %v want %v", sel, n.ID(), got, want)
			}
			return true
		})
	}
	if matched < 20 {
		t.Errorf("only %d matches; test is not exercising anything", matched)
	}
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

func TestSiblingPosConcurrent(_ *testing.T) {
	var sb strings.Builder
	sb.WriteString("<body>")
	for range 500 {
		sb.WriteString("<p>a</p> <i>b</i>")
	}
	doc := dom.Parse(sb.String())
	c := css.NewCascade()
	c.Add(css.Parse("p:nth-child(odd){color:red} i:nth-last-of-type(3){color:blue}", css.Options{}), css.OriginAuthor)
	done := make(chan struct{})
	for range 4 {
		go func() {
			defer func() { done <- struct{}{} }()
			doc.Walk(func(n *dom.Node) bool {
				if n.Type == dom.ElementNode {
					c.Compute(n)
				}
				return true
			})
		}()
	}
	for range 4 {
		<-done
	}
}

func benchSiblings(b *testing.B, sheet string, n int) {
	var sb strings.Builder
	sb.WriteString("<body>")
	for range n {
		sb.WriteString("<p>x</p>\n")
	}
	doc := dom.Parse(sb.String())
	var els []*dom.Node
	doc.Walk(func(x *dom.Node) bool {
		if x.Type == dom.ElementNode {
			els = append(els, x)
		}
		return true
	})
	c := css.NewCascade()
	c.Add(css.Parse(sheet, css.Options{}), css.OriginAuthor)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for _, e := range els {
			c.Compute(e)
		}
	}
}

func BenchmarkNthChild10k(b *testing.B) { benchSiblings(b, "p:nth-child(odd){color:red}", 10000) }
func BenchmarkNthLastOfType10k(b *testing.B) {
	benchSiblings(b, "p:nth-last-of-type(3n){color:red} p:last-child{color:red}", 10000)
}
