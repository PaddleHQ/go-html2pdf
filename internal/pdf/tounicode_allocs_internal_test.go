package pdf

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// The line buffer is reused, so allocations do not grow by one per glyph.
func TestToUnicodeReusesLine(t *testing.T) {
	allocs := func(n int) float64 {
		f := &fontRes{used: map[uint16]rune{}}
		gids := make([]int, n)
		for i := range gids {
			gids[i] = i + 1
			f.used[uint16(i+1)] = 'A'
		}
		return testing.AllocsPerRun(5, func() { f.toUnicode(gids) })
	}
	small, large := allocs(100), allocs(2000)
	assert.Less(t, large-small, 1000.0, "allocs: 100 glyphs %v, 2000 glyphs %v", small, large)
}
