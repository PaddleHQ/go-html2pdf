package css

import (
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/PaddleHQ/go-html2pdf/internal/ascii"
)

// tokKind is the type of a CSS token, as in CSS Syntax Level 3, section 4.
type tokKind uint8

// The token kinds.
const (
	tkEOF tokKind = iota
	tkWhitespace
	tkIdent
	tkFunction // an identifier directly followed by "("
	tkAtKeyword
	tkHash
	tkString
	tkBadString // a string ended by a newline
	tkURL       // an unquoted url(...)
	tkBadURL
	tkNumber
	tkPercentage
	tkDimension
	tkDelim
	tkColon
	tkSemicolon
	tkComma
	tkOpenParen
	tkCloseParen
	tkOpenSquare
	tkCloseSquare
	tkOpenCurly
	tkCloseCurly
	tkCDO // <!--
	tkCDC // -->
)

// token is a CSS token.
type token struct {
	kind tokKind
	raw  string // the source text of the token
	// value is the decoded name of an identifier, function, at-keyword or
	// hash, the content of a string or URL, or the character of a delim.
	value string
	num   float64 // the value of a number, percentage or dimension
	unit  string  // the decoded unit of a dimension
}

// punctuation maps the single-byte punctuation tokens to their kind; other
// bytes map to tkEOF.
var punctuation = [256]tokKind{
	':': tkColon, ';': tkSemicolon, ',': tkComma, '(': tkOpenParen, ')': tkCloseParen,
	'[': tkOpenSquare, ']': tkCloseSquare, '{': tkOpenCurly, '}': tkCloseCurly,
}

// newlines maps the newline forms CSS Syntax §3.3 preprocesses away to LF.
var newlines = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\f", "\n")

// normalizeNewlines turns CR LF, CR and FF into LF, so that the tokenizer,
// which sees one byte per newline, never splits a CR LF.
func normalizeNewlines(s string) string {
	if !strings.ContainsAny(s, "\r\f") {
		return s
	}
	return newlines.Replace(s)
}

// nextToken returns the token starting at s[i], after any comments, and the
// index just past it. At the end of s it returns a tkEOF token.
func nextToken(s string, i int) (t token, next int) {
	i = skipComments(s, i)
	if i >= len(s) {
		return token{kind: tkEOF}, len(s)
	}
	t, j := consumeToken(s, i)
	t.raw = s[i:j]
	return t, j
}

// skipComments returns the index of the first byte at or after s[i] that is
// not inside a comment.
func skipComments(s string, i int) int {
	for strings.HasPrefix(s[i:], "/*") {
		e := strings.Index(s[i+2:], "*/")
		if e < 0 {
			return len(s)
		}
		i += e + 4
	}
	return i
}

func consumeToken(s string, i int) (t token, next int) {
	c := s[i]
	if k := punctuation[c]; k != tkEOF {
		return token{kind: k}, i + 1
	}
	switch {
	case ascii.IsSpace(c):
		return token{kind: tkWhitespace}, spaceEnd(s, i)
	case isQuote(c):
		return consumeString(s, i)
	case startsNumber(s, i):
		return consumeNumeric(s, i)
	case strings.HasPrefix(s[i:], "-->"):
		return token{kind: tkCDC}, i + 3
	case startsIdent(s, i):
		return consumeIdentLike(s, i)
	}
	return consumeOther(s, i)
}

// consumeOther consumes a hash, an at-keyword, a CDO or a delim.
func consumeOther(s string, i int) (t token, next int) {
	switch c := s[i]; {
	case c == '#' && i+1 < len(s) && (isNameByte(s[i+1]) || validEscape(s, i+1)):
		v, j := consumeName(s, i+1)
		return token{kind: tkHash, value: v}, j
	case c == '@' && startsIdent(s, i+1):
		v, j := consumeName(s, i+1)
		return token{kind: tkAtKeyword, value: v}, j
	case strings.HasPrefix(s[i:], "<!--"):
		return token{kind: tkCDO}, i + 4
	}
	return token{kind: tkDelim, value: s[i : i+1]}, i + 1
}

// ScanString decodes the CSS string whose opening quote is at s[i],
// escapes included, and returns its value and the index just past it: past
// the closing quote, at the newline that ends a bad string, or at the end
// of s.
func ScanString(s string, i int) (value string, next int) {
	t, next := consumeString(s, i)
	return t.value, next
}

