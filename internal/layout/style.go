package layout

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/PaddleHQ/go-html2pdf/internal/ascii"
	"github.com/PaddleHQ/go-html2pdf/internal/css"
)

// Text decoration bits.
const (
	decoUnderline uint8 = 1 << iota
	decoOverline
	decoLineThrough
)

// LineHeight is a computed line-height: normal, a multiplier, or pixels.
type LineHeight struct {
	Kind LineHeightKind
	V    float64
}

// LineHeightKind says what LineHeight.V holds.
type LineHeightKind uint8

// The kinds of line-height.
const (
	lhNormal LineHeightKind = iota // V is unused
	lhNumber                       // V multiplies the font size
	lhPx                           // V is in pixels
)

// Style is the computed style of an element.
type Style struct {
	Display    Display
	Position   Position
	Float      Float
	Clear      Clear
	Visibility Visibility

	Color, BgColor                   Color
	BgImage, BgRepeat, BgPos, BgSize string

	Family []string
	// FontSize is the size text is set in: the computed size rounded to
	// whole pixels (see em).
	FontSize float64
	emSize   float64
	Italic   bool
	// Weight is the font-weight from 1 to 1000; 0, in a zero Style, means
	// 400 (see Style.FontWeight).
	Weight int16
	LH     LineHeight

	TextAlign     TextAlign
	WhiteSpace    WhiteSpace
	TextTransform TextTransform
	VAlign        VAlign
	// WebkitAlign is set when text-align was -webkit-left, -webkit-right or
	// -webkit-center, which also align block children with a definite width.
	WebkitAlign                  bool
	VAlignLen                    float64
	Deco                         uint8
	LetterSp, WordSp, TextIndent float64
	BreakWord                    bool          // overflow-wrap: break-word
	BreakAll                     bool          // word-break: break-all
	TextRendering                TextRendering // see Style.Kerning
	FontKerning                  FontKerning

	// MarginQuirk marks a top or bottom margin given in __qem, which quirks
	// mode drops at the edges of a body or table cell (see quirkyTop).
	MarginQuirk [2]bool

	Margin, Padding [4]Length // top, right, bottom, left
	BorderW         [4]float64
	BorderS         [4]BorderStyle
	BorderC         [4]Color
	borderCSet      [4]bool
	// Radius holds the horizontal and vertical radius of each corner, top
	// left first; percentages refer to the border box (see radii).
	Radius [4][2]Length

	W, H, MinW, MaxW, MinH, MaxH Length
	BorderBox                    bool
	Top, Right, Bottom, Left     Length

	ListType ListStyle
	Collapse bool
	Spacing  [2]float64

	BreakBefore, BreakAfter, AvoidInside bool
	Clip                                 bool // overflow other than visible

	// flexbox
	FlexDir                        FlexDirection
	FlexWrap                       bool
	Justify, AlignItems, AlignSelf FlexAlign
	Grow, Shrink                   float64
	Basis                          Length
	Order                          int
	Gap                            [2]float64 // row gap, column gap
	// Legacy marks a 2009-syntax box (display: -webkit-box), laid out the
	// way wkhtmltopdf's WebKit lays it out; see flexStyle.
	Legacy bool

	RTL     bool    // direction: rtl
	Alpha   float64 // opacity times the ancestors' opacities
	Opacity float64 // the element's own opacity, which opacity: inherit takes
	Content string

	// Orphans and Widows are the inherited orphans and widows properties;
	// 0 is their initial value, which wkhtmltopdf's WebKit treats as auto:
	// neither is enforced unless set (see layoutInline).
	Orphans, Widows int

	// Fixed marks position: fixed (Position is then posAbsolute): the box is
	// positioned against the initial containing block instead of its
	// nearest positioned ancestor.
	Fixed bool
	// Z is the z-index of a positioned box when ZSet (z-index other than
	// auto); such a box establishes a stacking context.
	Z        int
	ZSet     bool
	Ellipsis bool // text-overflow: ellipsis
}

// FontWeight returns the font-weight, from 1 to 1000.
func (s *Style) FontWeight() int {
	if s.Weight == 0 {
		return 400
	}
	return int(s.Weight)
}

const (
	top = iota
	right
	bottom
	left
)

// Kerning reports whether text in the style is kerned. wkhtmltopdf's
// WebKit kerns (and would form ligatures) only under text-rendering:
// optimizeLegibility or geometricPrecision, whatever the font size, and
// ignores font-kerning; here font-kerning: normal or none overrides that,
// auto (the initial value) follows text-rendering.
func (s *Style) Kerning() bool {
	if s.FontKerning != kerningAuto {
		return s.FontKerning == kerningNormal
	}
	return s.TextRendering == renderingOptimizeLegibility || s.TextRendering == renderingGeometricPrecision
}

func (s *Style) hasBorder() bool {
	for i := range 4 {
		if s.BorderW[i] > 0 {
			return true
		}
	}
	return false
}

func (s *Style) decorated() bool {
	return s.BgColor.A > 0 || s.BgImage != "" || s.hasBorder()
}

// rootFamily is the root's font family. It is shared, so that the
// inherited family of every layout's root has one identity (see styleKey).
var rootFamily = []string{"serif"}

func rootStyle() *Style {
	return &Style{
		Display: displayBlock, Color: Color{A: 1}, Family: rootFamily, FontSize: 16, Weight: 400, Alpha: 1, Opacity: 1,
	}
}

var borderWidthKeywords = map[string]float64{"thin": 1, "medium": 3, "thick": 5}

// computeStyle derives an element's computed style from its cascaded
// declarations and its parent's computed style, with no custom properties
// inherited.
func (c *ctx) computeStyle(decl *css.Computed, p *Style) *Style {
	s, _ := c.computeStyleEnv(decl, p, nil)
	return s
}

