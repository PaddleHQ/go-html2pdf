package svg

import (
	"maps"
	"math"
	"strings"

	"github.com/PaddleHQ/go-html2pdf/internal/ascii"
	"github.com/PaddleHQ/go-html2pdf/internal/css"
	"github.com/PaddleHQ/go-html2pdf/internal/dom"
	"github.com/PaddleHQ/go-html2pdf/internal/pdf"
)

// props gives access to the properties of one element: declarations from
// style sheets and the style attribute win over presentation attributes.
type props struct {
	n       *dom.Node
	css     *css.Computed     // the cascaded declarations, or nil
	vars    map[string]string // computed custom properties in effect
	ownVars bool              // the element declares custom properties
}

// get returns a property's value with var() substituted. A declaration that
// is invalid once substituted leaves the property unset.
func (p props) get(name string) string {
	if p.css != nil {
		if _, declared := p.css.Decls[name]; declared {
			v, _ := p.css.Resolve(name, lookupIn(p.vars))
			return strings.TrimSpace(v)
		}
	}
	return strings.TrimSpace(p.n.Attr(name))
}

// lookupIn returns a var() lookup over a set of computed custom properties.
func lookupIn(vars map[string]string) func(string) (string, bool) {
	return func(name string) (string, bool) {
		v, ok := vars[name]
		return v, ok
	}
}

// inheritVars computes the custom properties of an element: the parent's,
// overridden by the element's own declarations with var() substituted. The
// parent's map is returned, and own is false, when there are none.
func inheritVars(decls, parent map[string]string) (vars map[string]string, own bool) {
	for name, v := range decls {
		if !css.IsCustomProp(name) {
			continue
		}
		if !own {
			vars, own = maps.Clone(parent), true
			if vars == nil {
				vars = map[string]string{}
			}
		}
		if sub, ok := css.Substitute(v, lookupIn(parent)); ok {
			vars[name] = sub
		} else {
			delete(vars, name)
		}
	}
	if !own {
		return parent, false
	}
	return vars, true
}

// paintSpec is a fill or stroke value as specified: a color, or currentColor.
// With ref set (url(#id)), the value is the fallback for an unresolvable
// reference. A spec paints nothing when it is not current and c has no alpha.
type paintSpec struct {
	ref     string
	current bool
	c       css.Color
}

func parsePaint(s string) (paintSpec, bool) {
	s = strings.TrimSpace(s)
	if id, rest, ok := urlRef(s); ok {
		p, _ := parsePlainPaint(rest)
		p.ref = id
		return p, true
	}
	return parsePlainPaint(s)
}

// parsePlainPaint parses none, currentColor or a color.
func parsePlainPaint(s string) (paintSpec, bool) {
	switch ascii.ToLower(s) {
	case keywordNone:
		return paintSpec{}, true
	case "currentcolor":
		return paintSpec{current: true}, true
	}
	if c, ok := css.ParseColor(s); ok {
		return paintSpec{c: c}, true
	}
	return paintSpec{}, false
}

const (
	anchorStart = iota
	anchorMiddle
	anchorEnd
)

const (
	baselineAlphabetic = iota
	baselineMiddle
	baselineCentral
	baselineHanging
	baselineTop
	baselineBottom
)

// style holds the inherited properties of an element.
type style struct {
	color                      css.Color
	fill, stroke               paintSpec
	fillOpacity, strokeOpacity float64
	evenOdd, clipEvenOdd       bool
	strokeWidth                float64
	lineCap                    pdf.LineCap
	lineJoin                   pdf.LineJoin
	miterLimit                 float64
	dash                       []float64
	dashOffset                 float64
	strokeFirst                bool // paint-order puts the stroke under the fill
	visible                    bool
	vars                       map[string]string // computed custom properties

	fontFamily    []string
	fontSize      float64
	rootFontSize  float64  // the root element's font size, for rem
	outer         viewport // the outermost viewport, for vw and vh
	rootNext      bool     // the element computed next is the root
	bold, italic  bool
	anchor        int
	baseline      int
	letterSpacing float64
	preserveSpace bool
	rtl           bool // the direction property is rtl
}

// lengths returns what relative lengths resolve against in an element with
// style s.
func (s *style) lengths() lengthBase {
	return lengthBase{em: s.fontSize, rem: s.rootFontSize, vw: s.outer.w, vh: s.outer.h}
}

// viewport is the size percentages resolve against.
type viewport struct{ w, h float64 }

// diag is the reference for percentages that are neither horizontal nor
// vertical, such as a circle's radius.
func (v viewport) diag() float64 { return math.Sqrt((v.w*v.w + v.h*v.h) / 2) }

