package font

import (
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func countHigh(c *glyphCache) int {
	n := 0
	c.high.Range(func(_, _ any) bool {
		n++
		return true
	})
	return n
}

func TestGlyphCacheBMPStoresMisses(t *testing.T) {
	var c glyphCache
	c.put('A', 0)
	g, ok := c.get('A')
	assert.True(t, ok)
	assert.Equal(t, uint16(0), g)
}

func TestGlyphCacheAstralStoresOnlyHits(t *testing.T) {
	var c glyphCache
	c.put(0xF0000, 0)
	_, ok := c.get(0xF0000)
	assert.False(t, ok, "astral miss must not be cached")
	assert.Equal(t, 0, countHigh(&c))

	c.put(0x1F600, 7)
	g, ok := c.get(0x1F600)
	assert.True(t, ok)
	assert.Equal(t, uint16(7), g)
	assert.Equal(t, 1, countHigh(&c))

	c.put(-1, 7)
	assert.Equal(t, 1, countHigh(&c))
}

const benchText = "The quick brown fox jumps over the lazy dog 0123456789 — café naïve Ünïcödé “quoted” € ½ Привет мир 你好  ‑"

// benchFaces returns a system TrueType face if one is found, a synthetic
// TrueType face, and a standard face.
func benchFaces(tb testing.TB) map[string]*Face {
	faces := map[string]*Face{"standard": Standard("Helvetica")}
	c := NewCollection()
	for _, fam := range []string{"Arial", "Helvetica", "DejaVu Sans", "Liberation Sans", "Times New Roman"} {
		if f := c.Match([]string{fam}, false, false); f != nil && !f.IsStandard() && f.usable() {
			faces["system"] = f
			break
		}
	}
	for _, format := range []int{4, 12} {
		sc := NewEmptyCollection()
		require.NoError(tb, sc.AddData(testFont(format, "Bench", false, false), "", false, false))
		faces["synthetic-cmap"+strconv.Itoa(format)] = sc.Match([]string{"Bench"}, false, false)
	}
	return faces
}

func BenchmarkAdvanceGlyphID(b *testing.B) {
	runes := []rune(strings.Repeat(benchText, 4))
	for name, f := range benchFaces(b) {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			var sum float64
			for i := 0; i < b.N; i++ {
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

func TestGlyphCacheMatchesUncached(t *testing.T) {
	for name, f := range benchFaces(t) {
		if f.IsStandard() {
			continue
		}
		t.Run(name, func(t *testing.T) {
			tt := f.load()
			for pass := range 2 { // cold then warm
				for r := rune(-2); r < 0x30000; r++ {
					got, want := f.GlyphID(r), f.glyphIDUncached(tt, r)
					require.Equal(t, want, got, "pass %d GlyphID(%U)", pass, r)
				}
				for _, r := range []rune{0x10FFFF, 0x110000, 0x7FFFFFFF} {
					got, want := f.GlyphID(r), f.glyphIDUncached(tt, r)
					require.Equal(t, want, got, "GlyphID(%U)", r)
				}
			}
		})
	}
}

func TestGlyphCacheConcurrent(t *testing.T) {
	for name, f := range benchFaces(t) {
		t.Run(name, func(t *testing.T) {
			runes := []rune(benchText)
			for r := rune(0); r < 0x3000; r += 7 {
				runes = append(runes, r)
			}
			want := make([]float64, len(runes))
			if tt := f.load(); tt != nil {
				for i, r := range runes {
					want[i] = f.GlyphAdvance(f.glyphIDUncached(tt, r))
				}
			}
			var wg sync.WaitGroup
			for range 8 {
				wg.Go(func() {
					for i, r := range runes {
						if f.IsStandard() {
							f.Advance(r)
							continue
						}
						if !assert.InDelta(t, want[i], f.Advance(r), 1e-9, "Advance(%U)", r) {
							return
						}
					}
				})
			}
			wg.Wait()
		})
	}
}
