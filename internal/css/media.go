package css

import (
	"math"
	"strings"

	"github.com/PaddleHQ/go-html2pdf/internal/ascii"
)

// Options controls how a stylesheet is parsed.
type Options struct {
	Media         string  // "screen" or "print"
	ViewportWidth float64 // CSS px, for min-width/max-width media queries
	BaseURL       string  // base for url(...), @import and @font-face src; "" leaves them as-is

	// The rest of the media query environment: CSS px for the viewport
	// height and the device (screen) size, and the device pixel ratio
	// (0 means 1).
	ViewportHeight, DeviceWidth, DeviceHeight float64
	DevicePixelRatio                          float64
}

// Media queries are evaluated as wkhtmltopdf 0.12.6 (QtWebKit) evaluates
// them, which differs from current CSS in ways measured against it:
//
//   - A syntax error anywhere invalidates the whole list ("screen, @@" and
//     "screen," match nothing), and "not" and "only" need a media type.
//   - A query with an expression whose value cannot be represented (an
//     unknown keyword, or a unit such as vw, rem or dppx) never matches,
//     even after "not"; an unknown feature with a representable value is
//     simply false, so "not all and (hover: none)" matches.
//   - Lengths are truncated to whole pixels, em is 16px, and a number that
//     is not a length ("600", "50%", "1deg") compares as minus infinity:
//     min-width matches and max-width and width do not.
//   - min-/max- features without a value are boolean, like the plain name.
//   - Only the features WebKit knew in 2012 exist: no resolution, hover,
//     pointer or prefers-color-scheme, which are false.

// matchMedia evaluates the media query list of an @media or @import rule.
// An empty list matches.
func matchMedia(q string, o Options) bool {
	qs, ok := parseMediaList(q)
	if !ok {
		return false
	}
	return evalMediaList(qs, o)
}

// MatchMediaAttr evaluates the media attribute of a <style> or <link>
// element. A value that is not a valid media query list falls back to
// HTML 4 media descriptors, as in WebKit: each comma-separated entry is cut
// at its first character that is not a letter, digit or hyphen, so
// "screen print" and "screen," apply to screen.
func MatchMediaAttr(q string, o Options) bool {
	if qs, ok := parseMediaList(q); ok {
		return evalMediaList(qs, o)
	}
	media := mediaType(o)
	for part := range strings.SplitSeq(ascii.ToLower(q), ",") {
		part = strings.TrimLeft(part, " \t\n\r\f")
		i := 0
		for i < len(part) && (ascii.IsDigit(part[i]) || part[i] == '-' || part[i] >= 'a' && part[i] <= 'z') {
			i++
		}
		if d := part[:i]; d == kwAll || d == media {
			return true
		}
	}
	return false
}

// mediaScreen is the default media type.
const mediaScreen = "screen"

func mediaType(o Options) string {
	if m := ascii.ToLower(o.Media); m != "" {
		return m
	}
	return mediaScreen
}

type mediaQuery struct {
	not     bool
	typ     string // "" for none
	exprs   []mediaExpr
	invalid bool // an expression value could not be represented
}

type mediaExpr struct {
	feature string
	val     mediaValue
}

type mediaValueKind int

const (
	mvNone   mediaValueKind = iota
	mvNumber                // n with unit ("" for a plain number)
	mvIdent
	mvString
	mvRatio // num/den
	mvList  // any other list of plain numbers and slashes
)

type mediaValue struct {
	kind     mediaValueKind
	n        float64
	unit     string
	ident    string
	num, den int
}

// tokenizeMedia splits a lower-cased media query list into tokens.
func tokenizeMedia(q string) []token {
	var toks []token
	for i := 0; ; {
		t, j := nextToken(q, i)
		if t.kind == tkEOF {
			return toks
		}
		toks = append(toks, t)
		i = j
	}
}

// trimMediaSpace drops the white space tokens at both ends of t.
func trimMediaSpace(t []token) []token {
	for len(t) > 0 && t[0].kind == tkWhitespace {
		t = t[1:]
	}
	for len(t) > 0 && t[len(t)-1].kind == tkWhitespace {
		t = t[:len(t)-1]
	}
	return t
}

