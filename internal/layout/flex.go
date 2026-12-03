package layout

import (
	"math"
	"sort"
)

type flexItem struct {
	b            *Box
	base         float64 // flex base size (content box, main axis)
	minW, maxW   float64
	hyp          float64 // base clamped by min/max
	w            float64 // resolved content width
	extra        float64 // padding, border and margins on the main axis
	ml, mt, mb   float64
	autoL, autoR bool
	frozen       bool
	grow, shrink float64 // flex factors
	shrinkW      float64 // weight of the item when shrinking
	h            float64 // border-box height after layout
	start, end   int     // display item range
}

// flexKids returns the in-flow items of a flex container in order-modified
// document order, registering absolutely positioned children on the way.
func (c *ctx) flexKids(b *Box, x, y float64, register bool) []*Box {
	var kids []*Box
	for _, k := range b.Kids {
		if k.St.Position == posAbsolute {
			if register {
				c.addAbs(k, x, y)
			}
			continue
		}
		kids = append(kids, k)
	}
	sort.SliceStable(kids, func(i, j int) bool { return kids[i].St.Order < kids[j].St.Order })
	return kids
}

func (b *Box) flexColumn() bool {
	return b.St.FlexDir == flexColumn || b.St.FlexDir == flexColumnReverse
}

func (d FlexDirection) reverse() bool { return d == flexRowReverse || d == flexColumnReverse }

// flexMinMax returns the intrinsic content widths of a flex container.
func (c *ctx) flexMinMax(b *Box) (mn, mx float64) {
	kids := c.flexKids(b, 0, 0, false)
	row := !b.flexColumn()
	for _, k := range kids {
		kn, kx := c.outerMinMax(k)
		if l := k.St.Basis; l.U == UPx && row {
			hx := c.hExtra(k, 0)
			kx = contentSize(k.St, l.V, hx) + hx + k.St.Margin[left].px(0) + k.St.Margin[right].px(0)
			if k.St.Shrink == 0 {
				kn = kx
			}
		}
		if row {
			mx += kx
			if b.St.FlexWrap {
				mn = max(mn, kn)
			} else {
				mn += kn
			}
		} else {
			mn, mx = max(mn, kn), max(mx, kx)
		}
	}
	if row && len(kids) > 1 {
		g := b.St.Gap[1] * float64(len(kids)-1)
		mx += g
		if !b.St.FlexWrap {
			mn += g
		}
	}
	return mn, mx
}

func (c *ctx) alignOf(container, item *Style) FlexAlign {
	if item.AlignSelf != flexAuto {
		return item.AlignSelf
	}
	return container.AlignItems
}

// layoutFlex lays out a flex container's items inside its content box and
// returns the content height.
func (c *ctx) layoutFlex(b *Box, x, y, w float64) float64 {
	kids := c.flexKids(b, x, y, true)
	if len(kids) == 0 {
		return 0
	}
	// definite content height of the container, or -1
	defH := -1.0
	if st := b.St; st.H.U == UPx {
		defH = st.H.V
		if st.BorderBox {
			defH -= c.vExtra(b, w)
		}
	}
	if b.flexColumn() {
		return c.flexColumnLayout(b, kids, x, y, w, defH)
	}
	return c.flexRowLayout(b, kids, x, y, w, defH)
}

func (c *ctx) flexRowLayout(b *Box, kids []*Box, x, y, w, defH float64) float64 {
	st := b.St
	gap, rowGap := st.Gap[1], st.Gap[0]
	items := make([]*flexItem, len(kids))
	for i, k := range kids {
		items[i] = c.rowItem(st, k, w)
	}
	lines := flexLines(items, st.FlexWrap, gap, w)
	f := rowLayout{c: c, st: st, x: x, w: w, gap: gap, defH: defH, nlines: len(lines)}
	f.reverse = st.FlexDir.reverse() != st.RTL
	cur := y
	for li, line := range lines {
		top, lineH := f.line(li, line, cur)
		cur = top + lineH
		if li < len(lines)-1 {
			cur += rowGap
		}
	}
	return cur - y
}

