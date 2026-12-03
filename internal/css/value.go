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

// hexDigit returns the value of the hex digit c (see isHex).
func hexDigit(c byte) int {
	if isDigit(c) {
		return int(c - '0')
	}
	return int(c|0x20-'a') + 10
}

// isNameChar reports whether c can appear in a CSS identifier (escapes are
// handled separately).
func isNameChar(c byte) bool {
	return c|0x20 >= 'a' && c|0x20 <= 'z' || isDigit(c) || c == '-' || c == '_' || c >= 0x80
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

func hasPrefixFold(s, prefix string) bool {
	return len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix)
}

// skipString returns the index just past the string starting at s[i] (a
// quote). An unterminated string ends at a newline or at the end of input.
func skipString(s string, i int) int {
	q := s[i]
	i++
	for i < len(s) {
		switch s[i] {
		case q:
			return i + 1
		case '\\':
			i += 2
			continue
		case '\n':
			return i
		}
		i++
	}
	return len(s)
}

// skipQuoted returns the index just past the string or backslash escape
// starting at s[i], and false if s[i] starts neither.
func skipQuoted(s string, i int) (int, bool) {
	switch s[i] {
	case '"', '\'':
		return skipString(s, i), true
	case '\\':
		return i + 2, true
	}
	return i, false
}

// stringContent strips the quotes from a string token.
func stringContent(tok string) string {
	if len(tok) >= 2 && tok[len(tok)-1] == tok[0] {
		return tok[1 : len(tok)-1]
	}
	return tok[1:]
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

// stripComments removes /* */ comments that are not inside strings or
// unquoted url() tokens.
func stripComments(s string) string {
	if !strings.Contains(s, "/*") {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case isQuote(c):
			j := skipString(s, i)
			b.WriteString(s[i:j])
			i = j
		case strings.HasPrefix(s[i:], "/*"):
			e := strings.Index(s[i+2:], "*/")
			if e < 0 {
				return b.String()
			}
			i += e + 4
		case c == '\\' && i+1 < len(s):
			b.WriteString(s[i : i+2])
			i += 2
		case startsURL(s, i):
			j := unquotedURLEnd(s, i)
			b.WriteString(s[i:j])
			i = j
		default:
			b.WriteByte(c)
			i++
		}
	}
	return b.String()
}

func isQuote(c byte) bool { return c == '"' || c == '\'' }

// startsURL reports whether a url( token, in any case, starts at s[i].
func startsURL(s string, i int) bool {
	return s[i]|0x20 == 'u' && hasPrefixFold(s[i:], "url(")
}

// unquotedURLEnd returns the index just past the unquoted url( token
// starting at s[i], so that stripComments copies it whole; for a quoted
// URL it returns the index of the quote.
func unquotedURLEnd(s string, i int) int {
	j := i + 4
	for j < len(s) && isSpace(s[j]) {
		j++
	}
	if j < len(s) && !isQuote(s[j]) {
		if e := urlEnd(s, j); e >= 0 {
			return e + 1
		}
		return len(s)
	}
	return j
}

// parseURLToken parses the url(...) token starting at v[i], returning the
// index just past it and the unescaped, unresolved URL.
func parseURLToken(v string, i int) (end int, u string) {
	k := i + 4
	for k < len(v) && isSpace(v[k]) {
		k++
	}
	if k < len(v) && (v[k] == '"' || v[k] == '\'') {
		j := skipString(v, k)
		u = unescape(stringContent(v[k:j]))
		if e := strings.IndexByte(v[j:], ')'); e >= 0 {
			return j + e + 1, u
		}
		return len(v), u
	}
	e := urlEnd(v, k)
	if e < 0 {
		return len(v), unescape(strings.TrimSpace(v[k:]))
	}
	return e + 1, unescape(strings.TrimSpace(v[k:e]))
}