// computeStyleEnv is computeStyle for an element whose parent has the
// custom properties pv. It also returns the element's own custom
// properties, which its children inherit.
func (c *ctx) computeStyleEnv(decl *css.Computed, p *Style, pv *varEnv) (*Style, *varEnv) {
	s, env, _, _ := c.computeStyleKeyed(decl, p, pv)
	return s, env
}

// computeStyleKeyed is computeStyleEnv; keyed is false when the style read a
// parent field that inheritedKey leaves out, through inherit on a property
// that is not inherited, or the body's color, and viewport is true when it
// resolved a viewport unit.
func (c *ctx) computeStyleKeyed(decl *css.Computed, p *Style, pv *varEnv) (s *Style, env *varEnv, keyed, viewport bool) {
	if p == nil {
		p = rootStyle()
	}
	s = initialStyle(p)
	env = pv
	c.usedViewport = false
	if hasCustomProps(decl) {
		env = c.customEnv(decl, pv)
	}
	sc := styleComputer{
		c: c, decl: decl, p: p, s: s, env: env,
		lc: lenCtx{em: p.em(), rem: c.remSize, vw: c.cfg.Width, vh: c.cfg.ViewportHeight, strict: c.strict, viewport: &c.usedViewport},
	}
	sc.wideKeywords()
	sc.fontSize()
	sc.keywords()
	sc.colors()
	sc.font()
	sc.text()
	for i, side := range css.Sides {
		sc.side(i, side)
	}
	for i, name := range css.RadiusLonghands {
		sc.radius(name, &s.Radius[i])
	}
	sc.sizes()
	sc.table()
	sc.paging()
	sc.misc()
	sc.wideKeywords()
	blockify(s)
	if s.Display == displayTableCell {
		s.Margin = [4]Length{}
	}
	return s, env, !sc.readParent && !sc.readBody, c.usedViewport
}

// initialStyle returns the style of a child of p before its declarations
// apply: initial values, and the inherited properties of p.
func initialStyle(p *Style) *Style {
	s := &Style{
		W: autoLen, H: autoLen, MinW: autoLen, MaxW: noneLen, MaxH: noneLen,
		Top: autoLen, Right: autoLen, Bottom: autoLen, Left: autoLen,
		AlignItems: flexStretch, AlignSelf: flexAuto, Shrink: 1, Basis: autoLen,
		RTL: p.RTL, Opacity: 1,
		// inherited
		Visibility: p.Visibility, Color: p.Color, Family: p.Family, FontSize: p.FontSize, emSize: p.emSize,
		Italic: p.Italic, Weight: p.Weight, LH: p.LH, TextAlign: p.TextAlign, WebkitAlign: p.WebkitAlign,
		WhiteSpace: p.WhiteSpace, TextTransform: p.TextTransform, Deco: p.Deco, LetterSp: p.LetterSp, WordSp: p.WordSp,
		TextIndent: p.TextIndent, BreakWord: p.BreakWord, BreakAll: p.BreakAll, ListType: p.ListType,
		TextRendering: p.TextRendering, FontKerning: p.FontKerning,
		Collapse: p.Collapse, Spacing: p.Spacing, Alpha: p.Alpha,
		Orphans: p.Orphans, Widows: p.Widows,
	}
	return s
}

// styleComputer is the state of computeStyleEnv.
type styleComputer struct {
	c    *ctx
	decl *css.Computed // the element's cascaded declarations; nil if none
	p    *Style        // the parent's computed style
	s    *Style        // the style being computed
	env  *varEnv       // the element's custom properties
	lc   lenCtx
	// readParent is set when a property took a parent field that is not
	// inherited (see computeStyleKeyed).
	readParent bool
	// readBody is set when a property took the body's color, which is
	// outside the key too.
	readBody bool
}

// resolve returns the cascaded value of a property with var() substituted;
// ok is false if it is not declared or invalid at computed-value time.
func (sc *styleComputer) resolve(name string) (string, bool) {
	v, ok := sc.decl.Resolve(name, sc.env.lookup)
	return v.String(), ok
}

// val returns the declared value of a property, or false if it is not
// declared or takes the inherited or initial value.
func (sc *styleComputer) val(name string) (string, bool) {
	if sc.decl == nil {
		return "", false
	}
	// Invalid at computed-value time leaves ok false: the property is unset.
	v, ok := sc.resolve(name)
	if !ok || v == kwInherit || v == kwInitial || v == kwUnset || v == kwRevert {
		return "", false
	}
	return v, true
}

// wideProp is how the CSS-wide keywords apply to a property: whether it is
// inherited, and how to copy its fields from one style to another.
type wideProp struct {
	inherited bool
	copy      func(dst, src *Style)
}

