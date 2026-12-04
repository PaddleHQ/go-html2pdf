package layout

import (
	"strings"
	"unicode"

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
	x     float64
	level uint8 // bidi embedding level
}

type lineBuilder struct {
	c      *ctx
	blk    *Box
	x0, w  float64 // content box of the block
	y      float64 // top of the current line
	lx, lw float64 // float-free band of the current line
	line   []frag
	lineW  float64
	pend   []frag
	pendW  float64
	first  bool
	space  bool // last character was a collapsible space (or line start)

	// bidirectional text: nil levels means the paragraph is purely
	// left-to-right and none of this is used
	levels []uint8
	para   uint8
	shaped map[*Box][]rune // text of each text box after Arabic shaping
	offs   map[*Box]int    // offset of each text box / atom in the paragraph
}

// layoutInline lays out the inline content of a block container and
// returns the content height.
func (c *ctx) layoutInline(b *Box, x, y, w float64) float64 {
	return c.inlineLines(b, x, y, w).y - y
}

// inlineLines lays out the lines of a block container's inline content.
func (c *ctx) inlineLines(b *Box, x, y, w float64) *lineBuilder {
	lb := &lineBuilder{c: c, blk: b, x0: x, w: w, y: y, first: true, space: true}
	lb.startLine()
	lb.walk(b.Kids)
	lb.commit()
	if lb.hasContent() {
		lb.finish(true)
	}
	return lb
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

func (lb *lineBuilder) push(f frag) {
	lb.pend = append(lb.pend, f)
	lb.pendW += f.w
}

// commit moves the pending unbreakable unit onto the line, wrapping first
// if it does not fit.
func (lb *lineBuilder) commit() {
	if len(lb.pend) == 0 {
		return
	}
	if lb.lineW+lb.pendW > lb.lw+eps && lb.hasContent() {
		lb.finish(false)
	}
	lb.line = append(lb.line, lb.pend...)
	lb.lineW += lb.pendW
	lb.pend, lb.pendW = lb.pend[:0], 0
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
	// (The conversion stays here so that short texts stay on the stack.)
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
		default:
			t.char(r, level)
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
	t.spaceW = t.primary.Advance(' ')*st.FontSize/1000 + st.LetterSp + st.WordSp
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
	t.lb.pushWord(t.tb, t.wordFace, string(t.word), t.wordLevel, t.wordPrev)
	t.prevR, t.prevF, t.prevLevel = t.word[len(t.word)-1], t.wordFace, t.wordLevel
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
	f := frag{kind: fSpace, kprev: kp, box: t.tb, text: " ", face: primary, w: t.spaceW + pairKern(st, primary, kp, ' '), level: level}
	if !t.wrap {
		lb.push(f)
		return
	}
	lb.commit()
	if lb.hasContent() {
		lb.line = append(lb.line, f)
		lb.lineW += f.w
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

// char adds a character other than white space.
func (t *textAdder) char(r rune, level uint8) {
	lb := t.lb
	f := lb.c.faceFor(t.sel, r)
	if f != t.wordFace || level != t.wordLevel {
		t.flush()
		t.wordFace, t.wordLevel = f, level
	}
	if t.wrap && isCJK(r) {
		t.flush()
		lb.commit()
		t.wordPrev = t.kprev(f, level)
		t.word = append(t.word, r)
		t.flush()
		lb.commit()
	} else {
		if len(t.word) == 0 {
			t.wordPrev = t.kprev(f, level)
		}
		t.word = append(t.word, r)
	}
	lb.space = false
}

// pushWord adds a word drawn in face f at bidi level level, kerned with
// the character prev before it unless that is 0.
func (lb *lineBuilder) pushWord(tb *Box, f *font.Face, s string, level uint8, prev rune) {
	st := tb.St
	kern2 := kerned(st, f, level)
	kern := pairKern(st, f, prev, firstRune(s))
	if kern == 0 {
		prev = 0
	}
	w := measureText(st, f, s, kern2) + kern
	lb.push(frag{kind: fText, kprev: prev, box: tb, text: s, face: f, w: w, level: level})
}

// pairKern returns the kerning between prev and r in face f and the
// style's size, or 0 if prev is 0.
func pairKern(st *Style, f *font.Face, prev, r rune) float64 {
	if prev == 0 {
		return 0
	}
	return f.Kern(f.GlyphID(prev), f.GlyphID(r)) * st.FontSize / 1000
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

// finish positions the fragments of the current line and emits its items.
func (lb *lineBuilder) finish(last bool) {
	c := lb.c
	line := lb.hangSpaces()
	cache := metricsCache{}
	ls := lineSet{lb: lb, c: c, bst: lb.blk.St, line: line}
	ls.metrics(cache)
	lineH := ls.asc + ls.desc
	y := c.fit(lb.y, lineH)
	ls.y = y
	ls.base = y + ls.asc
	// vis is made here so that it can live on the stack
	vis := lb.visualOrder(line, make([]int, len(line)))
	ls.position(last, vis)
	ls.content(cache, vis)

	lb.y = y + lineH
	lb.line = lb.line[:0]
	lb.lineW = 0
	lb.first = false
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

// lineMetrics is the ascent and descent of text in a style.
type lineMetrics struct{ a, d float64 }

// lineSet is the state of finish for one line.
type lineSet struct {
	lb   *lineBuilder
	c    *ctx
	bst  *Style // the block's style
	line []frag

	asc, desc float64 // of the line box
	y, base   float64 // top and baseline of the line box
	extra     float64 // justification added to each space
}

// metricsCache holds the metrics of the styles of a line's text. It is
// kept out of lineSet so that it can live on the stack.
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

// metrics computes the ascent and descent of the line box.
func (ls *lineSet) metrics(cache metricsCache) {
	c, bst := ls.c, ls.bst
	ls.asc, ls.desc, _ = c.metrics(bst)
	for i := range ls.line {
		f := &ls.line[i]
		if f.kind == fText {
			m := cache.get(c, f.box.St)
			ls.asc = max(ls.asc, m.a+f.box.Shift)
			ls.desc = max(ls.desc, m.d-f.box.Shift)
		}
	}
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
	lv := make([]uint8, len(line))
	mixed := false
	for i := range line {
		lv[i] = line[i].level
		mixed = mixed || lv[i] != 0
	}
	if mixed {
		vis = bidi.VisualOrder(lv)
	}
	return vis
}

// content emits the text, atoms, decorations and links of the line, in
// visual order.
func (ls *lineSet) content(cache metricsCache, vis []int) {
	line := ls.line
	for vi := 0; vi < len(vis); vi++ {
		f := &line[vis[vi]]
		switch f.kind {
		case fText, fSpace:
			vi = ls.text(vi, vis, cache) - 1
		}
	}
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
		ls.textItem(f, text, endRun, b, m)
	}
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
		Kern: kerned(st, f.face, f.level),
	})
}