// rowItem sets up the flex item for the child k of a row flex container
// with style st and content width w.
func (c *ctx) rowItem(st *Style, k *Box, w float64) *flexItem {
	ks := k.St
	hx := c.hExtra(k, w)
	it := &flexItem{
		b: k, ml: ks.Margin[left].px(w), mt: ks.Margin[top].px(w), mb: ks.Margin[bottom].px(w),
		autoL: ks.Margin[left].auto(), autoR: ks.Margin[right].auto(), maxW: math.Inf(1),
	}
	it.extra = hx + it.ml + ks.Margin[right].px(w)
	mn, mx := c.minMax(k)
	definite := c.flexBase(it, st, w, hx, mn, mx)
	it.grow, it.shrink = ks.Grow, ks.Shrink
	it.shrinkW = ks.Shrink * it.base // scaled flex shrink factor (§9.7)
	it.flexMinW(st, w, hx, mn, definite)
	if st.Legacy {
		// -webkit-box-flex is both the grow and the shrink factor, and
		// the space is shared by that factor alone, not weighted by
		// size; children with no box-flex keep their size and overflow
		it.shrink, it.shrinkW = ks.Grow, ks.Grow
	}
	if ks.MaxW.set() {
		it.maxW = max(contentSize(ks, ks.MaxW.px(w), hx), it.minW)
	}
	it.hyp = max(it.minW, min(it.base, it.maxW))
	return it
}

// contentSize converts a size v given for the box with style st and
// horizontal padding and border hx to a content size.
func contentSize(st *Style, v, hx float64) float64 {
	if st.BorderBox {
		v -= hx
	}
	return max(v, 0)
}

// flexBase sets the flex base size of a row item and reports whether it is
// definite.
func (c *ctx) flexBase(it *flexItem, st *Style, w, hx, mn, mx float64) bool {
	k := it.b
	ks := k.St
	switch {
	case ks.Basis.set():
		it.base = contentSize(ks, ks.Basis.px(w), hx)
	case ks.W.set():
		it.base = contentSize(ks, ks.W.px(w), hx)
	case k.Kind == KImage || k.Kind == KCheck:
		it.base, _ = c.replacedSize(k, w)
	case st.Legacy:
		// a 2009 box sizes its children shrink-to-fit against its
		// own width, never wider (WebKit's RenderDeprecatedFlexibleBox)
		it.base = min(mx, max(mn, w-it.extra))
	default:
		// flex-basis: auto with an auto width: the max-content size
		it.base = mx
		return false
	}
	return true
}

// flexMinW sets the minimum width of a row item in a container with style
// st; mn is its min-content width.
func (it *flexItem) flexMinW(st *Style, w, hx, mn float64, definite bool) {
	ks := it.b.St
	switch {
	case ks.MinW.set():
		it.minW = contentSize(ks, ks.MinW.px(w), hx)
	case st.Legacy:
		// a 2009 box shrinks a flexible child down to min-width, whose
		// initial value is 0: there is no content-based minimum
	case ks.Clip:
	case definite:
		// automatic minimum size: the min-content size, but no more
		// than a definite size (CSS Flexbox §4.5)
		it.minW = min(mn, it.base)
	default:
		it.minW = mn
	}
}

// flexLines breaks the items of a row flex container into lines.
func flexLines(items []*flexItem, wrap bool, gap, w float64) [][]*flexItem {
	if !wrap {
		return [][]*flexItem{items}
	}
	var lines [][]*flexItem
	var line []*flexItem
	used := 0.0
	for _, it := range items {
		need := it.hyp + it.extra
		if len(line) > 0 && used+gap+need > w+eps {
			lines = append(lines, line)
			line, used = nil, 0
		}
		if len(line) > 0 {
			used += gap
		}
		line = append(line, it)
		used += need
	}
	return append(lines, line)
}

// rowLayout is the state of flexRowLayout.
type rowLayout struct {
	c       *ctx
	st      *Style
	x, w    float64 // content box left edge and width
	gap     float64 // column gap
	defH    float64 // definite content height, or -1
	nlines  int
	reverse bool // items run right to left
}

// lineSpace is how a flex line shares its free space.
type lineSpace struct {
	lead      float64 // before the first item
	between   float64 // between items
	autoShare float64 // to each auto margin
}

