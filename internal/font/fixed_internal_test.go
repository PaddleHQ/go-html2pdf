package font

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestFixedAdvance(t *testing.T) {
	for _, tc := range []struct {
		adv, size, want float64
	}{
		{481.5, 10, 308.0 / 64}, // 4.815 truncates to 4.8125
		{500, 10, 5},            // a whole number of 1/64 stays
		{556, 12, 427.0 / 64},   // 6.672 truncates to 6.671875
	} {
		assert.InDelta(t, tc.want, FixedAdvance(tc.adv, tc.size), 1e-12, "%v at %v", tc.adv, tc.size)
	}
}