// computeStyle derives an element's inherited properties from its parent's.
// The parent is returned unchanged when the element sets none of them.
func computeStyle(parent *style, p props, vp viewport) *style {
	s := *parent
	r := styleReader{p: p}

	r.fontSize(&s.fontSize, parent)
	if parent.rootNext {
		s.rootFontSize, s.rootNext = s.fontSize, false
		r.changed = true
	}
	r.color("color", &s.color)
	r.paint("fill", &s.fill)
	r.paint("stroke", &s.stroke)
	r.fraction("fill-opacity", &s.fillOpacity)
	r.fraction("stroke-opacity", &s.strokeOpacity)
	r.flag("fill-rule", &s.evenOdd, isEvenOdd)
	r.flag("clip-rule", &s.clipEvenOdd, isEvenOdd)
	r.length("stroke-width", vp.diag(), s.lengths(), &s.strokeWidth, false)
	readKeyword(&r, "stroke-linecap", lineCaps, &s.lineCap)
	readKeyword(&r, "stroke-linejoin", lineJoins, &s.lineJoin)
	r.miterLimit(&s.miterLimit)
	r.dashes(vp.diag(), s.lengths(), &s.dash)
	r.length("stroke-dashoffset", vp.diag(), s.lengths(), &s.dashOffset, true)
	r.paintOrder(&s.strokeFirst)
	r.flag("visibility", &s.visible, isVisible)

	r.families(&s.fontFamily)
	r.fontWeight(&s.bold)
	r.flag("font-style", &s.italic, isItalic)
	readKeyword(&r, "text-anchor", textAnchors, &s.anchor)
	readKeyword(&r, "dominant-baseline", baselines, &s.baseline)
	readKeyword(&r, "alignment-baseline", baselines, &s.baseline)
	r.letterSpacing(s.lengths(), &s.letterSpacing)
	r.flag("xml:space", &s.preserveSpace, isPreserve)
	r.flag("white-space", &s.preserveSpace, isPreWhiteSpace)
	r.flag("direction", &s.rtl, isRTL)

	if !r.changed && !p.ownVars {
		return parent
	}
	s.vars = p.vars
	return &s
}

var (
	lineCaps  = map[string]pdf.LineCap{"butt": pdf.CapButt, "round": pdf.CapRound, "square": pdf.CapSquare}
	lineJoins = map[string]pdf.LineJoin{
		"miter": pdf.JoinMiter, "miter-clip": pdf.JoinMiter, "arcs": pdf.JoinMiter, "round": pdf.JoinRound, "bevel": pdf.JoinBevel,
	}

	textAnchors = map[string]int{"start": anchorStart, "middle": anchorMiddle, "end": anchorEnd}

	baselines = map[string]int{
		"auto": baselineAlphabetic, "alphabetic": baselineAlphabetic, "baseline": baselineAlphabetic,
		"middle":  baselineMiddle,
		"central": baselineCentral,
		"hanging": baselineHanging, "mathematical": baselineHanging,
		"text-before-edge": baselineTop, "text-top": baselineTop, "before-edge": baselineTop,
		"text-after-edge": baselineBottom, "text-bottom": baselineBottom, "after-edge": baselineBottom, "ideographic": baselineBottom,
	}
)

func isEvenOdd(v string) bool { return v == "evenodd" }

func isVisible(v string) bool { return v == "visible" }

func isItalic(v string) bool { return v == "italic" || strings.HasPrefix(v, "oblique") }

func isPreserve(v string) bool { return v == "preserve" }

func isRTL(v string) bool { return v == "rtl" }

func isPreWhiteSpace(v string) bool { return strings.HasPrefix(v, "pre") || v == "break-spaces" }

// styleReader reads the properties of one element for computeStyle and
// records whether any of them is set.
type styleReader struct {
	p       props
	changed bool
}

// raw returns a property's value as written, unless it is unset or
// inherit.
func (r *styleReader) raw(name string) (string, bool) {
	v := r.p.get(name)
	if v == "" || ascii.ToLower(v) == "inherit" {
		return "", false
	}
	r.changed = true
	return v, true
}

// get returns a property's value, lower-cased, unless it is unset or
// inherit.
func (r *styleReader) get(name string) (string, bool) {
	v, ok := r.raw(name)
	return ascii.ToLower(v), ok
}

// fontSize sets dst from font-size, where em is the parent's font size.
func (r *styleReader) fontSize(dst *float64, parent *style) {
	parentSize := parent.fontSize
	v, ok := r.get("font-size")
	if !ok {
		return
	}
	if px, ok := css.FontSizeKeyword(v); ok {
		*dst = px
		return
	}
	switch v {
	case "larger":
		*dst = parentSize * 1.2
	case "smaller":
		*dst = parentSize / 1.2
	default:
		if l, ok := parseLength(v); ok && l.v >= 0 {
			*dst = l.resolve(parentSize, parent.lengths())
		}
	}
}

