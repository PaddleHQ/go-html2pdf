package svg

import (
	"math"
	"strconv"
	"strings"
)

func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f'
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// skipSep skips whitespace and at most one comma.
func skipSep(s string, i int) int {
	for i < len(s) && isSpace(s[i]) {
		i++
	}
	if i < len(s) && s[i] == ',' {
		i++
		for i < len(s) && isSpace(s[i]) {
			i++
		}
	}
	return i
}

// scanNumber reads an SVG number starting at s[i] and returns it with the
// index just past it. Numbers may run into each other ("1.5.5-2e-3" is 1.5,
// .5, -2e-3). Non-finite results are rejected.
func scanNumber(s string, i int) (v float64, next int, ok bool) {
	start := i
	i = skipSign(s, i)
	i, digits := scanDigits(s, i)
	if i < len(s) && s[i] == '.' {
		var frac int
		i, frac = scanDigits(s, i+1)
		digits += frac
	}
	if digits == 0 {
		return 0, start, false
	}
	i = scanExponent(s, i)
	v, err := strconv.ParseFloat(s[start:i], 64)
	if err != nil || math.IsInf(v, 0) || math.IsNaN(v) {
		return 0, start, false
	}
	return v, i, true
}

// skipSign skips an optional sign at s[i].
func skipSign(s string, i int) int {
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		i++
	}
	return i
}

// scanDigits skips decimal digits from s[i] and reports how many there were.
func scanDigits(s string, i int) (next, digits int) {
	for i < len(s) && isDigit(s[i]) {
		i++
		digits++
	}
	return i, digits
}

// scanExponent skips an exponent at s[i]. An exponent needs at least one
// digit; otherwise "e" starts a unit (em, ex) and i is returned unchanged.
func scanExponent(s string, i int) int {
	if i >= len(s) || (s[i] != 'e' && s[i] != 'E') {
		return i
	}
	j, digits := scanDigits(s, skipSign(s, i+1))
	if digits == 0 {
		return i
	}
	return j
}

// parseNumber parses a string holding exactly one number.
func parseNumber(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	v, n, ok := scanNumber(s, 0)
	if !ok || n != len(s) {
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
	s = strings.TrimSpace(s)
	v, n, ok := scanNumber(s, 0)
	if !ok {
		return 0, false
	}
	switch s[n:] {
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

var absUnits = map[string]float64{
	"": 1, "px": 1, "pt": 96.0 / 72, "pc": 16, "mm": 96 / 25.4, "cm": 96 / 2.54, "in": 96, "q": 96 / 101.6,
}

func parseLength(s string) (length, bool) {
	s = strings.TrimSpace(s)
	v, n, ok := scanNumber(s, 0)
	if !ok {
		return length{}, false
	}
	switch u := strings.ToLower(s[n:]); u {
	case "%":
		return length{v, unitPercent}, true
	case "em", "rem":
		return length{v, unitEm}, true
	case "ex", "ch":
		return length{v, unitEx}, true
	default:
		f, ok := absUnits[u]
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
