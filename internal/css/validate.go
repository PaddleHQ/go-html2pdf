package css

import (
	"fmt"
	"slices"
	"strings"

	"github.com/PaddleHQ/go-html2pdf/internal/ascii"
)

// lengthProps lists the longhands whose value is a single length,
// percentage, number or keyword.
var lengthProps = ascii.Words(`width height min-width min-height max-width max-height top right bottom left
	margin-top margin-right margin-bottom margin-left padding-top padding-right padding-bottom padding-left
	border-top-width border-right-width border-bottom-width border-left-width outline-width
	border-top-left-radius border-top-right-radius border-bottom-right-radius border-bottom-left-radius
	text-indent letter-spacing word-spacing line-height font-size vertical-align flex-basis`)

// validLonghand reports whether v can be a value of the longhand name. As
// in CSS parsers, an invalid declaration is dropped, so that an earlier
// valid one for the same property stays in force.
func validLonghand(name, v string) bool {
	if isWide(v) || strings.Contains(v, "var(") {
		return true // var() is only checked once substituted
	}
	switch {
	case lengthProps.Has(name):
		return validLength(name, v)
	case colorProps.Has(name):
		return validColor(v)
	case name == "fill" || name == "stroke":
		return validPaint(v)
	}
	if name == propFontWeight {
		return validFontWeight(v)
	}
	return true
}

// propFontWeight is the font-weight property's name.
const propFontWeight = "font-weight"

// validFontWeight reports whether v is a font weight QtWebKit's parser
// takes: a keyword, or a number from 100 to 900 in steps of 100.
func validFontWeight(v string) bool {
	t, whole := firstToken(v)
	switch {
	case !whole:
		return false
	case t.kind == tkIdent:
		switch ascii.ToLower(v) {
		case "normal", weightBold, weightBolder, weightLighter:
			return true
		}
		return false
	case t.kind == tkNumber:
		n := t.num
		return n >= 100 && n <= 900 && n == float64(int(n)/100*100)
	}
	return isMathFunction(v) // checked once computed
}

// colorProps lists the longhands whose value is a color.
var colorProps = ascii.Words(`color background-color border-top-color border-right-color border-bottom-color
	border-left-color outline-color`)

// colorKeywords are the color keywords QtWebKit accepts besides those
// ParseColor resolves: currentColor, the CSS 2 system colors and its own.
var colorKeywords = ascii.Words(`currentcolor activeborder activecaption appworkspace background buttonface
	buttonhighlight buttonshadow buttontext captiontext graytext highlight highlighttext inactiveborder
	inactivecaption inactivecaptiontext infobackground infotext menu menutext scrollbar threeddarkshadow
	threedface threedhighlight threedlightshadow threedshadow window windowframe windowtext
	-webkit-text -webkit-link -webkit-activelink -webkit-focus-ring-color`)

// validColor reports whether v is a color.
func validColor(v string) bool {
	if _, ok := ParseColor(v); ok {
		return true
	}
	return colorKeywords.Has(ascii.ToLower(v))
}

// validPaint reports whether v is an SVG paint: none, a color, or a url()
// reference with an optional fallback.
func validPaint(v string) bool {
	if hasPrefixFold(v, "url(") {
		end := urlEnd(v)
		if end < 0 {
			return false
		}
		if v = strings.TrimSpace(v[end:]); v == "" {
			return true
		}
	}
	return ascii.ToLower(v) == "none" || validColor(v)
}

// urlEnd returns the index just past the url() at the start of v, or -1.
func urlEnd(v string) int {
	t, j := nextToken(v, 0)
	if t.kind == tkURL {
		return j
	}
	for t.kind != tkEOF {
		if t, j = nextToken(v, j); t.kind == tkCloseParen {
			return j
		}
	}
	return -1
}

// validLength reports whether v is a valid value of the length longhand
// name: one of its keywords, or a number, length, percentage or math
// function.
func validLength(name, v string) bool {
	if t, whole := firstToken(v); t.kind == tkIdent {
		return whole && lengthKeywords[name].Has(ascii.ToLower(v))
	}
	return isLength(v)
}

