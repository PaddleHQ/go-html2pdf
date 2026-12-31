package layout

import (
	"math"
	"slices"
	"sort"
	"strings"
	"unicode"

	"github.com/PaddleHQ/go-html2pdf/internal/ascii"
	"github.com/PaddleHQ/go-html2pdf/internal/bidi"
	"github.com/PaddleHQ/go-html2pdf/internal/font"
)

const (
	fText uint8 = iota
	fSpace
	fAtom
	fOpen
	fClose
)

// frag is a piece of a line box.
type frag struct {
	kind uint8
	// kprev is the character before the fragment when w includes the
	// kerning between the two (see finish), else 0.
	kprev rune
	box   *Box // text box, atom box, or inline box for open/close
	text  string
	face  *font.Face
	w     float64
	// adj is how much wider than w line breaking counts the fragment: a word
	// is measured together with the space before it (see pushWord).
	adj   float64
	x     float64
	level uint8   // bidi embedding level
	items []Item  // atom content, positioned relative to the atom's margin box
	ah    float64 // atom margin-box height
	abase float64 // atom baseline, from the top of its margin box
}

type lineBuilder struct {
	c      *ctx
	blk    *Box
	x0, w  float64 // content box of the block
	y      float64 // top of the current line
	y0     float64 // top of the first line
	lx, lw float64 // float-free band of the current line
	line   []frag
	lineW  float64
	pend   []frag
	pendW  float64
	// lineAdj and pendAdj sum the adj of the line's and the pending
	// fragments; gap is the exact width of a collapsible space just added
	// and gapBox its text box, which the next word there is measured with.
	lineAdj, pendAdj float64
	gap              float64
	gapBox           *Box
	open             []*Box // inline boxes open at the start of the current line
	first            bool
	space            bool // last character was a collapsible space (or line start)
	lines            int

	// pagination: the top of each line laid out, and the index of a line
	// that must start a page (-1 for none), see layoutInline
	tops    []float64
	breakAt int

	// bidirectional text: nil levels means the paragraph is purely
	// left-to-right and none of this is used
	levels []uint8
	para   uint8
	shaped map[*Box][]rune // text of each text box after Arabic shaping
	offs   map[*Box]int    // offset of each text box / atom in the shaped paragraph
	spans  map[*Box][2]int // extent of each text box / atom in the unshaped paragraph
}

// layoutInline lays out the inline content of a block container and
// returns the content height.
//
// When the lines are split across pages, the block's orphans and widows
// are enforced the way wkhtmltopdf's WebKit does it, which differs from
// CSS 2.1 in that both properties start out as auto, enforcing nothing:
//
//   - orphans, when set, is checked at the first page break inside the
//     block: if fewer than orphans lines precede it, the whole block is to
//     move to the next page. The block's parent does that (see layoutKids),
//     unless the block already starts a page or is taller than one.
//   - widows, when set, is checked at the last page break: if fewer than
//     widows lines follow it, the break moves up to leave widows lines for
//     the next page, but no further than leaves orphans lines (2 while
//     orphans is auto) before it. Lines are not taken from an earlier page.
func (c *ctx) layoutInline(b *Box, x, y, w float64) float64 {
	st := b.St
	if !c.paginating() || (st.Orphans == 0 && st.Widows == 0) {
		return c.inlineLines(b, x, y, w, -1).y - y
	}
	s := c.snap()
	lb := c.inlineLines(b, x, y, w, -1)
	first, last, prev := pageBreaks(lb.tops, c.cfg.PageHeight)
	switch {
	case first < 0:
	case st.Orphans > 0 && first < st.Orphans:
		c.orphanMove = b
	case st.Widows > 0 && len(lb.tops)-last < st.Widows:
		if at, ok := widowBreak(st, len(lb.tops), last, prev); ok {
			c.restore(s)
			lb = c.inlineLines(b, x, y, w, at)
		}
	}
	return lb.y - y
}

// pageBreaks returns the indexes of the lines with tops tops that start
// the first and the last page break, or -1, and the start of the page
// before the last.
func pageBreaks(tops []float64, ph float64) (first, last, prev int) {
	page := func(i int) float64 { return math.Floor((tops[i] + eps) / ph) }
	first, last, prev = -1, -1, 0
	for i := 1; i < len(tops); i++ {
		if page(i) == page(i-1) {
			continue
		}
		if first < 0 {
			first = i
		}
		if last >= 0 {
			prev = last
		}
		last = i
	}
	return first, last, prev
}

// widowBreak returns the line of n lines to move the last page break, at
// line last, up to so as to leave widows lines after it, if it can move.
func widowBreak(st *Style, n, last, prev int) (int, bool) {
	orphans := st.Orphans
	if orphans == 0 {
		orphans = 2
	}
	avail := last - prev - orphans
	if avail <= 0 {
		return 0, false
	}
	return last - min(st.Widows-(n-last), avail), true
}

// inlineLines lays out the lines of a block container's inline content,
// starting a new page at line breakAt (if >= 0) unless it starts one.
func (c *ctx) inlineLines(b *Box, x, y, w float64, breakAt int) *lineBuilder {
	lb := &lineBuilder{c: c, blk: b, x0: x, w: w, y: y, y0: y, first: true, space: true, breakAt: breakAt}
	lb.prepareBidi()
	lb.startLine()
	lb.walk(b.Kids)
	lb.commit()
	if lb.hasContent() {
		lb.finish(true)
	} else {
		for _, f := range lb.line {
			if f.kind == fOpen && f.box.Anchor != "" {
				c.items = append(c.items, Item{Kind: IAnchor, Y: lb.y, Anchor: f.box.Anchor})
			}
		}
	}
	return lb
}

func hasRTL(kids []*Box) bool {
	for _, k := range kids {
		switch k.Kind {
		case KText:
			if bidi.HasRTL(k.Text) {
				return true
			}
		case KInline:
			if k.Dir != 0 || hasRTL(k.Kids) {
				return true
			}
		default: // blocks, breaks and replaced boxes hold no text of their own
		}
	}
	return false
}

// prepareBidi resolves the embedding level of every character of the
// paragraph when it contains right-to-left text.
func (lb *lineBuilder) prepareBidi() {
	rtl := lb.blk.St.RTL
	if !rtl && !hasRTL(lb.blk.Kids) {
		return
	}
	lb.shaped, lb.offs, lb.spans = map[*Box][]rune{}, map[*Box]int{}, map[*Box][2]int{}
	par := lb.paragraph(lb.blk.Kids, nil)
	c := lb.c
	sel := c.sel(lb.blk.St)
	out, src := bidi.Shape(par, func(r rune) bool { return c.faceFor(sel, r).Has(r) })
	base := bidi.LTR
	if rtl {
		base = bidi.RTL
	}
	var paras []bidi.Paragraph
	lb.levels, paras = bidi.Levels(out, base)
	if lb.levels == nil {
		lb.levels = []uint8{}
	}
	lb.para = paras[0].Level
	lb.mapShaped(out, src)
}

// mapShaped finds the text and offset of each text box and atom in the
// shaped paragraph out, whose runes came from the unshaped one by src.
func (lb *lineBuilder) mapShaped(out []rune, src []int32) {
	at := func(j int) int {
		if src == nil {
			return j
		}
		i, _ := slices.BinarySearch(src, int32(j))
		return i
	}
	for k, sp := range lb.spans {
		a := at(sp[0])
		lb.offs[k] = a
		if k.Kind == KText {
			lb.shaped[k] = out[a:at(sp[1])]
		}
	}
}

