package layout

import (
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// kinds summarizes a display list: clip pushes and pops as "[" and "]",
// rects by color name, texts by content.
func kinds(items []Item) string {
	names := map[Color]string{red: "red", blue: "blue", {G: 1, A: 1}: "green", {R: 1, G: 1, A: 1}: "yellow"}
	var out []string
	for i := range items {
		it := &items[i]
		switch it.Kind {
		case IClipPush:
			out = append(out, "[")
		case IClipPop:
			out = append(out, "]")
		case IRect:
			if n, ok := names[it.Color]; ok {
				out = append(out, n)
			}
		case IText:
			out = append(out, strings.TrimSpace(it.Text))
		case IHeading:
			out = append(out, "h:"+it.Text)
		}
	}
	return strings.Join(out, " ")
}

func checkBalanced(t *testing.T, items []Item) {
	t.Helper()
	depth := 0
	for i := range items {
		switch items[i].Kind {
		case IClipPush:
			depth++
		case IClipPop:
			depth--
			require.GreaterOrEqual(t, depth, 0, "IClipPop without IClipPush: %s", kinds(items))
		}
	}
	require.Zero(t, depth, "clips left open: %s", kinds(items))
}

func clipItems(r *Result) []Item {
	var out []Item
	for i := range r.Items {
		if r.Items[i].Kind == IClipPush {
			out = append(out, r.Items[i])
		}
	}
	return out
}

func TestOverflowClip(t *testing.T) {
	r := run(t, reset+`<div style="overflow:hidden;width:100px;height:40px;padding:5px;border:2px solid;border-radius:10px">
		<div style="width:300px;height:100px;background:red">x</div></div><p>after</p>`, 400, 0)
	checkBalanced(t, r.Items)
	assert.Equal(t, "[ red x ] after", kinds(r.Items), "items")
	c := clipItems(r)[0]
	assert.InDelta(t, 2, c.X, 1e-9, "clip x, want the padding box")
	assert.InDelta(t, 2, c.Y, 1e-9, "clip y, want the padding box")
	assert.InDelta(t, 110, c.W, 1e-9, "clip w, want the padding box")
	assert.InDelta(t, 50, c.H, 1e-9, "clip h, want the padding box")
	require.NotNil(t, c.Deco, "clip deco")
	assert.Equal(t, circular(8), c.Deco.Radius, "clip deco, want inner radii 8")
	// clipped content neither widens nor lengthens the document
	assert.LessOrEqual(t, r.Overflow, 400.0, "overflow: clipped content counted")
	assert.LessOrEqual(t, r.Height, 74.0, "height: clipped content counted")
	// the root and body do not clip
	r = run(t, `<html style="overflow:hidden"><body style="overflow:hidden"><p>x</p></body></html>`, 400, 0)
	assert.Empty(t, clipItems(r), "the root or body clips")
	// overflow-x alone clips too; scroll and auto clip like hidden
	for _, v := range []string{"overflow-x:hidden", "overflow:scroll", "overflow:auto", "overflow:clip"} {
		r := run(t, reset+`<div style="`+v+`">x</div>`, 400, 0)
		assert.Len(t, clipItems(r), 1, "%s clips", v)
	}
}

func TestOverflowClipAndPositionedDescendants(t *testing.T) {
	// An absolute box is clipped only when its containing block is inside
	// the clipping box.
	r := run(t, reset+`<div style="overflow:hidden;height:20px">
		<div style="position:absolute;left:300px;width:10px;height:10px;background:red"></div></div>
		<div style="overflow:hidden;height:20px;position:relative">
		<div style="position:absolute;left:300px;width:10px;height:10px;background:blue"></div></div>`, 400, 0)
	checkBalanced(t, r.Items)
	got := kinds(r.Items)
	assert.Contains(t, got, "[ blue ]", "want blue clipped")
	assert.NotContains(t, got, "[ red ]", "want red not clipped")
	// A relative child with a z-index paints after the flow, still clipped.
	r = run(t, reset+`<div style="overflow:hidden;height:20px">
		<div style="position:relative;z-index:1;height:40px;background:red"></div><p>flow</p></div><p>after</p>`, 400, 0)
	checkBalanced(t, r.Items)
	assert.Equal(t, "[ flow ] after [ red ]", kinds(r.Items), "items")
}

func TestZIndexOrder(t *testing.T) {
	abs := func(z, color string) string {
		return `<div style="position:absolute;top:0;left:0;width:10px;height:10px;background:` + color + `;z-index:` + z + `"></div>`
	}
	r := run(t, reset+abs("3", "red")+abs("auto", "blue")+abs("-1", "#0f0")+
		`<h1>Title</h1><div style="position:relative;background:yellow">rel</div><p>flow</p>`, 400, 0)
	assert.Equal(t, "green h:Title Title flow blue yellow rel red", kinds(r.Items), "items")
	// A stacking context keeps its descendants together; z-index auto
	// lets them join the parent context.
	r = run(t, reset+`
		<div style="position:relative;z-index:1">A<div style="position:absolute;z-index:100;background:red;width:5px;height:5px"></div></div>
		<div style="position:relative;z-index:2">B</div>
		<div style="position:relative">C<div style="position:absolute;z-index:3;background:blue;width:5px;height:5px"></div></div>`, 400, 0)
	assert.Equal(t, "C A red B blue", kinds(r.Items), "items")
	// headings keep document order for the outline
	r = run(t, reset+`<h2 style="position:relative;z-index:2">one</h2><h2>two</h2>`, 400, 0)
	var hs []string
	for _, it := range r.Items {
		if it.Kind == IHeading {
			hs = append(hs, it.Text)
		}
	}
	assert.Equal(t, "one,two", strings.Join(hs, ","), "headings")
}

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

func TestTextOverflowEllipsis(t *testing.T) {
	r := run(t, reset+`<div style="width:60px;white-space:nowrap;overflow:hidden;text-overflow:ellipsis">A long line of text that overflows</div>`, 400, 0)
	it := find(t, r, "…")
	assert.True(t, strings.HasPrefix(it.Text, "A long"), "ellipsis item %q", it.Text)
	assert.LessOrEqual(t, it.X+it.W, 60.01, "ellipsis item %q, want within 60px", it.Text)
	r = run(t, reset+`<div style="width:60px;white-space:nowrap;overflow:hidden">A long line of text that overflows</div>`, 400, 0)
	assert.NotContains(t, find(t, r, "A long").Text, "…", "ellipsis without text-overflow")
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

func TestOverflowClipInnerRadiiPerAxis(t *testing.T) {
	clip := func(radius string) [4][2]float64 {
		r := run(t, reset+`<div style="overflow:hidden;width:100px;height:40px;border:solid;border-width:2px 6px;border-radius:`+
			radius+`"><div style="height:100px;background:red">x</div></div>`, 400, 0)
		c := clipItems(r)
		require.Len(t, c, 1, radius)
		require.NotNil(t, c[0].Deco, radius)
		return c[0].Deco.Radius
	}
	// horizontal radii lose the left and right borders, vertical ones the top and bottom
	assert.Equal(t, [2]float64{4, 8}, clip("10px")[0], "10px")
	// percentages resolve against the 112 × 44 border box
	assert.Equal(t, [2]float64{50, 20}, clip("50%")[2], "50%")
}

func TestTextOverflowEllipsisPerLine(t *testing.T) {
	r := run(t, reset+`<div style="width:60px;white-space:nowrap;overflow:hidden;text-overflow:ellipsis">`+
		`First line that overflows<br>Hi<br>Third line that overflows</div>`, 400, 0)
	var texts []string
	for _, it := range r.Items {
		if it.Kind == IText && it.Text != "" {
			texts = append(texts, it.Text)
			assert.LessOrEqual(t, it.X+it.W, 60.01, "%q, want within 60px", it.Text)
		}
	}
	require.Len(t, texts, 3, "one run per line: %q", texts)
	assert.True(t, strings.HasPrefix(texts[0], "Fir") && strings.HasSuffix(texts[0], "…"), "first line %q", texts[0])
	assert.Equal(t, "Hi", texts[1], "a line that fits")
	assert.True(t, strings.HasPrefix(texts[2], "Thi") && strings.HasSuffix(texts[2], "…"), "third line %q", texts[2])
}
