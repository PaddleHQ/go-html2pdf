package font

import (
	"strings"
	"testing"
)

func BenchmarkAdvanceGlyphID(b *testing.B) {
	runes := []rune(strings.Repeat(benchText, 4))
	for name, f := range benchFaces(b) {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			var sum float64
			for b.Loop() {
				for _, r := range runes {
					sum += f.Advance(r)
					if f.Has(r) {
						sum += float64(f.GlyphID(r))
					}
				}
			}
			_ = sum
		})
	}
}

// BenchmarkKern looks up every adjacent pair of a line of text.
func BenchmarkKern(b *testing.B) {
	f := systemKernFont(b)
	text := []rune("AVAVAVAV To To To P. P. Wa Wa. The quick brown fox jumps over the lazy dog.")
	gids := make([]uint16, len(text))
	for i, r := range text {
		gids[i] = f.GlyphID(r)
	}
	for b.Loop() {
		for j := 1; j < len(gids); j++ {
			f.Kern(gids[j-1], gids[j])
		}
	}
}
