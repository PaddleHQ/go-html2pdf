package svg

import (
	"strings"

	"github.com/PaddleHQ/go-html2pdf/internal/ascii"
	"github.com/PaddleHQ/go-html2pdf/internal/css"
)

// skipSep skips whitespace and at most one comma.
func skipSep(s string, i int) int {
	for i < len(s) && ascii.IsSpace(s[i]) {
		i++
	}
	if i < len(s) && s[i] == ',' {
		i++
		for i < len(s) && ascii.IsSpace(s[i]) {
			i++
		}
	}
	return i
}

// scanNumber reads a number at s[i] as css.ScanNumber does, and also takes
// the trailing dot the SVG 1.1 number grammar allows in lists and path data
// ("3." is 3). Numbers may run into each other ("1.5.5-2e-3" is 1.5, .5,
// -2e-3).
func scanNumber(s string, i int) (v float64, next int, ok bool) {
	v, next, ok = css.ScanNumber(s, i)
	if ok && next < len(s) && s[next] == '.' && !strings.ContainsAny(s[i:next], ".eE") &&
		(next+1 == len(s) || !ascii.IsDigit(s[next+1])) {
		next++
	}
	return v, next, ok
}

// parseNumber parses a string holding exactly one number.
func parseNumber(s string) (float64, bool) {
	v, u, ok := css.SplitDimension(strings.TrimSpace(s))
	if !ok || u != "" {
		return 0, false
	}
	return v, true
}

// parseNumbers parses a whitespace and/or comma separated list, stopping at
// the first thing that is not a number.
func parseNumbers(s string) []float64 {
	var out []float64
	for i := skipSep(s, 0); i < len(s); i = skipSep(s, i) {
		v, n, ok := scanNumber(s, i)
		if !ok {
			break
		}
		out = append(out, v)
		i = n
	}
	return out
}

// parseFraction parses a number or percentage (opacity, stop offset) and
// clamps it to 0..1.
func parseFraction(s string) (float64, bool) {
	v, u, ok := css.SplitDimension(strings.TrimSpace(s))
	if !ok {
		return 0, false
	}
	switch u {
	case "":
	case "%":
		v /= 100
	default:
		return 0, false
	}
	return clamp01(v), true
}

type unit uint8

const (
	unitUser unit = iota // user units, px
	unitPercent
	unitEm
	unitEx
)

// length is a parsed <length>: absolute units are already converted to px.
type length struct {
	v float64
	u unit
}

func parseLength(s string) (length, bool) {
	v, u, ok := css.SplitDimension(strings.TrimSpace(s))
	if !ok {
		return length{}, false
	}
	switch u = ascii.ToLower(u); u {
	case "":
		return length{v, unitUser}, true
	case "%":
		return length{v, unitPercent}, true
	case "em", "rem":
		return length{v, unitEm}, true
	case "ex", "ch":
		return length{v, unitEx}, true
	default:
		f, ok := css.AbsoluteUnitPx(u)
		if !ok {
			return length{}, false
		}
		return length{v * f, unitUser}, true
	}
}

// resolve converts l to user units; ref is what 100% means and em the font
// size.
func (l length) resolve(ref, em float64) float64 {
	switch l.u {
	case unitPercent:
		return l.v / 100 * ref
	case unitEm:
		return l.v * em
	case unitEx:
		return l.v * em / 2
	case unitUser:
	}
	return l.v
}

func clamp01(v float64) float64 {
	if !(v > 0) {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