// wideProps lists the properties that inherit and initial copy.
var wideProps = boxWideProps(map[string]wideProp{
	"font-size":           {true, func(d, s *Style) { d.FontSize, d.emSize = s.FontSize, s.emSize }},
	"display":             {false, func(d, s *Style) { d.Display = s.Display }},
	"position":            {false, func(d, s *Style) { d.Position = s.Position }},
	"float":               {false, func(d, s *Style) { d.Float = s.Float }},
	"clear":               {false, func(d, s *Style) { d.Clear = s.Clear }},
	"visibility":          {true, func(d, s *Style) { d.Visibility = s.Visibility }},
	"text-align":          {true, func(d, s *Style) { d.TextAlign, d.WebkitAlign = s.TextAlign, s.WebkitAlign }},
	"white-space":         {true, func(d, s *Style) { d.WhiteSpace = s.WhiteSpace }},
	"text-transform":      {true, func(d, s *Style) { d.TextTransform = s.TextTransform }},
	"list-style-type":     {true, func(d, s *Style) { d.ListType = s.ListType }},
	"direction":           {true, func(d, s *Style) { d.RTL = s.RTL }},
	"color":               {true, func(d, s *Style) { d.Color = s.Color }},
	"opacity":             {false, func(d, s *Style) { d.Opacity = s.Opacity }},
	"background-color":    {false, func(d, s *Style) { d.BgColor = s.BgColor }},
	"font-family":         {true, func(d, s *Style) { d.Family = s.Family }},
	"font-weight":         {true, func(d, s *Style) { d.Weight = s.Weight }},
	"font-style":          {true, func(d, s *Style) { d.Italic = s.Italic }},
	"line-height":         {true, func(d, s *Style) { d.LH = s.LH }},
	"letter-spacing":      {true, func(d, s *Style) { d.LetterSp = s.LetterSp }},
	"word-spacing":        {true, func(d, s *Style) { d.WordSp = s.WordSp }},
	"text-indent":         {true, func(d, s *Style) { d.TextIndent = s.TextIndent }},
	"word-wrap":           {true, func(d, s *Style) { d.BreakWord = s.BreakWord }},
	"overflow-wrap":       {true, func(d, s *Style) { d.BreakWord = s.BreakWord }},
	"word-break":          {true, func(d, s *Style) { d.BreakWord, d.BreakAll = s.BreakWord, s.BreakAll }},
	"text-rendering":      {true, func(d, s *Style) { d.TextRendering = s.TextRendering }},
	"font-kerning":        {true, func(d, s *Style) { d.FontKerning = s.FontKerning }},
	"vertical-align":      {false, func(d, s *Style) { d.VAlign, d.VAlignLen = s.VAlign, s.VAlignLen }},
	"background-image":    {false, func(d, s *Style) { d.BgImage = s.BgImage }},
	"background-repeat":   {false, func(d, s *Style) { d.BgRepeat = s.BgRepeat }},
	"background-position": {false, func(d, s *Style) { d.BgPos = s.BgPos }},
	"background-size":     {false, func(d, s *Style) { d.BgSize = s.BgSize }},
	"width":               {false, func(d, s *Style) { d.W = s.W }},
	"height":              {false, func(d, s *Style) { d.H = s.H }},
	"min-width":           {false, func(d, s *Style) { d.MinW = s.MinW }},
	"min-height":          {false, func(d, s *Style) { d.MinH = s.MinH }},
	"max-width":           {false, func(d, s *Style) { d.MaxW = s.MaxW }},
	"max-height":          {false, func(d, s *Style) { d.MaxH = s.MaxH }},
	"top":                 {false, func(d, s *Style) { d.Top = s.Top }},
	"right":               {false, func(d, s *Style) { d.Right = s.Right }},
	"bottom":              {false, func(d, s *Style) { d.Bottom = s.Bottom }},
	"left":                {false, func(d, s *Style) { d.Left = s.Left }},
	"box-sizing":          {false, func(d, s *Style) { d.BorderBox = s.BorderBox }},
	"border-collapse":     {true, func(d, s *Style) { d.Collapse = s.Collapse }},
	"border-spacing":      {true, func(d, s *Style) { d.Spacing = s.Spacing }},
	"page-break-before":   {false, func(d, s *Style) { d.BreakBefore = s.BreakBefore }},
	"page-break-after":    {false, func(d, s *Style) { d.BreakAfter = s.BreakAfter }},
	"page-break-inside":   {false, func(d, s *Style) { d.AvoidInside = s.AvoidInside }},
	"overflow-x":          {false, func(d, s *Style) { d.Clip = s.Clip }},
	"overflow-y":          {false, func(d, s *Style) { d.Clip = s.Clip }},
	"content":             {false, func(d, s *Style) { d.Content = s.Content }},
	"z-index":             {false, func(d, s *Style) { d.Z, d.ZSet = s.Z, s.ZSet }},
	"text-overflow":       {false, func(d, s *Style) { d.Ellipsis = s.Ellipsis }},
	"flex-direction":      {false, func(d, s *Style) { d.FlexDir = s.FlexDir }},
	"flex-wrap":           {false, func(d, s *Style) { d.FlexWrap = s.FlexWrap }},
	"justify-content":     {false, func(d, s *Style) { d.Justify = s.Justify }},
	"align-items":         {false, func(d, s *Style) { d.AlignItems = s.AlignItems }},
	"align-self":          {false, func(d, s *Style) { d.AlignSelf = s.AlignSelf }},
	"flex-grow":           {false, func(d, s *Style) { d.Grow = s.Grow }},
	"flex-shrink":         {false, func(d, s *Style) { d.Shrink = s.Shrink }},
	"flex-basis":          {false, func(d, s *Style) { d.Basis = s.Basis }},
	"order":               {false, func(d, s *Style) { d.Order = s.Order }},
	"row-gap":             {false, func(d, s *Style) { d.Gap[0] = s.Gap[0] }},
	"column-gap":          {false, func(d, s *Style) { d.Gap[1] = s.Gap[1] }},
})

// boxWideProps adds the per-side and per-corner properties to m.
func boxWideProps(m map[string]wideProp) map[string]wideProp {
	for i, side := range css.Sides {
		m["margin-"+side] = wideProp{false, func(d, s *Style) { d.Margin[i] = s.Margin[i] }}
		m["padding-"+side] = wideProp{false, func(d, s *Style) { d.Padding[i] = s.Padding[i] }}
		m["border-"+side+"-width"] = wideProp{false, func(d, s *Style) { d.BorderW[i] = s.BorderW[i] }}
		m["border-"+side+"-style"] = wideProp{false, func(d, s *Style) { d.BorderS[i] = s.BorderS[i] }}
		m["border-"+side+"-color"] = wideProp{false, func(d, s *Style) {
			d.BorderC[i], d.borderCSet[i] = s.BorderC[i], s.borderCSet[i]
		}}
	}
	for i, name := range css.RadiusLonghands {
		m[name] = wideProp{false, func(d, s *Style) { d.Radius[i] = s.Radius[i] }}
	}
	return m
}

