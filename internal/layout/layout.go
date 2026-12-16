package layout

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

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
	// InlineSVG registers an inline <svg> element and returns the key its
	// image item will carry as URL, with its intrinsic size. inherited holds
	// the parent's computed values and custom properties, and rootFontSize
	// the root element's font size that rem refers to (see svg.Options).
	InlineSVG   func(n *dom.Node, inherited map[string]string, rootFontSize float64) (key string, w, h float64, ok bool)
	MinFontSize float64
	// Styles, if set, shares computed styles with the document's other
	// layouts (see StyleCache).
	Styles       *StyleCache
	NoImages     bool
	NoBackground bool
	Forms        bool
	// MissingGlyph, if set, is called when no available font has a glyph
	// for r (once per rune and style in a layout).
	MissingGlyph func(r rune)
	// Check, if set, is called at coarse intervals during layout with the
	// number of boxes built so far. A non-nil error stops the layout and
	// is reported in Result.Err; it bounds the work a hostile document can
	// cause (a box budget, a context deadline).
	Check func(boxes int) error
	// MaxPages, if positive, is the page limit the caller enforces after
	// layout: work that only matters beyond it is skipped.
	MaxPages int64
	// Tagged builds the logical structure for tagged PDF: Result.Tags and
	// Item.Tag (see tags.go).
	Tagged bool
	// Prior is the Result.Prior of a paginated layout of the same document
	// at another width, which this one follows.
	Prior *Prior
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
	// Tags is the logical structure, in document order, with Config.Tagged.
	Tags []Tag
	// Prior is set by a paginated layout without Config.Prior, for
	// Config.Prior.
	Prior *Prior
}

type faceKey struct {
	fam    string
	weight int
	italic bool
}

// faceKeyOf returns the key of the font selection for the style's
// font-family list, weight and style.
func faceKeyOf(st *Style) faceKey {
	return faceKey{strings.Join(st.Family, ","), st.FontWeight(), st.Italic}
}

type missKey struct {
	r      rune
	weight int
	italic bool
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
	faces   map[faceKey]*font.Selection
	missing map[missKey]bool         // reported to Config.MissingGlyph
	styles  map[styleKey]cachedStyle // see (*ctx).style
	envs    map[envKey]*varEnv       // interned custom property environments
	// famLists interns font-family lists; see (*ctx).families.
	famLists map[string][]string
	// usedViewport records a viewport unit in the style being computed;
	// it lives here so that taking its address does not allocate.
	usedViewport bool
	strict       bool // a standards-mode document; see lenCtx
	// bodyColor is the body's color once its style is computed: QtWebKit's
	// -webkit-text, the document text color.
	bodyColor *Color
	// rowStruts is how far the table rows laid out since it was reset moved
	// down to start a page (see tableLayout.row).
	rowStruts float64
	// wholeLines is the cell being laid out whose own lines don't move to
	// the next page, as in QtWebKit: one in a row avoiding breaks inside.
	// Lines of blocks inside it still do.
	wholeLines *Box
	// copying counts the repeated header and footer rows being laid out:
	// QtWebKit paints them from their first layout, so their lines don't
	// move to a page again.
	copying int
	// screenMemo holds the screen-layout heights of rows laid out at a
	// position, so laying a row out again there reuses them instead of
	// re-running the extra layouts of every table nested in it; screenAt
	// counts the throwaway layouts at a screen offset in progress, and
	// screenReplay the layouts again at the printed position.
	screenMemo   map[screenKey]screenRow
	screenAt     int
	screenReplay int
	// screenShift is how far below its printed position the screen layout
	// left the table row being laid out, for the rows of tables nested in it.
	screenShift float64
	// baseline of the last line box laid out (for inline-block alignment)
	lastBaseline float64
	treeOrd      int     // boxes built so far (Box.ord)
	layers       []layer // positioned boxes laid out, see layers.go
	openLayers   []int32 // the positioned boxes being laid out, innermost last
	// orphanMove is a block whose lines broke across pages leaving fewer
	// than its orphans on the first page, set by layoutInline for the
	// block's parent to move it to the next page.
	orphanMove *Box
	// kid is the block the innermost layoutKid is laying out.
	kid kidFrame
	// screen holds, by table element, the offsets of the table's rows in
	// the screen layout (see screenRows); rowsOut collects them there.
	screen, rowsOut map[*dom.Node][]float64
	// prior is Config.Prior; priorOut collects Result.Prior; openCells are
	// the table cells being laid out, innermost last.
	prior, priorOut *Prior
	openCells       []cellPos
	tags            []Tag  // see tags.go
	cellTags        []*Box // table cells with a Tag; see fixCellSpans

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
	c := newCtx(doc, cfg)
	screenCfg := cfg
	if cfg.PageHeight > 0 {
		c.cfg.InlineSVG = onceSVG(cfg.InlineSVG)
		c.cfg.ImageSize, screenCfg.ImageSize = shareImageSize(cfg.ImageSize)
		screenCfg.InlineSVG = c.cfg.InlineSVG
		c.prior, c.priorOut = cfg.Prior, newPriorFor(cfg.Prior)
	}
	res := &Result{}
	root := c.buildRoot(doc)
	if c.err == nil && root != nil && cfg.PageHeight > 0 && hasTable(root) {
		c.screen = screenRows(doc, screenCfg)
	}
	root, h, mt := c.layoutRoot(root, &res.Background)
	if root == nil {
		res.Err = c.err
		return res
	}
	res.Height = h + mt + c.marginBottom(root, cfg.Width)
	if c.err == nil && cfg.Check != nil {
		c.err = cfg.Check(c.boxes)
	}
	if res.Err = c.err; res.Err != nil {
		res.Items = c.items
		return res
	}
	c.extent(res)
	res.Items = c.paintOrder()
	c.fixCellSpans()
	res.Tags = c.tags
	res.Prior = c.priorOut
	return res
}