// line lays out line li of the container at cur and returns its top,
// moved to the next page if it straddled one, and its height.
func (f *rowLayout) line(li int, line []*flexItem, cur float64) (top, lineH float64) {
	c := f.c
	resolveFlex(line, f.w-f.gap*float64(len(line)-1))
	free, autoShare := f.freeSpace(line)
	sp := f.distribute(free, len(line))
	sp.autoShare = autoShare
	visual := line
	if f.reverse {
		visual = make([]*flexItem, len(line))
		for i, it := range line {
			visual[len(line)-1-i] = it
		}
	}
	s := c.snap()
	lineH = f.place(visual, cur, sp)
	if c.straddles(cur, lineH) && (li > 0 || !c.atPageTop(cur)) {
		c.restore(s)
		cur = c.nextPage(cur)
		lineH = f.place(visual, cur, sp)
	}
	if f.nlines == 1 && f.defH > lineH {
		lineH = f.defH
	}
	f.alignItems(line, lineH)
	return cur, lineH
}

// freeSpace returns the free space left on a line, and the share of each
// auto margin, which takes all of it.
func (f *rowLayout) freeSpace(line []*flexItem) (free, autoShare float64) {
	used := f.gap * float64(len(line)-1)
	autos := 0
	for _, it := range line {
		used += it.w + it.extra
		if it.autoL {
			autos++
		}
		if it.autoR {
			autos++
		}
	}
	free = f.w - used
	if free > 0 && autos > 0 {
		autoShare, free = free/float64(autos), 0
	}
	return free, autoShare
}

// distribute shares the free space of a line of n items by
// justify-content.
func (f *rowLayout) distribute(free float64, n int) lineSpace {
	justify := f.st.Justify
	if f.reverse {
		justify = mirrored(justify)
	}
	var sp lineSpace
	switch {
	case free > 0:
		sp.lead, sp.between = justifyFree(justify, free, float64(n))
	case f.st.Legacy:
		// a 2009 box packs only positive free space
	case free < 0 && justify == flexEnd:
		sp.lead = free
	case free < 0 && justify == flexCenter:
		sp.lead = free / 2
	}
	return sp
}

// mirrored returns the justification that packs a reversed line the way
// a forward line is packed by a.
func mirrored(a FlexAlign) FlexAlign {
	switch a {
	case flexStart:
		return flexEnd
	case flexEnd:
		return flexStart
	default:
		return a
	}
}

// justifyFree shares positive free space among n items by
// justify-content.
func justifyFree(justify FlexAlign, free, n float64) (lead, between float64) {
	switch justify {
	case flexEnd:
		lead = free
	case flexCenter:
		lead = free / 2
	case flexSpaceBetween:
		if n > 1 {
			between = free / (n - 1)
		}
	case flexSpaceAround:
		between = free / n
		lead = between / 2
	case flexSpaceEvenly:
		between = free / (n + 1)
		lead = between
	default: // flex-start and the align-only values pack at the start
	}
	return lead, between
}

// place lays out the items of a line in visual order with their tops at
// top and returns the line height.
func (f *rowLayout) place(visual []*flexItem, top float64, sp lineSpace) float64 {
	c := f.c
	px := f.x + sp.lead
	lineH := 0.0
	for _, it := range visual {
		if it.autoL {
			px += sp.autoShare
		}
		it.start = len(c.items)
		it.h = c.layoutBlock(it.b, px, top+it.mt, f.w, it.w)
		it.end = len(c.items)
		lineH = max(lineH, it.h+it.mt+it.mb)
		px += it.w + it.extra + f.gap + sp.between
		if it.autoR {
			px += sp.autoShare
		}
	}
	return lineH
}

// alignItems aligns the items of a line of height lineH by align-items and
// align-self.
func (f *rowLayout) alignItems(line []*flexItem, lineH float64) {
	c := f.c
	for _, it := range line {
		ks := it.b.St
		outer := it.h + it.mt + it.mb
		d := lineH - outer
		if d <= eps {
			continue
		}
		switch c.alignOf(f.st, ks) {
		case flexStretch:
			c.stretchBackground(it.b, d)
		case flexCenter:
			c.shift(it.start, it.end, 0, d/2)
		case flexEnd:
			c.shift(it.start, it.end, 0, d)
		default: // the rest align at the top
		}
	}
}