// keyedWide lists the properties that are not inherited but whose fields
// inheritedKey holds, so inheriting them keeps a style cacheable: the UA
// style sheet has rows and cells inherit them.
var keyedWide = map[string]bool{
	"vertical-align": true, "border-top-color": true, "border-right-color": true,
	"border-bottom-color": true, "border-left-color": true,
}

// initialValues holds the initial value of every property.
var initialValues = initialStyle(rootStyle())

// wideKeywords applies inherit, initial, unset and revert, which val treats
// as undeclared. initialStyle already gives an inherited property the
// parent's value and any other its initial value, so only inherit on a
// property that is not inherited and initial on one that is copy fields.
// revert is taken as unset: author styles cannot see the UA's. It runs
// before the declarations are read, for the values they depend on (em,
// currentColor), and again after, over defaults derived from other
// properties (a border's width from its style, its color from color).
func (sc *styleComputer) wideKeywords() {
	if sc.decl == nil {
		return
	}
	for name := range sc.decl.All() {
		wp, ok := wideProps[name]
		if !ok {
			continue
		}
		switch v, _ := sc.resolve(name); {
		case v == kwInherit && !wp.inherited:
			wp.copy(sc.s, sc.p)
			sc.readParent = sc.readParent || !keyedWide[name]
		case v == kwInitial && wp.inherited:
			wp.copy(sc.s, initialValues)
		}
	}
}

// length reads a length property into dst. A pixel length is truncated to
// whole pixels here, as QtWebKit's integer layout uses it; percentages are
// truncated once resolved (see Length.px).
func (sc *styleComputer) length(name string, dst *Length, allowAuto, allowNone bool) {
	v, ok := sc.val(name)
	if !ok {
		return
	}
	switch {
	case v == kwAuto && allowAuto:
		*dst = autoLen
	case v == kwNone && allowNone:
		*dst = noneLen
	default:
		if l, ok := parseLength(v, sc.lc); ok {
			if l.U == UPx {
				l.V = lengthTrunc(l.V)
			}
			*dst = l
		}
	}
}

// px reads a pixel length property, where normal is 0, into dst, truncated
// to whole pixels as QtWebKit's integer spacing and indent are.
func (sc *styleComputer) px(name string, dst *float64) {
	if v, ok := sc.val(name); ok {
		if v == kwNormal {
			*dst = 0
		} else if l, ok := parseLength(v, sc.lc); ok && l.U == UPx {
			*dst = lengthTrunc(l.V)
		}
	}
}

// kw reads a property whose value is kept as written into dst.
func (sc *styleComputer) kw(name string, dst *string) {
	if v, ok := sc.val(name); ok {
		*dst = v
	}
}

// keyword reads the keyword property name into dst; a value not in table
// is invalid and leaves dst unchanged.
func keyword[T ~uint8](sc *styleComputer, name string, table keywordTable[T], dst *T) {
	if v, ok := sc.val(name); ok {
		setKeyword(table, v, dst)
	}
}

// setKeyword sets dst to the value of keyword v, if table has it.
func setKeyword[T ~uint8](table keywordTable[T], v string, dst *T) {
	if k, ok := table[v]; ok {
		*dst = k
	}
}

// fontSize computes font-size, which the other lengths depend on.
func (sc *styleComputer) fontSize() {
	s := sc.s
	size := s.em()
	if v, ok := sc.val("font-size"); ok {
		if f, ok := sc.fontSizeValue(v); ok {
			size = f
		}
	}
	size = max(size, sc.c.cfg.MinFontSize)
	// QtWebKit sets text in Qt fonts of whole pixel sizes, while em lengths
	// keep the computed size.
	s.emSize, s.FontSize = size, pixelRound(size)
	sc.lc.em = size
}

// em returns the computed font size, which em lengths resolve against;
// FontSize is the whole pixel size text is set in.
func (s *Style) em() float64 {
	if s.emSize != 0 {
		return s.emSize
	}
	return s.FontSize
}

// fontSizeValue resolves a font-size value.
func (sc *styleComputer) fontSizeValue(v string) (float64, bool) {
	p := sc.p
	if px, ok := css.FontSizeKeyword(v); ok {
		return px, true
	}
	switch v {
	case "smaller":
		return p.em() / 1.2, true
	case "larger":
		return p.em() * 1.2, true
	}
	if l, ok := parseLength(v, sc.lc); ok && l.exact(p.em()) >= 0 {
		return l.exact(p.em()), true
	}
	return 0, false
}

