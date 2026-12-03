package css

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestUnicodeRange(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want [][2]rune
	}{
		{"U+0041", [][2]rune{{0x41, 0x41}}},
		{"u+0-7F", [][2]rune{{0, 0x7F}}},
		{"U+0100-024F, U+0259, U+1E00-1EFF", [][2]rune{{0x100, 0x24F}, {0x259, 0x259}, {0x1E00, 0x1EFF}}},
		{"U+4??", [][2]rune{{0x400, 0x4FF}}},
		{"U+??", [][2]rune{{0, 0xFF}}},
		{"U+1F6??", [][2]rune{{0x1F600, 0x1F6FF}}},
		{"U+abcd-ABCE", [][2]rune{{0xABCD, 0xABCE}}},
		{" U+20 ,U+10FFFF", [][2]rune{{0x20, 0x20}, {0x10FFFF, 0x10FFFF}}},
		{"U+10????", [][2]rune{{0x100000, 0x10FFFF}}},
		{"U+FFFF-10FFFFF", nil}, // seven digits
		{"U+0-110000", nil},     // beyond Unicode
		{"U+11????", nil},
		{"U+50-40", nil},   // reversed
		{"U+4?0", nil},     // digit after a wildcard
		{"U+4??-500", nil}, // wildcard in a range
		{"U+", nil},
		{"0041", nil},
		{"U+0041,", nil},
		{"U+GG", nil},
	} {
		assert.Equal(t, tc.want, parseUnicodeRange(tc.in), "parseUnicodeRange(%q)", tc.in)
	}
}

func TestFontFaceDescriptors(t *testing.T) {
	s := Parse(`
		@font-face { font-family: Lato; src: url(a.woff2) format("woff2"); font-weight: 300; unicode-range: U+0100-024F, U+0259 }
		@font-face { font-family: Lato; src: url(b.woff2); font-weight: 100 900; font-style: italic; UNICODE-RANGE: u+00?? }
		@font-face { font-family: Lato; src: url(c.woff2); font-weight: 900 200; unicode-range: U+zz }
		@font-face { font-family: Lato; src: url(d.woff2); font-weight: bold }
		@font-face { font-family: Lato; src: url(e.woff2); font-weight: 0 }
		@font-face { font-family: Lato; src: url(f.woff2); font-weight: nan }
		@font-face { font-family: Lato; src: url(g.woff2); font-weight: 0x1p9 }
		@font-face { font-family: "Lato (x)"; src: url("h).woff2") format("woff2"), url(i.woff) format(woff); font-weight: 450.6 }
	`, Options{})
	want := []FontFace{
		{Family: "Lato", Sources: []string{"a.woff2"}, MinWeight: 300, MaxWeight: 300, Ranges: [][2]rune{{0x100, 0x24F}, {0x259, 0x259}}},
		{Family: "Lato", Sources: []string{"b.woff2"}, MinWeight: 100, MaxWeight: 900, Italic: true, Ranges: [][2]rune{{0, 0xFF}}},
		{Family: "Lato", Sources: []string{"c.woff2"}, MinWeight: 200, MaxWeight: 900},
		{Family: "Lato", Sources: []string{"d.woff2"}, MinWeight: 700, MaxWeight: 700, Bold: true},
		{Family: "Lato", Sources: []string{"e.woff2"}, MinWeight: 400, MaxWeight: 400},
		{Family: "Lato", Sources: []string{"f.woff2"}, MinWeight: 400, MaxWeight: 400},
		{Family: "Lato", Sources: []string{"g.woff2"}, MinWeight: 400, MaxWeight: 400},
		{Family: "Lato (x)", Sources: []string{"h).woff2", "i.woff"}, MinWeight: 451, MaxWeight: 451},
	}
	assert.Equal(t, want, s.FontFaces)
}
