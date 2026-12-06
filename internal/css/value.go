package css

import (
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/PaddleHQ/go-html2pdf/internal/ascii"
)

func isQuote(c byte) bool { return c == '"' || c == '\'' }

// hexDigit returns the value of the hex digit c (see ascii.IsHex).
func hexDigit(c byte) int {
	if ascii.IsDigit(c) {
		return int(c - '0')
	}
	return int(c|0x20-'a') + 10
}

func hasPrefixFold(s, prefix string) bool {
	return len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix)
}

// ScanNumber reads the CSS <number> that starts at s[i]: an optional sign,
// digits with an optional fraction (".5" but not "1."), and an optional
// exponent that needs a digit, so "1em" is 1 followed by the unit em. It
// returns the value and the index just past the number; ok is false if no
// number starts at s[i] or it overflows.
func ScanNumber(s string, i int) (v float64, next int, ok bool) {
	if i >= len(s) || !startsNumber(s, i) {
		return 0, i, false
	}
	j := numberEnd(s, i)
	v, err := strconv.ParseFloat(s[i:j], 64)
	if err != nil {
		return 0, i, false
	}
	return v, j, true
}

// SplitDimension splits s, a number directly followed by an optional unit
// or "%", into the number and the rest of s as written. ok is false if s
// does not start with a number.
func SplitDimension(s string) (v float64, unit string, ok bool) {
	v, j, ok := ScanNumber(s, 0)
	if !ok {
		return 0, "", false
	}
	return v, s[j:], true
}

// AbsoluteUnitPx returns the size in CSS px of one unit of the absolute
// length unit (px, pt, pc, in, cm, mm or q, lower-case); ok is false for
// any other unit.
func AbsoluteUnitPx(unit string) (px float64, ok bool) {
	switch unit {
	case "px":
		return 1, true
	case "pt":
		return 96.0 / 72, true
	case "pc":
		return 16, true
	case "in":
		return 96, true
	case "cm":
		return 96 / 2.54, true
	case "mm":
		return 96 / 25.4, true
	case "q":
		return 96 / 101.6, true
	}
	return 0, false
}

// unescape decodes CSS backslash escapes.
func unescape(s string) string {
	if strings.IndexByte(s, '\\') < 0 {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		c := s[i]
		if c != '\\' {
			b.WriteByte(c)
			i++
			continue
		}
		i++
		if i >= len(s) {
			break
		}
		switch {
		case ascii.IsHex(s[i]):
			var r rune
			r, i = hexEscape(s, i)
			b.WriteRune(r)
		case s[i] == '\n':
			i++ // line continuation
		default:
			b.WriteByte(s[i])
			i++
		}
	}
	return b.String()
}

// hexEscape decodes the hex digits of an escape starting at s[i] (at most
// six, and one white space character after them), returning the code
// point, or U+FFFD for zero, a surrogate or one out of range, and the
// index just past the escape.
func hexEscape(s string, i int) (r rune, next int) {
	n, j := 0, i
	for j < len(s) && j < i+6 && ascii.IsHex(s[j]) {
		n = n*16 + hexDigit(s[j])
		j++
	}
	if j < len(s) && ascii.IsSpace(s[j]) {
		j++
	}
	if n == 0 || n > utf8.MaxRune || n >= 0xD800 && n <= 0xDFFF {
		n = utf8.RuneError
	}
	return rune(n), j
}

