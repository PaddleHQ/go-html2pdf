package dom

import (
	"math/bits"
	"slices"

	"github.com/PaddleHQ/go-html2pdf/internal/ascii"
)

// Classes of open elements whose nearest stack position the tree builder
// asks for. Indexing them keeps those questions O(1) however deep the stack
// is, so that a deeply nested document stays linear to parse.
const (
	classScope       = iota // scopeStop: the boundary of "has an element in scope"
	classSpecial            // special: stops generic end-tag matching
	classListStop           // special but address, div and p: stops implied li/dd/dt closing
	classHeading            // h1–h6
	classForeign            // svg, math
	classIntegration        // foreignobject, annotation-xml: HTML inside foreign content
	classCell               // td, th, caption
	numClasses
)

var tagClasses = func() map[string]uint8 {
	m := map[string]uint8{}
	add := func(class int, tags ascii.WordSet) {
		for t := range tags {
			m[t] |= 1 << class
		}
	}
	add(classScope, scopeStop)
	add(classSpecial, special)
	add(classListStop, special)
	for _, t := range []string{"address", "div", "p"} {
		m[t] &^= 1 << classListStop
	}
	add(classHeading, headings)
	add(classForeign, ascii.Words("svg math"))
	add(classIntegration, ascii.Words("foreignobject annotation-xml"))
	add(classCell, ascii.Words("td th caption"))
	return m
}()

// stackIndex keeps, for every tag and every class, the ascending stack
// positions of the open elements that have it.
type stackIndex struct {
	byTag   map[string]*tagIndex
	byClass [numClasses][]int
}

type tagIndex struct {
	pos     []int
	classes uint8
}

// tag returns the index entry of tag, creating it on first use.
func (x *stackIndex) tag(tag string) *tagIndex {
	t := x.byTag[tag]
	if t == nil {
		t = &tagIndex{classes: tagClasses[tag]}
		x.byTag[tag] = t
	}
	return t
}

// last returns the highest position in s, or -1.
func last(s []int) int {
	if len(s) == 0 {
		return -1
	}
	return s[len(s)-1]
}

// lastTag returns the stack position of the nearest open element with the
// given tag, or -1.
func (p *parser) lastTag(tag string) int {
	if t := p.index.byTag[tag]; t != nil {
		return last(t.pos)
	}
	return -1
}

// lastClass returns the stack position of the nearest open element of the
// given class, or -1.
func (p *parser) lastClass(class int) int { return last(p.index.byClass[class]) }

func (p *parser) push(n *Node) {
	i := len(p.stack)
	p.stack = append(p.stack, n)
	t := p.index.tag(n.Tag)
	t.pos = append(t.pos, i)
	for m := t.classes; m != 0; m &= m - 1 {
		c := bits.TrailingZeros8(m)
		p.index.byClass[c] = append(p.index.byClass[c], i)
	}
}

// truncate pops the open elements from stack position i up.
func (p *parser) truncate(i int) {
	for _, n := range slices.Backward(p.stack[i:]) {
		t := p.index.byTag[n.Tag]
		t.pos = t.pos[:len(t.pos)-1]
		for m := t.classes; m != 0; m &= m - 1 {
			c := bits.TrailingZeros8(m)
			p.index.byClass[c] = p.index.byClass[c][:len(p.index.byClass[c])-1]
		}
	}
	clear(p.stack[i:])
	p.stack = p.stack[:i]
}

// shift adds d to every indexed position at or above i. It costs the number
// of open elements from i up, as the adoption agency's own scans do.
func (p *parser) shift(i, d int) {
	var classes uint8
	for _, n := range p.stack[i:] {
		classes |= p.index.byTag[n.Tag].classes
	}
	seen := map[*tagIndex]bool{}
	for _, n := range p.stack[i:] {
		if t := p.index.byTag[n.Tag]; !seen[t] {
			seen[t] = true
			shiftFrom(t.pos, i, d)
		}
	}
	for m := classes; m != 0; m &= m - 1 {
		c := bits.TrailingZeros8(m)
		shiftFrom(p.index.byClass[c], i, d)
	}
}

func shiftFrom(s []int, i, d int) {
	for j := len(s) - 1; j >= 0 && s[j] >= i; j-- {
		s[j] += d
	}
}

// deleteAt removes the open element at stack position i.
func (p *parser) deleteAt(i int) {
	t := p.index.byTag[p.stack[i].Tag]
	t.pos = deleteIndex(t.pos, i)
	for m := t.classes; m != 0; m &= m - 1 {
		c := bits.TrailingZeros8(m)
		p.index.byClass[c] = deleteIndex(p.index.byClass[c], i)
	}
	p.shift(i+1, -1)
	p.stack = slices.Delete(p.stack, i, i+1)
}

// insertAt inserts n into the stack of open elements at position i.
func (p *parser) insertAt(i int, n *Node) {
	p.shift(i, 1)
	p.stack = slices.Insert(p.stack, i, n)
	t := p.index.tag(n.Tag)
	t.pos = insertIndex(t.pos, i)
	for m := t.classes; m != 0; m &= m - 1 {
		c := bits.TrailingZeros8(m)
		p.index.byClass[c] = insertIndex(p.index.byClass[c], i)
	}
}

func deleteIndex(s []int, i int) []int {
	if k, ok := slices.BinarySearch(s, i); ok {
		return slices.Delete(s, k, k+1)
	}
	return s
}

func insertIndex(s []int, i int) []int {
	k, _ := slices.BinarySearch(s, i)
	return slices.Insert(s, k, i)
}

// replaceAt puts n, which has the same tag, in place of the open element at
// stack position i.
func (p *parser) replaceAt(i int, n *Node) { p.stack[i] = n }