// paragraph appends the text of kids to the paragraph par, with
// isolates around inline elements with a dir attribute and an object
// replacement character for each atom, and returns it.
func (lb *lineBuilder) paragraph(kids []*Box, par []rune) []rune {
	for _, k := range kids {
		switch {
		case k.Kind == KText:
			par = lb.shapeText(k, par)
		case k.Kind == KBreak:
			par = append(par, ' ')
		case k.outOfFlow():
		case k.Kind == KInline:
			par = lb.isolate(k, par)
		default:
			lb.spans[k] = [2]int{len(par), len(par) + 1}
			par = append(par, '\ufffc')
		}
	}
	return par
}

// shapeText appends the text of the text box k to par.
func (lb *lineBuilder) shapeText(k *Box, par []rune) []rune {
	n := len(par)
	par = append(par, []rune(transform(k.Text, k.St.TextTransform))...)
	lb.spans[k] = [2]int{n, len(par)}
	return par
}

// isolate appends the text of the inline box k to par; an inline element
// with its own dir attribute is isolated.
func (lb *lineBuilder) isolate(k *Box, par []rune) []rune {
	switch k.Dir {
	case 1:
		par = append(par, '\u2067') // right-to-left isolate
	case -1:
		par = append(par, '\u2066') // left-to-right isolate
	}
	par = lb.paragraph(k.Kids, par)
	if k.Dir != 0 {
		par = append(par, '\u2069') // pop directional isolate
	}
	return par
}

func (lb *lineBuilder) levelAt(i int) uint8 {
	if i >= 0 && i < len(lb.levels) {
		return lb.levels[i]
	}
	return lb.para
}

func (lb *lineBuilder) startLine() {
	c := lb.c
	_, _, lh := c.metrics(lb.blk.St)
	for {
		x0, x1 := c.band(lb.y, lh, lb.x0, lb.x0+lb.w)
		lb.lx, lb.lw = x0, x1-x0
		if lb.lw > 1 || (x0 <= lb.x0+eps && x1 >= lb.x0+lb.w-eps) {
			break
		}
		ny := c.nextFloatEdge(lb.y)
		if ny <= lb.y {
			break
		}
		lb.y = ny
	}
	lb.indent()
	lb.space = true
}

// indent applies text-indent to the band of the first line.
func (lb *lineBuilder) indent() {
	if !lb.first {
		return
	}
	ind := lb.blk.St.TextIndent
	if !lb.blk.St.RTL {
		lb.lx += ind
	}
	lb.lw -= ind
}

func (lb *lineBuilder) walk(kids []*Box) {
	c := lb.c
	for _, k := range kids {
		switch {
		case k.Kind == KText:
			lb.addText(k)
		case k.Kind == KBreak:
			lb.newline()
		case k.St.Position == posAbsolute:
			c.addAbs(k, lb.lx+lb.lineW, lb.y)
		case k.St.Float != floatNone:
			lb.float(k)
		case k.Kind == KInline:
			lb.inlineBox(k)
		default:
			lb.atomBox(k)
		}
	}
}

// float places a float met on the current line.
func (lb *lineBuilder) float(k *Box) {
	c := lb.c
	lb.commit()
	c.placeFloat(k, lb.x0, lb.y, lb.w)
	x0, x1 := c.band(lb.y, 1, lb.x0, lb.x0+lb.w)
	lb.lx, lb.lw = x0, x1-x0
	lb.indent()
}

// inlineBox adds an inline box and its content.
func (lb *lineBuilder) inlineBox(k *Box) {
	st := k.St
	marked := st.decorated() || k.Anchor != ""
	ow := st.Margin[left].px(lb.w) + st.BorderW[left] + st.Padding[left].px(lb.w)
	cw := st.Margin[right].px(lb.w) + st.BorderW[right] + st.Padding[right].px(lb.w)
	if marked || ow != 0 {
		lb.push(frag{kind: fOpen, box: k, w: ow, level: lb.para})
	}
	lb.walk(k.Kids)
	if marked || cw != 0 {
		lb.push(frag{kind: fClose, box: k, w: cw, level: lb.para})
	}
}

// atomBox adds an atomic inline.
func (lb *lineBuilder) atomBox(k *Box) {
	lb.commit()
	f := lb.atom(k)
	f.level = lb.para
	if off, ok := lb.offs[k]; ok {
		f.level = lb.levelAt(off)
	}
	lb.push(f)
	lb.commit()
	lb.space = false
}

func (lb *lineBuilder) push(f frag) {
	if f.kind != fSpace {
		lb.gapBox = nil
	}
	lb.pend = append(lb.pend, f)
	lb.pendW += f.w
	lb.pendAdj += f.adj
}

// commit moves the pending unbreakable unit onto the line, wrapping first
// if it does not fit.
func (lb *lineBuilder) commit() {
	if len(lb.pend) == 0 {
		return
	}
	if lb.lineW+lb.lineAdj+lb.pendW+lb.pendAdj > lb.lw+eps && lb.hasContent() {
		lb.finish(false)
		// The space measured with the first word stays on the line above.
		for i := range lb.pend {
			lb.pend[i].adj = 0
		}
		lb.pendAdj = 0
	}
	lb.line = append(lb.line, lb.pend...)
	lb.lineW += lb.pendW
	lb.lineAdj += lb.pendAdj
	lb.pend, lb.pendW, lb.pendAdj = lb.pend[:0], 0, 0
}

func (lb *lineBuilder) hasContent() bool {
	for _, f := range lb.line {
		if f.kind == fText || f.kind == fAtom {
			return true
		}
	}
	return false
}

func (lb *lineBuilder) newline() {
	lb.commit()
	lb.finish(true)
}

func isCJK(r rune) bool {
	return r >= 0x2E80 && (unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) ||
		unicode.Is(unicode.Katakana, r) || unicode.Is(unicode.Hangul, r) || (r >= 0x3000 && r <= 0x303F) || (r >= 0xFF00 && r <= 0xFFEF))
}

func transform(s string, mode TextTransform) string {
	switch mode {
	case transformUppercase:
		return strings.ToUpper(s)
	case transformLowercase:
		return strings.ToLower(s)
	case transformCapitalize:
		prev := ' '
		return strings.Map(func(r rune) rune {
			out := r
			if unicode.IsSpace(prev) {
				out = unicode.ToUpper(r)
			}
			prev = r
			return out
		}, s)
	case transformNone:
	}
	return s
}

func (lb *lineBuilder) addText(tb *Box) {
	t := textAdder{lb: lb, tb: tb}
	t.init()
	// With bidi, iterate the shaped text and look up each rune's level.
	var runes []rune
	off := -1
	if lb.levels != nil {
		runes, off = lb.shaped[tb], lb.offs[tb]
	} else {
		runes = []rune(transform(tb.Text, tb.St.TextTransform))
	}
	for i, r := range runes {
		level := lb.runeLevel(off, i)
		switch {
		case r == '\r':
		case r == '\n' && t.keepNL:
			t.flush()
			lb.newline()
			t.prevF = nil
		case isWhite(r):
			t.flush()
			t.space(r, level)
		case r == 0x200B: // zero-width space: break opportunity
			t.flush()
			t.breakOpportunity()
		case isBidiControl(r):
			// directional formatting characters are not rendered
		default:
			t.char(r, runeAt(runes, i+1), level)
		}
	}
	t.flush()
}

// runeLevel returns the bidi level of character i of a text box whose
// text starts at offset off in the paragraph, or at no offset if off < 0.
func (lb *lineBuilder) runeLevel(off, i int) uint8 {
	if off < 0 {
		return lb.para
	}
	return lb.levelAt(off + i)
}

// isWhite reports whether r is white space in the sense of white-space.
func isWhite(r rune) bool { return r == ' ' || r == '\t' || r == '\n' || r == '\f' }

// isBidiControl reports whether r is a directional formatting character.
func isBidiControl(r rune) bool {
	return r >= 0x200E && r <= 0x200F || r >= 0x202A && r <= 0x202E || r >= 0x2066 && r <= 0x2069 || r == 0x061C
}

