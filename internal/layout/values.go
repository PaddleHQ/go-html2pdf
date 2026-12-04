// Package layout turns a styled DOM into a paginated display list.
//
// All lengths are CSS pixels. Vertical positions are continuous document
// coordinates: page k of a paginated layout covers [k*PageHeight,
// (k+1)*PageHeight). Line boxes and other unbreakable boxes are pushed to
// the next page boundary during layout, so the display list can simply be
// sliced per page when painting.
package layout

import (
	"math"
	"strconv"
	"strings"

	"github.com/PaddleHQ/go-html2pdf/internal/css"
)

// Color is an sRGB color with components in 0..1, parsed by css.ParseColor.
type Color = css.Color

// Unit is the kind of a Length.
type Unit uint8

// The length units.
const (
	UPx   Unit = iota // pixels
	UPct              // percent of the base
	UAuto             // auto
	UNone             // none
)

// Length is a resolved CSS length: pixels, a percentage, auto, none, or the
// result of a math function that still depends on the percentage base.
// It is kept to 16 bytes as every Style holds many.
type Length struct {
	V float64
	U Unit
}

// lenCtx carries what is needed to resolve relative units.
type lenCtx struct{ em, rem, vw, vh float64 }

func splitNum(s string) (f float64, unit string, ok bool) {
	i := numPrefixLen(s)
	if i == 0 {
		return 0, "", false
	}
	f, err := strconv.ParseFloat(s[:i], 64)
	if err != nil {
		return 0, "", false
	}
	return f, s[i:], true
}

// numPrefixLen returns the length of the number at the start of s.
func numPrefixLen(s string) int {
	i := 0
	for i < len(s) && isNumByte(s[i]) {
		i++
	}
	// allow exponent only when followed by a digit ("1e3"), so "1em" stays a unit
	if i < len(s)-1 && s[i] == 'e' && isDigit(s[i+1]) {
		i++
		for i < len(s) && isDigit(s[i]) {
			i++
		}
	}
	return i
}

func isDigit(b byte) bool { return b >= '0' && b <= '9' }

func isNumByte(b byte) bool { return b == '+' || b == '-' || b == '.' || isDigit(b) }

// parseLength parses a length or percentage (not keywords), including the
// math functions calc(), min(), max() and clamp().
func parseLength(s string, lc lenCtx) (Length, bool) {
	s = strings.TrimSpace(s)
	f, unit, ok := splitNum(s)
	if !ok {
		return Length{}, false
	}
	return unitLength(f, unit, lc)
}

// unitLength resolves f in the given unit ("" is taken as px).
func unitLength(f float64, unit string, lc lenCtx) (Length, bool) {
	switch unit {
	case "px", "":
		return Length{V: f}, true
	case "%":
		return Length{V: f, U: UPct}, true
	}
	if l, ok := absoluteLength(f, unit); ok {
		return l, true
	}
	return relativeLength(f, unit, lc)
}

// absoluteLength resolves f in an absolute unit other than px.
func absoluteLength(f float64, unit string) (Length, bool) {
	switch unit {
	case "pt":
		return Length{V: f * 96 / 72}, true
	case "pc":
		return Length{V: f * 16}, true
	case "in":
		return Length{V: f * 96}, true
	case "cm":
		return Length{V: f * 96 / 2.54}, true
	case "mm":
		return Length{V: f * 96 / 25.4}, true
	case "q":
		return Length{V: f * 96 / 101.6}, true
	}
	return Length{}, false
}

// relativeLength resolves f in a font- or viewport-relative unit.
func relativeLength(f float64, unit string, lc lenCtx) (Length, bool) {
	switch unit {
	case "em":
		return Length{V: f * lc.em}, true
	case "rem":
		return Length{V: f * lc.rem}, true
	case "ex", "ch":
		return Length{V: f * lc.em / 2}, true
	case "vw":
		return Length{V: f * lc.vw / 100}, true
	case "vh":
		return Length{V: f * lc.vh / 100}, true
	case "vmin":
		return Length{V: f * math.Min(lc.vw, lc.vh) / 100}, true
	case "vmax":
		return Length{V: f * math.Max(lc.vw, lc.vh) / 100}, true
	}
	return Length{}, false
}