// keywords computes the keyword properties, direction and flexbox.
func (sc *styleComputer) keywords() {
	s, p := sc.s, sc.p
	display, _ := sc.val("display")
	if d, ok := displayKeywords[display]; ok {
		s.Display = d
	}
	keyword(sc, "position", positionKeywords, &s.Position)
	keyword(sc, "float", floatKeywords, &s.Float)
	keyword(sc, "clear", clearKeywords, &s.Clear)
	keyword(sc, "visibility", visibilityKeywords, &s.Visibility)
	if v, ok := sc.val("text-align"); ok {
		a, webkit := strings.CutPrefix(v, "-webkit-")
		if k, ok := textAlignKeywords[a]; ok {
			s.TextAlign, s.WebkitAlign = k, webkit
		}
	}
	keyword(sc, "white-space", whiteSpaceKeywords, &s.WhiteSpace)
	keyword(sc, "text-transform", textTransformKeywords, &s.TextTransform)
	keyword(sc, "list-style-type", listStyleKeywords, &s.ListType)
	sc.kw("background-repeat", &s.BgRepeat)
	sc.kw("background-position", &s.BgPos)
	sc.kw("background-size", &s.BgSize)
	s.BgPos = resolveMathTokens(s.BgPos, sc.lc)
	s.BgSize = resolveMathTokens(s.BgSize, sc.lc)
	if v, ok := sc.val("direction"); ok {
		s.RTL = v == kwRTL
	}
	// wkhtmltopdf's WebKit ignores the modern flex keywords, so a box
	// declared "display: -webkit-box; display: flex" is a 2009 box there.
	s.Legacy = legacyBox.Has(display) || (strings.Contains(display, "flex") && legacyBox.Has(sc.decl.LegacyDisplay))
	sc.flexStyle(s.Legacy, p.legacyContainer())
}

// legacyContainer reports whether s lays out its children as the items of a
// 2009 box.
func (s *Style) legacyContainer() bool {
	return s.Legacy && (s.Display == displayFlex || s.Display == displayInlineFlex)
}

// colors computes the colors, background image and opacity.
func (sc *styleComputer) colors() {
	s := sc.s
	if v, ok := sc.val("color"); ok {
		if col, ok := css.ParseColor(v); ok {
			s.Color = col
		} else if v == "-webkit-text" {
			s.Color = sc.c.textColor()
			sc.readBody = true
		}
	}
	if v, ok := sc.val("background-color"); ok {
		if col, ok := css.ParseColor(v); ok {
			s.BgColor = col
		}
	}
	if v, ok := sc.val("background-image"); ok {
		s.BgImage, _ = css.ValueOf(v).FirstURL()
	}
	if v, ok := sc.val("opacity"); ok {
		if f, ok := numberValue(v); ok {
			s.Opacity = min(max(f, 0), 1)
		}
	}
	s.Alpha = sc.p.Alpha * s.Opacity
}

// font computes the font family, weight and style, and the line height.
func (sc *styleComputer) font() {
	s := sc.s
	if v, ok := sc.val("font-family"); ok {
		s.Family = sc.c.families(v)
	}
	if v, ok := sc.val("font-weight"); ok {
		sc.fontWeight(v)
	}
	if v, ok := sc.val("font-style"); ok {
		s.Italic = v == "italic" || strings.HasPrefix(v, "oblique")
	}
	if v, ok := sc.val("line-height"); ok {
		sc.lineHeight(v)
	}
}

// fontWeight applies a font-weight value.
func (sc *styleComputer) fontWeight(v string) {
	w, ok := css.FontWeight(v, sc.p.FontWeight())
	if !ok {
		n, ok := mathNumber(v)
		if !ok || n < 1 || n > 1000 {
			return
		}
		w = int(math.Round(n))
	}
	sc.s.Weight = int16(w)
}

// lineHeight applies a line-height value.
func (sc *styleComputer) lineHeight(v string) {
	s := sc.s
	if v == kwNormal {
		s.LH = LineHeight{}
	} else if f, ok := lineHeightNumber(v); ok {
		if f >= 0 {
			s.LH = LineHeight{lhNumber, min(f, maxLength)}
		}
	} else if l, ok := parseLength(v, sc.lc); ok && l.px(s.FontSize) >= 0 {
		s.LH = LineHeight{lhPx, l.px(s.FontSize)}
	}
}

// lineHeightNumber parses a unitless line-height multiplier.
func lineHeightNumber(v string) (float64, bool) {
	if f, unit, ok := css.SplitDimension(v); ok && unit == "" {
		return f, true
	}
	return mathNumber(v)
}

// text computes the text decoration, spacing, kerning, indent, wrapping
// and vertical alignment.
func (sc *styleComputer) text() {
	s := sc.s
	if v, ok := sc.val("text-decoration-line"); ok {
		s.Deco = decoration(v)
	}
	sc.px("letter-spacing", &s.LetterSp)
	sc.px("word-spacing", &s.WordSp)
	sc.kerning()
	sc.px("text-indent", &s.TextIndent)
	for _, name := range []string{"overflow-wrap", "word-wrap"} {
		if v, ok := sc.val(name); ok {
			s.BreakWord = v == "break-word" || v == "anywhere"
		}
	}
	if v, ok := sc.val("word-break"); ok {
		// WebKit's break-word value breaks like overflow-wrap: break-word.
		s.BreakAll = v == "break-all"
		s.BreakWord = s.BreakWord || v == "break-word"
	}
	sc.verticalAlign()
}

// decoration returns the decoration bits of a text-decoration-line value.
func decoration(v string) uint8 {
	var d uint8
	for part := range ascii.Fields(v) {
		switch part {
		case "underline":
			d |= decoUnderline
		case "overline":
			d |= decoOverline
		case "line-through":
			d |= decoLineThrough
		}
	}
	return d
}

// kerning computes text-rendering and font-kerning.
func (sc *styleComputer) kerning() {
	s := sc.s
	// SVG's camel-case keywords are matched case-insensitively.
	if v, ok := sc.val("text-rendering"); ok {
		if k, ok := textRenderingKeywords[ascii.ToLower(v)]; ok {
			s.TextRendering = k
		}
	}
	if v, ok := sc.val("font-kerning"); ok {
		if k, ok := fontKerningKeywords[ascii.ToLower(v)]; ok {
			s.FontKerning = k
		}
	}
}