// skipMediaSpace returns the index of the first token at or after t[i]
// that is not white space.
func skipMediaSpace(t []token, i int) int {
	for i < len(t) && t[i].kind == tkWhitespace {
		i++
	}
	return i
}

// isMediaDelim reports whether t[i] is the punctuation or delim s.
func isMediaDelim(t []token, i int, s string) bool {
	return i < len(t) && t[i].kind != tkString && t[i].kind != tkBadString && t[i].raw == s
}

// parseMediaList parses a media query list; ok is false on a syntax error.
func parseMediaList(q string) (qs []mediaQuery, ok bool) {
	toks := trimMediaSpace(tokenizeMedia(ascii.ToLower(q)))
	if len(toks) == 0 {
		return nil, true
	}
	start, depth := 0, 0
	for {
		var end int
		end, depth = nextMediaComma(toks, start, depth)
		mq, ok := parseMediaQuery(trimMediaSpace(toks[start:end]))
		if !ok {
			return nil, false
		}
		qs = append(qs, mq)
		if end == len(toks) {
			return qs, true
		}
		start = end + 1
	}
}

// nextMediaComma returns the index of the first comma at or after toks[i]
// outside parentheses, or len(toks), and the parenthesis depth there.
// depth is the depth at toks[i]; it carries over from one query to the
// next, so an unbalanced ')' leaves later commas nested.
func nextMediaComma(toks []token, i, depth int) (end, depthAfter int) {
	for ; i < len(toks); i++ {
		switch toks[i].kind {
		case tkFunction, tkOpenParen:
			depth++
		case tkCloseParen:
			depth--
		case tkComma:
			if depth == 0 {
				return i, depth
			}
		default:
		}
	}
	return len(toks), depth
}

func parseMediaQuery(t []token) (mq mediaQuery, ok bool) {
	if len(t) == 0 {
		return mq, false
	}
	i := 0
	needExpr := true
	if t[0].kind == tkIdent {
		if i, ok = parseMediaType(t, &mq); !ok {
			return mq, false
		}
		needExpr = false
	}
	for {
		if !needExpr {
			i = skipMediaSpace(t, i)
			if i == len(t) {
				return mq, true
			}
			if !isMediaAnd(t[i]) {
				return mq, false
			}
			i = skipMediaSpace(t, i+1)
		}
		e, n, valid, ok := parseMediaExpr(t[i:])
		if !ok {
			return mq, false
		}
		mq.exprs = append(mq.exprs, e)
		mq.invalid = mq.invalid || !valid
		i += n
		needExpr = false
	}
}

// isMediaAnd reports whether t is the identifier "and".
func isMediaAnd(t token) bool { return t.kind == tkIdent && t.value == "and" }

// parseMediaType parses the optional "not" or "only" and the media type
// at the start of t, which begins with an identifier, returning the index
// just past the type.
func parseMediaType(t []token, mq *mediaQuery) (next int, ok bool) {
	i := 0
	if t[0].value == kwNot || t[0].value == "only" {
		mq.not = t[0].value == kwNot
		i++
		if i >= len(t) || t[i].kind != tkWhitespace {
			return i, false
		}
		i = skipMediaSpace(t, i)
		if i >= len(t) || t[i].kind != tkIdent {
			return i, false
		}
	}
	switch t[i].value {
	case "and", kwNot, "only":
		return i, false
	}
	mq.typ = t[i].value
	return i + 1, true
}

// parseMediaExpr parses "(feature[: value])" at the start of t, returning
// the number of tokens used and whether the value can be represented.
func parseMediaExpr(t []token) (e mediaExpr, n int, valid, ok bool) {
	if !isMediaDelim(t, 0, "(") {
		return e, 0, false, false
	}
	i := skipMediaSpace(t, 1)
	if i >= len(t) || t[i].kind != tkIdent {
		return e, 0, false, false
	}
	e.feature = t[i].value
	i = skipMediaSpace(t, i+1)
	if i >= len(t) {
		return e, 0, false, false
	}
	valid = true
	if isMediaDelim(t, i, ":") {
		var vals []token
		if vals, i, ok = mediaExprValues(t, i+1); !ok {
			return e, 0, false, false
		}
		e.val, valid = mediaValueOf(vals)
	}
	if !isMediaDelim(t, i, ")") {
		return e, 0, false, false
	}
	return e, i + 1, valid, true
}

