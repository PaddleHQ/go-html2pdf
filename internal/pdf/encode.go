package pdf

import (
	"encoding/hex"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf16"
)

// maxNum bounds the numbers written: ISO 32000-1 Annex C, mandatory in
// PDF/A, limits integers to ±(2^31−1), and a large real without a fraction
// is written as an integer.
const maxNum = math.MaxInt32

// appendNum appends v in the most compact plain decimal form with at most
// prec decimals: no exponent, no trailing zeros and no negative zero. NaN
// is written as 0, and values beyond ±maxNum, infinities included, as
// ±maxNum.
func appendNum(b []byte, v float64, prec int) []byte {
	if math.IsNaN(v) {
		return append(b, '0')
	}
	v = min(max(v, -maxNum), maxNum)
	start := len(b)
	b = strconv.AppendFloat(b, v, 'f', prec, 64)
	if prec > 0 {
		for b[len(b)-1] == '0' {
			b = b[:len(b)-1]
		}
		if b[len(b)-1] == '.' {
			b = b[:len(b)-1]
		}
	}
	if string(b[start:]) == "-0" {
		b = append(b[:start], '0')
	}
	return b
}

func num(v float64) string { return string(appendNum(nil, v, 3)) }

// nums formats values separated by spaces.
func nums(vals ...float64) string { return string(appendNums(nil, vals...)) }

// appendNums appends values, with three decimals, separated by spaces.
func appendNums(b []byte, vals ...float64) []byte {
	for i, v := range vals {
		if i > 0 {
			b = append(b, ' ')
		}
		b = appendNum(b, v, 3)
	}
	return b
}

// literal returns b as a PDF literal string.
func literal(b []byte) string {
	out := make([]byte, 0, len(b)+2)
	out = append(out, '(')
	for _, c := range b {
		out = appendLiteralByte(out, c)
	}
	return string(append(out, ')'))
}

// appendLiteralByte appends c as it appears inside a PDF literal string.
func appendLiteralByte(b []byte, c byte) []byte {
	switch {
	case c == '(' || c == ')' || c == '\\':
		return append(b, '\\', c)
	case c < 32 || c > 126:
		return append(b, '\\', '0'+c>>6, '0'+c>>3&7, '0'+c&7)
	}
	return append(b, c)
}

const hexDigits = "0123456789ABCDEF"

// appendHex4 appends v as four upper-case hex digits.
func appendHex4(b []byte, v uint16) []byte {
	return append(b, hexDigits[v>>12], hexDigits[v>>8&15], hexDigits[v>>4&15], hexDigits[v&15])
}

// textString encodes s as a PDF text string: a literal when it is plain
// ASCII (where PDFDocEncoding and ASCII coincide), otherwise UTF-16BE with a
// byte order mark.
func textString(s string) string {
	if isPrintableASCII(s) {
		return literal([]byte(s))
	}
	return hexString(textBytes(s))
}

// hexString returns b as a PDF hexadecimal string.
func hexString(b []byte) string {
	return "<" + strings.ToUpper(hex.EncodeToString(b)) + ">"
}

// textBytes returns the bytes of s as a PDF text string: s itself when it
// is printable ASCII, otherwise UTF-16BE with a byte order mark.
func textBytes(s string) []byte {
	if isPrintableASCII(s) {
		return []byte(s)
	}
	units := utf16.Encode([]rune(s))
	b := make([]byte, 2, 2+2*len(units))
	b[0], b[1] = 0xFE, 0xFF
	for _, u := range units {
		b = append(b, byte(u>>8), byte(u))
	}
	return b
}

// isPrintableASCII reports whether s holds only printable ASCII, tabs and
// line breaks.
func isPrintableASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if c := s[i]; c > 126 || (c < 32 && c != '\n' && c != '\r' && c != '\t') {
			return false
		}
	}
	return true
}

// delimiters are the PDF delimiter characters (ISO 32000-1, 7.2.2).
const delimiters = "()<>[]{}/%"

// needsNameEscape reports whether c must be written as #xx in a name: white
// space, delimiters, '#' itself and bytes outside printable ASCII.
func needsNameEscape(c byte) bool {
	return c <= 32 || c > 126 || c == '#' || strings.IndexByte(delimiters, c) >= 0
}

// name returns s as a PDF name object, escaping irregular characters.
func name(s string) string {
	var sb strings.Builder
	sb.WriteByte('/')
	for i := 0; i < len(s); i++ {
		c := s[i]
		if needsNameEscape(c) {
			fmt.Fprintf(&sb, "#%02X", c)
		} else {
			sb.WriteByte(c)
		}
	}
	return sb.String()
}
