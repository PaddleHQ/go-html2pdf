package bidi

import "testing"

func FuzzLevels(f *testing.F) {
	f.Add("abc אבג (123) " + rli + "x" + pdi + rlo + "y" + pdf + " سلام لا")
	f.Add("\xff\xed\xa0\x80" + fsi + lre)
	f.Fuzz(func(t *testing.T, s string) {
		// Bytes are widened rather than decoded so invalid runes survive.
		text := make([]rune, 0, len(s)/2+1)
		for i := 0; i+1 < len(s); i += 2 {
			r := rune(s[i])<<8 | rune(s[i+1])
			if r&0xF000 == 0xF000 {
				r = runePool[int(r&0xFFF)%len(runePool)]
			}
			text = append(text, r)
		}
		checkInvariants(t, text)
		checkInvariants(t, []rune(s))
	})
}
