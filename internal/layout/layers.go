package layout

import (
	"math"
	"slices"
	"sort"

	"github.com/PaddleHQ/go-html2pdf/internal/font"
)

// Painting order and clipping.
//
// Layout emits items in layout order. Positioned boxes are recorded as
// layers while they are laid out, every item is tagged with the innermost
// positioned box it belongs to, and paintOrder then sorts the display list
// into CSS 2.1 painting order (Appendix E), simplified:
//
//   - the root element and every positioned box with an integer z-index
//     establish a stacking context;
//   - within a stacking context its own background comes first, then the
//     contexts with a negative z-index, then its in-flow content in layout
//     order, then the positioned boxes with z-index auto or 0 in tree
//     order, then the positive z-index contexts in ascending order;
//   - the descendants of a positioned box with z-index auto take part in
//     the enclosing stacking context.
//
// Not modeled: opacity, transforms and flex items with a z-index do not
// establish stacking contexts, positioned inline boxes paint in flow, and
// a fixed box belongs to the root stacking context even when it has a
// positioned ancestor with a z-index.
//
// Overflow clipping is carried by IClipPush/IClipPop pairs around the
// content of a clipping box. When paintOrder moves items, it rebuilds the
// pairs from the clips that enclosed each item where it was laid out, so a
// positioned descendant painted later is still clipped by an overflow
// ancestor, while an absolutely positioned box whose containing block is
// outside the clipping box (laid out after the clip ended) is not.

// layer is a positioned box laid out.
type layer struct {
	parent int32 // enclosing positioned box; 0 for the root
	ord    int   // tree order of the box
	z      int
	sc     bool // establishes a stacking context
	bg     bool // its first item is its own background
}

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

func (c *ctx) openLayer(b *Box) {
	if len(c.layers) == 0 {
		c.layers = append(c.layers, layer{}) // id 0: none
	}
	l := layer{ord: b.ord, z: b.St.Z, sc: b.St.ZSet || len(c.openLayers) == 0, bg: b.bgIdx >= 0}
	if n := len(c.openLayers); n > 0 {
		l.parent = c.openLayers[n-1]
	}
	c.layers = append(c.layers, l)
	c.openLayers = append(c.openLayers, int32(len(c.layers)-1))
}

// closeLayer ends the innermost positioned box, whose items start at start.
func (c *ctx) closeLayer(start int) {
	n := len(c.openLayers) - 1
	id := c.openLayers[n]
	c.openLayers = c.openLayers[:n]
	for i := start; i < len(c.items); i++ {
		if c.items[i].layer == 0 {
			c.items[i].layer = id
		}
	}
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
	w := font.FixedAdvance(it.Face.Advance(r), it.Size) + it.LetterSp
	if it.Kern {
		w = it.Face.Advance(r)*it.Size/1000 + it.LetterSp
	}
	if r == ' ' {
		w += it.WordSp
	}
	return w
}

// keyPart is one level of a paint order key: where a unit sits in a
// stacking context.
type keyPart struct {
	bucket int // 0 background, 1 negative z, 2 in flow, 3 z auto or 0, 4 positive z
	z, ord int
}

// paintOrder returns the display list in painting order; see the comment
// at the top of the file.
func (c *ctx) paintOrder() []Item {
	items, ls := c.items, c.layers
	if !anyNested(items, ls) {
		return items
	}
	k := &paintKeys{ls: ls, unit: make([][]keyPart, len(ls)), done: make([]bool, len(ls))}
	paint := k.entries(items)
	sort.SliceStable(paint, func(a, b int) bool { return keyLess(paint[a].key, paint[b].key) })
	r := clipRebuilder{items: items, out: make([]Item, 0, len(items))}
	r.inner, r.outer = clipChains(items)
	return r.rebuild(paint)
}

// anyNested reports whether an item belongs to a positioned box inside
// another, which is what makes the paint order differ from the layout
// order.
func anyNested(items []Item, ls []layer) bool {
	for i := range items {
		if l := items[i].layer; l != 0 && ls[l].parent != 0 {
			return true
		}
	}
	return false
}

// paintEntry is the paint order key of the item at index i.
type paintEntry struct {
	key []keyPart
	i   int
}

// paintKeys computes paint order keys.
type paintKeys struct {
	ls   []layer
	unit [][]keyPart // unit[id] is the key of the stacking context id within its ancestors
	done []bool      // unit[id] is computed
}

// scOf returns the stacking context layer id belongs to.
func (k *paintKeys) scOf(id int32) int32 {
	for id != 0 && !k.ls[id].sc {
		id = k.ls[id].parent
	}
	return id
}

