package svg

import (
	"math"
	"strings"

	"github.com/PaddleHQ/go-html2pdf/internal/css"
	"github.com/PaddleHQ/go-html2pdf/internal/dom"
)

// props gives access to the properties of one element, which come from its
// presentation attributes.
type props struct {
	n *dom.Node
}

func (p props) get(name string) string {
	return strings.TrimSpace(p.n.Attrs[name])
}

type paintKind uint8

const (
	paintNone paintKind = iota
	paintColor
	paintCurrent // currentColor, resolved against the color property
)

// paintSpec is a fill or stroke value as specified.
type paintSpec struct {
	kind paintKind
	c    css.Color
}

func parsePaint(s string) (paintSpec, bool) {
	s = strings.TrimSpace(s)
	switch strings.ToLower(s) {
	case keywordNone:
		return paintSpec{}, true
	case "currentcolor":
		return paintSpec{kind: paintCurrent}, true
	}
	if c, ok := css.ParseColor(s); ok {
		return paintSpec{kind: paintColor, c: c}, true
	}
	return paintSpec{}, false
}

// style holds the inherited properties of an element.
type style struct {
	color                      css.Color
	fill, stroke               paintSpec
	fillOpacity, strokeOpacity float64
	evenOdd                    bool
	strokeWidth                float64
	visible                    bool
	fontSize                   float64
	rootFontSize               float64  // the root element's font size, for rem
	outer                      viewport // the outermost viewport, for vw and vh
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

var fontSizeKeywords = map[string]float64{
	"xx-small": 9, "x-small": 10, "small": 13, "medium": 16, "large": 18, "x-large": 24, "xx-large": 32, "xxx-large": 48,
}

// computeStyle derives an element's inherited properties from its parent's.
// The parent is returned unchanged when the element sets none of them.
func computeStyle(parent *style, p props) *style {
	s := *parent
	r := styleReader{p: p}

	r.fontSize(&s.fontSize, parent)
	r.color("color", &s.color)
	r.paint("fill", &s.fill)
	r.paint("stroke", &s.stroke)
	r.fraction("fill-opacity", &s.fillOpacity)
	r.fraction("stroke-opacity", &s.strokeOpacity)
	r.flag("fill-rule", &s.evenOdd, isEvenOdd)
	r.flag("visibility", &s.visible, isVisible)

	if !r.changed {
		return parent
	}
	return &s
}

func isEvenOdd(v string) bool { return v == "evenodd" }

func isVisible(v string) bool { return v == "visible" }

// styleReader reads the properties of one element for computeStyle and
// records whether any of them is set.
type styleReader struct {
	p       props
	changed bool
}

// get returns a property's value, lower-cased, unless it is unset or
// inherit.
func (r *styleReader) get(name string) (string, bool) {
	v := r.p.get(name)
	if v == "" || v == "inherit" {
		return "", false
	}
	r.changed = true
	return strings.ToLower(v), true
}

// fontSize sets dst from font-size, where em is the parent's font size.
func (r *styleReader) fontSize(dst *float64, parent *style) {
	parentSize := parent.fontSize
	v, ok := r.get("font-size")
	if !ok {
		return
	}
	switch {
	case v == "larger":
		*dst = parentSize * 1.2
	case v == "smaller":
		*dst = parentSize / 1.2
	case fontSizeKeywords[v] != 0:
		*dst = fontSizeKeywords[v]
	default:
		if l, ok := parseLength(v); ok && l.v >= 0 {
			*dst = l.resolve(parentSize, parent.lengths())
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
	if _, ok := r.get(name); ok {
		if ps, ok := parsePaint(r.p.get(name)); ok {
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
