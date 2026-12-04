package layout

import (
	"math"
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
	pg := NewPager(3, 100)
	for i := range items {
		pg.Place(items[i])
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

func TestPageCount(t *testing.T) {
	for _, tc := range []struct {
		height, pageH, want float64
	}{
		{0, 100, 1},
		{100, 100, 1},
		{100.4, 100, 1},
		{100.6, 100, 2},
		{250, 100, 3},
		{500, 0, 1},
		{math.NaN(), 100, 1},
	} {
		assert.InDelta(t, tc.want, PageCount(tc.height, tc.pageH), 0, "PageCount(%v, %v)", tc.height, tc.pageH)
	}
	assert.True(t, math.IsInf(PageCount(math.Inf(1), 100), 1), "an infinite layout is left for the caller's page limit")
}

func TestPagerPlace(t *testing.T) {
	pg := NewPager(3, 100)
	items := []Item{
		{Kind: IText, Y: 85, H: 20, Base: 100, Text: "baseline on the boundary"},
		{Kind: IText, Y: 95, H: 20, Base: 110, Text: "baseline below it"},
		{Kind: IRect, Y: 50, H: 150, Text: "spans pages 0 and 1"},
		{Kind: IRect, Y: 150, H: 500, Text: "runs off the last page"},
		{Kind: IAnchor, Y: 299, H: 40, Text: "anchor"},
		{Kind: INone, Y: 0, Text: "dropped"},
		{Kind: IRect, Y: -20, H: 10, Text: "above the first page"},
	}
	for i := range items {
		pg.Place(items[i])
	}
	want := [][]string{
		{"baseline on the boundary", "spans pages 0 and 1", "above the first page"},
		{"baseline below it", "spans pages 0 and 1", "runs off the last page"},
		{"runs off the last page", "anchor"},
	}
	for p, items := range pg.Pages {
		got := make([]string, 0, len(items))
		for i := range items {
			got = append(got, items[i].Text)
		}
		assert.Equal(t, want[p], got, "page %d", p)
	}
	assert.Equal(t, 0, NewPager(1, 0).PageOf(5000), "pageH 0 puts everything on one page")
}