// textAdder is the state of addText for one text box.
type textAdder struct {
	lb       *lineBuilder
	tb       *Box
	st       *Style
	sel      *font.Selection
	primary  *font.Face
	preserve bool    // white space is preserved
	keepNL   bool    // newlines are preserved
	wrap     bool    // lines may wrap
	spaceW   float64 // width of a space in the primary face

	// Kerning applies between adjacent characters of the text box drawn in
	// the same face at the same left-to-right level, so between a
	// fragment's first character and the last one pushed before it
	// (prev*), which kprev returns if it is kerned with a fragment in face
	// f at the level; see also frag.kprev.
	prevR     rune
	prevF     *font.Face
	prevLevel uint8

	// the word being collected
	word      []rune
	wordFace  *font.Face
	wordLevel uint8
	wordPrev  rune
}

// init sets up the textAdder for its text box.
func (t *textAdder) init() {
	st := t.tb.St
	ws := st.WhiteSpace
	t.st, t.sel = st, t.lb.c.sel(st)
	t.primary = t.sel.Primary()
	t.preserve = ws == wsPre || ws == wsPreWrap
	t.keepNL = t.preserve || ws == wsPreLine
	t.wrap = ws != wsPre && ws != wsNowrap
	t.spaceW = t.lb.c.spaceWidth(st, t.sel)
	if st.Kerning() && !t.primary.IsStandard() {
		t.spaceW = t.primary.Advance(' ')*st.FontSize/1000 + st.LetterSp + st.WordSp
	}
}

// breakOpportunity ends the unbreakable unit at a zero-width space.
func (t *textAdder) breakOpportunity() {
	if t.wrap {
		t.lb.commit()
	}
}

// kprev returns the character a fragment in face f at level is kerned
// with, or 0.
func (t *textAdder) kprev(f *font.Face, level uint8) rune {
	if t.prevF != f || t.prevLevel != level || !kerned(t.st, f, level) {
		return 0
	}
	return t.prevR
}

// flush pushes the word collected so far.
func (t *textAdder) flush() {
	if len(t.word) == 0 {
		return
	}
	word := string(t.word)
	t.lb.pushWord(t.tb, t.wordFace, word, t.wrap, t.wordLevel, t.wordPrev)
	lastShaped := false
	for _, shaped := range font.Segments(word) {
		lastShaped = shaped
	}
	t.prevR, t.prevF, t.prevLevel = t.word[len(t.word)-1], t.wordFace, t.wordLevel
	if lastShaped {
		t.prevR = 0 // no kerning out of a shaped word; see font.Segments
	}
	t.word = t.word[:0]
}

// space adds the white space character r.
func (t *textAdder) space(r rune, level uint8) {
	lb, st, primary := t.lb, t.st, t.primary
	if t.preserve {
		t.preservedSpace(r, level)
		return
	}
	if lb.space {
		return
	}
	lb.space = true
	kp := t.kprev(primary, level)
	t.prevR, t.prevF, t.prevLevel = ' ', primary, level
	kern := pairKern(st, primary, kp, ' ')
	f := frag{kind: fSpace, kprev: kp, box: t.tb, text: " ", face: primary, w: t.spaceW + kern, level: level}
	gap := font.FixedAdvance(primary.Advance(' '), st.FontSize) + st.LetterSp + st.WordSp + kern
	if !t.wrap {
		lb.push(f)
		return
	}
	lb.commit()
	if lb.hasContent() {
		lb.line = append(lb.line, f)
		lb.lineW += f.w
		lb.gap, lb.gapBox = gap, t.tb
	}
}

// preservedSpace adds a preserved space or tab.
func (t *textAdder) preservedSpace(r rune, level uint8) {
	lb, st, primary := t.lb, t.st, t.primary
	n := 1
	if r == '\t' {
		n = 8
	}
	kp := t.kprev(primary, level)
	w := t.spaceW*float64(n) + pairKern(st, primary, kp, ' ')
	if n > 1 && kerned(st, primary, level) {
		w += float64(n-1) * pairKern(st, primary, ' ', ' ')
	}
	t.prevR, t.prevF, t.prevLevel = ' ', primary, level
	f := frag{kind: fSpace, kprev: kp, box: t.tb, text: strings.Repeat(" ", n), face: primary, w: w, level: level}
	if t.wrap {
		lb.commit()
		lb.line = append(lb.line, f)
		lb.lineW += f.w
	} else {
		lb.push(f)
	}
}

// char adds a character other than white space; next is the character
// after it in the text box, or 0.
func (t *textAdder) char(r, next rune, level uint8) {
	lb := t.lb
	var prev *font.Face
	if len(t.word) > 0 {
		prev = t.wordFace
	}
	f := lb.c.faceAfter(t.sel, prev, t.lastChar(), r, next)
	if f != t.wordFace || level != t.wordLevel {
		t.flush()
		t.wordFace, t.wordLevel = f, level
	}
	if t.wrap && isCJK(r) && breakBetween(t.lastChar(), r) {
		t.flush()
		lb.commit()
	}
	if len(t.word) == 0 {
		t.wordPrev = t.kprev(f, level)
	}
	t.word = append(t.word, r)
	if t.breaksAfter(r, next) {
		t.flush()
		lb.commit()
	}
	lb.space = false
}

// lastChar returns the character added before the next one.
func (t *textAdder) lastChar() rune {
	if len(t.word) > 0 {
		return t.word[len(t.word)-1]
	}
	return t.prevR
}

// breaksAfter reports whether a line may break after r, just added to the
// word.
func (t *textAdder) breaksAfter(r, next rune) bool {
	return t.wrap && breakAfter(r, next, len(t.word))
}

// breakAfter reports whether a line may break after r, the nth character of
// a word: after a CJK character or a hyphen that is not the first, unless
// next continues its grapheme cluster.
func breakAfter(r, next rune, n int) bool {
	return (isCJK(r) || r == '-' && n > 1) && !joins(r, next) && breakBetween(r, next)
}

// pushWord adds a word drawn in face f at bidi level level, kerned with
// the character prev before it unless that is 0.
func (lb *lineBuilder) pushWord(tb *Box, f *font.Face, s string, wrap bool, level uint8, prev rune) {
	st := tb.St
	kern2 := kerned(st, f, level)
	kern := pairKern(st, f, prev, firstRune(s))
	if font.NeedsShaping(s) {
		kern = 0 // no kerning into a shaped word; see font.Segments
	}
	if kern == 0 {
		prev = 0
	}
	w, adj := lb.wordWidth(tb, measureText(st, f, s, kern2), kern, kern2)
	// Break a word when allowed: with break-all wherever it overflows the
	// line, as WebKit does; with break-word only one longer than a line.
	overflows := st.BreakAll && lb.lineW+lb.lineAdj+lb.pendW+lb.pendAdj+w+adj > lb.lw+eps || st.BreakWord && lb.pendW+w > lb.lw
	if wrap && overflows && lb.lw > st.FontSize {
		lb.commit()
		lb.breakWord(tb, f, []rune(s), level, wordKern{kern, prev, kern2})
		return
	}
	lb.push(frag{kind: fText, kprev: prev, box: tb, text: s, face: f, w: w, adj: adj, level: level})
}

// wordWidth returns the width of a word in text box tb, exact wide with
// kerning kern with the character before it, and how much wider line
// breaking counts it. Unkerned, QtWebKit lays a word out in whole pixels,
// but breaks lines measuring it together with the space before it.
func (lb *lineBuilder) wordWidth(tb *Box, exact, kern float64, kerned bool) (w, adj float64) {
	if kerned {
		return exact + kern, 0
	}
	if lb.gapBox == tb && len(lb.pend) == 0 {
		adj = pixelRound(lb.gap+exact) - pixelRound(exact) - pixelRound(lb.gap)
	}
	return pixelRound(exact) + kern, adj
}