// stripComments removes the comments from s, leaving every token, strings
// and url() included, as written.
func stripComments(s string) string {
	if !strings.Contains(s, "/*") {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	prev := ""
	for i := 0; ; {
		t, j := nextToken(s, i)
		if t.kind == tkEOF {
			return b.String()
		}
		if j-len(t.raw) > i && merges(prev, t.raw) {
			b.WriteByte(' ') // the comment kept "12px/**/serif" two tokens
		}
		b.WriteString(t.raw)
		prev, i = t.raw, j
	}
}

// merges reports whether a and b, written next to each other, tokenize as
// something other than a followed by b.
func merges(a, b string) bool {
	if a == "" {
		return false
	}
	_, n := nextToken(a+b, 0)
	return n != len(a)
}

// ResolveURL resolves ref against base. Fragment-only, empty and data:
// references, and anything that fails to parse, are returned unchanged
// (trimmed): a fragment-only url() refers to the current document, and the
// scheme of data: is case-insensitive like any other.
func ResolveURL(base, ref string) string {
	ref = strings.TrimSpace(ref)
	if base == "" || ref == "" || ref[0] == '#' || hasPrefixFold(ref, "data:") {
		return ref
	}
	b, err := url.Parse(base)
	if err != nil {
		return ref
	}
	r, err := url.Parse(ref)
	if err != nil {
		return ref
	}
	return b.ResolveReference(r).String()
}

// CutURL reads the url() at the start of s, quoted or not, returning its
// unescaped reference and the rest of s, trimmed. ok is false, with rest s,
// if s does not start with a well-formed url().
func CutURL(s string) (ref, rest string, ok bool) {
	t, j := nextNonSpace(s, 0)
	switch {
	case t.kind == tkURL:
		return t.value, strings.TrimSpace(s[j:]), true
	case t.kind == tkFunction && strings.EqualFold(t.value, "url"):
		arg, k := nextNonSpace(s, j)
		if arg.kind != tkString {
			return "", s, false
		}
		end, k := nextNonSpace(s, k)
		if end.kind != tkCloseParen && end.kind != tkEOF {
			return "", s, false
		}
		return arg.value, strings.TrimSpace(s[k:]), true
	default:
		return "", s, false
	}
}

// writeQuoted writes s as a double-quoted CSS string.
func writeQuoted(b *strings.Builder, s string) {
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '"', '\\':
			b.WriteByte('\\')
			b.WriteByte(c)
		case '\n':
			b.WriteString(`\a `)
		case '\r':
			b.WriteString(`\d `)
		case '\f':
			b.WriteString(`\c `)
		default:
			b.WriteByte(c)
		}
	}
	b.WriteByte('"')
}

// normValue canonicalizes a declaration value: comments are dropped, white
// space is trimmed and collapsed, every other token is lower-cased except
// custom property names (var(--Name) is case-sensitive), strings are
// re-quoted with double quotes (escapes decoded), and url() tokens are
// rewritten to url("ABSOLUTE").
func normValue(v, base string) string {
	var w normWriter
	w.b.Grow(len(v))
	for i := 0; ; {
		t, j := nextToken(v, i)
		switch t.kind {
		case tkEOF:
			return w.b.String()
		case tkWhitespace:
			w.space = true
		case tkString, tkBadString:
			w.sep()
			writeQuoted(&w.b, t.value)
		case tkURL, tkBadURL:
			w.url(t.value, base)
		case tkFunction:
			j = w.function(v, t, j, base)
		case tkIdent:
			w.sep()
			if IsCustomProp(t.value) {
				w.b.WriteString(t.raw)
			} else {
				w.writeLower(t.raw)
			}
		default:
			w.sep()
			w.writeLower(t.raw)
		}
		i = j
	}
}

// normWriter accumulates a normalized value, collapsing white space
// between tokens to one space.
type normWriter struct {
	b     strings.Builder
	space bool // white space is pending
}

// sep writes a pending space, unless at the start.
func (w *normWriter) sep() {
	if w.space && w.b.Len() > 0 {
		w.b.WriteByte(' ')
	}
	w.space = false
}

// writeLower writes the source text of a token lower-cased, leaving the
// character after a backslash as written.
func (w *normWriter) writeLower(raw string) {
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c == '\\' && i+1 < len(raw) {
			w.b.WriteByte(c)
			i++
			w.b.WriteByte(raw[i])
			continue
		}
		w.b.WriteByte(ascii.LowerByte(c))
	}
}

// url writes an unescaped, unresolved URL as url("ABSOLUTE").
func (w *normWriter) url(u, base string) {
	w.sep()
	w.b.WriteString("url(")
	writeQuoted(&w.b, strings.ReplaceAll(ResolveURL(base, u), `"`, "%22"))
	w.b.WriteByte(')')
}

