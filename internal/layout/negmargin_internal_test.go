package layout

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestNegativeMarginTop checks that a negative top margin pulls a block up
// over the one before it, as wkhtmltopdf 0.12.6 does, and that clearance
// still moves a block below the floats it clears.
func TestNegativeMarginTop(t *testing.T) {
	cases := []struct {
		name string
		html string
		want float64 // top of the marker X
	}{
		{"after a sibling", `<div>A</div><div style="margin-top:-6px">X</div>`, 14},
		{"collapsed with a positive margin", `<div style="margin-bottom:10px">A</div><div style="margin-top:-4px">X</div>`, 26},
		{"collapsed with a negative margin", `<div style="margin-bottom:-3px">A</div><div style="margin-top:-4px">X</div>`, 16},
		{"through a parent", `<div>A</div><div style="margin-top:-8px"><div style="margin-top:-5px">X</div></div>`, 12},
		{"cleared below a float", `<div style="float:left;width:50px;height:60px"></div><div style="clear:left;margin-top:-10px">X</div>`, 60},
		{"clear with no float", `<div>A</div><div style="clear:both;margin-top:-6px">X</div>`, 14},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, ph := range []float64{0, 1000} {
				assert.InDelta(t, tc.want, find(t, run(t, reset+tc.html, 400, ph), "X").Y, 0.001, "page height %v", ph)
			}
		})
	}
}