func newCtx(doc *dom.Node, cfg Config) *ctx {
	c := &ctx{cfg: cfg, remSize: 16, faces: map[faceKey]*font.Selection{}, strict: standardsMode(doc)}
	c.attachStyles()
	return c
}

// layoutDoc builds and lays out the box tree of doc, setting *bg to its
// canvas background, and returns its root, the root's height and its top
// margin; the root is nil when there is nothing to lay out or building
// failed.
func (c *ctx) layoutDoc(doc *dom.Node, bg *Color) (root *Box, h, mt float64) {
	return c.layoutRoot(c.buildRoot(doc), bg)
}

// layoutRoot is layoutDoc after the box tree is built.
func (c *ctx) layoutRoot(root *Box, bg *Color) (_ *Box, h, mt float64) {
	if c.err != nil || root == nil {
		return nil, 0, 0
	}
	if c.cfg.Tagged {
		c.buildTags(root)
	}
	*bg = canvasBackground(root)
	fl := []floatBox{}
	c.floats = &fl
	mt = c.marginTop(root, c.cfg.Width)
	if c.paginating() {
		mt = c.truncateMargin(0, mt)
	}
	return root, c.layoutBlock(root, 0, mt, c.cfg.Width, -1), mt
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
	c.remSize = c.computeStyle(c.cfg.Cascade.Compute(html), nil).em()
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
	var clips [][2]float64 // right and bottom edges of the open clips
	for i := range c.items {
		it := &c.items[i]
		switch it.Kind {
		case INone, IAnchor, IHeading:
			continue
		case IClipPop:
			if len(clips) > 0 {
				clips = clips[:len(clips)-1]
			}
			continue
		default: // items with an extent
		}
		// content clipped away by overflow does not extend the document
		r, b := it.X+it.W, it.Y+it.H
		if n := len(clips); n > 0 {
			r, b = min(r, clips[n-1][0]), min(b, clips[n-1][1])
		}
		if it.Kind == IClipPush {
			clips = append(clips, [2]float64{r, b})
		}
		res.Overflow = max(res.Overflow, r)
		res.Height = max(res.Height, b)
	}
}

// ---- text helpers ----

// sel returns the font selection for the style's font-family list,
// weight and style.
func (c *ctx) sel(st *Style) *font.Selection {
	k := faceKeyOf(st)
	if s, ok := c.faces[k]; ok {
		return s
	}
	s := c.cfg.Fonts.Select(st.Family, k.weight, st.Italic)
	c.faces[k] = s
	return s
}

// face returns the style's first available font, which sets the line
// metrics and draws spaces.
func (c *ctx) face(st *Style) *font.Face { return c.sel(st).Primary() }

// faceFor returns the face used to draw r: the first face of the
// font-family list (and unicode-range) with a glyph for it, else another
// font that has one, else the primary face, which draws it as .notdef.
func (c *ctx) faceFor(sel *font.Selection, r rune) *font.Face {
	if f := sel.FaceFor(r); f != nil {
		return f
	}
	return c.missingFace(sel, r)
}

// emojiFaceFor is faceFor for r drawn as an emoji (see
// font.EmojiPresentation), which prefers color fonts.
func (c *ctx) emojiFaceFor(sel *font.Selection, r, next rune) *font.Face {
	if f := sel.EmojiFaceFor(r, next); f != nil {
		return f
	}
	return c.missingFace(sel, r)
}

