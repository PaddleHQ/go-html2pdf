package layout

import (
	"math"
	"slices"
	"sort"

	"github.com/PaddleHQ/go-html2pdf/internal/css"
	"github.com/PaddleHQ/go-html2pdf/internal/dom"
	"github.com/PaddleHQ/go-html2pdf/internal/font"
)

// Config describes one layout run.
type Config struct {
	Width          float64 // available width (viewport) in px
	PageHeight     float64 // page height in px; 0 disables pagination
	ViewportHeight float64 // for vh units
	Fonts          *font.Collection
	Cascade        *css.Cascade
	ResolveURL     func(string) string
	ImageSize      func(url string) (w, h int, ok bool)
	MinFontSize    float64
	NoBackground   bool
	// Check, if set, is called at coarse intervals during layout with the
	// number of boxes built so far. A non-nil error stops the layout and
	// is reported in Result.Err; it bounds the work a hostile document can
	// cause (a box budget, a context deadline).
	Check func(boxes int) error
}

// Result is a laid-out document.
type Result struct {
	Items      []Item
	Height     float64 // document height in px
	Overflow   float64 // right-most extent of content in px
	Background Color   // canvas background (from html/body)
	// Err is the error returned by Config.Check, if it stopped the layout;
	// the other fields are then incomplete.
	Err error
}

type floatBox struct {
	x, y, w, h float64
	left       bool
	// reach is the largest bottom edge of this and every earlier float of
	// the list, so that floats wholly above a position can be skipped.
	reach float64
}

type absEntry struct {
	b    *Box
	x, y float64 // static position
}

type ctx struct {
	cfg     Config
	items   []Item
	floats  *[]floatBox
	abs     []*[]absEntry
	noBreak int
	remSize float64
	styles  map[styleKey]cachedStyle // see (*ctx).style
	envs    map[envKey]*varEnv       // interned custom property environments
	strict  bool                     // a standards-mode document; see lenCtx
	// bodyColor is the body's color once its style is computed: QtWebKit's
	// -webkit-text, the document text color.
	bodyColor *Color

	boxes, work int   // boxes built and work units done, for Config.Check
	err         error // set once Config.Check fails; layout then winds down
}

// checkEvery is how many work units (boxes built, blocks laid out) pass
// between calls of Config.Check.
const checkEvery = 256

// tick counts a unit of work and reports whether layout must stop.
func (c *ctx) tick() bool {
	if c.err != nil {
		return true
	}
	c.work++
	if c.work%checkEvery == 0 && c.cfg.Check != nil {
		c.err = c.cfg.Check(c.boxes)
	}
	return c.err != nil
}

// Layout builds and lays out the box tree of a parsed document.
func Layout(doc *dom.Node, cfg Config) *Result {
	c := &ctx{cfg: cfg, remSize: 16, strict: standardsMode(doc)}
	res := &Result{}
	root := c.buildRoot(doc)
	if c.err != nil {
		res.Err = c.err
		return res
	}
	if root == nil {
		return res
	}
	res.Background = canvasBackground(root)
	fl := []floatBox{}
	c.floats = &fl
	mt := c.marginTop(root, cfg.Width)
	if c.paginating() {
		mt = c.truncateMargin(0, mt)
	}
	h := c.layoutBlock(root, 0, mt, cfg.Width, -1)
	res.Height = h + mt + c.marginBottom(root, cfg.Width)
	if c.err == nil && cfg.Check != nil {
		c.err = cfg.Check(c.boxes)
	}
	if res.Err = c.err; res.Err != nil {
		res.Items = c.items
		return res
	}
	c.extent(res)
	res.Items = c.items
	return res
}

// standardsMode reports whether n belongs to a document parsed in
// standards mode. A detached element is taken to be in quirks mode.
func standardsMode(n *dom.Node) bool {
	for n.Parent != nil {
		n = n.Parent
	}
	return n.Type == dom.DocumentNode && !n.Quirks()
}

