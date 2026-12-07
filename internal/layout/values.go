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
	// UCalc is V pixels plus P percent of the base, from calc().
	UCalc
	// UExpr is a math expression that can only be evaluated once the
	// percentage base is known, such as min(100%, 600px).
	UExpr
)

// Length is a resolved CSS length: pixels, a percentage, auto, none, or the
// result of a math function that still depends on the percentage base.
// Every Style holds many, so it stays small.
type Length struct {
	V    float64
	P    float32 // UCalc: the percentage part
	U    Unit
	expr *mathNode // UExpr: the expression, never modified once parsed
}

var (
	autoLen = Length{U: UAuto}
	noneLen = Length{U: UNone}
)

// px resolves the length against a percentage base to the whole pixels
// QtWebKit lays out with: its integer layout truncates every used length
// toward zero (Length::calcValue). Auto and none give 0.
func (l Length) px(base float64) float64 {
	if l.U == UPx {
		return lengthTrunc(l.V)
	}
	return pixelTrunc(l.exact(base))
}

// exact resolves the length against a percentage base without truncating,
// for values QtWebKit keeps fractional, such as font sizes.
func (l Length) exact(base float64) float64 {
	switch l.U {
	case UPx:
		return l.V
	case UPct:
		return l.V * base / 100
	case UCalc:
		return l.V + float64(l.P)*base/100
	case UExpr:
		if l.expr != nil {
			if v := l.expr.eval(base); !math.IsNaN(v) {
				return clampLength(v)
			}
		}
	default: // auto and none
	}
	return 0
}

func (l Length) auto() bool { return l.U == UAuto }
func (l Length) set() bool  { return l.U == UPx || l.U == UPct || l.U == UCalc || l.U == UExpr }

// lenCtx carries what is needed to resolve relative units.
type lenCtx struct {
	em, rem, vw, vh float64
	// strict rejects a unitless non-zero length, as QtWebKit does outside
	// quirks mode.
	strict bool
	// viewport, if set, is set to true when a viewport unit is resolved.
	viewport *bool
}

// usedViewport records that a length depended on the viewport size.
func (lc lenCtx) usedViewport() {
	if lc.viewport != nil {
		*lc.viewport = true
	}
}

// maxLength is QtWebKit's largest length (intMaxForLength, a 28-bit int).
// Longer lengths clamp to it, so that the sums layout makes stay finite.
const maxLength = 0x7ffffff

// parseLength parses a length or percentage (not keywords), including the
// math functions calc(), min(), max() and clamp().
func parseLength(s string, lc lenCtx) (Length, bool) {
	f, unit, ok := css.SplitDimension(strings.TrimSpace(s))
	if !ok {
		if s != "" && (s[0] == 'c' || s[0] == 'm' || s[0] == '-') {
			return mathLength(s, lc)
		}
		return Length{}, false
	}
	return unitLength(f, unit, lc)
}

// unitLength resolves f in the given unit ("" is taken as px, in quirks
// mode or for zero), clamped to ±maxLength.
func unitLength(f float64, unit string, lc lenCtx) (Length, bool) {
	if unit == "" && f != 0 && lc.strict {
		return Length{}, false
	}
	l, ok := convertLength(f, unit, lc)
	if !ok || math.IsNaN(l.V) {
		return Length{}, false
	}
	l.V = clampLength(l.V)
	return l, true
}

// pixelCeil rounds v up to a whole pixel, ignoring float noise.
func pixelCeil(v float64) float64 { return math.Ceil(v - 1e-6) }

// pixelRound rounds v to the nearest whole pixel.
func pixelRound(v float64) float64 { return math.Round(v) }

// pixelTrunc rounds v toward zero to a whole pixel, ignoring float noise.
func pixelTrunc(v float64) float64 {
	if v < 0 {
		return -math.Floor(-v + 1e-6)
	}
	return math.Floor(v + 1e-6)
}

// lengthTrunc converts a CSS length to whole pixels as QtWebKit does
// (roundForImpreciseConversion): toward zero, after moving it 0.01 away
// from zero, so that 0.99px is 1px.
func lengthTrunc(v float64) float64 {
	if v < 0 {
		return -math.Floor(-v + 0.01)
	}
	return math.Floor(v + 0.01)
}

// clampLength limits a finite or infinite length to ±maxLength.
func clampLength(v float64) float64 { return max(-maxLength, min(v, maxLength)) }

func convertLength(f float64, unit string, lc lenCtx) (Length, bool) {
	switch unit {
	case "px", "":
		return Length{V: f}, true
	case "%":
		return Length{V: f, U: UPct}, true
	}
	if px, ok := css.AbsoluteUnitPx(unit); ok {
		return Length{V: f * px}, true
	}
	return relativeLength(f, unit, lc)
}

// relativeLength resolves f in a font- or viewport-relative unit.
func relativeLength(f float64, unit string, lc lenCtx) (Length, bool) {
	switch unit {
	case "em", "__qem":
		return Length{V: f * lc.em}, true
	case "rem":
		return Length{V: f * lc.rem}, true
	case "ex", "ch":
		return Length{V: f * lc.em / 2}, true
	case "vw":
		lc.usedViewport()
		return Length{V: f * lc.vw / 100}, true
	case "vh":
		lc.usedViewport()
		return Length{V: f * lc.vh / 100}, true
	case "vmin":
		lc.usedViewport()
		return Length{V: f * min(lc.vw, lc.vh) / 100}, true
	case "vmax":
		lc.usedViewport()
		return Length{V: f * max(lc.vw, lc.vh) / 100}, true
	}
	return Length{}, false
}