// wordKern is the kerning of a word: with the character prev before it,
// and between its characters if pairs is set.
type wordKern struct {
	kern  float64 // with prev
	prev  rune
	pairs bool
}

// breakWord adds the word rs, breaking it across lines.
func (lb *lineBuilder) breakWord(tb *Box, f *font.Face, rs []rune, level uint8, k wordKern) {
	shaped := !f.IsStandard() && font.NeedsShaping(string(rs)) // once, not per line: a word may be long
	for len(rs) > 0 {
		n, cw := lb.fitRunes(tb.St, f, rs, k, shaped)
		if n == 0 {
			lb.finish(false)
			k.kern, k.prev = 0, 0 // the piece starts a line
			continue
		}
		lb.line = append(lb.line, frag{kind: fText, kprev: k.prev, box: tb, text: string(rs[:n]), face: f, w: cw, level: level})
		lb.lineW += cw
		rs, k.kern, k.prev = rs[n:], 0, 0
		if len(rs) > 0 {
			lb.finish(false)
		}
	}
	// finish marked a line start; a space after the word still counts.
	lb.space = false
}

// fitShaped is fitRunes for a word drawn shaped: it breaks only between
// the clusters shaping forms, so a conjunct stays whole, and measures each
// piece as it is drawn.
func (lb *lineBuilder) fitShaped(st *Style, f *font.Face, rs []rune, k wordKern, avail float64) (n int, cw float64) {
	// Shape a window of the word, doubling it until the line fills, so a long
	// word costs about a line of shaping per line rather than the whole rest.
	for size := 64; ; size *= 2 {
		window := rs[:min(size, len(rs))]
		whole := len(window) == len(rs)
		ends := clusterBreaks(f, window, whole)
		width := func(i int) float64 { return k.kern + measureText(st, f, string(rs[:ends[i]]), k.pairs) }
		if !whole && (len(ends) == 0 || width(len(ends)-1) <= avail) {
			continue
		}
		// Wider prefixes are never narrower, so search for the first that overflows.
		i := sort.Search(len(ends), func(i int) bool { return width(i) > avail })
		if i == 0 {
			if lb.hasContent() {
				return 0, 0
			}
			i = 1
		}
		return ends[i-1], width(i - 1)
	}
}

// clusterBreaks returns where a shaped word may break: before each cluster
// but the first, and at its end if whole is set. A window cut from a longer
// word drops the breaks near the cut, where it may have split a syllable.
func clusterBreaks(f *font.Face, rs []rune, whole bool) []int {
	const cutMargin = 16 // longer than any syllable of the scripts shaped
	var ends []int
	for _, g := range f.Shape(rs) {
		if g.Cluster > 0 && (len(ends) == 0 || ends[len(ends)-1] != g.Cluster) {
			ends = append(ends, g.Cluster)
		}
	}
	if whole {
		return append(ends, len(rs))
	}
	for len(ends) > 0 && ends[len(ends)-1] > len(rs)-cutMargin {
		ends = ends[:len(ends)-1]
	}
	return ends
}

// clusterEnd returns the end of the grapheme cluster that starts at rs[n].
func clusterEnd(rs []rune, n int) int {
	end := n + 1
	if end < len(rs) && isRegionalIndicator(rs[n]) && isRegionalIndicator(rs[end]) {
		end++ // a flag
	}
	for end < len(rs) && joins(rs[end-1], rs[end]) {
		end++
	}
	return end
}

// fitRunes returns how many of rs fit on the rest of the line, at least
// one grapheme cluster on an empty line, and their width. It breaks only
// between clusters.
func (lb *lineBuilder) fitRunes(st *Style, f *font.Face, rs []rune, k wordKern, shaped bool) (n int, cw float64) {
	if shaped {
		return lb.fitShaped(st, f, rs, k, lb.lw-lb.lineW-lb.lineAdj)
	}
	return lb.fitPlain(st, f, rs, k)
}

// fitPlain is fitRunes for a word drawn one glyph per character.
func (lb *lineBuilder) fitPlain(st *Style, f *font.Face, rs []rune, k wordKern) (n int, cw float64) {
	adv := func(i int) float64 {
		a := font.FixedAdvance(f.Advance(rs[i]), st.FontSize) + st.LetterSp
		if k.pairs {
			a = f.Advance(rs[i])*st.FontSize/1000 + st.LetterSp
		}
		if i > 0 && k.pairs {
			a += f.Kern(f.GlyphID(rs[i-1]), f.GlyphID(rs[i])) * st.FontSize / 1000
		}
		return a
	}
	avail := lb.lw - lb.lineW - lb.lineAdj
	n, cw = 0, k.kern
	// QFontMetrics rounds each simple glyph to a whole pixel before the break
	// sum; cw stays the 26.6 advance that is drawn. Kerned runs stay exact.
	fit := cw
	for n < len(rs) {
		end := clusterEnd(rs, n)
		w, fw := cw, fit
		for i := n; i < end; i++ {
			a := adv(i)
			w += a
			if k.pairs {
				fw += a
			} else {
				fw += pixelRound(a)
			}
		}
		if fw > avail && (n > 0 || lb.hasContent()) {
			break
		}
		n, cw, fit = end, w, fw
	}
	return n, cw
}

const zwj = '\u200d'

// joins reports whether r continues the grapheme cluster of prev, so that
// a line must not break between them: r extends any cluster, either is a
// zero-width joiner, or both are part of one Hangul syllable. Pairs of
// regional indicators are left to the caller, which knows their parity.
func joins(prev, r rune) bool {
	return prev == zwj || r == zwj || extends(r) || hangulJoins(prev, r)
}

// pairKern returns the kerning between prev and r in face f and the
// style's size, or 0 if prev is 0.
func pairKern(st *Style, f *font.Face, prev, r rune) float64 {
	if prev == 0 {
		return 0
	}
	return f.Kern(f.GlyphID(prev), f.GlyphID(r)) * st.FontSize / 1000
}

// runeAt returns rs[i], or 0 past the end.
func runeAt(rs []rune, i int) rune {
	if i < len(rs) {
		return rs[i]
	}
	return 0
}

func firstRune(s string) rune {
	for _, r := range s {
		return r
	}
	return 0
}

// kerned reports whether text in style st, face f and bidi level level is
// kerned. Right-to-left runs, drawn reversed, are not.
func kerned(st *Style, f *font.Face, level uint8) bool {
	return level&1 == 0 && st.Kerning() && !f.IsStandard()
}

// atom lays out an atomic inline (image, inline-block, form control).
func (lb *lineBuilder) atom(k *Box) frag {
	c, st := lb.c, k.St
	cw := lb.w
	saved, savedBase := c.items, c.lastBaseline
	c.items = nil
	c.noBreak++
	c.lastBaseline = math.NaN()
	mt, mb := st.Margin[top].px(cw), st.Margin[bottom].px(cw)
	fw := c.usedWidth(k, cw, -1)
	sf := c.floats
	c.floats = &[]floatBox{}
	h := c.layoutBlock(k, 0, mt, cw, fw)
	c.floats = sf
	c.noBreak--
	f := frag{
		kind: fAtom, box: k, items: c.items, ah: h + mt + mb,
		w: fw + c.hExtra(k, cw) + st.Margin[left].px(cw) + st.Margin[right].px(cw),
	}
	f.abase = f.ah
	if !math.IsNaN(c.lastBaseline) && k.Kind == KBlock && !st.Clip {
		f.abase = c.lastBaseline
	}
	c.items, c.lastBaseline = saved, savedBase
	return f
}