// verticalAlign computes vertical-align.
func (sc *styleComputer) verticalAlign() {
	s := sc.s
	if v, ok := sc.val("vertical-align"); ok {
		if k, ok := valignKeywords[v]; ok {
			s.VAlign = k
		} else if l, ok := parseLength(v, sc.lc); ok {
			s.VAlign = valignLength
			s.VAlignLen = l.px(s.FontSize)
		}
	}
}

// quirkyMargin reports whether the margin of side is given in __qem.
func (sc *styleComputer) quirkyMargin(side string) bool {
	v, ok := sc.val("margin-" + side)
	return ok && strings.HasSuffix(v, "__qem")
}

// side computes the margin, padding and border of side i.
func (sc *styleComputer) side(i int, side string) {
	s := sc.s
	sc.length("margin-"+side, &s.Margin[i], true, false)
	if i == top || i == bottom {
		s.MarginQuirk[i/2] = sc.quirkyMargin(side)
	}
	sc.length("padding-"+side, &s.Padding[i], false, false)
	if s.Padding[i].V < 0 && (s.Padding[i].U == UPx || s.Padding[i].U == UPct) {
		s.Padding[i].V = 0
	}
	s.BorderC[i] = s.Color
	if v, ok := sc.val("border-" + side + "-color"); ok {
		if col, ok := css.ParseColor(v); ok {
			s.BorderC[i] = col
			s.borderCSet[i] = true
		}
	}
	keyword(sc, "border-"+side+"-style", borderStyleKeywords, &s.BorderS[i])
	w := sc.borderWidth(side)
	if s.BorderS[i] != borderNone && s.BorderS[i] != borderHidden {
		s.BorderW[i] = w
	}
}

// borderWidth returns the border width of a side, if it has a border, in
// the whole pixels of QtWebKit's integer border widths.
func (sc *styleComputer) borderWidth(side string) float64 {
	w := 3.0
	if v, ok := sc.val("border-" + side + "-width"); ok {
		if k, ok := borderWidthKeywords[v]; ok {
			w = k
		} else if l, ok := parseLength(v, sc.lc); ok && l.U == UPx && l.V >= 0 {
			w = lengthTrunc(l.V)
		}
	}
	return w
}

// radius reads a corner radius: one length-percentage for both axes, or a
// horizontal and a vertical one.
func (sc *styleComputer) radius(name string, dst *[2]Length) {
	v, ok := sc.val(name)
	if !ok {
		return
	}
	parts := valueFields(v)
	if len(parts) == 0 || len(parts) > 2 {
		return
	}
	var r [2]Length
	for i := range r {
		l, ok := parseLength(parts[min(i, len(parts)-1)], sc.lc)
		if !ok || l.U != UPx && l.U != UPct || l.V < 0 {
			return
		}
		r[i] = l
	}
	*dst = r
}

// rounded reports whether any corner of the box has a radius.
func (s *Style) rounded() bool { return s.Radius != [4][2]Length{} }

// radii resolves the corner radii for a border box of w × h: horizontal
// radii against the width, vertical ones against the height.
func (s *Style) radii(w, h float64) [4][2]float64 {
	var r [4][2]float64
	for i, c := range s.Radius {
		r[i] = [2]float64{c[0].px(w), c[1].px(h)}
	}
	return r
}

// sizes computes the box sizes and offsets.
func (sc *styleComputer) sizes() {
	s := sc.s
	sc.length("width", &s.W, true, false)
	sc.length("height", &s.H, true, false)
	sc.length("min-width", &s.MinW, true, false)
	sc.length("min-height", &s.MinH, false, false)
	sc.length("max-width", &s.MaxW, false, true)
	sc.length("max-height", &s.MaxH, false, true)
	sc.length("top", &s.Top, true, false)
	sc.length("right", &s.Right, true, false)
	sc.length("bottom", &s.Bottom, true, false)
	sc.length("left", &s.Left, true, false)
	if v, ok := sc.val("box-sizing"); ok {
		s.BorderBox = v == "border-box"
	}
}

// table computes the table properties.
func (sc *styleComputer) table() {
	s := sc.s
	if v, ok := sc.val("border-collapse"); ok {
		s.Collapse = v == "collapse"
	}
	if v, ok := sc.val("border-spacing"); ok {
		sc.borderSpacing(v)
	}
}

// borderSpacing applies a border-spacing value, in whole pixels as
// QtWebKit's integer spacing is.
func (sc *styleComputer) borderSpacing(v string) {
	s := sc.s
	parts := valueFields(v)
	if len(parts) > 0 {
		if l, ok := parseLength(parts[0], sc.lc); ok {
			s.Spacing = [2]float64{lengthTrunc(l.V), lengthTrunc(l.V)}
		}
	}
	if len(parts) > 1 {
		if l, ok := parseLength(parts[1], sc.lc); ok {
			s.Spacing[1] = lengthTrunc(l.V)
		}
	}
}

// paging computes the page break properties.
func (sc *styleComputer) paging() {
	s := sc.s
	if v, ok := sc.val("page-break-before"); ok {
		s.BreakBefore = v == "always" || v == kwLeft || v == kwRight
	}
	if v, ok := sc.val("page-break-after"); ok {
		s.BreakAfter = v == "always" || v == kwLeft || v == kwRight
	}
	if v, ok := sc.val("page-break-inside"); ok {
		s.AvoidInside = v == "avoid"
	}
	sc.lineCount("orphans", &s.Orphans)
	sc.lineCount("widows", &s.Widows)
}

// lineCount reads the orphans or widows property into dst. inherit, unset
// and revert keep the inherited count.
func (sc *styleComputer) lineCount(name string, dst *int) {
	if sc.decl == nil {
		return
	}
	v, ok := sc.resolve(name)
	switch {
	case !ok:
	case v == kwInitial || v == kwAuto:
		*dst = 0
	default:
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			*dst = n
		}
	}
}

