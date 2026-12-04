package layout

import (
	"math"
	"strings"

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
	Kind uint8 // 0 normal, 1 number, 2 px
	V    float64
}

// Style is the computed style of an element.
type Style struct {
	Display, Position, Float, Clear, Visibility string

	Color, BgColor                   Color
	BgImage, BgRepeat, BgPos, BgSize string

	Family       []string
	FontSize     float64
	Bold, Italic bool
	// Weight is the font-weight from 1 to 1000; 0 means 400, or 700 when
	// Bold (see Style.FontWeight).
	Weight int16
	LH     LineHeight

	TextAlign, WhiteSpace, TextTransform, VAlign string
	// WebkitAlign is set when text-align was -webkit-left, -webkit-right or
	// -webkit-center, which also align block children with a definite width.
	WebkitAlign                  bool
	VAlignLen                    float64
	Deco                         uint8
	LetterSp, WordSp, TextIndent float64
	BreakWord                    bool
	// Kerning (see Style.Kerning): TextRendering is 1 for text-rendering
	// optimizeLegibility or geometricPrecision, else 0; FontKerning is 0
	// for font-kerning auto, 1 for normal and 2 for none.
	TextRendering, FontKerning uint8

	Margin, Padding [4]Length // top, right, bottom, left
	BorderW         [4]float64
	BorderS         [4]string
	BorderC         [4]Color

	W, H, MinW, MaxW, MinH, MaxH Length
	BorderBox                    bool
	Top, Right, Bottom, Left     Length

	ListType string
	Collapse bool
	Spacing  [2]float64

	RTL     bool // direction: rtl
	Alpha   float64
	Content string
}

// FontWeight returns the font-weight, from 1 to 1000.
func (s *Style) FontWeight() int {
	switch {
	case s.Weight != 0:
		return int(s.Weight)
	case s.Bold:
		return 700
	}
	return 400
}

// Kerning reports whether text in the style is kerned. wkhtmltopdf's
// WebKit kerns (and would form ligatures) only under text-rendering:
// optimizeLegibility or geometricPrecision, whatever the font size, and
// ignores font-kerning; here font-kerning: normal or none overrides that,
// auto (the initial value) follows text-rendering.
func (s *Style) Kerning() bool {
	return s.FontKerning == 1 || s.FontKerning == 0 && s.TextRendering == 1
}

func rootStyle() *Style {
	return &Style{
		Display: displayBlock, Position: kwStatic, Float: kwNone, Clear: kwNone, Visibility: "visible",
		Color: Color{A: 1}, Family: []string{"serif"}, FontSize: 16,
		TextAlign: kwStart, WhiteSpace: kwNormal, TextTransform: kwNone, VAlign: kwBaseline,
		ListType: "disc", Spacing: [2]float64{0, 0}, Alpha: 1,
	}
}