// visualText returns the text of a fragment as it is drawn left to right.
func visualText(f *frag) string {
	if f.level&1 == 0 {
		return f.text
	}
	rs := []rune(f.text)
	for i, j := 0, len(rs)-1; i < j; i, j = i+1, j-1 {
		rs[i], rs[j] = rs[j], rs[i]
	}
	for i, r := range rs {
		rs[i] = bidi.Mirror(r)
	}
	return string(rs)
}

// paginate returns where the line at y goes when its glyphs would cross a
// page boundary, as QtWebKit's adjustLinePositionForPagination places it:
// moved down until they start the next page. A block's first line instead
// moves the whole block, by as much, to start that page, which its parent
// does (see layoutKid).
func (lb *lineBuilder) paginate(ls *lineSet, y float64) float64 {
	c := lb.c
	top, h := y+ls.asc-ls.vasc, ls.vasc+ls.vdesc
	// Glyphs reaching above the document's top cross no page boundary.
	if !c.paginating() || c.copying > 0 || lb.blk == c.wholeLines || !c.straddles(max(top, 0), top+h-max(top, 0)) {
		return y
	}
	next := c.nextPage(top)
	if lb.lines == 0 && takesStrut(lb.blk) {
		bt := lb.y0
		if c.kid.b == lb.blk {
			bt = c.kid.y
		}
		if h+max(0, top-bt) < c.cfg.PageHeight {
			// The block's top goes to the page's top, or as far below it
			// as glyphs above the top, from a negative half-leading, reach.
			to := next + max(0, bt-top)
			lb.blk.strut = pageStrut{on: true, to: to}
			return y + to - bt
		}
	}
	return y + next - top
}

// finish positions the fragments of the current line and emits its items.
func (lb *lineBuilder) finish(last bool) {
	c := lb.c
	line := lb.hangSpaces()
	lb.dropLineStartKerning(line)
	cache := metricsCache{}
	ls := lineSet{lb: lb, c: c, bst: lb.blk.St, line: line}
	ls.metrics(cache)
	lineH := ls.asc + ls.desc
	y := lb.paginate(&ls, lb.y)
	if lb.lines == lb.breakAt && c.paginating() && !c.atPageTop(y) {
		y = c.nextPage(y)
	}
	lb.tops = append(lb.tops, y+ls.asc-ls.vasc)
	ls.y = y
	ls.base = y + ls.asc
	c.lastBaseline = ls.base
	vis := lb.visualOrder(line, make([]int, len(line)))
	ls.position(last, vis)
	ls.inlineBoxes()
	ls.content(cache, vis)

	lb.y = y + lineH
	lb.line = lb.line[:0]
	lb.lineW = 0
	lb.lineAdj, lb.gapBox = 0, nil
	lb.first = false
	lb.lines++
	lb.startLine()
}

// hangSpaces returns the current line without its trailing collapsible
// spaces, which hang.
func (lb *lineBuilder) hangSpaces() []frag {
	line := lb.line
	for len(line) > 0 {
		f := &line[len(line)-1]
		if f.kind != fSpace || f.box.St.WhiteSpace == wsPre || f.box.St.WhiteSpace == wsPreWrap {
			break
		}
		lb.lineW -= f.w
		line = line[:len(line)-1]
	}
	return line
}

// dropLineStartKerning removes the kerning of fragments with the
// character before them where that character does not end the previous
// fragment on the line: a fragment's kerning with the character before it
// is drawn only when that character ends the previous fragment on the
// line, not at the start of a line.
func (lb *lineBuilder) dropLineStartKerning(line []frag) {
	for i := range line {
		f := &line[i]
		if f.kprev == 0 {
			continue
		}
		if i > 0 && continuesRun(&line[i-1], f) {
			continue
		}
		k := pairKern(f.box.St, f.face, f.kprev, firstRune(f.text))
		f.w -= k
		lb.lineW -= k
		f.kprev = 0
	}
}

// continuesRun reports whether the text fragment f continues the run of
// the fragment p before it: same box, face and level.
func continuesRun(p, f *frag) bool {
	return (p.kind == fText || p.kind == fSpace) && p.box == f.box && p.face == f.face && p.level == f.level
}

// lineMetrics is the ascent and descent of text in a style.
type lineMetrics struct{ a, d float64 }

// lineSet is the state of finish for one line.
type lineSet struct {
	lb   *lineBuilder
	c    *ctx
	bst  *Style // the block's style
	line []frag

	asc, desc float64 // of the line box
	// vasc and vdesc are how far the line's glyphs and atoms reach above
	// and below the baseline, without leading: QtWebKit paginates a line
	// by them, not by the line box.
	vasc, vdesc float64
	xh          float64 // x-height of the block's font
	y, base     float64 // top and baseline of the line box
	extra       float64 // justification added to each space

	link linkRun
}

// metricsCache holds the metrics of the styles of a line's text.
type metricsCache map[*Style]lineMetrics

// get returns the metrics of text in style st.
func (mc metricsCache) get(c *ctx, st *Style) lineMetrics {
	m, ok := mc[st]
	if !ok {
		a, d, _ := c.metrics(st)
		m = lineMetrics{a, d}
		mc[st] = m
	}
	return m
}

// atomAbove returns how far an atom extends above the baseline.
func (ls *lineSet) atomAbove(f *frag) float64 {
	bst := ls.bst
	switch f.box.St.VAlign {
	case valignMiddle:
		return f.ah/2 + ls.xh/2
	case valignTop, valignTextTop:
		return ls.asc
	case valignBottom, valignTextBottom:
		return f.ah - ls.desc
	case valignSub:
		return f.abase - bst.FontSize*0.2
	case valignSuper:
		return f.abase + bst.FontSize*0.33
	case valignLength:
		return f.abase + f.box.St.VAlignLen
	default: // baseline
		return f.abase
	}
}

// metrics computes the ascent and descent of the line box.
func (ls *lineSet) metrics(cache metricsCache) {
	c, bst := ls.c, ls.bst
	ls.asc, ls.desc, _ = c.metrics(bst)
	ls.vasc, ls.vdesc = c.fontBox(bst)
	ls.xh = c.face(bst).XHeight() * bst.FontSize / 1000
	if ls.xh == 0 {
		ls.xh = bst.FontSize / 2
	}
	if !c.strict && ls.atomsOnly() {
		// In quirks mode QtWebKit leaves the block's strut out of a line of
		// images and other atoms without text: it is as tall as they are.
		ls.asc, ls.desc, ls.vasc, ls.vdesc = 0, 0, 0, 0
	}
	for i := range ls.line {
		f := &ls.line[i]
		switch f.kind {
		case fText:
			m := cache.get(c, f.box.St)
			ls.asc = max(ls.asc, m.a+f.box.Shift)
			ls.desc = max(ls.desc, m.d-f.box.Shift)
			fa, fd := c.fontBox(f.box.St)
			ls.vasc = max(ls.vasc, fa+f.box.Shift)
			ls.vdesc = max(ls.vdesc, fd-f.box.Shift)
		case fAtom:
			above := ls.atomAbove(f)
			ls.asc = max(ls.asc, above)
			ls.desc = max(ls.desc, f.ah-above)
			ls.vasc = max(ls.vasc, above)
			ls.vdesc = max(ls.vdesc, f.ah-above)
		}
	}
}

// atomsOnly reports whether the line holds atoms and no text.
func (ls *lineSet) atomsOnly() bool {
	atoms := false
	for i := range ls.line {
		switch ls.line[i].kind {
		case fText, fSpace:
			return false
		case fAtom:
			atoms = true
		}
	}
	return atoms
}

