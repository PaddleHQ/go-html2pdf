package layout

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFixedUsesInitialContainingBlock(t *testing.T) {
	r := run(t, reset+`<div style="position:relative;margin:50px">
		<div style="position:fixed;top:5px;left:5px;width:10px;height:10px;background:red"></div>
		<div style="position:absolute;top:5px;left:5px;width:10px;height:10px;background:blue"></div></div>`, 400, 0)
	f, a := rects(r, red), rects(r, blue)
	require.Len(t, f, 1, "fixed box")
	assert.InDelta(t, 5, f[0].X, 1e-9, "fixed box x")
	assert.InDelta(t, 5, f[0].Y, 1e-9, "fixed box y")
	require.Len(t, a, 1, "absolute box")
	assert.InDelta(t, 55, a[0].X, 1e-9, "absolute box x")
	assert.InDelta(t, 55, a[0].Y, 1e-9, "absolute box y")
}
