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
