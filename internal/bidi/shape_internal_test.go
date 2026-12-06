package bidi

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestShape(t *testing.T) {
	without := func(missing ...rune) func(rune) bool {
		return func(r rune) bool { return !slices.Contains(missing, r) }
	}
	tests := []struct {
		name string
		text string
		has  func(rune) bool
		want []rune
	}{
		{"salam", "سلام", nil, []rune{0xFEB3, 0xFEFC, 0xFEE1}},
		{"ktb", "كتب", nil, []rune{0xFEDB, 0xFE98, 0xFE90}},
		{"single letter", "ب", nil, []rune{0xFE8F}},
		{"lam alef", "لا", nil, []rune{0xFEFB}},
		{"lam alef joined on the right", "بلا", nil, []rune{0xFE91, 0xFEFC}},
		{"lam alef variants", "لآ لأ لإ", nil, []rune{0xFEF5, ' ', 0xFEF7, ' ', 0xFEF9}},
		{"lam alef with mark", "لَا", nil, []rune{0xFEFB, 0x064E}},
		{"lam alef then letter", "لاب", nil, []rune{0xFEFB, 0xFE8F}},
		{"lam alone before non-alef", "لب", nil, []rune{0xFEDF, 0xFE90}},
		{"right-joining letters break joins", "درو", nil, []rune{0xFEA9, 0xFEAD, 0xFEED}},
		{"dal between behs", "بدب", nil, []rune{0xFE91, 0xFEAA, 0xFE8F}},
		{"waw between behs", "بوب", nil, []rune{0xFE91, 0xFEEE, 0xFE8F}},
		{"reh then beh", "برب", nil, []rune{0xFE91, 0xFEAE, 0xFE8F}},
		{"hamza never joins", "بءب", nil, []rune{0xFE8F, 0xFE80, 0xFE8F}},
		{"harakat are transparent", "بَبُب", nil, []rune{0xFE91, 0x064E, 0xFE92, 0x064F, 0xFE90}},
		{"shadda and vowel", "بَّب", nil, []rune{0xFE91, 0x064E, 0x0651, 0xFE90}},
		{"space breaks joins", "ب ب", nil, []rune{0xFE8F, ' ', 0xFE8F}},
		{"latin breaks joins", "بaب", nil, []rune{0xFE8F, 'a', 0xFE8F}},
		{"zwnj breaks joins", "ب\u200cب", nil, []rune{0xFE8F, 0x200C, 0xFE8F}},
		{"zwj forces joining", "ب\u200d", nil, []rune{0xFE91, 0x200D}},
		{"zwj forces joining on both sides", "\u200dب\u200d", nil, []rune{0x200D, 0xFE92, 0x200D}},
		{"tatweel joins", "بـب", nil, []rune{0xFE91, 0x0640, 0xFE90}},
		{"persian", "گچپژ", nil, []rune{0xFB94, 0xFB7D, 0xFB59, 0xFB8B}},
		{"persian finals", "گپ ژ", nil, []rune{0xFB94, 0xFB57, ' ', 0xFB8A}},
		{"farsi yeh and keheh", "کیک", nil, []rune{0xFB90, 0xFBFF, 0xFB8F}},
		{"urdu", "ہے", nil, []rune{0xFBA8, 0xFBAF}},
		{"mixed with latin and digits", "ab سلام 12", nil, []rune{'a', 'b', ' ', 0xFEB3, 0xFEFC, 0xFEE1, ' ', '1', '2'}},
		{"missing form isolates the letter", "ببب", without(0xFE92), []rune{0xFE8F, 0xFE8F, 0xFE8F}},
		{"missing ligature keeps two letters", "لا", without(0xFEFB), []rune{0xFEDF, 0xFE8E}},
		{"missing final ligature keeps two letters", "بلا", without(0xFEFC), []rune{0xFE91, 0xFEE0, 0xFE8E}},
		{"nothing available", "سلام", func(rune) bool { return false }, []rune("سلام")},
		{"letter without initial form", "ںب", nil, []rune{0xFB9E, 0xFE8F}},
		{"letter without forms", "بێب", nil, []rune{0xFE8F, 0x06CE, 0xFE8F}},
		{"right-joining letter without forms", "بە", nil, []rune{0xFE8F, 0x06D5}},
		{"letter without forms before waw", "ټو", nil, []rune{0x067C, 0xFEED}},
		{"joins across a new mark", "ب\U00010ECBب", nil, []rune{0xFE91, 0x10ECB, 0xFE90}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, _ := Shape([]rune(tt.text), tt.has)
			assert.Equal(t, tt.want, got, "Shape(%+q)", tt.text)
		})
	}
}