// length sets dst from a length property; ref is what 100% means.
func (r *styleReader) length(name string, ref float64, b lengthBase, dst *float64, allowNegative bool) {
	if v, ok := r.get(name); ok {
		if l, ok := parseLength(v); ok && (allowNegative || l.v >= 0) {
			*dst = l.resolve(ref, b)
		}
	}
}

func (r *styleReader) color(name string, dst *css.Color) {
	if v, ok := r.get(name); ok {
		if c, ok := css.ParseColor(v); ok {
			*dst = c
		}
	}
}

// paint sets dst from a fill or stroke property, parsed with its case
// preserved because it can hold a url(#id) reference.
func (r *styleReader) paint(name string, dst *paintSpec) {
	if v, ok := r.raw(name); ok {
		if ps, ok := parsePaint(v); ok {
			*dst = ps
		}
	}
}

func (r *styleReader) fraction(name string, dst *float64) {
	if v, ok := r.get(name); ok {
		if f, ok := parseFraction(v); ok {
			*dst = f
		}
	}
}

// flag sets dst to test(value) when the property is set.
func (r *styleReader) flag(name string, dst *bool, test func(string) bool) {
	if v, ok := r.get(name); ok {
		*dst = test(v)
	}
}

// readKeyword sets dst from a keyword property; unknown keywords are
// ignored.
func readKeyword[T any](r *styleReader, name string, values map[string]T, dst *T) {
	if v, ok := r.get(name); ok {
		if k, known := values[v]; known {
			*dst = k
		}
	}
}

func (r *styleReader) miterLimit(dst *float64) {
	if v, ok := r.get("stroke-miterlimit"); ok {
		if f, ok := parseNumber(v); ok && f >= 1 {
			*dst = f
		}
	}
}

func (r *styleReader) dashes(ref float64, b lengthBase, dst *[]float64) {
	v, ok := r.get("stroke-dasharray")
	if !ok {
		return
	}
	if v == keywordNone {
		*dst = nil
	} else if d, ok := parseDashes(v, ref, b); ok {
		*dst = d
	}
}

// paintOrder sets dst from paint-order: normal, or fill, stroke and markers
// in some order. Any other keyword makes the value invalid.
func (r *styleReader) paintOrder(dst *bool) {
	v, ok := r.get("paint-order")
	if !ok {
		return
	}
	if v == "normal" {
		*dst = false
		return
	}
	first := ""
	for w := range ascii.Fields(v) {
		switch w {
		case "fill", "stroke":
			if first == "" {
				first = w
			}
		case "markers":
		default:
			return
		}
	}
	*dst = first == "stroke"
}

// families sets dst from font-family, parsed with its case preserved.
func (r *styleReader) families(dst *[]string) {
	if _, ok := r.get("font-family"); ok {
		if fams := parseFamilies(r.p.get("font-family")); len(fams) > 0 {
			*dst = fams
		}
	}
}

func (r *styleReader) fontWeight(dst *bool) {
	v, ok := r.get("font-weight")
	if !ok {
		return
	}
	switch v {
	case "normal", "lighter":
		*dst = false
	case "bold", "bolder":
		*dst = true
	default:
		if f, ok := parseNumber(v); ok {
			*dst = f >= 600
		}
	}
}

func (r *styleReader) letterSpacing(b lengthBase, dst *float64) {
	v, ok := r.get("letter-spacing")
	if !ok {
		return
	}
	if v == "normal" {
		*dst = 0
	} else if l, ok := parseLength(v); ok && l.u != unitPercent {
		*dst = l.resolve(0, b)
	}
}

// isDashSep reports whether r separates the entries of a dash array.
func isDashSep(r rune) bool { return r == ',' || ascii.IsSpaceRune(r) }

// parseDashes parses stroke-dasharray. Negative entries make the value
// invalid; a list summing to zero means a solid line.
func parseDashes(v string, ref float64, b lengthBase) ([]float64, bool) {
	fields := strings.FieldsFunc(v, isDashSep)
	if len(fields) == 0 || len(fields) > 1024 {
		return nil, false
	}
	out := make([]float64, 0, len(fields))
	sum := 0.0
	for _, f := range fields {
		l, ok := parseLength(f)
		if !ok || l.v < 0 {
			return nil, false
		}
		d := l.resolve(ref, b)
		out = append(out, d)
		sum += d
	}
	if sum <= 0 {
		return nil, true
	}
	return out, true
}

// parseFamilies splits a font-family list, dropping quotes.
func parseFamilies(v string) []string {
	var out []string
	for rest, more := v, true; more; {
		var f string
		f, rest, more = strings.Cut(rest, ",")
		f = strings.TrimSpace(f)
		f = strings.TrimSpace(strings.Trim(f, `"'`))
		if f != "" {
			out = append(out, f)
		}
	}
	return out
}
