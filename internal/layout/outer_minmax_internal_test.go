package layout

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A border-box child's min-width and max-width already include its padding
// and border, so a shrink-to-fit container must not add them a second time.
func TestOuterMinMaxBorderBox(t *testing.T) {
	for _, tc := range []struct {
		name, style, body string
		want              float64
	}{
		{
			name:  "border-box min-width",
			style: "box-sizing:border-box;min-width:100px;padding:0 10px;border:5px solid black",
			body:  "x",
			want:  100,
		},
		{
			name:  "border-box max-width",
			style: "box-sizing:border-box;max-width:100px;padding:0 10px;border:5px solid black;white-space:nowrap",
			body:  "some content much wider than one hundred pixels",
			want:  100,
		},
		{
			name:  "border-box max-width smaller than padding",
			style: "box-sizing:border-box;max-width:10px;padding:0 20px;white-space:nowrap",
			body:  "some content much wider than forty pixels",
			want:  40,
		},
		{
			name:  "border-box empty min-width",
			style: "box-sizing:border-box;min-width:100px;padding:0 10px",
			body:  "",
			want:  100,
		},
		{
			name:  "content-box min-width",
			style: "min-width:100px;padding:0 10px",
			body:  "x",
			want:  120,
		},
		{
			name:  "content-box max-width",
			style: "max-width:100px;padding:0 10px;white-space:nowrap",
			body:  "some content much wider than one hundred pixels",
			want:  120,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := run(t, reset+`<div style="float:left;background:blue"><div style="`+tc.style+`;height:10px">`+tc.body+`</div></div>`, 400, 0)
			got := rects(r, blue)
			require.Len(t, got, 1)
			assert.InDelta(t, tc.want, got[0].W, 0.01)
		})
	}
}

// Per CSS 2.1 §10.4, min-width overrides max-width when min-width > max-width.
func TestOuterMinMaxMinOverridesMax(t *testing.T) {
	for _, tc := range []struct {
		name, style string
		want        float64
	}{
		{
			name:  "content-box",
			style: "min-width:150px;max-width:100px;padding:0 10px",
			want:  170,
		},
		{
			name:  "border-box",
			style: "box-sizing:border-box;min-width:150px;max-width:100px;padding:0 10px",
			want:  150,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := run(t, reset+`<div style="float:left;background:blue"><div style="`+tc.style+`">x</div></div>`, 400, 0)
			got := rects(r, blue)
			require.Len(t, got, 1)
			assert.InDelta(t, tc.want, got[0].W, 0.01)
		})
	}
}

// Shrink-to-fit containers across inline-block, flex and table-cell callers
// of outerMinMax all honor border-box min-width without double-counting padding.
func TestOuterMinMaxBorderBoxContainers(t *testing.T) {
	for _, tc := range []struct {
		name, html string
		want       float64
	}{
		{
			name: "inline-block",
			html: `<div style="float:left;background:blue"><span style="display:inline-block;box-sizing:border-box;min-width:100px;padding:0 10px">x</span></div>`,
			want: 100,
		},
		{
			name: "flex",
			html: `<div style="float:left;background:blue"><div style="display:flex"><div style="box-sizing:border-box;min-width:100px;padding:0 10px">x</div></div></div>`,
			want: 100,
		},
		{
			name: "table cell",
			html: `<table cellspacing=0 cellpadding=0><tr><td style="background:blue"><div style="box-sizing:border-box;min-width:100px;padding:0 10px">x</div></td></tr></table>`,
			want: 100,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := run(t, reset+tc.html, 400, 0)
			got := rects(r, blue)
			require.Len(t, got, 1)
			assert.InDelta(t, tc.want, got[0].W, 0.01)
		})
	}
}