// missingFace reports, once, that no font has a glyph for r and returns the
// primary face, which draws it as .notdef.
func (c *ctx) missingFace(sel *font.Selection, r rune) *font.Face {
	if k := (missKey{r, sel.Weight(), sel.Italic()}); !c.missing[k] {
		if c.missing == nil {
			c.missing = map[missKey]bool{}
		}
		c.missing[k] = true
		if c.cfg.MissingGlyph != nil {
			c.cfg.MissingGlyph(r)
		}
	}
	return sel.Primary()
}

// The Indic full stops, which Unicode gives no script of their own.
const (
	danda       = '\u0964'
	doubleDanda = '\u0965'
)

// faceAfter returns the face used to draw r, between prevR and next, after
// a character drawn in prev, which is nil at the start of a word. A joiner,
// a combining mark, a danda or the rest of an emoji sequence stays in prev
// when it has a glyph there: in another face it would end the cluster that
// shaping forms, as in ශ්‍රී or 👍🏽. An emoji prefers a color font.
func (c *ctx) faceAfter(sel *font.Selection, prev *font.Face, prevR, r, next rune) *font.Face {
	if prev != nil && (unicode.Is(unicode.Inherited, r) || r == danda || r == doubleDanda ||
		font.EmojiContinues(prevR, r)) && (prev.Has(r) || font.EmojiJoiner(r)) {
		return prev
	}
	if font.EmojiPresentation(r, next) {
		return c.emojiFaceFor(sel, r, next)
	}
	return c.faceFor(sel, r)
}

// textRun is a piece of text drawn in one face.
type textRun struct {
	face *font.Face
	text string
}

// runs splits s into runs of characters drawn in the same face.
func (c *ctx) runs(sel *font.Selection, s string) []textRun {
	var out []textRun
	start := 0
	var cur *font.Face
	var prevR rune
	for i, r := range s {
		next, _ := utf8.DecodeRuneInString(s[i+utf8.RuneLen(r):])
		f := c.faceAfter(sel, cur, prevR, r, next)
		prevR = r
		if cur != nil && f != cur {
			out = append(out, textRun{cur, s[start:i]})
			start = i
		}
		cur = f
	}
	if cur != nil {
		out = append(out, textRun{cur, s[start:]})
	}
	return out
}

// measureRuns returns the width of s drawn left to right in the style,
// each character in the face that draws it; kern enables pair kerning
// (within runs of one face) for faces that are not standard fonts.
//
// It is measureText, done in one pass with the choice of faces: for text
// drawn in one face the result is the same.
func (c *ctx) measureRuns(st *Style, sel *font.Selection, s string, kern bool) float64 {
	if font.NeedsShaping(s) {
		w := 0.0
		for _, run := range c.runs(sel, s) {
			w += measureText(st, run.face, run.text, kern && !run.face.IsStandard())
		}
		return w
	}
	w, k := 0.0, 0.0
	var prevF *font.Face
	var prevG uint16
	for i, r := range s {
		next, _ := utf8.DecodeRuneInString(s[i+utf8.RuneLen(r):])
		f := c.faceAfter(sel, nil, 0, r, next)
		if kern && !f.IsStandard() {
			g := f.GlyphID(r)
			w += f.GlyphAdvance(g)*st.FontSize/1000 + st.LetterSp
			if f == prevF {
				k += f.Kern(prevG, g)
			}
			prevF, prevG = f, g
		} else {
			w += font.FixedAdvance(f.Advance(r), st.FontSize) + st.LetterSp
			prevF = nil
		}
		if r == ' ' {
			w += st.WordSp
		}
	}
	return w + k*st.FontSize/1000
}

// fontBox returns the ascent and descent of the style's font, without
// leading. QtWebKit takes Qt's FreeType metrics, which round them up to
// whole pixels.
func (c *ctx) fontBox(st *Style) (a, d float64) {
	f := c.face(st)
	return pixelCeil(f.Ascent() * st.FontSize / 1000), pixelCeil(f.Descent() * st.FontSize / 1000)
}

// metrics returns the ascent and descent of a line of text in the style,
// including half-leading, and the resulting line height.
func (c *ctx) metrics(st *Style) (asc, desc, lh float64) {
	f := c.face(st)
	a, d := c.fontBox(st)
	switch st.LH.Kind {
	case lhNumber:
		// QtWebKit multiplies the whole-pixel font size and truncates.
		lh = pixelTrunc(st.LH.V * pixelRound(st.FontSize))
	case lhPx:
		lh = st.LH.V
	case lhNormal:
		lh = a + d + pixelRound(f.LineGap()*st.FontSize/1000)
	}
	// The half-leading above the text is truncated to whole pixels, as
	// QtWebKit's integer baseline position is.
	half := pixelTrunc((lh - a - d) / 2)
	return a + half, lh - a - half, lh
}

