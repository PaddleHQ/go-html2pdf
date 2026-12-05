package css

import (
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
	if lengthProps.Has(name) {
		return validLength(v)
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
		case "normal", "bold", "bolder", "lighter":
			return true
		}
		return false
	case t.kind == tkNumber:
		n := t.num
		return n >= 100 && n <= 900 && n == float64(int(n)/100*100)
	}
	return isMathFunction(v) // checked once computed
}

// validLength reports whether v is one keyword, number, length,
// percentage or math function.
func validLength(v string) bool {
	if t, whole := firstToken(v); t.kind == tkIdent {
		return whole
	}
	return isLength(v)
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