// misc computes overflow, content, z-index and text-overflow.
func (sc *styleComputer) misc() {
	s := sc.s
	for _, name := range []string{"overflow-x", "overflow-y"} {
		if v, ok := sc.val(name); ok && v != "visible" {
			s.Clip = true
		}
	}
	if v, ok := sc.val("content"); ok {
		s.Content = v
	}
	if v, ok := sc.val("z-index"); ok && v != kwAuto {
		if z, err := strconv.Atoi(v); err == nil {
			s.Z, s.ZSet = z, true
		}
	}
	if v, ok := sc.val("text-overflow"); ok {
		s.Ellipsis = v == "ellipsis"
	}
}

// blockify makes out-of-flow boxes block-level.
func blockify(s *Style) {
	if s.Position == posFixed {
		s.Position = posAbsolute
		s.Fixed = true
	}
	if s.Position == posAbsolute {
		s.Float = floatNone
	}
	if s.Float == floatNone && s.Position != posAbsolute {
		return
	}
	switch s.Display {
	case displayInlineFlex:
		s.Display = displayFlex
	case displayInline, displayInlineBlock, displayTableCell, displayTableRow, displayTableRowGroup,
		displayTableHeaderGroup, displayTableFooterGroup, displayTableCaption:
		s.Display = displayBlock
	case displayInlineTable:
		s.Display = displayTable
	case displayBlock, displayListItem, displayFlex, displayTable, displayNone:
	}
}

// cssString decodes the value of a `content` property (strings and attr()).
func cssString(v string, attr func(string) string) string {
	var b strings.Builder
	for i := 0; i < len(v); {
		switch {
		case v[i] == '"' || v[i] == '\'':
			var str string
			str, i = css.ScanString(v, i)
			b.WriteString(str)
		case strings.HasPrefix(v[i:], "attr("):
			j := strings.IndexByte(v[i:], ')')
			if j < 0 {
				return b.String()
			}
			b.WriteString(attr(strings.TrimSpace(v[i+5 : i+j])))
			i += j + 1
		default:
			i++
		}
	}
	return b.String()
}

// legacyBox lists the display values of the 2009 flexible box syntax.
var legacyBox = ascii.Words("-webkit-box -webkit-inline-box -moz-box -moz-inline-box box")

// flexStyle reads the flexbox properties, accepting the standard names as
// well as the 2009 (-webkit-box-*) and 2012 (-ms-flex-*) spellings.
//
// A legacy container (Style.Legacy) and the items of one read only the
// 2009 properties, as wkhtmltopdf does: justify-content, flex and friends
// are ignored there, and an item's -webkit-box-flex sets both how much it
// grows and how much it shrinks (see flexRowLayout).
func (sc *styleComputer) flexStyle(legacy, legacyItem bool) {
	r := flexReader{sc: sc}
	r.box2009(legacy)
	// the rest are container properties of the newer syntaxes
	r.only2009 = legacy
	r.flexFlow()
	if v, ok := r.first("justify-content", "-ms-flex-pack", "-webkit-box-pack", "-moz-box-pack", "box-pack"); ok {
		setKeyword(flexAlignKeywords, v, &sc.s.Justify)
	}
	if v, ok := r.first("align-items", "-ms-flex-align", "-webkit-box-align", "-moz-box-align", "box-align"); ok {
		setKeyword(flexAlignKeywords, v, &sc.s.AlignItems)
	}
	r.gaps()
	// item properties of the newer syntaxes
	r.only2009 = legacyItem
	r.item()
}

// flexReader reads flexbox properties, all of them or only the 2009 ones.
type flexReader struct {
	sc       *styleComputer
	only2009 bool
}

// val is styleComputer.val, limited to the 2009 properties if only2009.
func (r *flexReader) val(name string) (string, bool) {
	if r.only2009 && !strings.HasPrefix(name, "-webkit-box-") && !strings.HasPrefix(name, "-moz-box-") &&
		!strings.HasPrefix(name, "box-") {
		return "", false
	}
	return r.sc.val(name)
}

// first returns the value of the first of names that is set.
func (r *flexReader) first(names ...string) (string, bool) {
	for _, n := range names {
		if v, ok := r.val(n); ok {
			return v, true
		}
	}
	return "", false
}

// num reads a non-negative number from the first of names that is set.
func (r *flexReader) num(dst *float64, names ...string) {
	if v, ok := r.first(names...); ok {
		if f, ok := numberValue(v); ok && f >= 0 {
			*dst = f
		}
	}
}

// gap reads a pixel gap from the first of names that is set into gap i.
func (r *flexReader) gap(i int, names ...string) {
	if v, ok := r.first(names...); ok {
		if l, ok := parseLength(v, r.sc.lc); ok && l.U == UPx {
			r.sc.s.Gap[i] = l.V
		}
	}
}

// box2009 reads the 2009 syntax.
func (r *flexReader) box2009(legacy bool) {
	s := r.sc.s
	if v, ok := r.first("-webkit-box-orient", "-moz-box-orient", "box-orient"); ok && (v == "vertical" || v == "block-axis") {
		s.FlexDir = flexColumn
	}
	if v, ok := r.first("-webkit-box-direction", "-moz-box-direction", "box-direction"); ok && v == "reverse" {
		s.FlexDir = reversed(s.FlexDir)
	}
	if v, ok := r.first("-webkit-box-lines", "box-lines"); ok && !legacy {
		s.FlexWrap = v == "multiple" // WebKit never implemented multiple lines
	}
	r.num(&s.Grow, "-webkit-box-flex", "-moz-box-flex", "box-flex")
	if v, ok := r.first("-webkit-box-ordinal-group", "-moz-box-ordinal-group", "box-ordinal-group"); ok {
		s.Order, _ = strconv.Atoi(v)
	}
}