// buildRoot builds the box tree of a document, rooted at a block box for
// its root element, or returns nil.
func (c *ctx) buildRoot(doc *dom.Node) *Box {
	html := doc
	if doc.Type != dom.ElementNode {
		html = doc.Find(elemHTML)
	}
	if html == nil {
		return nil
	}
	// The root font size is needed for rem units before the tree is built.
	c.remSize = c.computeStyle(c.cfg.Cascade.Compute(html), nil).FontSize
	root := c.build(html, nil, buildEnv{})
	if c.err != nil || root == nil {
		return root
	}
	root.Kind = KBlock
	if root.St.Display != displayBlock {
		root.St.Display = displayBlock
		c.fixup(root)
	}
	return root
}

// canvasBackground moves the background color of the root element or,
// failing that, body, to the canvas and returns it.
func canvasBackground(root *Box) Color {
	for _, b := range append([]*Box{root}, root.Kids...) {
		if b.Node != nil && (b.Node.Tag == elemHTML || b.Node.Tag == elemBody) && b.St.BgColor.A > 0 {
			bg := b.St.BgColor
			b.St.BgColor = Color{}
			return bg
		}
	}
	return Color{}
}

// extent extends the height and overflow of res to the items' extent.
func (c *ctx) extent(res *Result) {
	for i := range c.items {
		it := &c.items[i]
		switch it.Kind {
		case INone, IAnchor, IHeading:
			continue
		default: // items with an extent
		}
		r, b := it.X+it.W, it.Y+it.H
		res.Overflow = max(res.Overflow, r)
		res.Height = max(res.Height, b)
	}
}

func (c *ctx) shift(from, to int, dx, dy float64) {
	if dx == 0 && dy == 0 {
		return
	}
	for i := from; i < to && i < len(c.items); i++ {
		c.items[i].X += dx
		c.items[i].Y += dy
	}
}

// ---- floats ----

// live returns the floats that may reach below y: earlier floats whose
// bottom edges are all at or above y (plus eps) cannot affect anything at
// y or below, and skipping them keeps a long run of floats linear.
func (c *ctx) live(y float64) []floatBox {
	fl := *c.floats
	i := sort.Search(len(fl), func(i int) bool { return fl[i].reach > y+eps })
	return fl[i:]
}

// band returns the horizontal range free of floats for the vertical span
// [y, y+h) within [x0, x1].
func (c *ctx) band(y, h, x0, x1 float64) (bx0, bx1 float64) {
	fl := c.live(y)
	// floats are placed with non-decreasing tops (see placeFloat), so
	// those starting below the span end the search
	end := y + math.Max(h, eps)
	fl = fl[:sort.Search(len(fl), func(i int) bool { return fl[i].y >= end })]
	for _, f := range fl {
		if f.y+f.h <= y+eps || f.y >= end {
			continue
		}
		if f.left {
			x0 = math.Max(x0, f.x+f.w)
		} else {
			x1 = math.Min(x1, f.x)
		}
	}
	return x0, x1
}

// floatsBelow returns the smallest float bottom edge greater than y, or y.
func (c *ctx) nextFloatEdge(y float64) float64 {
	best := math.Inf(1)
	for _, f := range c.live(y) {
		if b := f.y + f.h; b > y+eps && b < best {
			best = b
		}
	}
	if math.IsInf(best, 1) {
		return y
	}
	return best
}

func (c *ctx) clearY(y float64, clr Clear) float64 {
	if clr == clearNone {
		return y
	}
	for _, f := range c.live(y) {
		if clr == clearBoth || (clr == clearLeft) == f.left {
			y = math.Max(y, f.y+f.h)
		}
	}
	return y
}

func (c *ctx) floatBottom() float64 {
	if fl := *c.floats; len(fl) > 0 {
		return fl[len(fl)-1].reach
	}
	return math.Inf(-1)
}

// placeFloat lays out a floated box at or below y inside [cx, cx+cw).
func (c *ctx) placeFloat(b *Box, cx, y, cw float64) {
	st := b.St
	y = c.clearY(y, st.Clear)
	if fl := *c.floats; len(fl) > 0 {
		// CSS 2 float rule 5: a float's top is not above an earlier
		// float's. Starting there also saves re-scanning the full rows
		// of floats above, which made long runs of floats quadratic.
		y = math.Max(y, fl[len(fl)-1].y)
	}
	fw := c.usedWidth(b, cw, -1)
	mt, mb := st.Margin[top].px(cw), st.Margin[bottom].px(cw)
	outer := fw + st.Margin[left].px(cw) + st.Margin[right].px(cw) + c.hExtra(b, cw)
	x0, x1, y := c.floatSlot(y, cx, cw, outer)
	x := x0
	if st.Float == floatRight {
		x = x1 - outer
	}
	s := c.snap()
	h := c.layoutBlock(b, x, y+mt, cw, fw)
	if c.straddles(y, h+mt+mb) {
		c.restore(s)
		y = c.nextPage(y)
		h = c.layoutBlock(b, x, y+mt, cw, fw)
	}
	c.addFloat(floatBox{x: x, y: y, w: outer, h: h + mt + mb, left: st.Float != floatRight})
}