// textWidth returns the width of s drawn left to right in the style.
func (c *ctx) textWidth(st *Style, f *font.Face, s string) float64 {
	return measureText(st, f, s, st.Kerning() && !f.IsStandard())
}

// measureText returns the width of s drawn in face f in the style's size
// and spacing, with pair kerning if kern is set.
func measureText(st *Style, f *font.Face, s string, kern bool) float64 {
	if f.IsStandard() || !font.NeedsShaping(s) {
		return plainWidth(st, f, s, kern)
	}
	w := 0.0
	for seg, shaped := range font.Segments(s) {
		if shaped {
			w += shapedWidth(st, f, seg)
		} else {
			w += plainWidth(st, f, seg, kern)
		}
	}
	return w
}

// plainWidth is measureText for text drawn one glyph per character.
func plainWidth(st *Style, f *font.Face, s string, kern bool) float64 {
	w := 0.0
	if !kern {
		for _, r := range s {
			w += font.FixedAdvance(f.Advance(r), st.FontSize) + st.LetterSp
			if r == ' ' {
				w += st.WordSp
			}
		}
		return w
	}
	k, prev := 0.0, uint16(0)
	for i, r := range s {
		g := f.GlyphID(r)
		w += f.GlyphAdvance(g)*st.FontSize/1000 + st.LetterSp
		if r == ' ' {
			w += st.WordSp
		}
		if i > 0 {
			k += f.Kern(prev, g)
		}
		prev = g
	}
	return w + k*st.FontSize/1000
}

// shapedWidth returns the width of s, a word with no spaces, as Face.Shape
// draws it, with the style's letter spacing after each character.
func shapedWidth(st *Style, f *font.Face, s string) float64 {
	runes := []rune(s)
	w := 0.0
	for _, g := range f.Shape(runes) {
		w += g.Advance * st.FontSize / 1000
	}
	return w + float64(len(runes))*st.LetterSp
}

func (c *ctx) shift(from, to int, dx, dy float64) {
	if dx == 0 && dy == 0 {
		return
	}
	for i := from; i < to && i < len(c.items); i++ {
		c.items[i].X += dx
		c.items[i].Y += dy
		c.items[i].Base += dy
	}
}

// ---- box geometry ----

// hExtra is the horizontal padding plus border of a box.
func (c *ctx) hExtra(b *Box, cw float64) float64 {
	st := b.St
	return st.Padding[left].px(cw) + st.Padding[right].px(cw) + st.BorderW[left] + st.BorderW[right]
}

func (c *ctx) vExtra(b *Box, cw float64) float64 {
	st := b.St
	return st.Padding[top].px(cw) + st.Padding[bottom].px(cw) + st.BorderW[top] + st.BorderW[bottom]
}

// usedWidth is the content width of a box that does not simply fill its
// containing block (floats, inline-blocks, absolutely positioned boxes):
// its own width if definite, otherwise shrink-to-fit. stretch >= 0 replaces
// the shrink-to-fit result.
func (c *ctx) usedWidth(b *Box, cw, stretch float64) float64 {
	st := b.St
	if b.Kind == KImage || b.Kind == KCheck {
		w, _ := c.replacedSize(b, cw)
		return w
	}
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
	default:
		mn, mx := c.minMax(b)
		w = min(mx, max(mn, cw-hx-st.Margin[left].px(cw)-st.Margin[right].px(cw)))
	}
	return max(clampWidth(st, cw, hx, w), 0)
}