// urlEnd returns the index of the unescaped ')' ending an unquoted url()
// whose content starts at s[i], or -1.
func urlEnd(s string, i int) int {
	for ; i < len(s); i++ {
		switch s[i] {
		case ')':
			return i
		case '\\':
			i++
		}
	}
	return -1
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

// normValue canonicalises a declaration value: whitespace is trimmed and
// collapsed, everything outside strings and url() is lower-cased, strings
// are re-quoted with double quotes (escapes decoded), and url() tokens are
// rewritten to url("ABSOLUTE").
func normValue(v, base string) string {
	var w normWriter
	w.b.Grow(len(v))
	for i := 0; i < len(v); {
		switch normTokenAt(v, i) {
		case normSpace:
			w.space = true
			i++
		case normString:
			j := skipString(v, i)
			w.sep()
			writeQuoted(&w.b, unescape(stringContent(v[i:j])))
			i = j
		case normURL:
			i = w.url(v, i, base)
		case normEscape:
			w.sep()
			w.b.WriteString(v[i : i+2])
			i += 2
		case normCustomName:
			// Custom property names (var(--Name)) are case-sensitive.
			j := i + 2
			for j < len(v) && isNameChar(v[j]) {
				j++
			}
			w.sep()
			w.b.WriteString(v[i:j])
			i = j
		default:
			w.sep()
			w.b.WriteByte(lowerByte(v[i]))
			i++
		}
	}
	return w.b.String()
}

// What normValue finds at a position of a value.
const (
	normOther      = iota // any other byte, lower-cased
	normSpace             // white space
	normString            // a quoted string
	normURL               // a url( token
	normEscape            // a backslash escape
	normCustomName        // a custom property name, --*
)

// normTokenAt classifies the token starting at v[i] for normValue.
func normTokenAt(v string, i int) int {
	c := v[i]
	switch {
	case isSpace(c):
		return normSpace
	case isQuote(c):
		return normString
	case startsURL(v, i) && wordStart(v, i):
		return normURL
	case c == '\\' && i+1 < len(v):
		return normEscape
	case strings.HasPrefix(v[i:], "--") && wordStart(v, i):
		return normCustomName
	}
	return normOther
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

// url writes the url() token starting at v[i] as url("ABSOLUTE") and
// returns the index just past it.
func (w *normWriter) url(v string, i int, base string) int {
	j, u := parseURLToken(v, i)
	w.sep()
	w.b.WriteString("url(")
	writeQuoted(&w.b, strings.ReplaceAll(resolveURL(base, u), `"`, "%22"))
	w.b.WriteByte(')')
	return j
}

// wordStart reports whether v[i] is not preceded by an identifier
// character.
func wordStart(v string, i int) bool { return i == 0 || !isNameChar(v[i-1]) }

// lowerByte lower-cases an ASCII letter.
func lowerByte(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		return c + 0x20
	}
	return c
}

// tokens splits a normalised value on top-level spaces, keeping strings and
// parenthesised groups intact. With slash set, a top-level '/' becomes a
// token of its own.
func tokens(v string, slash bool) []string {
	// out stays a local slice appended to directly (not through a pointer
	// or helper) so that the compiler can grow it on the stack.
	var out []string
	depth, start := 0, -1
	for i := 0; i < len(v); {
		c := v[i]
		if j, skipped := skipQuoted(v, i); skipped {
			start = tokenStart(start, i)
			i = j
			continue
		}
		switch {
		case c == '(':
			depth++
		case c == ')':
			depth = max(depth-1, 0)
		case depth == 0 && isTokenSep(c, slash):
			if start >= 0 {
				out = append(out, v[start:i])
				start = -1
			}
			if c == '/' {
				out = append(out, "/")
			}
			i++
			continue
		}
		start = tokenStart(start, i)
		i++
	}
	if start >= 0 {
		out = append(out, v[start:])
	}
	return out
}

// tokenStart returns the start of the current token: start if a token is
// in progress (start >= 0), otherwise i.
func tokenStart(start, i int) int {
	if start < 0 {
		return i
	}
	return start
}

// isTokenSep reports whether c separates top-level tokens: white space,
// or with slash a '/', which is also a token of its own.
func isTokenSep(c byte, slash bool) bool {
	return isSpace(c) || slash && c == '/'
}

func fields(v string) []string { return tokens(v, false) }

// splitTop splits s on sep where it is not nested in (), [] or a string.
// Parts are trimmed.
func splitTop(s string, sep byte) []string {
	var out []string
	depth, start := 0, 0
	for i := 0; i < len(s); {
		if j, skipped := skipQuoted(s, i); skipped {
			i = j
			continue
		}
		switch c := s[i]; {
		case c == '(' || c == '[':
			depth++
		case c == ')' || c == ']':
			depth = max(depth-1, 0)
		case c == sep && depth == 0:
			out = append(out, strings.TrimSpace(s[start:i]))
			start = i + 1
		}
		i++
	}
	return append(out, strings.TrimSpace(s[min(start, len(s)):]))
}

// isLength reports whether a token looks like a number, dimension,
// percentage or calc() expression.
func isLength(f string) bool {
	if f == "" {
		return false
	}
	i := 0
	if f[0] == '+' || f[0] == '-' {
		i = 1
	}
	if i < len(f) && (isDigit(f[i]) || f[i] == '.' && i+1 < len(f) && isDigit(f[i+1])) {
		return true
	}
	return isMathFunction(f)
}

// isMathFunction reports whether f is a calc(), min(), max() or clamp()
// expression.
func isMathFunction(f string) bool {
	return strings.HasPrefix(f, "calc(") || strings.HasPrefix(f, "min(") ||
		strings.HasPrefix(f, "max(") || strings.HasPrefix(f, "clamp(")
}

func isWide(v string) bool {
	return v == "inherit" || v == "initial" || v == "unset" || v == "revert"
}
