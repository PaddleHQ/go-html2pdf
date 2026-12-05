package layout

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// In a right-to-left column the cross axis starts on the right: flex-end
// is the left edge and flex-start the right one. The container itself sits
// at the right of the page, at x=200.
func TestFlexColumnRTLAlign(t *testing.T) {
	x := func(align string) float64 {
		r := run(t, reset+`<div style="display:flex;flex-direction:column;direction:rtl;width:200px">`+
			`<div style="align-self:`+align+`;width:50px;height:10px;background:red"></div></div>`, 400, 0)
		got := rects(r, red)
		if !assert.Len(t, got, 1, align) {
			return -1
		}
		return got[0].X
	}
	assert.InDelta(t, 200, x("flex-end"), 0.01, "flex-end")
	assert.InDelta(t, 350, x("flex-start"), 0.01, "flex-start")
	assert.InDelta(t, 275, x("center"), 0.01, "center")
}