// floatSlot finds the first position at or below y where a float of the
// given outer width fits beside the floats already placed, and returns the
// free range there and the position.
func (c *ctx) floatSlot(y, cx, cw, outer float64) (x0, x1, fy float64) {
	for {
		x0, x1 = c.band(y, 1, cx, cx+cw)
		if x1-x0 >= outer-eps || (x0 <= cx+eps && x1 >= cx+cw-eps) {
			return x0, x1, y
		}
		ny := c.nextFloatEdge(y)
		if ny <= y {
			return x0, x1, y
		}
		y = ny
	}
}

// addFloat appends a placed float to the float list.
func (c *ctx) addFloat(f floatBox) {
	f.reach = math.Inf(-1)
	if fl := *c.floats; len(fl) > 0 {
		f.reach = fl[len(fl)-1].reach
	}
	if b := f.y + f.h; b > f.reach { // a NaN edge never raises it
		f.reach = b
	}
	*c.floats = append(*c.floats, f)
}

// ---- box geometry ----

// hExtra is the horizontal padding plus border of a box.
func (c *ctx) hExtra(b *Box, cw float64) float64 {
	st := b.St
	return st.Padding[left].px(cw) + st.Padding[right].px(cw) + st.BorderW[left] + st.BorderW[right]
}

// usedWidth is the content width of a box that does not simply fill its
// containing block (floats, inline-blocks, absolutely positioned boxes):
// its own width if definite, otherwise shrink-to-fit. stretch >= 0 replaces
// the shrink-to-fit result.
func (c *ctx) usedWidth(b *Box, cw, stretch float64) float64 {
	st := b.St
	hx := c.hExtra(b, cw)
	var w float64
	switch {
	case st.W.set():
		w = st.W.px(cw)
		if st.BorderBox {
			w -= hx
		}
	case stretch >= 0:
		w = stretch
	}
	return math.Max(clampWidth(st, cw, hx, w), 0)
}

// clampWidth applies max-width and min-width to the content width w of a
// box with horizontal padding and border hx.
func clampWidth(st *Style, cw, hx, w float64) float64 {
	if st.MaxW.set() {
		m := st.MaxW.px(cw)
		if st.BorderBox {
			m -= hx
		}
		w = min(w, m)
	}
	if m := st.MinW.px(cw); m > 0 {
		if st.BorderBox {
			m -= hx
		}
		w = max(w, m)
	}
	return w
}

func collapse(a, b float64) float64 {
	switch {
	case a >= 0 && b >= 0:
		return max(a, b)
	case a < 0 && b < 0:
		return min(a, b)
	}
	return a + b
}

func (b *Box) blockKids() bool {
	return b.Kind == KBlock && !b.InlineKids && !b.isTable() && !b.isFlex() && !tableInternal(b.St.Display)
}

func (b *Box) collapsesTop(cw float64) bool {
	return b.blockKids() && !b.isBFC() && b.St.Padding[top].px(cw) == 0 && b.St.BorderW[top] == 0
}

func (b *Box) collapsesBottom(cw float64) bool {
	st := b.St
	return b.blockKids() && !b.isBFC() && st.Padding[bottom].px(cw) == 0 && st.BorderW[bottom] == 0 &&
		st.H.auto() && st.MinH.V == 0
}

func inFlowBlock(k *Box) bool { return !k.outOfFlow() && !k.inlineLevel() }

// marginTop is the top margin of a box after collapsing with its first
// in-flow child where the rules allow it.
func (c *ctx) marginTop(b *Box, cw float64) float64 {
	m := b.St.Margin[top].px(cw)
	if k := topKid(b, cw); k != nil && !(c.quirkContainer(b) && c.quirkyTop(k, cw)) {
		m = collapse(m, c.marginTop(k, cw))
	}
	return m
}