// lineAlign returns the physical text alignment of the block.
func lineAlign(bst *Style) TextAlign {
	switch bst.TextAlign {
	case alignStart:
		if bst.RTL {
			return alignRight
		}
		return alignLeft
	case alignEnd:
		if bst.RTL {
			return alignLeft
		}
		return alignRight
	case alignLeft, alignRight, alignCenter, alignJustify:
	}
	return bst.TextAlign
}

// position aligns the line horizontally and gives each fragment its x, in
// visual order.
func (ls *lineSet) position(last bool, vis []int) {
	lb, bst := ls.lb, ls.bst
	free := lb.lw - lb.lineW
	x := lb.lx
	switch lineAlign(bst) {
	case alignRight:
		x += max(free, 0)
	case alignCenter:
		x += max(free, 0) / 2
	case alignJustify:
		if !last && free > 0 {
			ls.extra = justifyExtra(ls.line, free)
		} else if bst.RTL {
			x += max(free, 0)
		}
	case alignStart, alignEnd, alignLeft:
	}
	for _, i := range vis {
		f := &ls.line[i]
		f.x = x
		if f.kind == fSpace {
			f.w += ls.extra * float64(len(f.text))
		}
		x += f.w
	}
}

// justifyExtra returns the width to add to each space of a justified
// line with free space free.
func justifyExtra(line []frag, free float64) float64 {
	n := 0
	for i := range line {
		if line[i].kind == fSpace {
			n += len(line[i].text)
		}
	}
	if n > 0 {
		return free / float64(n)
	}
	return 0
}

// visualOrder returns the visual order of the fragments (rule L2 of the
// bidi algorithm), in vis if it is the logical order.
func (lb *lineBuilder) visualOrder(line []frag, vis []int) []int {
	for i := range vis {
		vis[i] = i
	}
	if lb.levels == nil {
		return vis
	}
	lv := lb.lineLevels(line)
	mixed := false
	for i := range line {
		line[i].level = lv[i]
		mixed = mixed || lv[i] != 0
	}
	if mixed {
		vis = bidi.VisualOrder(lv)
	}
	return vis
}

// lineLevels applies rule L1 to the fragments of a line: trailing white
// space and isolate controls take the paragraph level.
func (lb *lineBuilder) lineLevels(line []frag) []uint8 {
	rs := make([]rune, len(line))
	lv := make([]uint8, len(line))
	for i := range line {
		lv[i] = line[i].level
		switch line[i].kind {
		case fSpace:
			rs[i] = ' '
		case fOpen, fClose:
			rs[i] = '\u200b'
		case fAtom:
			rs[i] = '\ufffc'
		default:
			rs[i] = 'a'
		}
	}
	return bidi.LineLevels(rs, lv, lb.para)
}

// openBox is an inline box with fragments on the current line.
type openBox struct {
	b      *Box
	x0, x1 float64
	opened bool // opened on this line (draw the start border)
}

// inlineBoxes emits the backgrounds and borders of inline boxes, plus
// anchors. The box covers the horizontal extent of its fragments on this
// line, which is also right when bidi reordering moved them around.
func (ls *lineSet) inlineBoxes() {
	c, lb, line := ls.c, ls.lb, ls.line
	stack := make([]openBox, 0, len(lb.open))
	for _, b := range lb.open {
		stack = append(stack, openBox{b, math.Inf(1), math.Inf(-1), false})
	}
	for i := range line {
		f := &line[i]
		for j := range stack {
			stack[j].x0 = min(stack[j].x0, f.x)
			stack[j].x1 = max(stack[j].x1, f.x+f.w)
		}
		switch f.kind {
		case fOpen:
			stack = append(stack, openBox{f.box, f.x, f.x + f.w, true})
			if f.box.Anchor != "" {
				c.items = append(c.items, Item{Kind: IAnchor, Y: ls.y, Anchor: f.box.Anchor})
			}
		case fClose:
			stack = ls.closeBox(stack, f.box)
		}
	}
	carry := make([]*Box, 0, len(stack))
	for _, o := range stack {
		ls.emitBox(o, false)
		carry = append(carry, o.b)
	}
	lb.open = carry
}

// closeBox emits the innermost open box for b and removes it from stack.
func (ls *lineSet) closeBox(stack []openBox, b *Box) []openBox {
	for j, s := range slices.Backward(stack) {
		if s.b == b {
			ls.emitBox(s, true)
			return append(stack[:j], stack[j+1:]...)
		}
	}
	return stack
}

// emitBox emits the background and borders of an inline box on this line.
func (ls *lineSet) emitBox(o openBox, closed bool) {
	c, w := ls.c, ls.lb.w
	st := o.b.St
	if !st.decorated() || st.Visibility == visHidden || o.x1 <= o.x0 {
		return
	}
	pt, pb := st.Padding[top].px(w)+st.BorderW[top], st.Padding[bottom].px(w)+st.BorderW[bottom]
	f := c.face(st)
	fa, fd := f.Ascent()*st.FontSize/1000, f.Descent()*st.FontSize/1000
	x0, x1 := boxEdges(st, o, closed, w)
	it := c.boxItem(st, x0, ls.base-fa-pt, x1-x0, fa+fd+pt+pb)
	if it.Deco != nil && (!o.opened || !closed) {
		startSide, endSide := left, right
		if st.RTL {
			startSide, endSide = right, left
		}
		d := *it.Deco
		if !o.opened {
			d.BW[startSide] = 0
		}
		if !closed {
			d.BW[endSide] = 0
		}
		it.Deco = &d
	}
	c.items = append(c.items, it)
}

// boxEdges returns the left and right edges of an inline box's fragments
// on this line, extended by its start margin where it opens and its end
// margin where it closes.
func boxEdges(st *Style, o openBox, closed bool, w float64) (x0, x1 float64) {
	x0, x1 = o.x0, o.x1
	startEdge, endEdge := &x0, &x1
	startSide, endSide := left, right
	if st.RTL {
		startEdge, endEdge = &x1, &x0
		startSide, endSide = right, left
	}
	if o.opened {
		*startEdge += edgeSign(startEdge == &x0) * st.Margin[startSide].px(w)
	}
	if closed {
		*endEdge += edgeSign(endEdge == &x0) * st.Margin[endSide].px(w)
	}
	return x0, x1
}

// edgeSign is the direction a margin moves an edge outwards: 1 for the
// left edge, -1 for the right.
func edgeSign(leftEdge bool) float64 {
	if leftEdge {
		return 1
	}
	return -1
}

// content emits the text, atoms, decorations and links of the line, in
// visual order.
func (ls *lineSet) content(cache metricsCache, vis []int) {
	line := ls.line
	for vi := 0; vi < len(vis); vi++ {
		f := &line[vis[vi]]
		switch f.kind {
		case fAtom:
			ls.atom(f)
		case fText, fSpace:
			vi = ls.text(vi, vis, cache) - 1
		}
	}
	ls.link.flush(ls.c)
}

// atom emits the items of an atomic inline.
func (ls *lineSet) atom(f *frag) {
	c := ls.c
	top := ls.base - ls.atomAbove(f)
	for k := range f.items {
		it := f.items[k]
		it.X += f.x
		it.Y += top
		it.Base += top
		c.items = append(c.items, it)
	}
	ls.link.add(c, f.box.Link, f.box.tag, f.x, f.x+f.w, top, top+f.ah)
}

// text emits the run of visually adjacent text fragments starting at
// vis[vi] that share box, face and level, and returns the index after it.
func (ls *lineSet) text(vi int, vis []int, cache metricsCache) int {
	f := &ls.line[vis[vi]]
	st := f.box.St
	text, endRun, vj := ls.mergeRun(vi, vis)
	m := cache.get(ls.c, st)
	b := ls.base - f.box.Shift
	if st.Visibility != visHidden && strings.TrimSpace(text) != "" {
		at := len(ls.c.items) // textItem may append decorations after the text
		ls.textItem(f, text, endRun, b, m)
		ls.c.items[at].SpaceAfter = vj < len(vis) && strings.HasPrefix(ls.line[vis[vj]].text, " ")
	}
	ls.link.add(ls.c, f.box.Link, f.box.tag, f.x, endRun, b-m.a, b+m.d)
	return vj
}