func TestShapePassthrough(t *testing.T) {
	for _, s := range []string{"", "hello", "שלום עולם", "日本語 123", "َّ", "١٢٣ ،؟"} {
		text := []rune(s)
		got, src := Shape(text, nil)
		assert.Nil(t, src, "Shape(%q) source map", s)
		if assert.Len(t, got, len(text), "Shape(%q) did not return its input", s) && len(text) > 0 {
			assert.Same(t, &text[0], &got[0], "Shape(%q) did not return its input", s)
		}
	}
	text := []rune("سلام")
	got, _ := Shape(text, func(rune) bool { return false })
	assert.Same(t, &text[0], &got[0], "Shape with no glyphs did not return its input")
	// The input must never be modified.
	orig := []rune("ab سلام لا")
	text = slices.Clone(orig)
	Shape(text, nil)
	assert.Equal(t, orig, text, "Shape modified its input")
	assert.InDelta(t, 0, testing.AllocsPerRun(10, func() { Shape(orig[:2], nil) }), 1e-9, "Shape allocations on non-Arabic text")
}

func TestShapeSourceMap(t *testing.T) {
	tests := []struct {
		name string
		text string
		want []rune
		src  []int32
	}{
		{"ligature", "بلا", []rune{0xFE91, 0xFEFC}, []int32{0, 1}},
		{"ligature with mark", "لَا ب", []rune{0xFEFB, 0x064E, ' ', 0xFE8F}, []int32{0, 1, 3, 4}},
		{"ligature after unchanged prefix", "ab لا", []rune{'a', 'b', ' ', 0xFEFB}, []int32{0, 1, 2, 3}},
		{"no length change", "سلم", []rune{0xFEB3, 0xFEE0, 0xFEE2}, []int32{0, 1, 2}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, src := Shape([]rune(tt.text), nil)
			assert.Equal(t, tt.want, got, "Shape(%+q)", tt.text)
			assert.Equal(t, tt.src, src, "Shape(%+q) source map", tt.text)
		})
	}
}

// TestShapeKeepsContextAcrossRuns shows why callers shape the whole paragraph
// and map levels through src instead of shaping style runs separately.
func TestShapeKeepsContextAcrossRuns(t *testing.T) {
	word := []rune("بلا")
	whole, src := Shape(word, nil)
	assert.Equal(t, []rune{0xFE91, 0xFEFC}, whole)
	assert.Equal(t, []int32{0, 1}, src)
	head, _ := Shape(word[:2], nil)
	tail, _ := Shape(word[2:], nil)
	assert.NotEqual(t, whole, append(head, tail...), "per-run shaping loses the ligature")
}

func TestFormsTable(t *testing.T) {
	seen := map[rune]rune{}
	for i, f := range forms {
		base := rune(formsFirst + i)
		if f[formIsolated] == 0 {
			assert.Equal(t, [4]rune{}, f, "%U: forms without an isolated form", base)
			continue
		}
		jt := joining(base)
		if f[formInitial] != 0 {
			assert.Equal(t, jD, jt, "%U has an initial form but a different joining type", base)
		}
		assert.Equal(t, f[formInitial] == 0, f[formMedial] == 0, "%U: initial and medial forms must come together", base)
		assert.True(t, f[formFinal] == 0 || jt == jD || jt == jR, "%U has a final form but joining type %d", base, jt)
		for _, g := range f {
			if g == 0 {
				continue
			}
			assert.True(t, (g >= 0xFB50 && g <= 0xFBFF) || (g >= 0xFE80 && g <= 0xFEF4), "%U: form %U outside the presentation blocks", base, g)
			prev, dup := seen[g]
			assert.False(t, dup, "form %U used for both %U and %U", g, prev, base)
			seen[g] = base
			assert.Equal(t, clAL, classOf(g), "form %U class", g)
			assert.Equal(t, jU, joining(g), "form %U joining", g)
		}
	}
}
