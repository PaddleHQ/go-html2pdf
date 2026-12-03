package css

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"time"

	"github.com/PaddleHQ/go-html2pdf/internal/dom"
)

// naiveMatch is the straightforward backtracking matcher, kept as the
// reference for the pruned one.
func naiveMatch(s *selector, n *dom.Node, i int) bool {
	var m matchCtx
	c := &s.parts[i]
	if !c.match(&m, n) {
		return false
	}
	if i == len(s.parts)-1 {
		return true
	}
	switch c.comb {
	case '>':
		p := n.Parent
		return p != nil && p.Type == dom.ElementNode && naiveMatch(s, p, i+1)
	case '+':
		p := prevElement(n)
		return p != nil && naiveMatch(s, p, i+1)
	case '~':
		for p := prevElement(n); p != nil; p = prevElement(p) {
			if naiveMatch(s, p, i+1) {
				return true
			}
		}
		return false
	default:
		for p := n.Parent; p != nil && p.Type == dom.ElementNode; p = p.Parent {
			if naiveMatch(s, p, i+1) {
				return true
			}
		}
		return false
	}
}

// The pruned matcher and the ancestor filter agree with plain backtracking
// on random trees and selectors.
func TestSelectorMatchingAgreesWithBacktracking(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	tags := []string{"a", "b", "c"}
	classes := []string{"x", "y"}
	var html strings.Builder
	var gen func(depth int)
	gen = func(depth int) {
		for k := rng.Intn(4); k >= 0; k-- {
			tag := tags[rng.Intn(len(tags))]
			html.WriteString("<" + tag)
			if rng.Intn(2) == 0 {
				cl := classes[rng.Intn(len(classes))]
				if rng.Intn(3) == 0 { // long enough for the memoised class set
					cl += strings.Repeat(" filler", 50) + " " + cl
				}
				html.WriteString(" class='" + cl + "'")
			}
			html.WriteString(">")
			if depth < 6 {
				gen(depth + 1)
			}
			html.WriteString("</" + tag + ">")
		}
	}
	html.WriteString("<body>")
	gen(0)
	doc := dom.Parse(html.String())
	var elems []*dom.Node
	doc.Walk(func(n *dom.Node) bool {
		if n.Type == dom.ElementNode {
			elems = append(elems, n)
		}
		return true
	})

	simple := []string{"a", "b", "c", ".x", ".y", "a.x", "*", "b.y", "html", "body"}
	combs := []string{" ", " > ", " + ", " ~ "}
	hits, misses := 0, 0
	for range 400 {
		var sb strings.Builder
		for k := rng.Intn(4); ; k-- {
			sb.WriteString(simple[rng.Intn(len(simple))])
			if k == 0 {
				break
			}
			sb.WriteString(combs[rng.Intn(len(combs))])
		}
		src := sb.String()
		sels, ok := parseSelectorList(src)
		if !ok {
			continue
		}
		cas := NewCascade()
		cas.Add(Parse(src+"{color:red}", Options{}), OriginAuthor)
		for _, n := range elems {
			want := naiveMatch(sels[0], n, 0)
			if want {
				hits++
			} else {
				misses++
			}
			if got := sels[0].match(&matchCtx{}, n, 0); got != want {
				t.Fatalf("%q on <%s>: match = %v, backtracking = %v", src, n.Tag, got, want)
			}
			if got := cas.Compute(n)["color"] == "red"; got != want {
				t.Fatalf("%q on <%s>: cascade = %v, backtracking = %v", src, n.Tag, got, want)
			}
		}
	}
	if hits < 100 || misses < 100 {
		t.Errorf("unbalanced test: %d matches, %d misses", hits, misses)
	}
}

// A long descendant selector against deep markup must not backtrack
// exponentially: matching is linear in the depth.
func TestDescendantSelectorDeepMarkup(t *testing.T) {
	html := strings.Repeat("<div>", 500) + "x" + strings.Repeat("</div>", 500)
	doc := dom.Parse(html)
	cas := NewCascade()
	cas.Add(DefaultUA(), OriginUA)
	cas.Add(Parse("p div div div div div div div div div {color:red} ol ul div {color:blue}", Options{}), OriginAuthor)
	start := time.Now()
	doc.Walk(func(n *dom.Node) bool {
		cas.Compute(n)
		return true
	})
	if el := time.Since(start); el > 5*time.Second {
		t.Errorf("cascade over 500 nested divs took %v", el)
	}
}

// Elements with thousands of classes tested by thousands of class rules
// would cost K×R attribute scans if class sets were not memoised.
func TestManyClassesManyRules(t *testing.T) {
	const k = 4000
	var sheet, class strings.Builder
	for i := range k {
		fmt.Fprintf(&sheet, ".c%d{margin-left:%dpx} .c%d .x{color:red}", i, i, i)
		fmt.Fprintf(&class, "c%d c%d ", i, i) // every name twice
	}
	cas := NewCascade()
	cas.Add(Parse(sheet.String()+" .c3999.c0{padding-left:3px}", Options{}), OriginAuthor)
	var html strings.Builder
	for range 20 {
		html.WriteString("<div class='" + class.String() + "'><p class=x>x</p></div>")
	}
	doc := dom.Parse(html.String())
	start := time.Now()
	divs, ps := doc.FindAll("div"), doc.FindAll("p")
	for i := range divs {
		d, p := cas.Compute(divs[i]), cas.Compute(ps[i])
		if d["margin-left"] != fmt.Sprintf("%dpx", k-1) || d["padding-left"] != "3px" || p["color"] != "red" {
			t.Fatalf("wrong cascade: %q %q %q", d["margin-left"], d["padding-left"], p["color"])
		}
	}
	if el := time.Since(start); el > 10*time.Second {
		t.Errorf("took %v", el)
	}
}