// mergeRun returns the text and right edge of the run starting at vis[vi]
// and the index after it.
func (ls *lineSet) mergeRun(vi int, vis []int) (text string, endRun float64, vj int) {
	line := ls.line
	f := &line[vis[vi]]
	vj = vi + 1
	var sb strings.Builder
	sb.WriteString(visualText(f))
	endRun = f.x + f.w
	for vj < len(vis) {
		g := &line[vis[vj]]
		if (g.kind != fText && g.kind != fSpace) || g.box != f.box || g.face != f.face || g.level != f.level {
			break
		}
		sb.WriteString(visualText(g))
		endRun = g.x + g.w
		vj++
	}
	return sb.String(), endRun, vj
}

// textItem emits a text item and its decorations, on baseline b.
func (ls *lineSet) textItem(f *frag, text string, endRun, b float64, m lineMetrics) {
	c, st := ls.c, f.box.St
	col := st.Color
	col.A *= st.Alpha
	c.items = append(c.items, Item{
		Kind: IText, X: f.x, Y: b - m.a, W: endRun - f.x, H: m.a + m.d, Base: b,
		Text: text, Face: f.face, Size: st.FontSize, Color: col, LetterSp: st.LetterSp, WordSp: st.WordSp + ls.extra,
		Kern: kerned(st, f.face, f.level), Tag: f.box.tag,
	})
	if c.cfg.Tagged && f.level&1 == 1 {
		c.items[len(c.items)-1].RTL = true
	}
	if st.Deco != 0 {
		ls.decorations(f, col, endRun, b)
	}
}

// decorations emits the underline, overline and line-through of a text
// run on baseline b.
func (ls *lineSet) decorations(f *frag, col Color, endRun, b float64) {
	c, st := ls.c, f.box.St
	th := max(f.face.UnderlineThickness()*st.FontSize/1000, st.FontSize/18)
	line := func(ly float64) {
		c.items = append(c.items, Item{Kind: IRect, X: f.x, Y: ly, W: endRun - f.x, H: th, Color: col})
	}
	if st.Deco&decoUnderline != 0 {
		up := f.face.UnderlinePosition() * st.FontSize / 1000
		if up <= 0 {
			up = st.FontSize * 0.1
		}
		line(b + up - th/2)
	}
	if st.Deco&decoOverline != 0 {
		line(b - f.face.Ascent()*st.FontSize/1000)
	}
	if st.Deco&decoLineThrough != 0 {
		line(b - st.FontSize*0.27)
	}
}

// linkRun is the link area being collected on a line.
type linkRun struct {
	href             string
	x0, x1, top, bot float64
	tag              int32
}

// flush emits the link area collected so far.
func (l *linkRun) flush(c *ctx) {
	if l.href != "" && l.x1 > l.x0 {
		c.items = append(c.items, Item{Kind: ILink, X: l.x0, Y: l.top, W: l.x1 - l.x0, H: l.bot - l.top, URL: l.href, Tag: l.tag})
	}
	l.href = ""
}

// add extends the link area with the span [x0, x1] x [t, b] of a fragment
// linking to href, starting a new area when it does not continue this one.
func (l *linkRun) add(c *ctx, href string, tag int32, x0, x1, t, b float64) {
	if href != l.href || x0 > l.x1+0.5 {
		l.flush(c)
		if href == "" {
			return
		}
		l.href, l.x0, l.top, l.bot, l.tag = href, x0, t, b, tag
	}
	l.x1 = x1
	l.top, l.bot = min(l.top, t), max(l.bot, b)
}

// ---- intrinsic widths ----

// minMax returns the min-content and max-content widths of a box's content
// box (excluding its own padding, border and margin).
func (c *ctx) minMax(b *Box) (mn, mx float64) {
	if b.mm != nil {
		return b.mm[0], b.mm[1]
	}
	switch {
	case b.Kind == KImage || b.Kind == KCheck:
		w, _ := c.replacedSize(b, 0)
		mn, mx = w, w
	case b.isTable():
		mn, mx = c.tableMinMax(b)
	case b.isFlex():
		mn, mx = c.flexMinMax(b)
	case b.InlineKids:
		mn, mx = c.inlineBoxMinMax(b)
	default:
		mn, mx = c.blockMinMax(b)
	}
	b.mm = &[2]float64{mn, mx}
	return mn, mx
}

// inlineBoxMinMax is minMax for a block container of inline content.
func (c *ctx) inlineBoxMinMax(b *Box) (mn, mx float64) {
	var iw inlineWidths
	c.inlineMinMax(b.Kids, &iw)
	iw.endLine()
	mn, mx = iw.mn, max(iw.mx, iw.mn)
	if ind := b.St.TextIndent; ind > 0 {
		mn, mx = mn+ind, mx+ind
	}
	return mn, mx
}

// blockMinMax is minMax for a block container of block-level boxes.
func (c *ctx) blockMinMax(b *Box) (mn, mx float64) {
	floats := 0.0 // floats line up side by side
	for _, k := range b.Kids {
		if k.Kind == KText || k.Kind == KBreak || k.St.Position == posAbsolute {
			continue
		}
		kn, kx := c.outerMinMax(k)
		mn = max(mn, kn)
		if k.St.Float != floatNone {
			floats += kx
		} else {
			mx = max(mx, kx)
		}
	}
	mx = max(mx, floats)
	return mn, mx
}

// outerMinMax is minMax for the margin box, honoring a definite width.
func (c *ctx) outerMinMax(b *Box) (mn, mx float64) {
	st := b.St
	hx := c.hExtra(b, 0)
	mn, mx = c.minMax(b)
	if st.W.U == UPx && b.Kind == KBlock {
		w := contentSize(st, st.W.V, hx)
		if b.isTable() {
			w = max(w, mn)
		}
		mn, mx = w, w
	}
	// Tables take neither min-width nor max-width (see clampWidth), so
	// neither bounds what they contribute to their container's widths.
	if st.MaxW.U == UPx && b.Kind == KBlock && !b.isTable() {
		m := contentSize(st, st.MaxW.V, hx)
		mn, mx = min(mn, m), min(mx, m)
	}
	if st.MinW.U == UPx && !b.isTable() {
		m := contentSize(st, st.MinW.V, hx)
		mn, mx = max(mn, m), max(mx, m)
	}
	e := hx + st.Margin[left].px(0) + st.Margin[right].px(0)
	return mn + e, mx + e
}

// inlineWidths collects the intrinsic widths of inline content. Besides
// mn and mx so far, cur is the width of the line, run that of the text
// since the last break opportunity, which QtWebKit carries across inline
// boundaries, and trail that of a collapsible space ending the line, which
// it strips.
type inlineWidths struct {
	mn, mx, cur, run, trail float64
}

// endRun ends the text run at a break opportunity.
func (iw *inlineWidths) endRun() {
	iw.mn = max(iw.mn, iw.run)
	iw.run = 0
}

// endLine ends the line at a forced break or the end of the content.
func (iw *inlineWidths) endLine() {
	iw.mx = max(iw.mx, iw.cur-iw.trail)
	iw.cur, iw.trail = 0, 0
	iw.endRun()
}