// flexFlow reads flex-flow, flex-direction and flex-wrap.
func (r *flexReader) flexFlow() {
	s := r.sc.s
	for _, name := range []string{"-ms-flex-flow", "flex-flow", "-ms-flex-direction", "flex-direction", "-ms-flex-wrap", "flex-wrap"} {
		v, ok := r.val(name)
		if !ok {
			continue
		}
		for part := range ascii.Fields(v) {
			if d, ok := flexDirectionKeywords[part]; ok {
				s.FlexDir = d
			}
			switch part {
			case "wrap", "wrap-reverse":
				s.FlexWrap = true
			case kwNowrap:
				s.FlexWrap = false
			}
		}
	}
}

// gaps reads the gap shorthand and longhands.
func (r *flexReader) gaps() {
	s := r.sc.s
	if v, ok := r.first("gap", "grid-gap"); ok {
		parts := valueFields(v)
		for i := 0; i < 2 && len(parts) > 0; i++ {
			if l, ok := parseLength(parts[min(i, len(parts)-1)], r.sc.lc); ok && l.U == UPx {
				s.Gap[i] = l.V
			}
		}
	}
	r.gap(0, "row-gap", "grid-row-gap")
	r.gap(1, "column-gap", "grid-column-gap")
}

// item reads the flex item properties.
func (r *flexReader) item() {
	s := r.sc.s
	if v, ok := r.first("align-self", "-ms-flex-item-align"); ok {
		if v == kwAuto {
			s.AlignSelf = flexAuto
		} else {
			setKeyword(flexAlignKeywords, v, &s.AlignSelf)
		}
	}
	// flex shorthand, then longhands
	if v, ok := r.first("flex", "-ms-flex"); ok {
		r.flex(v)
	}
	r.num(&s.Grow, "flex-grow", "-ms-flex-positive")
	r.num(&s.Shrink, "flex-shrink", "-ms-flex-negative")
	if v, ok := r.first("flex-basis", "-ms-flex-preferred-size"); ok {
		if v == kwAuto || v == "content" {
			s.Basis = autoLen
		} else if l, ok := parseLength(v, r.sc.lc); ok {
			s.Basis = l
		}
	}
	if v, ok := r.first("order", "-ms-flex-order"); ok {
		s.Order, _ = strconv.Atoi(v)
	}
}

// flex applies a flex shorthand value.
func (r *flexReader) flex(v string) {
	s := r.sc.s
	switch v {
	case kwNone:
		s.Grow, s.Shrink, s.Basis = 0, 0, autoLen
	case kwAuto:
		s.Grow, s.Shrink, s.Basis = 1, 1, autoLen
	default:
		s.Grow, s.Shrink, s.Basis = 1, 1, Length{}
		r.flexParts(v)
	}
}

// flexParts applies the numbers and basis of a flex shorthand value.
func (r *flexReader) flexParts(v string) {
	s := r.sc.s
	nums := 0
	for _, part := range valueFields(v) {
		if f, ok := flexNumber(part); ok && nums < 2 {
			if nums == 0 {
				s.Grow = f
			} else {
				s.Shrink = f
			}
			nums++
		} else if part == kwAuto {
			s.Basis = autoLen
		} else if l, ok := parseLength(part, r.sc.lc); ok {
			s.Basis = l
		}
	}
}

// valueFields splits a value on whitespace outside parentheses, so that
// math functions stay whole.
func valueFields(v string) []string {
	if strings.IndexByte(v, '(') < 0 {
		return slices.Collect(ascii.Fields(v))
	}
	var out []string
	depth, start := 0, -1
	for i := 0; i < len(v); i++ {
		c := v[i]
		if depth == 0 && ascii.IsSpace(c) {
			if start >= 0 {
				out = append(out, v[start:i])
				start = -1
			}
			continue
		}
		depth = nestDepth(depth, c)
		if start < 0 {
			start = i
		}
	}
	if start >= 0 {
		out = append(out, v[start:])
	}
	return out
}

// nestDepth returns the parenthesis depth after c.
func nestDepth(depth int, c byte) int {
	switch {
	case c == '(':
		return depth + 1
	case c == ')' && depth > 0:
		return depth - 1
	}
	return depth
}

// flexNumber parses a unitless number in the flex shorthand.
func flexNumber(part string) (float64, bool) {
	if f, unit, ok := css.SplitDimension(part); ok {
		return f, unit == ""
	}
	return mathNumber(part)
}

// resolveMathTokens rewrites the math functions in a space-separated list
// of lengths (background-position, background-size), which is only parsed
// when painting, so that relative units in them resolve against this
// element: calc(1em + 10%) becomes calc(16px + 10%). Values without
// functions are returned unchanged.
func resolveMathTokens(v string, lc lenCtx) string {
	if strings.IndexByte(v, '(') < 0 {
		return v
	}
	f := valueFields(v)
	for i, t := range f {
		if !isMathFunc(t) {
			continue
		}
		l, ok := mathLength(t, lc)
		switch {
		case !ok:
		case l.U == UPx:
			f[i] = strconv.FormatFloat(l.V, 'f', -1, 64) + "px"
		case l.U == UPct:
			f[i] = strconv.FormatFloat(l.V, 'f', -1, 64) + "%"
		case l.U == UCalc:
			f[i] = "calc(" + strconv.FormatFloat(l.V, 'f', -1, 64) + "px + " +
				strconv.FormatFloat(float64(l.P), 'f', -1, 32) + "%)"
		}
	}
	return strings.Join(f, " ")
}