var fontSizeKeywords = map[string]float64{
	"xx-small": 9, "x-small": 10, "small": 13, "medium": 16, "large": 18,
	"x-large": 24, "xx-large": 32, "xxx-large": 48,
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
//
// The environment is kept beside the Style rather than in it: a Style is
// allocated per box and its size sits just under an allocation size class.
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
		Display: displayInline, Position: kwStatic, Float: kwNone, Clear: kwNone, VAlign: kwBaseline,
		W: autoLen, H: autoLen, MinW: autoLen, MaxW: noneLen, MaxH: noneLen,
		Top: autoLen, Right: autoLen, Bottom: autoLen, Left: autoLen,
		RTL: p.RTL,
		// inherited
		Visibility: p.Visibility, Color: p.Color, Family: p.Family, FontSize: p.FontSize,
		Bold: p.Bold, Italic: p.Italic, Weight: p.Weight, LH: p.LH, TextAlign: p.TextAlign, WebkitAlign: p.WebkitAlign,
		WhiteSpace: p.WhiteSpace, TextTransform: p.TextTransform, Deco: p.Deco, LetterSp: p.LetterSp, WordSp: p.WordSp,
		TextIndent: p.TextIndent, BreakWord: p.BreakWord, ListType: p.ListType,
		TextRendering: p.TextRendering, FontKerning: p.FontKerning,
		Collapse: p.Collapse, Spacing: p.Spacing, Alpha: p.Alpha,
	}
	for i := range s.BorderS {
		s.BorderS[i] = kwNone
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

// kw reads a keyword property into dst.
func (sc *styleComputer) kw(name string, dst *string) {
	if v, ok := sc.val(name); ok {
		*dst = v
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
	switch {
	case fontSizeKeywords[v] > 0:
		return fontSizeKeywords[v], true
	case v == "smaller":
		return p.FontSize / 1.2, true
	case v == "larger":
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
	sc.kw("display", &s.Display)
	sc.kw("position", &s.Position)
	sc.kw("float", &s.Float)
	sc.kw("clear", &s.Clear)
	sc.kw("visibility", &s.Visibility)
	if v, ok := sc.val("text-align"); ok {
		s.TextAlign = v
		s.WebkitAlign = strings.HasPrefix(v, "-webkit-")
	}
	sc.kw("white-space", &s.WhiteSpace)
	sc.kw("text-transform", &s.TextTransform)
	sc.kw("list-style-type", &s.ListType)
	s.TextAlign = strings.TrimPrefix(s.TextAlign, "-webkit-")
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
			s.Alpha = sc.p.Alpha * min(max(f, 0), 1)
		}
	}
}

// font computes the font family, weight and style, and the line height.
func (sc *styleComputer) font() {
	s := sc.s
	if v, ok := sc.val("font-family"); ok {
		s.Family = splitFamilies(v)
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
	s := sc.s
	switch pw := sc.p.FontWeight(); v {
	case "bold":
		s.Bold, s.Weight = true, 700
	case "bolder":
		s.Bold, s.Weight = true, 700
		if pw >= 700 {
			s.Weight = 900
		}
	case kwNormal:
		s.Bold, s.Weight = false, 400
	case "lighter":
		s.Bold, s.Weight = false, 400
		if pw <= 400 {
			s.Weight = 100
		}
	default:
		s.numericWeight(v)
	}
}

// numericWeight applies a numeric font-weight.
func (s *Style) numericWeight(v string) {
	if n, ok := numberValue(v); ok && n >= 1 && n <= 1000 {
		s.Bold, s.Weight = n >= 600, int16(math.Round(n))
	}
}

// lineHeight applies a line-height value.
func (sc *styleComputer) lineHeight(v string) {
	s := sc.s
	if v == kwNormal {
		s.LH = LineHeight{}
	} else if f, unit, ok := css.SplitDimension(v); ok && unit == "" {
		s.LH = LineHeight{1, f}
	} else if f, ok := mathNumber(v); ok && f >= 0 {
		s.LH = LineHeight{1, f}
	} else if l, ok := parseLength(v, sc.lc); ok && l.px(s.FontSize) >= 0 {
		s.LH = LineHeight{2, l.px(s.FontSize)}
	}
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
	for part := range strings.FieldsSeq(v) {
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
	if v, ok := sc.val("text-rendering"); ok {
		s.TextRendering = 0
		if strings.EqualFold(v, "optimizeLegibility") || strings.EqualFold(v, "geometricPrecision") {
			s.TextRendering = 1
		}
	}
	if v, ok := sc.val("font-kerning"); ok {
		switch strings.ToLower(v) {
		case kwAuto:
			s.FontKerning = 0
		case kwNormal:
			s.FontKerning = 1
		case kwNone:
			s.FontKerning = 2
		}
	}
}

// verticalAlign computes vertical-align.
func (sc *styleComputer) verticalAlign() {
	s := sc.s
	if sc.decl != nil && sc.decl.Decls["vertical-align"] == kwInherit {
		s.VAlign, s.VAlignLen = sc.p.VAlign, sc.p.VAlignLen
	}
	if v, ok := sc.val("vertical-align"); ok {
		switch v {
		case kwBaseline, kwSub, kwSuper, kwTop, kwBottom, kwMiddle, "text-top", "text-bottom":
			s.VAlign = v
		default:
			if l, ok := parseLength(v, sc.lc); ok {
				s.VAlign = valignLength
				s.VAlignLen = l.px(s.FontSize)
			}
		}
	}
}

func splitFamilies(v string) []string {
	var out []string
	for f := range strings.SplitSeq(v, ",") {
		f = strings.TrimSpace(f)
		f = strings.Trim(f, `"'`)
		if f != "" {
			out = append(out, f)
		}
	}
	return out
}