func (c *ctx) marginBottom(b *Box, cw float64) float64 {
	m := b.St.Margin[bottom].px(cw)
	if k := bottomKid(b, cw); k != nil && !(c.quirkContainer(b) && c.quirkyBottom(k, cw)) {
		m = collapse(m, c.marginBottom(k, cw))
	}
	return m
}

// topKid returns the child whose top margin collapses with b's, or nil.
func topKid(b *Box, cw float64) *Box {
	if !b.collapsesTop(cw) {
		return nil
	}
	for _, k := range b.Kids {
		if inFlowBlock(k) {
			if k.St.Clear == clearNone {
				return k
			}
			return nil
		}
	}
	return nil
}

// bottomKid returns the child whose bottom margin collapses with b's, or nil.
func bottomKid(b *Box, cw float64) *Box {
	if !b.collapsesBottom(cw) {
		return nil
	}
	for _, k := range slices.Backward(b.Kids) {
		if inFlowBlock(k) {
			return k
		}
	}
	return nil
}

// quirkContainer reports whether b drops the quirky margins of its first
// and last in-flow children, as QtWebKit does for the body and table cells
// of a quirks-mode document.
func (c *ctx) quirkContainer(b *Box) bool {
	return !c.strict && (b.St.Display == displayTableCell || b.Node != nil && b.Node.Tag == elemBody)
}

// quirkyTop reports whether b's collapsed top margin is quirky: non-zero,
// and made only of __qem margins (see Style.MarginQuirk).
func (c *ctx) quirkyTop(b *Box, cw float64) bool {
	m := b.St.Margin[top].px(cw)
	if m != 0 && !b.St.MarginQuirk[0] {
		return false
	}
	if k := topKid(b, cw); k != nil && c.marginTop(k, cw) != 0 {
		return c.quirkyTop(k, cw)
	}
	return m != 0
}

// quirkyBottom is quirkyTop for the bottom margin.
func (c *ctx) quirkyBottom(b *Box, cw float64) bool {
	m := b.St.Margin[bottom].px(cw)
	if m != 0 && !b.St.MarginQuirk[1] {
		return false
	}
	if k := bottomKid(b, cw); k != nil && c.marginBottom(k, cw) != 0 {
		return c.quirkyBottom(k, cw)
	}
	return m != 0
}

// ---- block layout ----

// layoutBlock lays out a block-level box with the top of its border box at
// y, inside a containing block spanning [cx, cx+cw). fw >= 0 forces the
// content width (shrink-to-fit callers, table cells). It returns the height
// of the border box.
func (c *ctx) layoutBlock(b *Box, cx, y, cw, fw float64) float64 {
	if c.tick() {
		return 0
	}
	l := blockLayout{c: c, b: b, st: b.St, cw: cw, fw: fw, y: y}
	l.edges()
	l.width()
	l.place(cx)
	l.open()
	l.content()
	l.close()
	l.height()
	l.decorate()
	l.finish()
	return l.h
}

// blockLayout is the state of layoutBlock for one box.
type blockLayout struct {
	c  *ctx
	b  *Box
	st *Style
	cw float64 // containing block width
	fw float64 // forced content width, or < 0
	y  float64 // top of the border box

	pl, pr, pt, pb float64 // padding
	bl, br, bt, bb float64 // border widths
	ml, mr         float64 // horizontal margins
	hx             float64 // horizontal padding and border
	replaced, cell bool

	w                  float64 // content width
	x                  float64 // left edge of the border box
	start              int     // index of the box's first item
	contentX, contentY float64 // top left of the content box

	bfc, positioned bool
	saved           *[]floatBox // the floats of the enclosing formatting context

	ch, h float64 // content height; border box height
}

// edges resolves the padding, borders and horizontal margins.
func (l *blockLayout) edges() {
	st, cw := l.st, l.cw
	l.pl, l.pr = st.Padding[left].px(cw), st.Padding[right].px(cw)
	l.pt, l.pb = st.Padding[top].px(cw), st.Padding[bottom].px(cw)
	l.bl, l.br, l.bt, l.bb = st.BorderW[left], st.BorderW[right], st.BorderW[top], st.BorderW[bottom]
	l.ml, l.mr = st.Margin[left].px(cw), st.Margin[right].px(cw)
	l.hx = l.pl + l.pr + l.bl + l.br
	l.replaced = l.b.Kind == KImage || l.b.Kind == KCheck
	l.cell = st.Display == displayTableCell
}