// stretchBackground grows the background of a stretched flex item b with
// an auto height by d.
func (c *ctx) stretchBackground(b *Box, d float64) {
	if b.St.H.auto() && b.Kind == KBlock && b.bgIdx >= 0 && b.bgIdx < len(c.items) {
		c.items[b.bgIdx].H += d
	}
}

// resolveFlex distributes the free space of a flex line (CSS Flexbox §9.7).
func resolveFlex(line []*flexItem, avail float64) {
	sumHyp := 0.0
	for _, it := range line {
		sumHyp += it.hyp + it.extra
	}
	growing := sumHyp < avail
	for _, it := range line {
		it.initFlex(growing)
	}
	for iter := 0; iter <= len(line); iter++ {
		remaining, sumFactor, sumScaled, unfrozen := flexFree(line, avail, growing)
		if unfrozen == 0 {
			return
		}
		if sumFactor < 1 {
			remaining *= sumFactor
		}
		violation := flexTargets(line, remaining, sumFactor, sumScaled, growing)
		freezeViolations(line, violation)
	}
}

// initFlex starts resolving the item's size: an inflexible item is frozen
// at its hypothetical size.
func (it *flexItem) initFlex(growing bool) {
	it.w, it.frozen = it.base, false
	factor := it.shrink
	if growing {
		factor = it.grow
	}
	if factor == 0 || (growing && it.base > it.hyp) || (!growing && it.base < it.hyp) {
		it.w, it.frozen = it.hyp, true
	}
}

// flexFree returns the remaining free space of a line, the sum of the flex
// factors and of the scaled shrink factors of its unfrozen items, and
// their number.
func flexFree(line []*flexItem, avail float64, growing bool) (remaining, sumFactor, sumScaled float64, unfrozen int) {
	remaining = avail
	for _, it := range line {
		if it.frozen {
			remaining -= it.w + it.extra
			continue
		}
		remaining -= it.base + it.extra
		unfrozen++
		if growing {
			sumFactor += it.grow
		} else {
			sumFactor += it.shrink
			sumScaled += it.shrinkW
		}
	}
	return remaining, sumFactor, sumScaled, unfrozen
}

// flexTargets gives the unfrozen items their share of remaining and
// returns the total min/max violation.
func flexTargets(line []*flexItem, remaining, sumFactor, sumScaled float64, growing bool) float64 {
	violation := 0.0
	for _, it := range line {
		if it.frozen {
			continue
		}
		switch {
		case growing && sumFactor > 0:
			it.w = it.base + remaining*it.grow/sumFactor
		case !growing && sumScaled > 0:
			it.w = it.base + remaining*it.shrinkW/sumScaled
		default:
			it.w = it.base
		}
		clamped := max(it.minW, min(it.w, it.maxW))
		violation += clamped - it.w
	}
	return violation
}

// freezeViolations clamps the unfrozen items and freezes those the total
// violation says to.
func freezeViolations(line []*flexItem, violation float64) {
	for _, it := range line {
		if it.frozen {
			continue
		}
		clamped := max(it.minW, min(it.w, it.maxW))
		if violation == 0 || (violation > 0 && clamped > it.w) || (violation < 0 && clamped < it.w) {
			it.frozen = true
		}
		it.w = clamped
	}
}

func (c *ctx) flexColumnLayout(b *Box, kids []*Box, x, y, w, defH float64) float64 {
	st := b.St
	gap := st.Gap[0]
	if strings.HasSuffix(st.FlexDir, "-reverse") {
		rev := make([]*Box, len(kids))
		for i, k := range kids {
			rev[len(kids)-1-i] = k
		}
		kids = rev
	}
	items := make([]*flexItem, len(kids))
	cur := y
	for i, k := range kids {
		it, cy := c.columnItem(st, k, x, w, cur)
		items[i] = it
		cur = cy + it.h + it.mb
		if i < len(kids)-1 {
			cur += gap
		}
	}
	total := cur - y
	free := defH - total
	if free <= eps {
		return total
	}
	c.distributeColumn(st, items, free)
	return defH
}