// clampWidth applies max-width and min-width to the content width w of a
// box with horizontal padding and border hx. Tables take neither, as in
// QtWebKit, whose RenderTable sizes itself from width and its columns.
func clampWidth(st *Style, cw, hx, w float64) float64 {
	if st.Display == displayTable || st.Display == displayInlineTable {
		return w
	}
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

func (c *ctx) replacedSize(b *Box, cw float64) (w, h float64) {
	st := b.St
	if b.Kind == KCheck {
		return checkSize(st, cw)
	}
	r := replacedBox{st: st, cw: cw, ratio: b.IH / b.IW, ws: st.W.set(), hs: st.H.U == UPx}
	if st.BorderBox {
		r.extraW, r.extraH = c.hExtra(b, cw), c.vExtra(b, cw)
	}
	w, h = r.specified(b.IW, b.IH)
	w, h = r.limit(w, h)
	return max(w, 0), max(h, 0)
}

// checkSize is the size of a checkbox or radio button.
func checkSize(st *Style, cw float64) (w, h float64) {
	w, h = 13, 13
	if st.W.set() {
		w = st.W.px(cw)
	}
	if st.H.U == UPx {
		h = st.H.V
	}
	return w, h
}

// replacedBox holds what the size of a replaced box depends on.
type replacedBox struct {
	st             *Style
	cw             float64
	extraW, extraH float64 // padding and border, with box-sizing: border-box
	ratio          float64 // intrinsic height / width
	ws, hs         bool    // width set, height set in px
}

// specified returns the size from the width and height properties and the
// intrinsic size iw x ih.
func (r *replacedBox) specified(iw, ih float64) (w, h float64) {
	st, cw := r.st, r.cw
	switch {
	case r.ws && r.hs:
		w, h = st.W.px(cw)-r.extraW, st.H.V-r.extraH
	case r.ws:
		w = st.W.px(cw) - r.extraW
		h = w * r.ratio
	case r.hs:
		h = st.H.V - r.extraH
		w = h / r.ratio
	default:
		w, h = iw, ih
	}
	return w, h
}

// limit applies max-width, min-width and max-height to the size w x h,
// keeping the aspect ratio of a dimension that is not set.
func (r *replacedBox) limit(w, h float64) (lw, lh float64) {
	st, cw := r.st, r.cw
	if st.MaxW.set() {
		if m := st.MaxW.px(cw) - r.extraW; w > m {
			w = m
			if !r.hs {
				h = w * r.ratio
			}
		}
	}
	if m := st.MinW.px(cw) - r.extraW; w < m {
		w = m
		if !r.hs {
			h = w * r.ratio
		}
	}
	if st.MaxH.U == UPx && h > st.MaxH.V-r.extraH {
		h = st.MaxH.V - r.extraH
		if !r.ws {
			w = h / r.ratio
		}
	}
	return w, h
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

	w, rh              float64 // content width; replaced content height
	x                  float64 // left edge of the border box
	start              int     // index of the box's first item
	clipIdx            int     // index of its IClipPush placeholder, or -1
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
	if l.replaced && l.fw >= 0 {
		var rw float64
		if rw, l.rh = l.c.replacedSize(l.b, l.cw); rw > 0 && l.st.H.auto() {
			l.rh *= l.fw / rw // keep the aspect ratio when a flex container resizes it
		}
	}
	if !l.replaced && l.fw < 0 {
		l.w = clampWidth(l.st, l.cw, l.hx, l.w)
	}
	l.w = max(l.w, 0)
}

// specifiedWidth sets the content width before min and max widths apply.
func (l *blockLayout) specifiedWidth() {
	c, b, st, cw := l.c, l.b, l.st, l.cw
	switch {
	case l.fw >= 0:
		l.w = l.fw
	case l.replaced:
		l.w, l.rh = c.replacedSize(b, cw)
	case st.W.set():
		l.w = st.W.px(cw)
		if st.BorderBox {
			l.w -= l.hx
		}
	case b.isTable():
		mn, mx := c.minMax(b)
		l.w = min(mx, max(mn, cw-l.ml-l.mr-l.hx))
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
	l.clipIdx = -1
	if c.clips(b) {
		l.clipIdx = len(c.items)
		c.items = append(c.items, Item{}) // the IClipPush, once the height is known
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
// so, and for a box of definite width or a table (which shrinks to fit)
// the ones its parent's -webkit-left, -webkit-right or -webkit-center
// text-align implies.
func (l *blockLayout) autoSides() (la, ra bool) {
	st := l.st
	la, ra = st.Margin[left].auto(), st.Margin[right].auto()
	if !st.W.set() && !l.b.isTable() {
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
		c.openLayer(b)
	}
}

// content lays out the content and sets its height.
func (l *blockLayout) content() {
	c, b, st := l.c, l.b, l.st
	switch {
	case b.Kind == KImage:
		l.ch = l.rh
		c.items = append(c.items, Item{
			Kind: IImage, X: l.contentX, Y: l.contentY, W: l.w, H: l.rh, Src: b.Src,
			Color: Color{A: st.Alpha}, Tag: b.tag,
		})
	case b.Kind == KCheck:
		l.ch = l.rh
		l.checkItem()
	case b.isTable():
		l.ch = c.layoutTable(b, l.contentX, l.contentY, l.w)
	case b.isFlex():
		l.ch = c.layoutFlex(b, l.contentX, l.contentY, l.w)
	case b.InlineKids:
		l.ch = c.layoutInline(b, l.contentX, l.contentY, l.w)
	default:
		l.ch = c.layoutKids(b, l.contentX, l.contentY, l.w)
	}
	if b.brokenAlt {
		h := l.ch
		if st.H.U == UPx {
			h = st.H.V
		}
		c.items = append(c.items, outlineRects(l.contentX, l.contentY, l.w, h, st)...)
	}
}

// brokenGray is the outline color of an image that failed to load:
// QtWebKit's Color::lightGray.
var brokenGray = Color{R: 0xc0 / 255.0, G: 0xc0 / 255.0, B: 0xc0 / 255.0, A: 1}

// outlineRects returns the four 1px sides of a w x h outline at x, y.
func outlineRects(x, y, w, h float64, st *Style) []Item {
	if w <= 2 || h <= 2 || st.Visibility == visHidden {
		return nil
	}
	col := brokenGray
	col.A *= st.Alpha
	return []Item{
		{Kind: IRect, X: x, Y: y, W: w, H: 1, Color: col},
		{Kind: IRect, X: x, Y: y + h - 1, W: w, H: 1, Color: col},
		{Kind: IRect, X: x, Y: y + 1, W: 1, H: h - 2, Color: col},
		{Kind: IRect, X: x + w - 1, Y: y + 1, W: 1, H: h - 2, Color: col},
	}
}

// checkItem emits a checkbox or radio button, or its form field.
func (l *blockLayout) checkItem() {
	c, b := l.c, l.b
	if b.Field != nil {
		c.items = append(c.items, Item{
			Kind: IField, X: l.contentX, Y: l.contentY, W: l.w, H: l.rh, Name: b.Field.name,
			On: b.Checked, Field: FieldCheckbox, Tag: b.tag,
		})
	} else {
		c.items = append(c.items, Item{
			Kind: ICheck, X: l.contentX, Y: l.contentY, W: l.w, H: l.rh, Radio: b.Radio,
			On: b.Checked, Color: l.st.Color,
		})
	}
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
		switch {
		case l.cell:
			// the row stretches the cell; its own content height is
			// needed for vertical alignment
		case l.b.isTable():
			l.ch = max(l.ch, hh)
		default:
			l.ch = hh
		}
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
	if b.Field != nil && b.Kind != KCheck {
		kind := FieldText
		if b.Field.multiline {
			kind = FieldMultiline
		}
		c.items = append(c.items, Item{
			Kind: IField, X: l.x, Y: l.y, W: l.w + l.hx, H: l.h, Name: b.Field.name, Text: b.Field.value,
			Field: kind, Size: st.FontSize, Tag: b.tag,
		})
	}
	if b.MarkerKind != markerNone && st.Visibility != visHidden {
		c.marker(b, l.start, l.contentX, l.contentY, l.w)
	}
	if b.Anchor != "" || b.Heading > 0 {
		l.anchorItems()
	}
}

// anchorItems emits the box's anchor and heading items.
func (l *blockLayout) anchorItems() {
	c, b := l.c, l.b
	ay := c.firstContentY(l.start, l.y)
	if b.Anchor != "" {
		c.items = append(c.items, Item{Kind: IAnchor, Y: ay, Anchor: b.Anchor})
	}
	if b.Heading > 0 {
		title := strings.Join(strings.Fields(b.Node.Text()), " ")
		if title != "" {
			c.items = append(c.items, Item{
				Kind: IHeading, X: l.x, Y: ay, W: l.w + l.hx, H: l.h, Heading: b.Heading, Text: title, Anchor: b.Anchor,
			})
		}
	}
}

// finish lays out the absolutely positioned boxes the box contains, clips
// and shifts its content, and ends its layer.
func (l *blockLayout) finish() {
	c, b, st := l.c, l.b, l.st
	if l.positioned {
		frame := c.abs[len(c.abs)-1]
		c.abs = c.abs[:len(c.abs)-1]
		for _, e := range *frame {
			c.layoutAbs(e, l.x+l.bl, l.y+l.bt, l.w+l.pl+l.pr, l.ch+l.pt+l.pb)
		}
	}
	if l.clipIdx >= 0 {
		if st.Ellipsis && b.InlineKids && !st.RTL {
			c.ellipsis(l.clipIdx, l.x+l.bl+l.pl+l.w)
		}
		c.clip(l.clipIdx, b, l.x+l.bl, l.y+l.bt, l.w+l.pl+l.pr, l.ch+l.pt+l.pb)
	}
	if st.Position == posRelative {
		c.relativeShift(st, l.cw, l.start)
	}
	if l.positioned {
		c.closeLayer(l.start)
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

// firstContentY returns the top of the first text or image emitted since
// item index start. A heading whose first line was pushed to the next page
// is thereby attributed to that page.
func (c *ctx) firstContentY(start int, def float64) float64 {
	for i := start; i < len(c.items); i++ {
		if k := c.items[i].Kind; k == IText || k == IImage {
			if c.items[i].Y > def {
				return c.items[i].Y
			}
			break
		}
	}
	return def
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
	img := c.backgroundImage(st)
	if st.hasBorder() || st.rounded() || img != "" {
		it.Deco = c.boxDeco(st, img, w, h)
	}
	return it
}

// backgroundImage returns the resolved URL of the background image a box
// styled st paints, or "".
func (c *ctx) backgroundImage(st *Style) string {
	if c.cfg.NoBackground || st.Visibility == visHidden {
		return ""
	}
	return c.resolveURL(st.BgImage)
}

// resolveURL resolves a resource URL with Config.ResolveURL.
func (c *ctx) resolveURL(u string) string {
	if u != "" && c.cfg.ResolveURL != nil {
		return c.cfg.ResolveURL(u)
	}
	return u
}

// boxDeco returns the borders, radii and background image img of a w × h
// border box.
func (c *ctx) boxDeco(st *Style, img string, w, h float64) *Deco {
	d := &Deco{BW: st.BorderW, BS: st.BorderS, BC: st.BorderC, Radius: st.radii(w, h), Alpha: st.Alpha}
	if img == "" {
		return d
	}
	d.Img, d.Repeat, d.Pos, d.Size = img, st.BgRepeat, st.BgPos, st.BgSize
	if c.cfg.ImageSize != nil {
		if iw, ih, ok := c.cfg.ImageSize(d.Img); ok {
			d.IW, d.IH = float64(iw), float64(ih)
		} else {
			d.Img = ""
		}
	}
	return d
}

// marker emits the list marker of b beside the first line of its content,
// which starts at item index start.
func (c *ctx) marker(b *Box, start int, contentX, contentY, contentW float64) {
	st := b.St
	asc, _, _ := c.metrics(st)
	base := c.firstBaseline(start, contentY+asc)
	col := st.Color
	col.A *= st.Alpha
	if b.MarkerKind == markerText {
		c.textMarker(b, col, base, asc, contentX, contentW)
		return
	}
	d := st.FontSize * 0.35
	it := Item{Kind: IEllipse, X: contentX - st.FontSize*0.6 - d, Y: base - st.FontSize*0.3 - d/2, W: d, H: d, Color: col}
	if st.RTL {
		it.X = contentX + contentW + st.FontSize*0.6
	}
	switch b.MarkerKind {
	case markerCircle:
		it.Ring = true
	case markerSquare:
		it.Kind = IRect
	default: // a disc
	}
	c.items = append(c.items, it)
}

// firstBaseline returns the baseline of the first text emitted since
// item index start, or def.
func (c *ctx) firstBaseline(start int, def float64) float64 {
	for i := start; i < len(c.items); i++ {
		if c.items[i].Kind == IText {
			return c.items[i].Base
		}
	}
	return def
}

// textMarker emits the text marker of list item b on the baseline base.
func (c *ctx) textMarker(b *Box, col Color, base, asc, contentX, contentW float64) {
	st := b.St
	text := b.Marker
	if st.RTL {
		text = "." + strings.TrimSuffix(text, ".")
	}
	// Each run of characters in the face that draws them.
	runs := c.runs(c.sel(st), text)
	ws := make([]float64, len(runs))
	w := 0.0
	for i, r := range runs {
		ws[i] = c.textWidth(st, r.face, r.text)
		w += ws[i]
	}
	mx := contentX - w - st.FontSize*0.4
	if st.RTL {
		mx = contentX + contentW + st.FontSize*0.4
	}
	for i, r := range runs {
		c.items = append(c.items, Item{
			Kind: IText, X: mx, Y: base - asc, W: ws[i], H: st.FontSize,
			Base: base, Text: r.text, Face: r.face, Size: st.FontSize, Color: col,
			Kern: st.Kerning() && !r.face.IsStandard(), Tag: b.lbl,
		})
		mx += ws[i]
	}
}

// layoutKids lays out block-level children and returns the content height.
func (c *ctx) layoutKids(b *Box, x, y, w float64) float64 {
	l := kidsLayout{b: b, x: x, w: w, cursor: y, first: true, hoistTop: b.collapsesTop(w), quirks: c.quirkContainer(b)}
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
	b        *Box    // the parent
}

// moved records that the in-flow child about to be laid out moved to the
// next page as a whole (strut): the first child takes its parent along, to
// the child's new top, the child's own offset coming on top.
func (l *kidsLayout) moved(s pageStrut) {
	if s.on && l.first && takesStrut(l.b) {
		l.b.strut = s
	}
}

// flowKid lays out the in-flow block-level child k.
func (c *ctx) flowKid(l *kidsLayout, k *Box) {
	st := k.St
	cy := c.kidTop(l, k)
	kx, kw := l.x, l.w
	if k.isBFC() && len(*c.floats) > 0 {
		kx, kw, cy = c.besideFloats(k, l.x, l.w, cy)
	}
	cy, h, strut := c.layoutKid(k, kx, cy, kw, c.carries(l))
	l.moved(strut)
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

// dropsTopMargin reports whether the in-flow child k is laid out without
// its top margin: the first child's margin collapses through the parent or
// is quirky at the edge of a quirk container.
func (c *ctx) dropsTopMargin(l *kidsLayout, k *Box) bool {
	return l.first && (l.hoistTop && k.St.Clear == clearNone || l.quirks && c.quirkyTop(k, l.w))
}

// kidTop returns the top of the border box of the in-flow child k: after
// the collapsed margins, clearance and any forced page break.
func (c *ctx) kidTop(l *kidsLayout, k *Box) float64 {
	st := k.St
	mt := c.marginTop(k, l.w)
	if c.dropsTopMargin(l, k) {
		mt = 0
	}
	cy := l.cursor + collapse(l.pend, mt)
	if c.paginating() {
		cy = c.truncateMargin(l.cursor, cy)
	}
	// Clearance moves the box below floats only: measuring it from the
	// cursor would undo a negative margin.
	if cl := c.clearY(cy, st.Clear); cl > cy {
		cy = cl
	}
	if st.BreakBefore && c.paginating() && !c.atPageTop(cy) {
		cy = c.nextPage(cy)
	}
	return cy
}

// layoutKid lays out the in-flow child k at cy, moving it to the next page
// when it must not break or would leave too few lines behind; it returns
// its top and height.
//
// A child moving whole (strut) whose parent will move with it (carry) is
// left for the parent to lay out again, which keeps a deep chain of first
// children from laying each level out again in turn.
func (c *ctx) layoutKid(k *Box, kx, cy, kw float64, carry bool) (ky, h float64, strut pageStrut) {
	outer := c.kid
	c.kid = kidFrame{k, cy}
	defer func() { c.kid = outer }()
	s := c.snap()
	c.orphanMove, k.strut = nil, pageStrut{}
	h = c.layoutBlock(k, kx, cy, kw, -1)
	orphaned := c.orphanMove == k && !c.atPageTop(cy) && h <= c.cfg.PageHeight+eps
	c.orphanMove = nil
	strut = k.takeStrut(cy)
	if strut.on && carry {
		return cy, h, strut
	}
	if unbreakable(k) && c.straddles(cy, h) || orphaned || strut.on {
		c.restore(s)
		cy = c.movedTop(cy, strut)
		c.kid.y = cy
		h = c.layoutBlock(k, kx, cy, kw, -1)
	}
	return cy, h, strut
}

// takeStrut clears b's strut and returns it if it moves b down from y.
func (b *Box) takeStrut(y float64) pageStrut {
	s := b.strut
	b.strut = pageStrut{}
	if !s.on || s.to <= y+eps {
		return pageStrut{}
	}
	return s
}

// movedTop returns where a block at y moving to the next page goes: where
// its strut takes it, else the top of the page.
func (c *ctx) movedTop(y float64, s pageStrut) float64 {
	if s.on {
		return s.to
	}
	return c.nextPage(y)
}

// kidFrame is the block layoutKid is laying out, and where.
type kidFrame struct {
	b *Box
	y float64
}

// carries reports whether the parent of l's children moves to the next
// page with its first child when that child moves whole: it is laid out by
// layoutKid, which moves it.
func (c *ctx) carries(l *kidsLayout) bool {
	return l.first && takesStrut(l.b) && c.kid.b == l.b
}

// takesStrut reports whether block b moves to the next page as a whole when
// its first line or first child does, as QtWebKit's pagination strut moves
// any block but a table cell or an absolutely positioned one.
func takesStrut(b *Box) bool {
	return b != nil && b.St.Display != displayTableCell && b.St.Position != posAbsolute
}

// textColor is the color -webkit-text stands for: the body's, else black.
func (c *ctx) textColor() Color {
	if c.bodyColor != nil {
		return *c.bodyColor
	}
	return Color{A: 1}
}

// selfCollapsing reports whether the in-flow child k, laid out with no
// height, lets its top and bottom margins collapse through it.
func selfCollapsing(k *Box, cw float64) bool {
	st := k.St
	return k.Kind == KBlock && !k.isTable() && !k.isFlex() && st.H.auto() && st.MinH.V == 0 &&
		st.Padding[top].px(cw) == 0 && st.Padding[bottom].px(cw) == 0 && st.BorderW[top] == 0 && st.BorderW[bottom] == 0
}