// width resolves the content width.
func (l *blockLayout) width() {
	l.specifiedWidth()
	if !l.replaced && l.fw < 0 {
		l.w = clampWidth(l.st, l.cw, l.hx, l.w)
	}
	l.w = max(l.w, 0)
}

// specifiedWidth sets the content width before min and max widths apply.
func (l *blockLayout) specifiedWidth() {
	st, cw := l.st, l.cw
	switch {
	case l.fw >= 0:
		l.w = l.fw
	case st.W.set():
		l.w = st.W.px(cw)
		if st.BorderBox {
			l.w -= l.hx
		}
	default:
		l.w = cw - l.ml - l.mr - l.hx
	}
}

// place positions the box horizontally and reserves its background and
// clip items.
func (l *blockLayout) place(cx float64) {
	c, b, st := l.c, l.b, l.st
	l.autoMargins()
	l.x = cx + l.ml
	b.bx, b.bw = l.x, l.w+l.hx
	l.start = len(c.items)
	b.bgIdx = -1
	if st.decorated() || l.cell || b.flexItem || st.Display == displayTableRow {
		b.bgIdx = l.start
		c.items = append(c.items, Item{})
	}
	l.contentX, l.contentY = l.x+l.bl+l.pl, l.y+l.bt+l.pt
}

// autoMargins gives the free space to auto left margins.
func (l *blockLayout) autoMargins() {
	b, st := l.b, l.st
	free := l.cw - l.w - l.hx - l.ml - l.mr
	if free <= 0 || l.fw >= 0 {
		return
	}
	la, ra := l.autoSides()
	switch {
	case la && ra, b.Center && b.isTable():
		l.ml += free / 2
	case la, !ra && st.RTL:
		l.ml += free
	}
}

// autoSides reports which horizontal margins act as auto: those declared
// so, and for a box of definite width the ones its parent's -webkit-left,
// -webkit-right or -webkit-center text-align implies.
func (l *blockLayout) autoSides() (la, ra bool) {
	st := l.st
	la, ra = st.Margin[left].auto(), st.Margin[right].auto()
	if !st.W.set() {
		return la, ra
	}
	switch l.b.parentAlign {
	case alignCenter:
		return true, true
	case alignLeft:
		return false, true
	case alignRight:
		return true, false
	case alignStart, alignEnd, alignJustify:
	}
	return la, ra
}

// open starts the box's block formatting context and positioned layer,
// if it has them.
func (l *blockLayout) open() {
	c, b, st := l.c, l.b, l.st
	l.bfc = b.isBFC()
	l.saved = c.floats
	if l.bfc {
		c.floats = &[]floatBox{}
	}
	l.positioned = st.Position != posStatic || (b.Node != nil && b.Node.Tag == elemHTML)
	if l.positioned {
		c.abs = append(c.abs, &[]absEntry{})
	}
}

// content lays out the content and sets its height.
func (l *blockLayout) content() {
	c, b := l.c, l.b
	l.ch = c.layoutKids(b, l.contentX, l.contentY, l.w)
}

// close ends the box's block formatting context: the box grows to contain
// its floats.
func (l *blockLayout) close() {
	if !l.bfc {
		return
	}
	if fb := l.c.floatBottom(); fb > l.contentY+l.ch {
		l.ch = fb - l.contentY
	}
	l.c.floats = l.saved
}

// height applies the height properties and sets the border box height.
func (l *blockLayout) height() {
	if !l.replaced {
		l.constrainHeight()
	}
	l.h = l.ch + l.pt + l.pb + l.bt + l.bb
}

// constrainHeight applies height, max-height and min-height to the
// content height.
func (l *blockLayout) constrainHeight() {
	st := l.st
	vx := 0.0
	if st.BorderBox {
		vx = l.pt + l.pb + l.bt + l.bb
	}
	if st.H.U == UPx {
		hh := max(st.H.V-vx, 0)
		l.ch = hh
	}
	if st.MaxH.U == UPx && !l.cell {
		l.ch = min(l.ch, max(st.MaxH.V-vx, 0))
	}
	if st.MinH.U == UPx {
		l.ch = max(l.ch, st.MinH.V-vx)
	}
}

