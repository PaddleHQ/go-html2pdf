package svg

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The chart's hot bar takes its color from a DOCTYPE entity in the style
// sheet, so the fixture exercises entity expansion.
func TestChartEntityColor(t *testing.T) {
	im := mustParse(t, fixtures["chart"])
	for _, tc := range []struct {
		x, y float64
		want [3]float64
		what string
	}{
		{200, 100, [3]float64{0xd8, 0x1b, 0x60}, "hot bar"},
		{140, 150, [3]float64{70, 130, 180}, "steelblue bar"},
	} {
		c, ok := treeColor(im, tc.x, tc.y)
		require.True(t, ok, tc.what)
		for i := range c {
			assert.InDelta(t, tc.want[i], c[i], 2, "%s: %v", tc.what, c)
		}
	}
}