// consumeString consumes the string starting with the quote at s[i]. A
// newline ends it as a bad string, without being consumed.
func consumeString(s string, i int) (t token, next int) {
	q := s[i]
	var b strings.Builder
	for i++; i < len(s); {
		switch c := s[i]; {
		case c == q:
			return token{kind: tkString, value: b.String()}, i + 1
		case isNewline(c):
			return token{kind: tkBadString, value: b.String()}, i
		case c == '\\':
			i = stringEscape(&b, s, i)
		default:
			b.WriteByte(c)
			i++
		}
	}
	return token{kind: tkString, value: b.String()}, i
}

// stringEscape decodes the escape at s[i] inside a string into b and returns
// the index just past it. An escaped newline is a line continuation.
func stringEscape(b *strings.Builder, s string, i int) int {
	switch {
	case i+1 >= len(s):
		return i + 1
	case isNewline(s[i+1]):
		return i + 2
	}
	r, j := consumeEscape(s, i)
	b.WriteRune(r)
	return j
}

// consumeEscape decodes the escape starting with the backslash at s[i],
// returning the code point and the index just past it.
func consumeEscape(s string, i int) (r rune, next int) {
	i++
	if i >= len(s) {
		return utf8.RuneError, i
	}
	if ascii.IsHex(s[i]) {
		return hexEscape(s, i)
	}
	r, size := utf8.DecodeRuneInString(s[i:])
	return r, i + size
}

// consumeNumeric consumes a number, percentage or dimension.
func consumeNumeric(s string, i int) (t token, next int) {
	j := numberEnd(s, i)
	n, _ := strconv.ParseFloat(s[i:j], 64) // a range error still yields ±Inf
	switch {
	case startsIdent(s, j):
		unit, k := consumeName(s, j)
		return token{kind: tkDimension, num: n, unit: unit}, k
	case j < len(s) && s[j] == '%':
		return token{kind: tkPercentage, num: n}, j + 1
	}
	return token{kind: tkNumber, num: n}, j
}

// numberEnd returns the index just past the number starting at s[i].
func numberEnd(s string, i int) int {
	if s[i] == '+' || s[i] == '-' {
		i++
	}
	i = digitsEnd(s, i)
	if i+1 < len(s) && s[i] == '.' && ascii.IsDigit(s[i+1]) {
		i = digitsEnd(s, i+1)
	}
	return exponentEnd(s, i)
}

// exponentEnd returns the index just past the exponent at s[i], or i if
// there is none.
func exponentEnd(s string, i int) int {
	if i+1 >= len(s) || s[i]|0x20 != 'e' {
		return i
	}
	k := i + 1
	if s[k] == '+' || s[k] == '-' {
		k++
	}
	if k < len(s) && ascii.IsDigit(s[k]) {
		return digitsEnd(s, k)
	}
	return i
}

func digitsEnd(s string, i int) int {
	for i < len(s) && ascii.IsDigit(s[i]) {
		i++
	}
	return i
}

func spaceEnd(s string, i int) int {
	for i < len(s) && ascii.IsSpace(s[i]) {
		i++
	}
	return i
}

// consumeIdentLike consumes an identifier, a function or a url(...).
func consumeIdentLike(s string, i int) (t token, next int) {
	name, j := consumeName(s, i)
	if j >= len(s) || s[j] != '(' {
		return token{kind: tkIdent, value: name}, j
	}
	if strings.EqualFold(name, "url") {
		if k := spaceEnd(s, j+1); k >= len(s) || !isQuote(s[k]) {
			return consumeURL(s, j+1)
		}
	}
	return token{kind: tkFunction, value: name}, j + 1
}

// consumeURL consumes the rest of an unquoted url(, whose content starts at
// s[i].
func consumeURL(s string, i int) (t token, next int) {
	i = spaceEnd(s, i)
	start := i
	var b strings.Builder
	for i < len(s) {
		c := s[i]
		switch {
		case c == ')':
			return token{kind: tkURL, value: b.String()}, i + 1
		case ascii.IsSpace(c):
			return urlAfterSpace(s, start, i, b.String())
		case isQuote(c) || c == '(' || nonPrintable(c):
			return badURL(s, start, i)
		case c == '\\':
			if !validEscape(s, i) {
				return badURL(s, start, i)
			}
			var r rune
			r, i = consumeEscape(s, i)
			b.WriteRune(r)
			continue
		default:
			b.WriteByte(c)
		}
		i++
	}
	return token{kind: tkURL, value: b.String()}, i
}

