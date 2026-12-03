package css

import (
	"net/url"
	"strings"
	"unicode/utf8"
)

func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f'
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func isHex(c byte) bool {
	return isDigit(c) || c|0x20 >= 'a' && c|0x20 <= 'f'
}

func isQuote(c byte) bool { return c == '"' || c == '\'' }

// hexDigit returns the value of the hex digit c (see isHex).
func hexDigit(c byte) int {
	if isDigit(c) {
		return int(c - '0')
	}
	return int(c|0x20-'a') + 10
}

// lower lower-cases ASCII letters only, leaving other bytes untouched.
func lower(s string) string {
	for i := 0; i < len(s); i++ {
		if c := s[i]; c >= 'A' && c <= 'Z' {
			b := []byte(s)
			for ; i < len(b); i++ {
				if c := b[i]; c >= 'A' && c <= 'Z' {
					b[i] = c + 0x20
				}
			}
			return string(b)
		}
	}
	return s
}

// lowerByte lower-cases an ASCII letter.
func lowerByte(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		return c + 0x20
	}
	return c
}

func hasPrefixFold(s, prefix string) bool {
	return len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix)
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
		case isHex(s[i]):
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
	for j < len(s) && j < i+6 && isHex(s[j]) {
		n = n*16 + hexDigit(s[j])
		j++
	}
	if j < len(s) && isSpace(s[j]) {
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
	for i := 0; ; {
		t, j := nextToken(s, i)
		if t.kind == tkEOF {
			return b.String()
		}
		b.WriteString(t.raw)
		i = j
	}
}

// resolveURL resolves ref against base. Fragment-only and data: references,
// and anything that fails to parse, are returned unchanged.
func resolveURL(base, ref string) string {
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
		default:
			b.WriteByte(c)
		}
	}
	b.WriteByte('"')
}

// normValue canonicalises a declaration value: comments are dropped, white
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

// normWriter accumulates a normalised value, collapsing white space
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
		w.b.WriteByte(lowerByte(c))
	}
}

// url writes an unescaped, unresolved URL as url("ABSOLUTE").
func (w *normWriter) url(u, base string) {
	w.sep()
	w.b.WriteString("url(")
	writeQuoted(&w.b, strings.ReplaceAll(resolveURL(base, u), `"`, "%22"))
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
