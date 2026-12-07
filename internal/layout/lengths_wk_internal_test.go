package layout

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestLengthsTruncateLikeQtWebKit checks that fractional lengths lay out
// like the whole pixels wkhtmltopdf 0.12.6 truncates them to: each case
// places a marker exactly where the same markup with the whole-pixel length
// does, as measured from wkhtmltopdf's output.
func TestLengthsTruncateLikeQtWebKit(t *testing.T) {
	cases := []struct {
		name      string
		frac, int string // markup around the marker X
	}{
		{"margin-top", `<div style="margin-top:11.9px">X</div>`, `<div style="margin-top:11px">X</div>`},
		{"em margin", `<div style="font-size:14px;margin-top:0.83em">X</div>`, `<div style="font-size:14px;margin-top:11px">X</div>`},
		{"default h2 margins", `<div>A</div><h2 style="font-size:14px;line-height:12px">H</h2>X`, `<div>A</div><h2 style="font-size:14px;line-height:12px;margin:11px 0">H</h2>X`},
		{"negative margin", `<div style="margin-left:20px"><div style="margin-left:-5.7px">X</div></div>`, `<div style="margin-left:15px">X</div>`},
		{"percentage margin", `<div style="margin-left:7.7%">X</div>`, `<div style="margin-left:68px">X</div>`},
		{"padding", `<div style="padding:2.5px 0 0 10.9px">X</div>`, `<div style="padding:2px 0 0 10px">X</div>`},
		{"height", `<div style="height:11.9px"></div><div style="height:0.5px"></div>X`, `<div style="height:11px"></div>X`},
		{"border", `<div style="border-left:2.7px solid;border-top:1.5px solid">X</div>`, `<div style="border-left:2px solid;border-top:1px solid">X</div>`},
		{"nearly whole border", `<div style="border-top:0.99px solid">X</div>`, `<div style="border-top:1px solid">X</div>`},
		{"text-indent", `<div style="text-indent:10.9px">X</div>`, `<div style="text-indent:10px">X</div>`},
		{"line-height", `<div style="line-height:12.9px">A<br>X</div>`, `<div style="line-height:12px">A<br>X</div>`},
		{"letter-spacing", `<div style="letter-spacing:1.7px">AAA <b>X</b></div>`, `<div style="letter-spacing:1px">AAA <b>X</b></div>`},
		{"word-spacing", `<div style="word-spacing:2.7px">A A A <b>X</b></div>`, `<div style="word-spacing:2px">A A A <b>X</b></div>`},
		{"relative offset", `<div style="position:relative;top:3.7px;left:3.7px">X</div>`, `<div style="position:relative;top:3px;left:3px">X</div>`},
		{"border-spacing", `<table style="border-spacing:5.8px"><tr><td>A</td><td>X</td></tr></table>`, `<table style="border-spacing:5px"><tr><td>A</td><td>X</td></tr></table>`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := find(t, run(t, reset+tc.frac, 896, 0), "X")
			want := find(t, run(t, reset+tc.int, 896, 0), "X")
			assert.InDelta(t, want.X, got.X, 0.001, "x")
			assert.InDelta(t, want.Y, got.Y, 0.001, "y")
		})
	}
}

// TestFontSizeRoundsForTextOnly checks that text is set in the computed
// font size rounded to whole pixels, half up, while em lengths and em font
// sizes resolve against the fractional computed size, as measured from
// wkhtmltopdf 0.12.6.
func TestFontSizeRoundsForTextOnly(t *testing.T) {
	cases := []struct {
		name, html string
		size, x    float64 // the marker's text size and left edge
	}{
		{"rounds up", `<div style="font-size:13.6px">X</div>`, 14, 0},
		{"rounds half up", `<div style="font-size:13.5px">X</div>`, 14, 0},
		{"rounds down", `<div style="font-size:13.49px">X</div>`, 13, 0},
		{"em margin uses the computed size", `<div style="font-size:13.6px;margin-left:10em">X</div>`, 14, 136},
		{"em font size inherits the computed size", `<div style="font-size:13.6px"><div style="font-size:2em">X</div></div>`, 27, 0},
		{"zero stays zero", `<div style="font-size:13.6px"><span style="font-size:0">X</span></div>`, 0, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			it := find(t, run(t, reset+tc.html, 896, 0), "X")
			assert.InDelta(t, tc.size, it.Size, 0.001, "size")
			assert.InDelta(t, tc.x, it.X, 0.001, "x")
		})
	}
}

// TestMiddleCellRoundsDown checks that a middle-aligned cell's content
// moves down by half the spare height in whole pixels, rounded down, as
// QtWebKit's integer division does.
func TestMiddleCellRoundsDown(t *testing.T) {
	row := func(valign string, pad int) string {
		return fmt.Sprintf(`<table cellspacing="0" cellpadding="0"><tr>`+
			`<td><div style="height:31px"></div></td>`+
			`<td valign="%s" style="padding-top:%dpx">X</td></tr></table>`, valign, pad)
	}
	got := find(t, run(t, reset+row("middle", 0), 896, 0), "X")
	want := find(t, run(t, reset+row("top", 5), 896, 0), "X")
	assert.InDelta(t, want.Y, got.Y, 0.001, "11px spare moves the content 5px")
}
