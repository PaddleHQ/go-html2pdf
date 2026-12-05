package layout

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// A border-box flex-basis already includes the item's padding, so a
// shrink-to-fit container measures the item at the basis.
func TestFlexMinMaxBorderBoxBasis(t *testing.T) {
	r := run(t, reset+`<div style="float:left"><div style="display:flex">`+
		`<div style="box-sizing:border-box;flex-basis:100px;padding:0 10px;background:red">x</div></div></div>`, 400, 0)
	got := rects(r, red)
	if assert.Len(t, got, 1) {
		assert.InDelta(t, 100, got[0].W, 0.01)
	}
}