// decorate emits the box's background, form field, list marker, anchor
// and heading.
func (l *blockLayout) decorate() {
	c, b, st := l.c, l.b, l.st
	if b.bgIdx >= 0 {
		c.items[b.bgIdx] = c.boxItem(st, l.x, l.y, l.w+l.hx, l.h)
	}
}

// finish lays out the absolutely positioned boxes the box contains, clips
// and shifts its content, and ends its layer.
func (l *blockLayout) finish() {
	c, st := l.c, l.st
	if l.positioned {
		frame := c.abs[len(c.abs)-1]
		c.abs = c.abs[:len(c.abs)-1]
		for _, e := range *frame {
			c.layoutAbs(e, l.x+l.bl, l.y+l.bt, l.w+l.pl+l.pr, l.ch+l.pt+l.pb)
		}
	}
	if st.Position == posRelative {
		c.relativeShift(st, l.cw, l.start)
	}
}

// relativeShift moves the items of a relatively positioned box emitted
// since start.
func (c *ctx) relativeShift(st *Style, cw float64, start int) {
	dx, dy := st.Left.px(cw), st.Top.px(0)
	if st.Left.auto() && st.Right.set() {
		dx = -st.Right.px(cw)
	}
	if st.Top.auto() && st.Bottom.U == UPx {
		dy = -st.Bottom.V
	}
	c.shift(start, len(c.items), dx, dy)
}

func (c *ctx) boxItem(st *Style, x, y, w, h float64) Item {
	it := Item{Kind: IRect, X: x, Y: y, W: w, H: h}
	if st.Visibility == visHidden {
		return Item{}
	}
	if !c.cfg.NoBackground {
		it.Color = st.BgColor
		it.Color.A *= st.Alpha
	}
	return it
}

// layoutKids lays out block-level children and returns the content height.
func (c *ctx) layoutKids(b *Box, x, y, w float64) float64 {
	l := kidsLayout{x: x, w: w, cursor: y, first: true, hoistTop: b.collapsesTop(w), quirks: c.quirkContainer(b)}
	for _, k := range b.Kids {
		switch {
		case k.Kind == KText || k.Kind == KBreak:
			continue
		case k.St.Position == posAbsolute:
			c.addAbs(k, x, l.cursor+l.pend)
			continue
		case k.St.Float != floatNone:
			c.placeFloat(k, x, l.cursor+l.pend, w)
			continue
		}
		c.flowKid(&l, k)
	}
	if b.collapsesBottom(w) || l.quirks && l.last != nil && c.quirkyBottom(l.last, w) {
		return l.cursor - y
	}
	return l.cursor + l.pend - y
}

// kidsLayout is the state of layoutKids.
type kidsLayout struct {
	x, w     float64 // content box left edge and width
	cursor   float64 // bottom of the last in-flow child's border box
	pend     float64 // its bottom margin, still to collapse
	first    bool    // no in-flow child laid out yet
	hoistTop bool    // the first child's top margin collapses through the parent
	quirks   bool    // the parent drops quirky edge margins (see quirkContainer)
	last     *Box    // the last in-flow child laid out
}

// flowKid lays out the in-flow block-level child k.
func (c *ctx) flowKid(l *kidsLayout, k *Box) {
	st := k.St
	cy := c.kidTop(l, k)
	kx, kw := l.x, l.w
	if k.isBFC() && len(*c.floats) > 0 {
		kx, kw, cy = c.besideFloats(k, l.x, l.w, cy)
	}
	cy, h := c.layoutKid(k, kx, cy, kw)
	if h == 0 && selfCollapsing(k, l.w) && (!l.first || !l.hoistTop) {
		// Its margins collapse together with the ones around it, and it
		// does not count as the last child for a quirky bottom margin.
		l.pend = collapse(cy-l.cursor, c.marginBottom(k, l.w))
		if st.BreakAfter {
			// "<div style="page-break-after:always"></div>" still breaks.
			c.pageBreakAfter(l)
		}
		return
	}
	l.cursor = cy + h
	l.pend = c.marginBottom(k, l.w)
	if st.BreakAfter {
		c.pageBreakAfter(l)
	}
	l.first = false
	l.last = k
}

