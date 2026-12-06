package layout

import (
	"math"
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

	Family   []string
	FontSize float64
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
	BreakWord                    bool
	TextRendering                TextRendering // see Style.Kerning
	FontKerning                  FontKerning

	Margin, Padding [4]Length // top, right, bottom, left
	BorderW         [4]float64
	BorderS         [4]BorderStyle
	BorderC         [4]Color

	W, H, MinW, MaxW, MinH, MaxH Length
	BorderBox                    bool
	Top, Right, Bottom, Left     Length

	ListType ListStyle
	Collapse bool
	Spacing  [2]float64

	RTL     bool    // direction: rtl
	Alpha   float64 // opacity times the ancestors' opacities
	Opacity float64 // the element's own opacity, which opacity: inherit takes
	Content string
}

// FontWeight returns the font-weight, from 1 to 1000.
func (s *Style) FontWeight() int {
	if s.Weight == 0 {
		return 400
	}
	return int(s.Weight)
}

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

func rootStyle() *Style {
	return &Style{
		Display: displayBlock, Color: Color{A: 1}, Family: []string{"serif"}, FontSize: 16, Weight: 400, Alpha: 1, Opacity: 1,
	}
}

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
	if p == nil {
		p = rootStyle()
	}
	s := initialStyle(p)
	env := pv
	sc := styleComputer{
		c: c, decl: decl, p: p, s: s, env: env,
		lc: lenCtx{em: p.FontSize, rem: c.remSize, vw: c.cfg.Width, vh: c.cfg.ViewportHeight},
	}
	sc.wideKeywords()
	sc.fontSize()
	sc.keywords()
	sc.colors()
	sc.font()
	sc.text()
	if s.Display == displayTableCell {
		s.Margin = [4]Length{}
	}
	return s, env
}