// columnItem lays out the child k of a column flex container with its
// margin box at cur and returns its item and top.
func (c *ctx) columnItem(st *Style, k *Box, x, w, cur float64) (it *flexItem, cy float64) {
	ks := k.St
	it = &flexItem{b: k, mt: ks.Margin[top].px(w), mb: ks.Margin[bottom].px(w)}
	hx := c.hExtra(k, w)
	ml, mr := ks.Margin[left].px(w), ks.Margin[right].px(w)
	align := c.alignOf(st, ks)
	stretch := -1.0
	if align == kwStretch && !ks.Margin[left].auto() && !ks.Margin[right].auto() {
		stretch = math.Max(w-hx-ml-mr, 0)
	}
	fw := c.usedWidth(k, w, stretch)
	px := columnX(st, ks, align, x, w-fw-hx-ml-mr)
	cy = cur + it.mt
	cy = c.placeColumnItem(it, px, cy, w, fw)
	return it, cy
}

// columnX returns the left edge of an item of a column flex container at
// x, given the free space beside it.
func columnX(st, ks *Style, align string, x, free float64) float64 {
	px := x
	if free > 0 {
		la, ra := ks.Margin[left].auto(), ks.Margin[right].auto()
		switch {
		case la && ra:
			px += free / 2
		case la:
			px += free
		case ra:
		case align == kwCenter:
			px += free / 2
		case align == kwFlexEnd, st.RTL && align == kwFlexStart:
			px += free
		}
	}
	return px
}

// placeColumnItem lays out the item at (px, cy), moving it to the next page
// if it must not break, and returns its top.
func (c *ctx) placeColumnItem(it *flexItem, px, cy, w, fw float64) float64 {
	k := it.b
	ks := k.St
	s := c.snap()
	it.start = len(c.items)
	it.h = c.layoutBlock(k, px, cy, w, fw)
	unbreakable := ks.AvoidInside || k.Kind == KImage || k.Kind == KCheck
	if unbreakable && c.straddles(cy, it.h) {
		c.restore(s)
		cy = c.nextPage(cy)
		it.start = len(c.items)
		it.h = c.layoutBlock(k, px, cy, w, fw)
	}
	// a definite flex-basis acts as a minimum height in a column
	if ks.Basis.U == UPx && ks.H.auto() && ks.Basis.V > it.h && k.bgIdx >= 0 {
		c.items[k.bgIdx].H += ks.Basis.V - it.h
		it.h = ks.Basis.V
	}
	it.end = len(c.items)
	return cy
}

// distributeColumn distributes the free space of a definite-height column.
func (c *ctx) distributeColumn(st *Style, items []*flexItem, free float64) {
	sumGrow := 0.0
	for _, it := range items {
		sumGrow += it.b.St.Grow
	}
	shiftBy := 0.0
	n := float64(len(items))
	for i, it := range items {
		lead := 0.0
		if sumGrow == 0 {
			lead = columnLead(st.Justify, i, n, free)
		}
		shiftBy += lead
		c.shift(it.start, it.end, 0, shiftBy)
		if sumGrow > 0 && it.b.St.Grow > 0 {
			shiftBy += c.growColumnItem(it, free, sumGrow)
		}
	}
}

// columnLead is the space justify-content puts before item i of n in a
// column with free space free and no growing items.
func columnLead(justify string, i int, n, free float64) float64 {
	if i == 0 {
		return firstColumnLead(justify, n, free)
	}
	switch justify {
	case kwSpaceBetween:
		if n > 1 {
			return free / (n - 1)
		}
	case kwSpaceAround:
		return free / n
	case kwSpaceEvenly:
		return free / (n + 1)
	}
	return 0
}

// firstColumnLead is columnLead for the first item.
func firstColumnLead(justify string, n, free float64) float64 {
	switch justify {
	case kwFlexEnd:
		return free
	case kwCenter:
		return free / 2
	case kwSpaceAround:
		lead := free / n
		return lead / 2
	case kwSpaceEvenly:
		return free / (n + 1)
	}
	return 0
}

// growColumnItem gives a growing item its share of the free space and
// returns it.
func (c *ctx) growColumnItem(it *flexItem, free, sumGrow float64) float64 {
	extra := free * it.b.St.Grow / math.Max(sumGrow, 1)
	if it.b.bgIdx >= 0 && it.b.bgIdx < len(c.items) {
		c.items[it.b.bgIdx].H += extra
	}
	return extra
}
