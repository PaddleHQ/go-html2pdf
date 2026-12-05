package layout

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFloatAcrossPageBreak(t *testing.T) {
	const doc = reset + `<div style="height:250px"></div>
		<div style="float:left;width:50px;height:120px;background:red%s"></div>
		<div style="overflow:hidden;height:100px;background:blue"></div>`
	for _, tc := range []struct {
		name  string
		style string
		y     float64
	}{
		{"breakable", "", 250},
		{"avoid inside", ";page-break-inside:avoid", 300},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := run(t, fmt.Sprintf(doc, tc.style), 400, 300)
			rd, bl := rects(r, red), rects(r, blue)
			require.NotEmpty(t, rd)
			require.NotEmpty(t, bl)
			assert.InDelta(t, tc.y, rd[0].Y, 0.01, "float top")
			if tc.y == 250 {
				assert.InDelta(t, 50, bl[0].X, 0.01, "the block beside the float avoids it")
			}
		})
	}
}