func (c *ctx) inlineMinMax(kids []*Box, iw *inlineWidths) {
	for _, k := range kids {
		switch {
		case k.Kind == KBreak:
			iw.endLine()
		case k.Kind == KText:
			c.textMinMax(k, iw)
		case k.St.Position == posAbsolute:
		case k.Kind == KInline:
			st := k.St
			e := c.hExtra(k, 0) + st.Margin[left].px(0) + st.Margin[right].px(0)
			iw.cur += e
			iw.run += e
			if e > 0 {
				iw.trail = 0
			}
			c.inlineMinMax(k.Kids, iw)
		default:
			iw.endRun()
			kn, kx := c.outerMinMax(k)
			iw.mn = max(iw.mn, kn)
			iw.cur += kx
			iw.trail = 0
		}
	}
}

// textMeasure measures the text of a text box for its intrinsic widths, as
// QtWebKit does word by word: each word and each space in whole pixels.
type textMeasure struct {
	c    *ctx
	st   *Style
	sel  *font.Selection
	kern bool // kerned as laid out
	ws   WhiteSpace
	wrap bool
}

func (m *textMeasure) measure(s string) float64 {
	return m.c.measureRuns(m.st, m.sel, s, m.kern)
}

// textMinMax is inlineMinMax for the text box k.
func (c *ctx) textMinMax(k *Box, iw *inlineWidths) {
	st := k.St
	ws := st.WhiteSpace
	keepNL := ws == wsPre || ws == wsPreWrap || ws == wsPreLine
	text := transform(k.Text, st.TextTransform)
	// Kerned as laid out (within runs of one face), except that
	// right-to-left text is not.
	m := textMeasure{
		c: c, st: st, sel: c.sel(st), kern: st.Kerning() && !bidi.HasRTL(text),
		ws: ws, wrap: ws != wsPre && ws != wsNowrap,
	}
	lines := []string{text}
	if keepNL {
		lines = strings.Split(text, "\n")
	}
	for li, ln := range lines {
		if li > 0 {
			iw.endLine()
		}
		m.line(ln, iw)
	}
}

// line adds a line of the text to the intrinsic widths. Its first word
// continues the run before it, and its last word runs on, unless white
// space separates them.
func (m *textMeasure) line(ln string, iw *inlineWidths) {
	after := iw.trail > 0
	w := m.lineWidth(ln, iw.cur, after)
	m.trailing(ln, w, after, iw)
	iw.cur += w
	if !m.wrap {
		iw.endRun()
		iw.mn = max(iw.mn, w)
		return
	}
	if m.st.BreakWord || m.st.BreakAll {
		iw.endRun()
		iw.mn = max(iw.mn, m.st.FontSize)
		return
	}
	if ln == "" {
		return
	}
	if ascii.IsSpace(ln[0]) {
		iw.endRun()
	}
	i := 0
	for word := range ascii.Fields(ln) {
		if i > 0 {
			iw.endRun()
		}
		i++
		first, last, widest := m.word(word)
		iw.mn = max(iw.mn, widest)
		iw.run += first
		if last >= 0 {
			iw.endRun()
			iw.run = last
		}
	}
	if ascii.IsSpace(ln[len(ln)-1]) {
		iw.endRun()
	}
}

// trailing sets iw.trail for a line of the text w wide, laid after a
// collapsible space if after is set: the width of the collapsible space it
// ends in, if it has other characters.
func (m *textMeasure) trailing(ln string, w float64, after bool, iw *inlineWidths) {
	if m.ws == wsPre || m.ws == wsPreWrap {
		if ln != "" {
			iw.trail = 0
		}
		return
	}
	trimmed := strings.TrimRight(ln, " \t\n\r\f")
	switch {
	case strings.TrimLeft(trimmed, " \t\n\r\f") == "":
	case len(trimmed) == len(ln):
		iw.trail = 0
	case m.kern:
		iw.trail = w - m.lineWidth(trimmed, iw.cur, after)
	default:
		iw.trail = m.c.spaceWidth(m.st, m.sel)
	}
}

// lineWidth returns the width of a line of the text, cur being the width
// before it on the line.
func (m *textMeasure) lineWidth(ln string, cur float64, afterSpace bool) float64 {
	if m.ws == wsPre || m.ws == wsPreWrap {
		ln = strings.ReplaceAll(ln, "\t", "        ")
		if m.kern {
			return m.measure(ln)
		}
		w := float64(strings.Count(ln, " ")) * m.c.spaceWidth(m.st, m.sel)
		for f := range strings.SplitSeq(ln, " ") {
			if f != "" {
				w += pixelRound(m.measure(f))
			}
		}
		return w
	}
	return m.collapsed(ln, cur, afterSpace)
}

// collapsed returns the width of a line of text with its white space
// collapsed, cur being the width before it on the line.
func (m *textMeasure) collapsed(ln string, cur float64, afterSpace bool) float64 {
	fields := slices.Collect(ascii.Fields(ln))
	lead, trail := false, false // collapsed spaces at either end
	if len(fields) > 0 {
		lead = ascii.IsSpace(ln[0]) && cur > 0 && !afterSpace
		trail = ascii.IsSpace(ln[len(ln)-1])
	}
	if m.kern {
		s := strings.Join(fields, " ")
		if lead {
			s = " " + s
		}
		if trail {
			s += " "
		}
		return m.measure(s)
	}
	spaces := max(len(fields)-1, 0)
	if lead {
		spaces++
	}
	if trail {
		spaces++
	}
	w := float64(spaces) * m.c.spaceWidth(m.st, m.sel)
	for _, f := range fields {
		w += pixelRound(m.measure(f))
	}
	return w
}

// spaceWidth is the width of a collapsible space in the style as laid out:
// its advance in whole pixels, as QtWebKit rounds it, with the spacing.
func (c *ctx) spaceWidth(st *Style, sel *font.Selection) float64 {
	return pixelRound(font.FixedAdvance(sel.Primary().Advance(' '), st.FontSize)) + st.LetterSp + st.WordSp
}

// kernAfter returns the kerning between prev, drawn with prevF, and r,
// drawn with f, if the measure kerns and both come from the same font.
func (m *textMeasure) kernAfter(prevF, f *font.Face, prev, r rune) float64 {
	if !m.kern || f.IsStandard() || f != prevF {
		return 0
	}
	return f.Kern(f.GlyphID(prev), f.GlyphID(r)) * m.st.FontSize / 1000
}

// word measures the pieces of a word between the break opportunities
// addText takes: the first, the last (-1 if it is the first) and the
// widest.
func (m *textMeasure) word(word string) (first, last, widest float64) {
	st := m.st
	seg := 0.0
	var pieces []float64
	end := func() {
		if !m.kern {
			seg = pixelRound(seg)
		}
		pieces = append(pieces, seg)
		seg = 0
	}
	var prevR rune
	var prevF *font.Face
	n := 0 // characters in the current piece
	rs := []rune(word)
	for i, r := range rs {
		if r == 0x200B { // a break with no advance, as in addText
			end()
			n, prevF = 0, nil
			continue
		}
		if n > 0 && isCJK(r) && breakBetween(prevR, r) {
			end()
			n, prevF = 0, nil
		}
		rf := m.c.faceAfter(m.sel, prevF, prevR, r, runeAt(rs, i+1))
		a := font.FixedAdvance(rf.Advance(r), st.FontSize) + st.LetterSp
		if m.kern {
			a = rf.Advance(r)*st.FontSize/1000 + st.LetterSp
		}
		if seg > 0 {
			a += m.kernAfter(prevF, rf, prevR, r)
		}
		seg += a
		n++
		prevR, prevF = r, rf
		if breakAfter(r, runeAt(rs, i+1), n) {
			end()
			n, prevF = 0, nil
		}
	}
	end()
	return pieces[0], lastPiece(pieces), slices.Max(pieces)
}

// lastPiece returns the last of a word's pieces, or -1 if it has one.
func lastPiece(pieces []float64) float64 {
	if len(pieces) < 2 {
		return -1
	}
	return pieces[len(pieces)-1]
}
