package css

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestFontSizeKeyword(t *testing.T) {
	for kw, want := range map[string]float64{
		"xx-small": 9, "x-small": 10, "small": 13, "medium": 16, "large": 18, "x-large": 24, "xx-large": 32, "xxx-large": 48,
	} {
		got, ok := FontSizeKeyword(kw)
		assert.True(t, ok, kw)
		assert.InDelta(t, want, got, 0, kw)
	}
	for _, kw := range []string{"", "Medium", "larger", "smaller", "12px"} {
		_, ok := FontSizeKeyword(kw)
		assert.False(t, ok, kw)
	}
}