// function writes the function token t, whose arguments start at v[i], and
// returns the index to continue from. A url() with a quoted argument is
// written as a URL, skipping anything else up to its closing parenthesis.
func (w *normWriter) function(v string, t token, i int, base string) int {
	if strings.EqualFold(t.value, "url") {
		if s, j := nextToken(v, spaceEnd(v, i)); s.kind == tkString || s.kind == tkBadString {
			w.url(s.value, base)
			return skipBlock(v, j, tkCloseParen)
		}
	}
	w.sep()
	w.writeLower(t.raw)
	return i
}

// tokens splits a normalized value into its top-level space-separated
// fields, keeping strings and blocks intact. With slash set, a top-level '/'
// also separates fields and is a field of its own.
func tokens(v string, slash bool) []string {
	var out []string
	start := -1
	for i := 0; ; {
		t, j := nextToken(v, i)
		at := j - len(t.raw)
		sep := fieldSep(t, slash)
		switch {
		case sep && start >= 0:
			out = append(out, v[start:at])
			start = -1
		case !sep && start < 0:
			start = at
		}
		if t.kind == tkEOF {
			return out
		}
		if sep && t.kind == tkDelim {
			out = append(out, "/")
		}
		i = skipBlockAt(v, t, j)
	}
}

// fieldSep reports whether t ends a field: white space, the end of input,
// or with slash a '/'.
func fieldSep(t token, slash bool) bool {
	return t.kind == tkWhitespace || t.kind == tkEOF || slash && t.kind == tkDelim && t.value == "/"
}

// skipBlockAt returns the index just past token t, which ends at v[j]: if t
// opens a block, just past the whole block.
func skipBlockAt(v string, t token, j int) int {
	if c := closerOf(t.kind); c != tkEOF {
		return skipBlock(v, j, c)
	}
	return j
}

func fields(v string) []string { return tokens(v, false) }

// splitTop splits s on the one-byte token sep (such as ',' or '/') where it
// is not inside a block or a string. Parts are trimmed.
func splitTop(s string, sep byte) []string {
	var out []string
	start := 0
	for i := 0; ; {
		t, j := nextToken(s, i)
		switch {
		case t.kind == tkEOF:
			return append(out, strings.TrimSpace(s[start:]))
		case len(t.raw) == 1 && t.raw[0] == sep && closerOf(t.kind) == tkEOF:
			out = append(out, strings.TrimSpace(s[start:j-1]))
			start = j
		}
		i = skipBlockAt(s, t, j)
	}
}

// firstToken returns the first token of f and whether it is all of f, a
// block it opens included.
func firstToken(f string) (t token, whole bool) {
	t, j := nextToken(f, 0)
	return t, skipBlockAt(f, t, j) == len(f)
}

// isLength reports whether a field is a number, a length in a unit the
// layout knows, a percentage or a calc() expression.
func isLength(f string) bool {
	t, whole := firstToken(f)
	switch t.kind {
	case tkNumber, tkPercentage:
		return whole
	case tkDimension:
		return whole && lengthUnits.Has(ascii.ToLower(t.unit))
	default:
		return isMathFunction(f) && knownUnits(f)
	}
}

// lengthUnits lists the length units the layout resolves.
// __qem is an em that QtWebKit marks quirky; its user-agent sheet gives
// it to the margins quirks mode drops at the edges of a body or cell.
var lengthUnits = ascii.Words("px em rem ex ch vw vh vmin vmax pt pc in cm mm q __qem")

// knownUnits reports whether every dimension in v, at any depth, has a
// length unit the layout knows.
func knownUnits(v string) bool {
	for i := 0; ; {
		t, j := nextToken(v, i)
		switch {
		case t.kind == tkEOF:
			return true
		case t.kind == tkDimension && !lengthUnits.Has(ascii.ToLower(t.unit)):
			return false
		}
		i = j
	}
}

// isMathFunction reports whether f is a calc(), min(), max() or clamp()
// expression.
func isMathFunction(f string) bool {
	switch funcName(f) {
	case "calc", "-webkit-calc", "min", "max", "clamp":
		return true
	}
	return false
}

// funcName returns the lower-cased name of the function that makes up the
// whole of f, or "".
func funcName(f string) string {
	if t, whole := firstToken(f); t.kind == tkFunction && whole {
		return ascii.ToLower(t.value)
	}
	return ""
}

func isWide(v string) bool {
	return v == "inherit" || v == "initial" || v == "unset" || v == "revert"
}
