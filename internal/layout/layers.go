package layout

import "math"

// addAbs registers an absolutely positioned box with its containing block:
// the nearest positioned ancestor, or the root for position: fixed.
func (c *ctx) addAbs(k *Box, x, y float64) {
	if len(c.abs) == 0 {
		return
	}
	frame := c.abs[len(c.abs)-1]
	if k.St.Fixed {
		frame = c.abs[0]
	}
	*frame = append(*frame, absEntry{k, x, y})
}

// clips reports whether a box clips its content (overflow other than
// visible). The overflow of the root and body applies to the viewport,
// which does not clip in print.
func (c *ctx) clips(b *Box) bool {
	return b.St.Clip && b.Kind == KBlock && (b.Node == nil || b.Node.Tag != elemHTML && b.Node.Tag != elemBody)
}

// clip completes the clip of a box: the IClipPush placeholder at idx gets
// the padding box (x, y, w, h), rounded by the inner border radii (each
// outer radius less the border width on its axis), and an IClipPop ends it.
func (c *ctx) clip(idx int, b *Box, x, y, w, h float64) {
	st := b.St
	it := Item{Kind: IClipPush, X: x, Y: y, W: w, H: h}
	if st.rounded() {
		bw := st.BorderW
		r := st.radii(w+bw[left]+bw[right], h+bw[top]+bw[bottom])
		adj := [4][2]int{{left, top}, {right, top}, {right, bottom}, {left, bottom}}
		for i := range r {
			r[i] = [2]float64{max(r[i][0]-bw[adj[i][0]], 0), max(r[i][1]-bw[adj[i][1]], 0)}
		}
		if r != [4][2]float64{} {
			it.Deco = &Deco{Radius: r}
		}
	}
	c.items[idx] = it
	c.items = append(c.items, Item{Kind: IClipPop, X: x, Y: y, W: w, H: h})
}

// ellipsis implements text-overflow: ellipsis for the text items emitted
// since from, line by line: on each baseline the first run crossing right
// is cut short and ends with an ellipsis, and the runs after it on that
// baseline are dropped.
func (c *ctx) ellipsis(from int, right float64) {
	for _, cut := range c.overflowingText(from, right) {
		c.cutRun(from, cut, right)
	}
}

// cutRun ends the text item cut with an ellipsis before right and drops the
// text items after it on its baseline.
func (c *ctx) cutRun(from int, cut *Item, right float64) {
	mark := []rune("…")
	if !cut.Face.Has(mark[0]) {
		mark = []rune("...")
	}
	mw := 0.0
	for i, r := range mark {
		mw += textAdvance(cut, r) + itemKern(cut, runeBefore(mark, i), r)
	}
	// markAfter is the width of the mark after the character last.
	markAfter := func(last rune) float64 { return mw + itemKern(cut, last, mark[0]) }
	rs := []rune(cut.Text)
	n, w := 0, 0.0
	for n < len(rs) {
		adv := textAdvance(cut, rs[n]) + itemKern(cut, runeBefore(rs, n), rs[n])
		if cut.X+w+adv+markAfter(rs[n]) > right+eps {
			break
		}
		w += adv
		n++
	}
	cut.Text = string(append(rs[:n:n], mark...))
	cut.W = w + markAfter(runeBefore(rs, n))
	x, base := cut.X, cut.Base
	for i := from; i < len(c.items); i++ {
		if it := &c.items[i]; it != cut && it.Kind == IText && it.Base == base && it.X >= x {
			*it = Item{}
		}
	}
}

// overflowingText returns, for each baseline of the text items emitted
// since from, the leftmost one that crosses right.
func (c *ctx) overflowingText(from int, right float64) map[float64]*Item {
	cuts := map[float64]*Item{}
	for i := from; i < len(c.items); i++ {
		it := &c.items[i]
		if it.Kind != IText || it.Face == nil || !(it.X+it.W > right+eps) {
			continue
		}
		if cut, ok := cuts[it.Base]; !ok || it.X < cut.X {
			cuts[it.Base] = it
		}
	}
	return cuts
}

// runeBefore returns rs[i-1], or 0 at the start.
func runeBefore(rs []rune, i int) rune {
	if i > 0 {
		return rs[i-1]
	}
	return 0
}