// mediaExprValues collects the value tokens of a media feature from t[i]
// up to the closing ')', returning them and the index of the ')' (or
// len(t)). ok is false on an unexpected token or an empty value.
func mediaExprValues(t []token, i int) (vals []token, end int, ok bool) {
	for i < len(t) && !isMediaDelim(t, i, ")") {
		switch {
		case t[i].kind == tkWhitespace:
		case isMediaValueToken(t, i):
			vals = append(vals, t[i])
		default:
			return nil, i, false
		}
		i++
	}
	return vals, i, len(vals) > 0
}

// isMediaValueToken reports whether t[i] may appear in a media feature
// value.
func isMediaValueToken(t []token, i int) bool {
	switch t[i].kind {
	case tkNumber, tkPercentage, tkDimension, tkIdent, tkString, tkBadString:
		return true
	default:
		return isMediaDelim(t, i, "/")
	}
}

// mediaKeywords are the keywords measured to be accepted as media feature
// values; any other identifier makes the query never match.
var mediaKeywords = map[string]bool{
	"portrait": true, "landscape": true, kwNone: true, kwAuto: true, "inherit": true, "initial": true,
}

// mediaUnits are the units QtWebKit's parser accepts in a media feature.
var mediaUnits = map[string]bool{
	"": true, "%": true, "px": true, "em": true, "ex": true, "pt": true, "pc": true, "in": true,
	"cm": true, "mm": true, "deg": true, "rad": true, "grad": true, "turn": true, "ms": true, "s": true,
	"hz": true, "khz": true,
}

func mediaValueOf(vals []token) (mediaValue, bool) {
	if len(vals) == 1 {
		return singleMediaValue(vals[0])
	}
	// A list is valid when it holds only plain numbers and slashes; it is
	// a ratio when it is exactly num/den, both truncated to integers.
	for _, v := range vals {
		if v.kind != tkNumber && v.kind != tkDelim {
			return mediaValue{}, false
		}
	}
	if len(vals) == 3 && vals[0].kind == tkNumber && vals[1].kind == tkDelim && vals[2].kind == tkNumber {
		return mediaValue{kind: mvRatio, num: int(vals[0].num), den: int(vals[2].num)}, true
	}
	return mediaValue{kind: mvList}, true
}

// singleMediaValue converts a one-token media feature value.
func singleMediaValue(v token) (mediaValue, bool) {
	switch v.kind {
	case tkNumber:
		return mediaValue{kind: mvNumber, n: v.num}, true
	case tkPercentage:
		return mediaValue{kind: mvNumber, n: v.num, unit: "%"}, true
	case tkDimension:
		return mediaValue{kind: mvNumber, n: v.num, unit: v.unit}, mediaUnits[v.unit]
	case tkIdent:
		return mediaValue{kind: mvIdent, ident: v.value}, mediaKeywords[v.value]
	case tkString, tkBadString:
		return mediaValue{kind: mvString}, true
	default:
		return mediaValue{}, false
	}
}

func evalMediaList(qs []mediaQuery, o Options) bool {
	if len(qs) == 0 {
		return true
	}
	for _, q := range qs {
		if q.invalid {
			continue
		}
		m := q.typ == "" || q.typ == kwAll || q.typ == mediaType(o)
		for _, e := range q.exprs {
			if !m {
				break
			}
			m = evalMediaExpr(e, o)
		}
		if m != q.not {
			return true
		}
	}
	return false
}

// mediaPx converts a length value to whole CSS px. A number that is not a
// length compares as minus infinity (measured). q never gets here: QtWebKit
// did not know it, so mediaUnits rejects it.
func mediaPx(v mediaValue) float64 {
	f, ok := AbsoluteUnitPx(v.unit)
	switch {
	case ok:
	case v.unit == "em":
		f = 16
	case v.unit == "ex":
		f = 8
	default:
		return math.Inf(-1)
	}
	return math.Trunc(v.n * f)
}

// compareMedia applies the min-/max- prefix of a feature.
func compareMedia(prefix string, have, want float64) bool {
	switch prefix {
	case "min-":
		return have >= want
	case "max-":
		return have <= want
	}
	return have == want
}