// intrinsicSizes are the sizing keywords QtWebKit takes for widths and
// heights.
const intrinsicSizes = `intrinsic min-intrinsic -webkit-min-content -webkit-max-content -webkit-fit-content
	-webkit-fill-available`

// lengthKeywords lists the keywords each length longhand takes.
var lengthKeywords = func() map[string]ascii.WordSet {
	m := map[string]ascii.WordSet{}
	set := func(props, words string) {
		w := ascii.Words(words)
		for p := range strings.FieldsSeq(props) {
			m[p] = w
		}
	}
	set(`width height min-width min-height`, `auto `+intrinsicSizes)
	set(`max-width max-height`, `none `+intrinsicSizes)
	set(`top right bottom left margin-top margin-right margin-bottom margin-left flex-basis`, `auto`)
	set(`border-top-width border-right-width border-bottom-width border-left-width outline-width`,
		`thin medium thick`)
	set(`letter-spacing word-spacing line-height`, `normal`)
	set(`font-size`, `xx-small x-small small medium large x-large xx-large -webkit-xxx-large larger smaller`)
	set(`vertical-align`, `baseline sub super text-top text-bottom middle top bottom -webkit-baseline-middle`)
	return m
}()

// quirkyLonghand reports whether only a quirks-mode parser accepts v for
// the longhand name: QtWebKit takes a unitless non-zero number as pixels
// there, outside line-height, where a number is valid in any mode.
func quirkyLonghand(name, v string) bool {
	switch {
	case lengthProps.Has(name) && name != "line-height":
		return unitlessNumber(v)
	case name == "background-position" || name == "background-size":
		for _, layer := range splitTop(v, ',') {
			if slices.ContainsFunc(fields(layer), unitlessNumber) {
				return true
			}
		}
	}
	return false
}

// unitlessNumber reports whether v is one non-zero number.
func unitlessNumber(v string) bool {
	t, whole := firstToken(v)
	return whole && t.kind == tkNumber && t.num != 0
}

// quirksValue returns v as a quirks-mode parser reads it for the longhand
// name, and whether only such a parser accepts it.
func quirksValue(name, v string) (string, bool) {
	if colorProps.Has(name) && !validColor(v) {
		if hex, ok := hashlessColor(v); ok {
			return hex, true
		}
	}
	return v, quirkyLonghand(name, v)
}

// hashlessColor reads v as QtWebKit's quirks-mode parser reads a color
// without '#': three or six hex digits, or a number below 1000000 padded
// to six digits.
func hashlessColor(v string) (string, bool) {
	t, whole := firstToken(v)
	if !whole {
		return "", false
	}
	h := t.raw
	switch t.kind {
	case tkNumber:
		if t.num < 0 || t.num >= 1000000 {
			return "", false
		}
		h = fmt.Sprintf("%06d", int(t.num+0.5))
	case tkIdent, tkDimension:
	default:
		return "", false
	}
	if len(h) != 3 && len(h) != 6 || !allHex(h) {
		return "", false
	}
	return "#" + h, true
}

func allHex(s string) bool {
	for i := range len(s) {
		if !ascii.IsHex(s[i]) {
			return false
		}
	}
	return true
}

// quirkyLonghands rewrites the values a shorthand expands to as a
// quirks-mode parser reads them, and reports whether any is quirky.
func quirkyLonghands(longs, vals []string) bool {
	quirky := false
	for i, l := range longs {
		var q bool
		vals[i], q = quirksValue(l, vals[i])
		quirky = quirky || q
	}
	return quirky
}

// validLonghands reports whether every value a shorthand expands to is
// valid for its longhand; one invalid component drops the shorthand.
func validLonghands(longs, vals []string) bool {
	for i, l := range longs {
		if !validLonghand(l, vals[i]) {
			return false
		}
	}
	return true
}
