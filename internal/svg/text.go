package svg

import (
	"slices"
	"sort"
	"strings"

	"github.com/PaddleHQ/go-html2pdf/internal/ascii"
	"github.com/PaddleHQ/go-html2pdf/internal/bidi"
	"github.com/PaddleHQ/go-html2pdf/internal/dom"
	"github.com/PaddleHQ/go-html2pdf/internal/font"
	"github.com/PaddleHQ/go-html2pdf/internal/pdf"
)

// textPos is the positioning carried by a <text> or <tspan> for the first
// character rendered inside it.
type textPos struct {
	x, y       float64
	hasX, hasY bool
	dx, dy     float64
}

func (p *textPos) merge(o textPos) {
	if o.hasX {
		p.x, p.hasX = o.x, true
	}
	if o.hasY {
		p.y, p.hasY = o.y, true
	}
	p.dx += o.dx
	p.dy += o.dy
}

type textSpan struct {
	s   string
	st  *style
	pos textPos
}

// firstLength resolves the first entry of a length list attribute.
func firstLength(n *dom.Node, name string, ref float64, st *style) (float64, bool) {
	v := strings.TrimSpace(n.Attr(name))
	if i := strings.IndexAny(v, ", \t\n\f\r"); i >= 0 {
		v = v[:i]
	}
	l, ok := parseLength(v)
	if !ok {
		return 0, false
	}
	return l.resolve(ref, st.lengths()), true
}

// textPosOf reads the first x, y, dx and dy of a text content element.
func textPosOf(n *dom.Node, st *style, vp viewport) textPos {
	var pos textPos
	pos.x, pos.hasX = firstLength(n, "x", vp.w, st)
	pos.y, pos.hasY = firstLength(n, "y", vp.h, st)
	pos.dx, _ = firstLength(n, "dx", vp.w, st)
	pos.dy, _ = firstLength(n, "dy", vp.h, st)
	return pos
}

// collectText flattens the content of a text element into spans.
func (c *compiler) collectText(n *dom.Node, st *style, vp viewport, depth int, pending *textPos, out *[]textSpan) {
	if depth > maxDepth {
		return
	}
	pending.merge(textPosOf(n, st, vp))
	for ch := n.FirstChild; ch != nil && c.work < c.maxWork; ch = ch.NextSibling {
		c.work++ // every node walked costs, even one that adds no text
		switch ch.Type {
		case dom.TextNode:
			if len(*out) >= maxNodes {
				return
			}
			*out = append(*out, textSpan{s: ch.Data, st: st, pos: *pending})
			*pending = textPos{}
		case dom.ElementNode:
			c.collectElement(ch, st, vp, depth, pending, out)
		default:
			// Comments and other nodes carry no text.
		}
	}
}

// collectElement collects the text of a <tspan> or <a> child of a text
// element; other elements and displayed-none ones add nothing.
func (c *compiler) collectElement(n *dom.Node, st *style, vp viewport, depth int, pending *textPos, out *[]textSpan) {
	if t := tagOf(n); t != "tspan" && t != "a" {
		return
	}
	p := c.props(n, st)
	if strings.EqualFold(p.get("display"), keywordNone) {
		return
	}
	c.collectText(n, computeStyle(st, p, vp), vp, depth+1, pending, out)
}

// collapseSpace applies SVG white-space handling across the spans of one
// text element: runs of white space become one space and the ends are
// trimmed, unless a span preserves space.
func collapseSpace(spans []textSpan) {
	lastSpace := true
	lastInk := -1
	for i := range spans {
		sp := &spans[i]
		sp.s, lastSpace = collapseSpan(sp.s, sp.st.preserveSpace, lastSpace)
		if sp.s != "" {
			lastInk = i
		}
	}
	if lastInk >= 0 && !spans[lastInk].st.preserveSpace {
		spans[lastInk].s = strings.TrimSuffix(spans[lastInk].s, " ")
	}
}

// collapseSpan collapses the white space of one span; lastSpace tells
// whether the text before it ended in a collapsible space, and the updated
// value is returned.
func collapseSpan(s string, preserve, lastSpace bool) (string, bool) {
	var b strings.Builder
	for _, r := range s {
		switch {
		case !ascii.IsSpaceRune(r):
			b.WriteRune(r)
			lastSpace = false
		case preserve:
			b.WriteByte(' ')
			lastSpace = false
		case !lastSpace:
			b.WriteByte(' ')
			lastSpace = true
		}
	}
	return b.String(), lastSpace
}

