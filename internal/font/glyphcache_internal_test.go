package font

import (
	"testing"

	"github.com/stretchr/testify/assert"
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
