package font

import (
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
)

// A character the family list lacks is drawn by another family's rule face,
// which layout loads, so Pending lists it too.
func TestPendingIncludesRuleFallback(t *testing.T) {
	var aLoads, bLoads atomic.Int32
	c := NewEmptyCollection()
	c.AddRule(FaceRule{Family: "A", Ranges: [][2]rune{{0, 0x7F}}}, static("a", latinSubset(), &aLoads))
	c.AddRule(FaceRule{Family: "B", Ranges: [][2]rune{{0x100, 0x17F}}}, static("b", latinExtSubset(), &bLoads))
	assert.Equal(t, []string{"a", "b"}, c.Pending([]string{"A"}, 400, false, "xŁ"))
	assert.Equal(t, []string{"a"}, c.Pending([]string{"A"}, 400, false, "x"))
	assert.Equal(t, "SynthLatinExt-Regular", psName(c.Select([]string{"A"}, 400, false).FaceFor('Ł')))
	assert.EqualValues(t, 1, bLoads.Load())
	assert.Empty(t, c.Pending([]string{"A"}, 400, false, "xŁ"), "loaded faces are not pending")
}
