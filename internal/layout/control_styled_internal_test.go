package layout

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// An author's "border:none" or "padding:0" styles a control as written; only
// the parts left undeclared get the native look, as in QtWebKit.
func TestControlDefaultsFollowDeclarations(t *testing.T) {
	textX := func(style string) float64 {
		r := run(t, reset+`<input value=Hi style="`+style+`">`, 400, 0)
		return find(t, r, "Hi").X
	}
	native := textX("")
	assert.InDelta(t, native-1, textX("border:none"), 0.01, "border:none")
	assert.InDelta(t, native-2, textX("padding:0"), 0.01, "padding:0")
	assert.InDelta(t, 0, textX("border:none;padding:0"), 0.01, "both")
	assert.InDelta(t, native, textX("border-color:red"), 0.01, "color alone keeps the native border")

	white := Color{R: 1, G: 1, B: 1, A: 1}
	assert.NotEmpty(t, rects(run(t, reset+`<input value=Hi>`, 400, 0), white), "native background")
	assert.Empty(t, rects(run(t, reset+`<input value=Hi style="background:transparent">`, 400, 0), white), "transparent background")

	afterCheck := func(style string) float64 {
		return find(t, run(t, reset+`<input type=checkbox style="`+style+`">X`, 400, 0), "X").X
	}
	assert.InDelta(t, afterCheck("")-7, afterCheck("margin:0"), 0.01, "checkbox margin:0")
}
