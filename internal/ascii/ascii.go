// Package ascii holds byte-level helpers for the ASCII syntax that HTML, CSS
// and SVG are defined over. Those specifications compare and case-fold ASCII
// only, so these helpers never touch bytes above 0x7F.
package ascii

import (
	"iter"
	"strings"
	"unicode/utf8"
)

// IsSpace reports whether c is ASCII whitespace as HTML and CSS define it:
// space, tab, line feed, form feed or carriage return.
func IsSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\f' || c == '\r'
}

// IsSpaceRune is IsSpace for the strings functions that take a rune
// predicate.
func IsSpaceRune(r rune) bool { return r < utf8.RuneSelf && IsSpace(byte(r)) }

// Fields returns the words of s separated by ASCII white space, as HTML
// splits class lists and CSS splits keyword lists.
func Fields(s string) iter.Seq[string] { return strings.FieldsFuncSeq(s, IsSpaceRune) }

// IsAllSpace reports whether s holds only IsSpace bytes; it is true for "".
func IsAllSpace(s string) bool {
	for i := range len(s) {
		if !IsSpace(s[i]) {
			return false
		}
	}
	return true
}

// IsDigit reports whether c is a decimal digit.
func IsDigit(c byte) bool { return c >= '0' && c <= '9' }

// IsHex reports whether c is a hexadecimal digit of either case.
func IsHex(c byte) bool { return IsDigit(c) || c|0x20 >= 'a' && c|0x20 <= 'f' }

// IsLetter reports whether c is an ASCII letter of either case.
func IsLetter(c byte) bool { return c|0x20 >= 'a' && c|0x20 <= 'z' }

// LowerByte lower-cases c if it is an upper-case ASCII letter.
func LowerByte(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		return c + 0x20
	}
	return c
}

// ToLower lower-cases the ASCII letters of s and leaves every other byte
// alone. It returns s itself, without allocating, when there is nothing to
// change.
func ToLower(s string) string {
	for i := range len(s) {
		if c := s[i]; c >= 'A' && c <= 'Z' {
			b := []byte(s)
			for j := i; j < len(b); j++ {
				b[j] = LowerByte(b[j])
			}
			return string(b)
		}
	}
	return s
}

// WordSet is a set of words, typically keywords or element names.
type WordSet map[string]struct{}

// Words returns the set of the whitespace-separated words in s.
func Words(s string) WordSet {
	m := WordSet{}
	for w := range strings.FieldsSeq(s) {
		m[w] = struct{}{}
	}
	return m
}

// Has reports whether w is in the set.
func (s WordSet) Has(w string) bool {
	_, ok := s[w]
	return ok
}