// itemKern is the pair kerning between prev and r in the text item it, or 0
// when it is not kerned or prev is 0.
func itemKern(it *Item, prev, r rune) float64 {
	if !it.Kern || prev == 0 {
		return 0
	}
	return it.Face.Kern(it.Face.GlyphID(prev), it.Face.GlyphID(r)) * it.Size / 1000
}

// textAdvance is the advance of r in the text item it, with its letter
// and word spacing.
func textAdvance(it *Item, r rune) float64 {
	w := it.Face.Advance(r)*it.Size/1000 + it.LetterSp
	if r == ' ' {
		w += it.WordSp
	}
	return w
}

// Pager distributes a display list over pages of a fixed height. Each item
// goes to the pages it reaches; the clips enclosing it are opened on those
// pages first, so that every page gets balanced IClipPush/IClipPop pairs
// around its share of a clipped box, however many pages the box spans.
type Pager struct {
	Pages [][]Item
	pageH float64
	open  []pagerClip
	depth []int // clips of open opened on each page: always a prefix of open
}

type pagerClip struct {
	push  Item
	pages []int
}

// PageCount returns how many pages of height pageH a layout of the given
// height fills, at least 1. It is not rounded to an int so that a caller can
// reject a count above its page limit (+Inf included) before NewPager. With
// pageH <= 0 everything is on one page.
func PageCount(height, pageH float64) float64 {
	if pageH <= 0 {
		return 1
	}
	// a layout overrunning a page by less than half a px opens no new page
	n := math.Ceil((height - 0.5) / pageH)
	if !(n > 1) { // NaN too
		return 1
	}
	return n
}

// NewPager returns a Pager for n pages of height pageH.
func NewPager(n int, pageH float64) *Pager {
	return &Pager{Pages: make([][]Item, n), pageH: pageH, depth: make([]int, n)}
}

// PageOf returns the page that document position y (in px) falls on.
func (p *Pager) PageOf(y float64) int {
	if p.pageH <= 0 {
		return 0
	}
	// Clamp before converting: int() of NaN, ±Inf or a huge float differs by architecture.
	pg := math.Floor((y + 0.01) / p.pageH)
	if !(pg > 0) {
		return 0
	}
	return int(min(pg, float64(len(p.Pages)-1)))
}

// Place adds a display list item to the pages it reaches: a text run to the
// page of its baseline, an anchor or heading to the page of its top, and
// anything else to every page it overlaps. Clip items open and close clips.
// The 0.02 px nudges keep a baseline or bottom edge lying on a page boundary
// on the page above.
func (p *Pager) Place(it Item) {
	if p.Clip(it) {
		return
	}
	switch it.Kind {
	case INone:
	case IAnchor, IHeading:
		p.Add(p.PageOf(it.Y), it)
	case IText:
		p.Add(p.PageOf(it.Base-0.02), it)
	default:
		p0, p1 := p.PageOf(it.Y), p.PageOf(it.Y+max(it.H, 0.02)-0.02)
		for pg := p0; pg <= p1; pg++ {
			p.Add(pg, it)
		}
	}
}

// Clip handles an IClipPush or IClipPop item and reports whether it was one.
func (p *Pager) Clip(it Item) bool {
	switch it.Kind {
	case IClipPush:
		p.open = append(p.open, pagerClip{push: it})
	case IClipPop:
		n := len(p.open) - 1
		if n < 0 {
			return true
		}
		for _, pg := range p.open[n].pages {
			p.Pages[pg] = append(p.Pages[pg], Item{Kind: IClipPop})
			p.depth[pg]--
		}
		p.open = p.open[:n]
	default:
		return false
	}
	return true
}

// Add appends an item to page pg.
func (p *Pager) Add(pg int, it Item) {
	for d := p.depth[pg]; d < len(p.open); d++ {
		p.Pages[pg] = append(p.Pages[pg], p.open[d].push)
		p.open[d].pages = append(p.open[d].pages, pg)
	}
	p.depth[pg] = len(p.open)
	p.Pages[pg] = append(p.Pages[pg], it)
}

// Close ends the clips left open by an unbalanced list.
func (p *Pager) Close() {
	for len(p.open) > 0 {
		p.Clip(Item{Kind: IClipPop})
	}
}