// unitKey returns the key of the stacking context id within its
// ancestors.
func (k *paintKeys) unitKey(id int32) []keyPart {
	ls := k.ls
	if id == 0 || ls[id].parent == 0 {
		return nil
	}
	if !k.done[id] {
		p := k.unitKey(k.scOf(ls[id].parent))
		l := ls[id]
		k.unit[id] = append(slices.Clip(p), keyPart{zBucket(l.z), l.z, l.ord})
		k.done[id] = true
	}
	return k.unit[id]
}

// zBucket is the keyPart bucket of a positioned box with z-index z.
func zBucket(z int) int {
	if z < 0 {
		return 1
	} else if z > 0 {
		return 4
	}
	return 3
}

// ownKey returns the key of the items of layer id.
func (k *paintKeys) ownKey(id int32) []keyPart {
	ls := k.ls
	switch {
	case id == 0:
		return []keyPart{{bucket: 2}}
	case ls[id].sc:
		p := k.unitKey(id)
		return append(slices.Clip(p), keyPart{bucket: 2})
	default:
		p := k.unitKey(k.scOf(ls[id].parent))
		return append(slices.Clip(p), keyPart{3, 0, ls[id].ord})
	}
}

// entries returns the keys of the paint items; anchors and headings keep
// their place.
func (k *paintKeys) entries(items []Item) []paintEntry {
	ls := k.ls
	paint := make([]paintEntry, 0, len(items))
	own := make([][]keyPart, len(ls)) // key of the items of each layer
	seen := make([]bool, len(ls))
	for i := range items {
		switch items[i].Kind {
		case IAnchor, IHeading, IClipPush, IClipPop:
			continue
		default: // painted items
		}
		id := items[i].layer
		if own[id] == nil {
			own[id] = k.ownKey(id)
		}
		key := own[id]
		if !seen[id] && id != 0 && ls[id].sc && ls[id].bg {
			// the background of a stacking context precedes its negative layers
			key = append(key[:len(key)-1:len(key)-1], keyPart{})
		}
		seen[id] = true
		paint = append(paint, paintEntry{key, i})
	}
	return paint
}

// keyLess orders paint order keys.
func keyLess(ka, kb []keyPart) bool {
	for i := 0; i < len(ka) && i < len(kb); i++ {
		if ka[i] != kb[i] {
			x, y := ka[i], kb[i]
			if x.bucket != y.bucket {
				return x.bucket < y.bucket
			}
			if x.z != y.z {
				return x.z < y.z
			}
			return x.ord < y.ord
		}
	}
	return len(ka) < len(kb)
}

// clipChains returns the clip chains where the items were laid out: the
// innermost IClipPush open at each item, or -1, and the enclosing
// IClipPush of each IClipPush.
func clipChains(items []Item) (inner, outer []int) {
	inner = make([]int, len(items))
	outer = make([]int, len(items))
	var stack []int
	for i := range items {
		top := -1
		if n := len(stack); n > 0 {
			top = stack[n-1]
		}
		inner[i] = top
		switch items[i].Kind {
		case IClipPush:
			outer[i] = top
			stack = append(stack, i)
		case IClipPop:
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		default: // other items do not change the clip stack
		}
	}
	return inner, outer
}

// clipRebuilder emits items in paint order, opening and closing clips so
// that each item is enclosed by the clips it was laid out in.
type clipRebuilder struct {
	items        []Item
	inner, outer []int // see clipChains
	out          []Item
	open, want   []int
}

func (r *clipRebuilder) rebuild(paint []paintEntry) []Item {
	next := 0
	for i := range r.items {
		switch r.items[i].Kind {
		case IClipPush, IClipPop:
			continue
		case IAnchor, IHeading:
			r.out = append(r.out, r.items[i])
			continue
		default: // painted items
		}
		j := paint[next].i
		next++
		r.enter(j)
		r.out = append(r.out, r.items[j])
	}
	for range r.open {
		r.out = append(r.out, Item{Kind: IClipPop})
	}
	return r.out
}

// enter closes and opens clips so that exactly the clips enclosing item j
// are open.
func (r *clipRebuilder) enter(j int) {
	r.want = r.want[:0]
	for p := r.inner[j]; p >= 0; p = r.outer[p] {
		r.want = append(r.want, p)
	}
	// want runs innermost first; keep the common outer part open
	open, want := r.open, r.want
	k := 0
	for k < len(open) && k < len(want) && open[k] == want[len(want)-1-k] {
		k++
	}
	for len(r.open) > k {
		r.out = append(r.out, Item{Kind: IClipPop})
		r.open = r.open[:len(r.open)-1]
	}
	for ; k < len(want); k++ {
		p := want[len(want)-1-k]
		r.out = append(r.out, r.items[p])
		r.open = append(r.open, p)
	}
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