// urlAfterSpace ends a URL at the white space at s[i]: only a ")" or the end
// of input may follow it.
func urlAfterSpace(s string, start, i int, value string) (t token, next int) {
	j := spaceEnd(s, i)
	if j >= len(s) {
		return token{kind: tkURL, value: value}, j
	}
	if s[j] == ')' {
		return token{kind: tkURL, value: value}, j + 1
	}
	return badURL(s, start, j)
}

// badURL consumes the remnants of a bad URL whose content starts at
// s[start], from s[i] up to and including the next unescaped ")". Its value
// is the trimmed, unescaped content, so a URL with spaces still resolves.
func badURL(s string, start, i int) (t token, next int) {
	for i < len(s) && s[i] != ')' {
		if validEscape(s, i) {
			_, i = consumeEscape(s, i)
			continue
		}
		i++
	}
	t = token{kind: tkBadURL, value: unescape(strings.TrimSpace(s[start:i]))}
	return t, min(i+1, len(s))
}

// consumeName consumes the name starting at s[i], returning it decoded.
func consumeName(s string, i int) (name string, next int) {
	j := i
	for j < len(s) {
		switch {
		case isNameByte(s[j]):
			j++
		case validEscape(s, j):
			_, j = consumeEscape(s, j)
		default:
			return unescape(s[i:j]), j
		}
	}
	return unescape(s[i:j]), j
}

// startsIdent reports whether an identifier starts at s[i].
func startsIdent(s string, i int) bool {
	if i >= len(s) {
		return false
	}
	switch c := s[i]; c {
	case '-':
		return i+1 < len(s) && (isNameStart(s[i+1]) || s[i+1] == '-' || validEscape(s, i+1))
	case '\\':
		return validEscape(s, i)
	}
	return isNameStart(s[i])
}

// startsNumber reports whether a number starts at s[i].
func startsNumber(s string, i int) bool {
	if s[i] == '+' || s[i] == '-' {
		i++
	}
	if i < len(s) && s[i] == '.' {
		i++
	}
	return i < len(s) && ascii.IsDigit(s[i])
}

// validEscape reports whether s[i] starts an escape: a backslash not
// followed by a newline.
func validEscape(s string, i int) bool {
	return i < len(s) && s[i] == '\\' && (i+1 >= len(s) || !isNewline(s[i+1]))
}

func isNameStart(c byte) bool { return c|0x20 >= 'a' && c|0x20 <= 'z' || c == '_' || c >= 0x80 }

func isNameByte(c byte) bool { return isNameStart(c) || ascii.IsDigit(c) || c == '-' }

func isNewline(c byte) bool { return c == '\n' || c == '\r' || c == '\f' }

func nonPrintable(c byte) bool { return c <= 0x08 || c == 0x0B || c >= 0x0E && c <= 0x1F || c == 0x7F }

// closerOf returns the kind of token that closes a block opened by a token
// of kind k, or tkEOF if k opens no block.
func closerOf(k tokKind) tokKind {
	switch k {
	case tkOpenParen, tkFunction:
		return tkCloseParen
	case tkOpenSquare:
		return tkCloseSquare
	case tkOpenCurly:
		return tkCloseCurly
	default:
		return tkEOF
	}
}

// skipBlock returns the index just past the token of kind closer that ends
// the block whose content starts at s[i], or len(s). Nested blocks are
// skipped whole, each ended only by its own closer.
func skipBlock(s string, i int, closer tokKind) int {
	end, _ := blockEnd(s, i, closer)
	return end
}

// blockEnd is skipBlock that also reports whether the block was closed
// before the end of s.
func blockEnd(s string, i int, closer tokKind) (end int, closed bool) {
	open := []tokKind{closer}
	for {
		t, j := nextToken(s, i)
		switch {
		case t.kind == tkEOF:
			return j, false
		case t.kind == open[len(open)-1]:
			open = open[:len(open)-1]
			if len(open) == 0 {
				return j, true
			}
		default:
			if c := closerOf(t.kind); c != tkEOF {
				open = append(open, c)
			}
		}
		i = j
	}
}