// initialStyle returns the style of a child of p before its declarations
// apply: initial values, and the inherited properties of p.
func initialStyle(p *Style) *Style {
	s := &Style{
		W: autoLen, H: autoLen, MinW: autoLen, MaxW: noneLen, MaxH: noneLen,
		Top: autoLen, Right: autoLen, Bottom: autoLen, Left: autoLen,
		RTL: p.RTL, Opacity: 1,
		// inherited
		Visibility: p.Visibility, Color: p.Color, Family: p.Family, FontSize: p.FontSize,
		Italic: p.Italic, Weight: p.Weight, LH: p.LH, TextAlign: p.TextAlign, WebkitAlign: p.WebkitAlign,
		WhiteSpace: p.WhiteSpace, TextTransform: p.TextTransform, Deco: p.Deco, LetterSp: p.LetterSp, WordSp: p.WordSp,
		TextIndent: p.TextIndent, BreakWord: p.BreakWord, ListType: p.ListType,
		TextRendering: p.TextRendering, FontKerning: p.FontKerning,
		Collapse: p.Collapse, Spacing: p.Spacing, Alpha: p.Alpha,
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
}

// val returns the declared value of a property, or false if it is not
// declared or takes the inherited or initial value.
func (sc *styleComputer) val(name string) (string, bool) {
	if sc.decl == nil {
		return "", false
	}
	// Invalid at computed-value time leaves ok false: the property is unset.
	v, ok := sc.decl.Resolve(name, sc.env.lookup)
	if !ok || v == kwInherit || v == kwInitial || v == "unset" || v == "revert" {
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
var wideProps = map[string]wideProp{
	"font-size":        {true, func(d, s *Style) { d.FontSize = s.FontSize }},
	"display":          {false, func(d, s *Style) { d.Display = s.Display }},
	"position":         {false, func(d, s *Style) { d.Position = s.Position }},
	"float":            {false, func(d, s *Style) { d.Float = s.Float }},
	"clear":            {false, func(d, s *Style) { d.Clear = s.Clear }},
	"visibility":       {true, func(d, s *Style) { d.Visibility = s.Visibility }},
	"text-align":       {true, func(d, s *Style) { d.TextAlign, d.WebkitAlign = s.TextAlign, s.WebkitAlign }},
	"white-space":      {true, func(d, s *Style) { d.WhiteSpace = s.WhiteSpace }},
	"text-transform":   {true, func(d, s *Style) { d.TextTransform = s.TextTransform }},
	"list-style-type":  {true, func(d, s *Style) { d.ListType = s.ListType }},
	"direction":        {true, func(d, s *Style) { d.RTL = s.RTL }},
	"color":            {true, func(d, s *Style) { d.Color = s.Color }},
	"opacity":          {false, func(d, s *Style) { d.Opacity = s.Opacity }},
	"background-color": {false, func(d, s *Style) { d.BgColor = s.BgColor }},
	"font-family":      {true, func(d, s *Style) { d.Family = s.Family }},
	"font-weight":      {true, func(d, s *Style) { d.Weight = s.Weight }},
	"font-style":       {true, func(d, s *Style) { d.Italic = s.Italic }},
	"line-height":      {true, func(d, s *Style) { d.LH = s.LH }},
	"letter-spacing":   {true, func(d, s *Style) { d.LetterSp = s.LetterSp }},
	"word-spacing":     {true, func(d, s *Style) { d.WordSp = s.WordSp }},
	"text-indent":      {true, func(d, s *Style) { d.TextIndent = s.TextIndent }},
	"word-wrap":        {true, func(d, s *Style) { d.BreakWord = s.BreakWord }},
	"overflow-wrap":    {true, func(d, s *Style) { d.BreakWord = s.BreakWord }},
	"word-break":       {true, func(d, s *Style) { d.BreakWord = s.BreakWord }},
	"text-rendering":   {true, func(d, s *Style) { d.TextRendering = s.TextRendering }},
	"font-kerning":     {true, func(d, s *Style) { d.FontKerning = s.FontKerning }},
	"vertical-align":   {false, func(d, s *Style) { d.VAlign, d.VAlignLen = s.VAlign, s.VAlignLen }},
}

// initialValues holds the initial value of every property.
var initialValues = initialStyle(rootStyle())

// wideKeywords applies inherit, initial, unset and revert, which val treats
// as undeclared. initialStyle already gives an inherited property the
// parent's value and any other its initial value, so only inherit on a
// property that is not inherited and initial on one that is copy fields.
// revert is taken as unset: author styles cannot see the UA's.
func (sc *styleComputer) wideKeywords() {
	if sc.decl == nil {
		return
	}
	for name := range sc.decl.Decls {
		wp, ok := wideProps[name]
		if !ok {
			continue
		}
		switch v, _ := sc.decl.Resolve(name, sc.env.lookup); {
		case v == kwInherit && !wp.inherited:
			wp.copy(sc.s, sc.p)
		case v == kwInitial && wp.inherited:
			wp.copy(sc.s, initialValues)
		}
	}
}

// px reads a pixel length property, where normal is 0, into dst.
func (sc *styleComputer) px(name string, dst *float64) {
	if v, ok := sc.val(name); ok {
		if v == kwNormal {
			*dst = 0
		} else if l, ok := parseLength(v, sc.lc); ok && l.U == UPx {
			*dst = l.V
		}
	}
}

// keyword reads the keyword property name into dst; a value not in table
// is invalid and leaves dst unchanged.
func keyword[T ~uint8](sc *styleComputer, name string, table keywordTable[T], dst *T) {
	if v, ok := sc.val(name); ok {
		if k, ok := table[v]; ok {
			*dst = k
		}
	}
}

// fontSize computes font-size, which the other lengths depend on.
func (sc *styleComputer) fontSize() {
	s := sc.s
	if v, ok := sc.val("font-size"); ok {
		if f, ok := sc.fontSizeValue(v); ok {
			s.FontSize = f
		}
	}
	sc.lc.em = s.FontSize
}

// fontSizeValue resolves a font-size value.
func (sc *styleComputer) fontSizeValue(v string) (float64, bool) {
	p := sc.p
	if px, ok := css.FontSizeKeyword(v); ok {
		return px, true
	}
	switch v {
	case "smaller":
		return p.FontSize / 1.2, true
	case "larger":
		return p.FontSize * 1.2, true
	}
	if l, ok := parseLength(v, sc.lc); ok && l.px(p.FontSize) >= 0 {
		return l.px(p.FontSize), true
	}
	return 0, false
}

// keywords computes the keyword properties, direction and flexbox.
func (sc *styleComputer) keywords() {
	s := sc.s
	keyword(sc, "display", displayKeywords, &s.Display)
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
	if v, ok := sc.val("direction"); ok {
		s.RTL = v == kwRTL
	}
}

// colors computes the colors, background image and opacity.
func (sc *styleComputer) colors() {
	s := sc.s
	if v, ok := sc.val("color"); ok {
		if col, ok := css.ParseColor(v); ok {
			s.Color = col
		}
	}
	if v, ok := sc.val("background-color"); ok {
		if col, ok := css.ParseColor(v); ok {
			s.BgColor = col
		}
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
		s.Family = css.SplitFamilies(v)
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
	for _, name := range []string{"overflow-wrap", "word-wrap", "word-break"} {
		if v, ok := sc.val(name); ok {
			s.BreakWord = v == "break-word" || v == "anywhere" || v == "break-all"
		}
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
