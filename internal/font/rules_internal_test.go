package font

import (
	"sort"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestWeightDistance(t *testing.T) {
	// Orders from the CSS Fonts examples.
	for _, tc := range []struct {
		w     int
		order []int
	}{
		{400, []int{400, 500, 300, 100, 600, 900}},
		{500, []int{500, 400, 300, 100, 600, 900}},
		{300, []int{300, 100, 400, 500, 600, 900}},
		{600, []int{600, 900, 500, 400, 300, 100}},
	} {
		got := []int{100, 300, 400, 500, 600, 900}
		sort.SliceStable(got, func(i, j int) bool {
			return weightDistance(got[i], got[i], tc.w) < weightDistance(got[j], got[j], tc.w)
		})
		assert.Equal(t, tc.order, got, "weight %d", tc.w)
	}
}