func textWidth(f *font.Face, size float64, s string, spacing float64) float64 {
	w := 0.0
	for _, r := range s {
		w += f.Advance(r)*size/1000 + spacing
	}
	return w
}

// baselineShift returns how far below the requested y the alphabetic
// baseline lies for a dominant-baseline value.
func baselineShift(f *font.Face, size float64, b baseline) float64 {
	switch b {
	case baselineMiddle:
		return f.XHeight() / 2 * size / 1000
	case baselineCentral:
		return (f.Ascent() - f.Descent()) / 2 * size / 1000
	case baselineHanging:
		return f.CapHeight() * size / 1000
	case baselineTop:
		return f.Ascent() * size / 1000
	case baselineBottom:
		return -f.Descent() * size / 1000
	case baselineAlphabetic:
	}
	return 0
}

// textLeaf is one run of text in a single face, starting at (x, y) on the
// baseline.
type textLeaf struct {
	paintOps
	face    *font.Face
	size    float64
	x, y    float64
	text    string
	spacing float64
	width   float64
}

func (*textLeaf) isLeaf() {}

// box is the run's bounding box.
func (t *textLeaf) box() rect {
	asc, desc := t.face.Ascent()*t.size/1000, t.face.Descent()*t.size/1000
	return rect{t.x, t.y - asc, t.width, asc + desc}
}

// textRun is one laid-out run of a single face.
type textRun struct {
	t  *textLeaf
	st *style
}

// textChunk is a range of runs that text-anchor aligns as a unit.
type textChunk struct {
	first, end int // runs[first:end]
	x0, x1     float64
	anchor     textAnchor
	rtl        bool // the chunk's paragraph runs right to left
}

// placedSpan is a span with the position it starts at.
type placedSpan struct {
	textSpan
	at textPos
}

// textLayout places the spans of a <text> element as runs.
type textLayout struct {
	c          *compiler
	runs       []textRun
	chunks     []textChunk
	penX, penY float64
}

// text lays out a <text> element into single-face runs.
func (c *compiler) text(n *dom.Node, st *style, vp viewport) *node {
	var spans []textSpan
	var pending textPos
	c.collectText(n, st, vp, 0, &pending, &spans)
	collapseSpace(spans)
	placed := placeSpans(spans)
	if len(placed) == 0 {
		return nil
	}

	l := textLayout{c: c}
	if st.rtl || hasRTL(placed) {
		base := bidi.LTR
		if st.rtl {
			base = bidi.RTL
		}
		l.bidiSpans(placed, base)
	} else {
		for _, sp := range placed {
			l.span(sp)
		}
	}
	if len(l.runs) == 0 {
		return nil
	}
	l.align()
	return c.paintRuns(l.runs, vp)
}

// placeSpans pairs each span that renders with its position. Positions of
// spans that render nothing carry over to the next one.
func placeSpans(spans []textSpan) []placedSpan {
	var out []placedSpan
	var carry textPos
	for _, sp := range spans {
		carry.merge(sp.pos)
		if sp.s == "" || !(sp.st.fontSize > 0) {
			continue
		}
		out = append(out, placedSpan{sp, carry})
		carry = textPos{}
	}
	return out
}

// hasRTL reports whether any span holds right-to-left characters.
func hasRTL(spans []placedSpan) bool {
	for _, sp := range spans {
		if bidi.HasRTL(sp.s) {
			return true
		}
	}
	return false
}

// selection returns the fonts that render text styled as st.
func (l *textLayout) selection(st *style) *font.Selection {
	return l.c.fonts.Select(st.fontFamily, st.weight, st.italic)
}

// span lays out one span left to right, splitting it into runs by the face
// that renders each character.
func (l *textLayout) span(sp placedSpan) {
	pos := sp.at
	// An absolute position starts a new chunk, the unit text-anchor
	// aligns.
	newChunk := len(l.chunks) == 0 || pos.hasX || pos.hasY
	if pos.hasX {
		l.penX = pos.x
	}
	if pos.hasY {
		l.penY = pos.y
	}
	l.penX += pos.dx
	l.penY += pos.dy
	if newChunk {
		l.chunks = append(l.chunks, textChunk{first: len(l.runs), end: len(l.runs), x0: l.penX, x1: l.penX, anchor: sp.st.anchor})
	}
	ck := &l.chunks[len(l.chunks)-1]

	sel := l.selection(sp.st)
	primary := sel.Primary()
	start := 0
	var cur *font.Face
	for i, r := range sp.s {
		f := faceFor(sel, primary, r)
		if cur == nil {
			cur = f
		}
		if f != cur {
			l.flush(cur, sp.s[start:i], sp.st, l.penY)
			start, cur = i, f
		}
	}
	l.flush(cur, sp.s[start:], sp.st, l.penY)
	ck.end, ck.x1 = len(l.runs), l.penX
}

