package layout

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The ellipsis cut measures kerned text as it is drawn, so the kept text
// and the mark fit the box and the item's width matches its drawing.
func TestEllipsisMeasuresKerning(t *testing.T) {
	r := runKern(t, `<p style="width:40px;overflow:hidden;white-space:nowrap;text-overflow:ellipsis;`+
		`text-rendering:optimizeLegibility">ABABABABABAB</p>`, 400)
	ts := texts(r)
	require.Len(t, ts, 1)
	it := ts[0]
	require.True(t, it.Kern)
	assert.InDelta(t, drawnWidth(it), it.W, 1e-9, "width of %q", it.Text)
	assert.LessOrEqual(t, it.X+it.W, 40+1e-6, "%q fits", it.Text)
}
