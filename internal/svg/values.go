package svg

import (
	"strings"

	"github.com/PaddleHQ/go-html2pdf/internal/ascii"
	"github.com/PaddleHQ/go-html2pdf/internal/css"
	"github.com/PaddleHQ/go-html2pdf/internal/pdf"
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
	return pdf.Clamp01(v), true
}

type unit uint8

const (
	unitUser unit = iota // user units: px, and absolute units converted to px
	unitPercent
	unitEm
	unitRem
	unitEx // ex and ch, taken as half an em
	unitVW
	unitVH
	unitVMin
	unitVMax
)

// length is a parsed <length>: absolute units are already converted to px.
type length struct {
	v float64
	u unit
}

// relativeUnits maps the relative units, lower-case, to their unit.
var relativeUnits = map[string]unit{
	"%": unitPercent, "em": unitEm, "rem": unitRem, "ex": unitEx, "ch": unitEx,
	"vw": unitVW, "vh": unitVH, "vmin": unitVMin, "vmax": unitVMax,
}

func parseLength(s string) (length, bool) {
	v, u, ok := css.SplitDimension(strings.TrimSpace(s))
	if !ok {
		return length{}, false
	}
	u = ascii.ToLower(u)
	if r, ok := relativeUnits[u]; ok {
		return length{v, r}, true
	}
	if u == "" {
		return length{v, unitUser}, true
	}
	f, ok := css.AbsoluteUnitPx(u)
	if !ok {
		return length{}, false
	}
	return length{v * f, unitUser}, true
}

// lengthBase is what relative lengths resolve against: em is the font size
// (the parent's, for font-size itself), rem the root element's font size,
// and vw and vh the size of the outermost viewport.
type lengthBase struct{ em, rem, vw, vh float64 }

// resolve converts l to user units; ref is what 100% means.
func (l length) resolve(ref float64, b lengthBase) float64 {
	switch l.u {
	case unitPercent:
		return l.v / 100 * ref
	case unitEm:
		return l.v * b.em
	case unitRem:
		return l.v * b.rem
	case unitEx:
		return l.v * b.em / 2
	case unitVW:
		return l.v / 100 * b.vw
	case unitVH:
		return l.v / 100 * b.vh
	case unitVMin:
		return l.v / 100 * min(b.vw, b.vh)
	case unitVMax:
		return l.v / 100 * max(b.vw, b.vh)
	case unitUser:
	}
	return l.v
}

// urlRef extracts the fragment id from a url(#id) or url("#id") reference at
// the start of s and returns what follows it.
func urlRef(s string) (id, rest string, ok bool) {
	s = strings.TrimSpace(s)
	if len(s) < 4 || !strings.EqualFold(s[:4], "url(") {
		return "", s, false
	}
	end := strings.IndexByte(s, ')')
	if end < 0 {
		return "", s, false
	}
	ref := strings.Trim(strings.TrimSpace(s[4:end]), `"'`)
	return fragment(ref), strings.TrimSpace(s[end+1:]), true
}

// fragment returns the id a same-document reference points at, or "".
func fragment(href string) string {
	href = strings.TrimSpace(href)
	if !strings.HasPrefix(href, "#") {
		return ""
	}
	return href[1:]
}
