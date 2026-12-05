package layout

import "unicode"

// extends reports whether r extends the grapheme cluster before it
// whatever that is: a combining mark (which includes the variation
// selectors), an emoji skin-tone modifier or an emoji tag character.
func extends(r rune) bool {
	return unicode.In(r, unicode.Mn, unicode.Me, unicode.Mc) ||
		r >= 0x1F3FB && r <= 0x1F3FF || r >= 0xE0020 && r <= 0xE007F
}

// isRegionalIndicator reports whether r is one of the letters that pair up
// into a flag.
func isRegionalIndicator(r rune) bool { return r >= 0x1F1E6 && r <= 0x1F1FF }

// hangulType is the Hangul syllable type of a rune.
type hangulType uint8

const (
	hangulNone hangulType = iota
	hangulL               // leading consonant jamo
	hangulV               // vowel jamo
	hangulT               // trailing consonant jamo
	hangulLV              // precomposed syllable without a trailing consonant
	hangulLVT             // precomposed syllable with one
)

// hangulJamo lists the ranges of the conjoining jamo by type.
var hangulJamo = []struct {
	lo, hi rune
	t      hangulType
}{
	{0x1100, 0x115F, hangulL},
	{0xA960, 0xA97C, hangulL},
	{0x1160, 0x11A7, hangulV},
	{0xD7B0, 0xD7C6, hangulV},
	{0x11A8, 0x11FF, hangulT},
	{0xD7CB, 0xD7FB, hangulT},
}

func hangulOf(r rune) hangulType {
	if r >= 0xAC00 && r <= 0xD7A3 {
		if (r-0xAC00)%28 == 0 {
			return hangulLV
		}
		return hangulLVT
	}
	for _, j := range hangulJamo {
		if r >= j.lo && r <= j.hi {
			return j.t
		}
	}
	return hangulNone
}

// hangulJoins reports whether r continues the Hangul syllable of prev
// (UAX #29 rules GB6 to GB8).
func hangulJoins(prev, r rune) bool {
	p, n := hangulOf(prev), hangulOf(r)
	switch p {
	case hangulL:
		return n == hangulL || n == hangulV || n == hangulLV || n == hangulLVT
	case hangulLV, hangulV:
		return n == hangulV || n == hangulT
	case hangulLVT, hangulT:
		return n == hangulT
	case hangulNone:
	}
	return false
}