// faceFor returns the face that renders r; spaces use the primary face.
func faceFor(sel *font.Selection, primary *font.Face, r rune) *font.Face {
	if r != ' ' {
		if f := sel.FaceFor(r); f != nil {
			return f
		}
	}
	return primary
}

// flush adds a run of s in face f at the pen position on the baseline y,
// within the node and work budgets.
func (l *textLayout) flush(f *font.Face, s string, st *style, y float64) {
	c := l.c
	if s == "" || c.nodes >= maxNodes || c.work >= c.maxWork {
		return
	}
	c.work += len(s)
	t := &textLeaf{face: f, size: st.fontSize, text: s, spacing: st.letterSpacing}
	t.width = textWidth(f, t.size, s, t.spacing)
	t.x, t.y = l.penX, y+baselineShift(f, t.size, st.baseline)
	l.penX += t.width
	l.runs = append(l.runs, textRun{t, st})
}

// align shifts each chunk as its text-anchor directs. In a right-to-left
// chunk start and end swap sides.
func (l *textLayout) align() {
	for _, ck := range l.chunks {
		anchor := ck.anchor
		if ck.rtl {
			switch anchor {
			case anchorStart:
				anchor = anchorEnd
			case anchorEnd:
				anchor = anchorStart
			case anchorMiddle:
			}
		}
		shift := 0.0
		switch anchor {
		case anchorStart:
		case anchorMiddle:
			shift = -(ck.x1 - ck.x0) / 2
		case anchorEnd:
			shift = -(ck.x1 - ck.x0)
		}
		for _, r := range l.runs[ck.first:ck.end] {
			r.t.x += shift
		}
	}
}

// bidiText is the shaped logical text of one <text> element with the bidi
// levels of its runes.
type bidiText struct {
	spans  []placedSpan
	sels   []*font.Selection
	runes  []rune
	levels []uint8 // embedding level of each rune
	para   []uint8 // level of the paragraph holding each rune
	owner  []int   // index in spans of the span each rune came from
}

// newBidiText joins the spans into one logical text, shapes it once and
// resolves its levels; joining and ligatures cross span boundaries.
func (l *textLayout) newBidiText(spans []placedSpan, base bidi.Direction) *bidiText {
	bt := &bidiText{spans: spans}
	var text []rune
	var owner []int
	for i, sp := range spans {
		bt.sels = append(bt.sels, l.selection(sp.st))
		for _, r := range sp.s {
			text = append(text, r)
			owner = append(owner, i)
		}
	}
	l.c.work += len(text)
	has := func(r rune) bool {
		sel := bt.sels[0]
		return faceFor(sel, sel.Primary(), r).Has(r)
	}
	var from []int
	bt.runes, bt.levels, bt.para, from = shapeLevels(text, base, has)
	bt.owner = make([]int, len(from))
	for i, j := range from {
		bt.owner[i] = owner[j]
	}
	return bt
}

// shapeLevels shapes text and resolves bidi levels. For each shaped rune it
// returns its embedding level, the level of its paragraph and the index of
// the logical rune it came from.
func shapeLevels(text []rune, base bidi.Direction, has func(rune) bool) (runes []rune, levels, para []uint8, from []int) {
	lv, paras := bidi.Levels(text, base)
	runes, src := bidi.Shape(text, has)
	levels = make([]uint8, len(runes))
	para = make([]uint8, len(runes))
	from = make([]int, len(runes))
	for i := range runes {
		j := i
		if src != nil {
			j = int(src[i])
		}
		levels[i], para[i], from[i] = lv[j], paraLevel(paras, j), j
	}
	return runes, levels, para, from
}

// paraLevel returns the level of the paragraph holding rune i.
func paraLevel(paras []bidi.Paragraph, i int) uint8 {
	k := sort.Search(len(paras), func(k int) bool { return i < paras[k].End })
	return paras[min(k, len(paras)-1)].Level
}

// bidiSpans lays out spans that hold right-to-left text: each chunk is put
// in visual order before it is split into face runs.
func (l *textLayout) bidiSpans(spans []placedSpan, base bidi.Direction) {
	bt := l.newBidiText(spans, base)
	k := 0
	for s0 := 0; s0 < len(spans) && l.c.work < l.c.maxWork; {
		s1 := s0 + 1
		for s1 < len(spans) && !spans[s1].at.hasX && !spans[s1].at.hasY {
			s1++
		}
		a := k
		for k < len(bt.runes) && bt.owner[k] < s1 {
			k++
		}
		if a < k {
			l.bidiChunk(bt, s0, a, k)
		}
		s0 = s1
	}
}

