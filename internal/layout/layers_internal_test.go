package layout

import (
	"strings"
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

func TestPagerBalancesClips(t *testing.T) {
	// a clip spanning three pages whose content lands on pages 0 and 2
	items := []Item{
		{Kind: IRect, Y: 0, H: 10},
		{Kind: IClipPush, Y: 50, H: 200},
		{Kind: IRect, Y: 60, H: 10},
		{Kind: IClipPush, Y: 220, H: 10},
		{Kind: IRect, Y: 220, H: 5},
		{Kind: IClipPop},
		{Kind: IClipPop},
		{Kind: IRect, Y: 260, H: 10},
	}
	pg := NewPager(3)
	pageOf := func(y float64) int { return int(y / 100) }
	for _, it := range items {
		if !pg.Clip(it) {
			pg.Add(pageOf(it.Y), it)
		}
	}
	pg.Close()
	want := []string{"rect [ rect ]", "", "[ [ rect ] ] rect"}
	for p, items := range pg.Pages {
		var got []string
		for _, it := range items {
			switch it.Kind {
			case IClipPush:
				got = append(got, "[")
			case IClipPop:
				got = append(got, "]")
			default:
				got = append(got, "rect")
			}
		}
		assert.Equal(t, want[p], strings.Join(got, " "), "page %d", p)
	}
}