// splitMediaPrefix splits a feature name into its min-/max- prefix and
// the feature, keeping a -webkit- vendor prefix on the feature. Both
// prefixes are tried in turn on what remains, as WebKit did, so
// "min-max-width" is a max-width.
func splitMediaPrefix(feature string) (name, prefix string) {
	name = feature
	for _, p := range []string{"min-", "max-"} {
		if strings.HasPrefix(name, p) {
			name, prefix = name[len(p):], p
		} else if strings.HasPrefix(name, "-webkit-"+p) {
			name, prefix = "-webkit-"+name[len("-webkit-"+p):], p
		}
	}
	return name, prefix
}

func evalMediaExpr(e mediaExpr, o Options) bool {
	name, prefix := splitMediaPrefix(e.feature)
	v := e.val
	switch name {
	case propWidth, propHeight, "device-width", "device-height":
		return evalMediaLength(prefix, mediaSize(name, o), v)
	case "aspect-ratio", "device-aspect-ratio":
		return evalMediaRatio(prefix, name, o, v)
	case "orientation":
		return evalOrientation(prefix, math.Trunc(o.ViewportWidth), math.Trunc(o.ViewportHeight), v)
	case propColor, "monochrome", "grid":
		have := 0.0
		if name == propColor {
			have = 8
		}
		return evalMediaInteger(prefix, have, v)
	case "-webkit-device-pixel-ratio":
		return evalPixelRatio(prefix, o.DevicePixelRatio, v)
	case "-webkit-transform-2d", "-webkit-transition", "-webkit-animation":
		return prefix == "" && v.kind == mvNone
	}
	// Unknown features, including -webkit-transform-3d, resolution,
	// color-index, scan, hover and pointer.
	return false
}

// mediaSize returns the viewport or device dimension named by a length
// feature, truncated to whole px.
func mediaSize(name string, o Options) float64 {
	switch name {
	case propWidth:
		return math.Trunc(o.ViewportWidth)
	case propHeight:
		return math.Trunc(o.ViewportHeight)
	case "device-width":
		return math.Trunc(o.DeviceWidth)
	case "device-height":
		return math.Trunc(o.DeviceHeight)
	}
	return 0
}

// evalMediaLength evaluates width, height, device-width and device-height.
func evalMediaLength(prefix string, have float64, v mediaValue) bool {
	switch v.kind {
	case mvNone:
		return have != 0
	case mvNumber:
		return compareMedia(prefix, have, mediaPx(v))
	default:
		return false
	}
}

// evalMediaRatio evaluates aspect-ratio and device-aspect-ratio.
func evalMediaRatio(prefix, name string, o Options, v mediaValue) bool {
	w, h := math.Trunc(o.ViewportWidth), math.Trunc(o.ViewportHeight)
	if name == "device-aspect-ratio" {
		w, h = math.Trunc(o.DeviceWidth), math.Trunc(o.DeviceHeight)
	}
	switch v.kind {
	case mvNone:
		return true
	case mvRatio:
		if v.den == 0 {
			return false
		}
		return compareMedia(prefix, w*float64(v.den), h*float64(v.num))
	default:
		return false
	}
}

// evalOrientation evaluates orientation against a w by h viewport.
func evalOrientation(prefix string, w, h float64, v mediaValue) bool {
	if prefix != "" || v.kind != mvIdent {
		return false
	}
	return v.ident == "portrait" && h >= w || v.ident == "landscape" && h < w
}

// evalMediaInteger evaluates color, monochrome and grid, whose value is
// have.
func evalMediaInteger(prefix string, have float64, v mediaValue) bool {
	switch v.kind {
	case mvNone:
		return have != 0
	case mvNumber:
		return v.unit == "" && compareMedia(prefix, have, math.Trunc(v.n))
	default:
		return false
	}
}

// evalPixelRatio evaluates -webkit-device-pixel-ratio; a ratio of 0 means 1.
func evalPixelRatio(prefix string, dpr float64, v mediaValue) bool {
	if dpr == 0 {
		dpr = 1
	}
	switch v.kind {
	case mvNone:
		return true
	case mvNumber:
		return v.unit == "" && compareMedia(prefix, dpr, v.n)
	default:
		return false
	}
}