// bidiChunk lays out the shaped runes bt.runes[a:b] of one chunk, which
// starts with span s0.
func (l *textLayout) bidiChunk(bt *bidiText, s0, a, b int) {
	first := bt.spans[s0]
	if first.at.hasX {
		l.penX = first.at.x
	}
	if first.at.hasY {
		l.penY = first.at.y
	}
	dx, ys := l.chunkOffsets(bt, a, b)
	line := bt.runes[a:b]
	lvl := bidi.LineLevels(line, bt.levels[a:b], bt.para[a])
	ck := textChunk{first: len(l.runs), x0: l.penX, anchor: first.st.anchor, rtl: bt.para[a]&1 == 1}
	var run bidiRun
	for _, vi := range bidi.VisualOrder(lvl) {
		r := line[vi]
		if lvl[vi]&1 == 1 {
			r = bidi.Mirror(r)
		}
		l.visualRune(bt, &run, bt.owner[a+vi], r, ys[vi], dx[vi])
	}
	l.emit(bt, &run)
	ck.end, ck.x1 = len(l.runs), l.penX
	l.chunks = append(l.chunks, ck)
}

// chunkOffsets returns, for the runes bt.runes[a:b] in logical order, the
// dx that applies before each (set on the first rune of a span) and the
// baseline each sits on, after the dy of its span.
func (l *textLayout) chunkOffsets(bt *bidiText, a, b int) (dx, ys []float64) {
	dx, ys = make([]float64, b-a), make([]float64, b-a)
	y, last := l.penY, -1
	for i := a; i < b; i++ {
		if s := bt.owner[i]; s != last {
			last = s
			y += bt.spans[s].at.dy
			dx[i-a] = bt.spans[s].at.dx
		}
		ys[i-a] = y
	}
	l.penY = y
	return dx, ys
}

// bidiRun collects consecutive runes of one span, face and baseline.
type bidiRun struct {
	span int
	face *font.Face
	y    float64
	text []rune
}

// visualRune adds r, taken from span, to the current run, starting a new
// run when the face or baseline changes or an offset intervenes.
func (l *textLayout) visualRune(bt *bidiText, run *bidiRun, span int, r rune, y, dx float64) {
	if dx != 0 {
		l.emit(bt, run)
		l.penX += dx
	}
	sel := bt.sels[span]
	f := faceFor(sel, sel.Primary(), r)
	if f != run.face || span != run.span || y != run.y {
		l.emit(bt, run)
		run.span, run.face, run.y = span, f, y
	}
	run.text = append(run.text, r)
}

// emit adds the collected run to the layout.
func (l *textLayout) emit(bt *bidiText, run *bidiRun) {
	if len(run.text) > 0 {
		l.flush(run.face, string(run.text), bt.spans[run.span].st, run.y)
	}
	run.text = run.text[:0]
}

// paintRuns resolves the fill and stroke of each run and groups the ones
// that paint something.
func (c *compiler) paintRuns(runs []textRun, vp viewport) *node {
	g := c.newNode()
	// Overflowing sizes and spacings leave runs nothing can place.
	runs = slices.DeleteFunc(runs, func(r textRun) bool { return !allFinite(r.t.x, r.t.y, r.t.width, r.t.box().h) })
	var bb bounds
	measured := false
	bbox := func() (rect, bool) {
		// Every run's paint may ask; measure the text once.
		if !measured {
			measured = true
			c.work += len(runs)
			for _, r := range runs {
				bb.addRect(r.t.box(), pdf.Identity)
			}
		}
		return bb.rect(), bb.ok
	}
	for _, r := range runs {
		if !r.st.visible {
			continue
		}
		t := r.t
		t.fill = c.resolvePaint(r.st.fill, r.st, r.st.fillOpacity, bbox, vp)
		if r.st.strokeWidth > 0 {
			t.stroke = c.resolvePaint(r.st.stroke, r.st, r.st.strokeOpacity, bbox, vp)
		}
		if t.fill.none() && t.stroke.none() {
			continue
		}
		if !t.stroke.none() {
			t.line = r.st.line()
		}
		t.strokeFirst = r.st.strokeFirst
		n := c.newNode()
		n.leaf = t
		g.kids = append(g.kids, n)
	}
	return g
}