// selfCollapsing reports whether the in-flow child k, laid out with no
// height, lets its top and bottom margins collapse through it.
func selfCollapsing(k *Box, cw float64) bool {
	st := k.St
	return k.Kind == KBlock && !k.isTable() && !k.isFlex() && st.H.auto() && st.MinH.V == 0 &&
		st.Padding[top].px(cw) == 0 && st.Padding[bottom].px(cw) == 0 && st.BorderW[top] == 0 && st.BorderW[bottom] == 0
}

// kidTop returns the top of the border box of the in-flow child k: after
// the collapsed margins, clearance and any forced page break.
func (c *ctx) kidTop(l *kidsLayout, k *Box) float64 {
	st := k.St
	mt := c.marginTop(k, l.w)
	if l.first && (l.hoistTop && st.Clear == clearNone || l.quirks && c.quirkyTop(k, l.w)) {
		mt = 0
	}
	cy := l.cursor + collapse(l.pend, mt)
	if c.paginating() {
		cy = c.truncateMargin(l.cursor, cy)
	}
	if cl := c.clearY(l.cursor, st.Clear); cl > cy {
		cy = cl
	}
	if st.BreakBefore && c.paginating() && !c.atPageTop(cy) {
		cy = c.nextPage(cy)
	}
	return cy
}

// besideFloats places a block formatting context root beside the floats
// instead of under them: it returns its left edge and width, and its top,
// moved down until it fits.
func (c *ctx) besideFloats(k *Box, x, w, cy float64) (kx, kw, ky float64) {
	need := 0.0
	if k.St.W.set() {
		need = c.usedWidth(k, w, -1) + c.hExtra(k, w)
	}
	for {
		x0, x1 := c.band(cy, 1, x, x+w)
		if x1-x0 >= need-eps && x1-x0 > 1 || (x0 <= x+eps && x1 >= x+w-eps) {
			return x0, x1 - x0, cy
		}
		ny := c.nextFloatEdge(cy)
		if ny <= cy {
			return x, w, cy
		}
		cy = ny
	}
}

// layoutKid lays out the in-flow child k at cy, moving it to the next page
// when it must not break or would leave too few lines behind; it returns
// its top and height.
func (c *ctx) layoutKid(k *Box, kx, cy, kw float64) (ky, h float64) {
	s := c.snap()
	h = c.layoutBlock(k, kx, cy, kw, -1)
	if unbreakable(k) && c.straddles(cy, h) {
		c.restore(s)
		cy = c.nextPage(cy)
		h = c.layoutBlock(k, kx, cy, kw, -1)
	}
	return cy, h
}

// layoutAbs lays out an absolutely positioned box against the padding box
// (px, py, pw, ph) of its containing block.
func (c *ctx) layoutAbs(e absEntry, px, py, pw, ph float64) {
	b, st := e.b, e.b.St
	c.noBreak++
	defer func() { c.noBreak-- }()
	ml, mr := st.Margin[left].px(pw), st.Margin[right].px(pw)
	mt, mb := st.Margin[top].px(pw), st.Margin[bottom].px(pw)
	stretch := -1.0
	if st.Left.set() && st.Right.set() {
		stretch = math.Max(pw-st.Left.px(pw)-st.Right.px(pw)-ml-mr-c.hExtra(b, pw), 0)
	}
	fw := c.usedWidth(b, pw, stretch)
	outer := fw + ml + mr + c.hExtra(b, pw)
	x := e.x
	switch {
	case st.Left.set():
		x = px + st.Left.px(pw)
	case st.Right.set():
		x = px + pw - st.Right.px(pw) - outer
	}
	y := e.y
	if st.Top.set() {
		y = py + st.Top.px(ph)
	}
	start := len(c.items)
	saved := c.floats
	c.floats = &[]floatBox{}
	h := c.layoutBlock(b, x, y+mt, pw, fw)
	c.floats = saved
	if !st.Top.set() && st.Bottom.set() {
		c.shift(start, len(c.items), 0, py+ph-st.Bottom.px(ph)-mb-h-(y+mt))
	}
}

// textColor is the color -webkit-text stands for: the body's, else black.
func (c *ctx) textColor() Color {
	if c.bodyColor != nil {
		return *c.bodyColor
	}
	return Color{A: 1}
}
