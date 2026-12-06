package html2pdf

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/layout"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func textItem(t *testing.T, st *objState, sub string) layout.Item {
	t.Helper()
	for i := range st.res.Items {
		if it := &st.res.Items[i]; it.Kind == layout.IText && strings.Contains(it.Text, sub) {
			return *it
		}
	}
	require.Failf(t, "no text item", "no text item containing %q", sub)
	return layout.Item{}
}

func TestMediaQueries(t *testing.T) {
	const html = `<style>
		p { color: #010000 }
		@media print { p { color: #020000 } }
		@media screen { .s { color: #030000 } }
		@media screen and (min-width: 500px) { .w { color: #040000 } }
		@media (max-width: 300px) { .w { color: #050000 } }
		@media not print { .n { color: #060000 } }
		@media screen { @media (min-width: 100px) { .nest { color: #070000 } } }
	</style><p>base</p><p class="s">screen</p><p class="w">wide</p><p class="n">notprint</p><p class="nest">nested</p>`
	red := func(st *objState, sub string) int {
		return int(math.Round(textItem(t, st, sub).Color.R * 255))
	}
	d := New()
	d.AddHTML(html)
	o := d.objects[0]
	st := render(t, d).objs[0]
	// The default viewport is 0px wide: max-width rules apply, min-width
	// rules do not.
	for sub, want := range map[string]int{"base": 1, "screen": 3, "wide": 5, "notprint": 6, "nested": 1} {
		assert.Equal(t, want, red(st, sub), "screen: %q matched rule", sub)
	}
	o.opts.PrintMediaType = true
	st = render(t, d).objs[0]
	for sub, want := range map[string]int{"base": 2, "screen": 2, "wide": 5, "notprint": 2, "nested": 2} {
		assert.Equal(t, want, red(st, sub), "print: %q matched rule", sub)
	}
	// <style media> and a narrow viewport
	d = New()
	d.AddHTML(`<style media="print">p{color:#020000}</style><style>@media (max-width:300px){p{color:#050000}}</style><p>x</p>`,
		ViewportSize("280x600"))
	assert.Equal(t, 5, red(render(t, d).objs[0], "x"), "viewport-size media query")
}

// TestMediaQueryViewport checks the environment media queries see, as
// measured with wkhtmltopdf 0.12.6, through @media rules and the media
// attribute of <style> and <link>.
func TestMediaQueryViewport(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "narrow.css"), []byte(".l{color:#0b0000}"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "wide.css"), []byte(".l{color:#0c0000}"), 0o644))
	page := `<style>
		p { color: #010000 }
		@media (max-width: 600px) { .mw { color: #020000 } }
		@media (min-width: 601px) { .mw { color: #030000 } }
		@media only screen and (max-device-width: 600px) { .dw { color: #040000 } }
		@media (device-width: 1366px) and (device-height: 768px) { .dw { color: #050000 } }
		@media (orientation: landscape) { .or { color: #060000 } }
		@media (max-height: 0px) { .h { color: #070000 } }
		@media (min-height: 600px) { .h { color: #080000 } }
		@media (-webkit-min-device-pixel-ratio: 2) { .r { color: #090000 } }
	</style>
	<style media="(max-width: 600px)">.s { color: #0a0000 }</style>
	<style media="screen and (min-width: 601px)">.s { color: #0d0000 }</style>
	<link rel=stylesheet href="narrow.css" media="only screen and (max-width: 600px)">
	<link rel=stylesheet href="wide.css" media="screen and (min-width: 601px)">
	<p class=mw>Xmw</p><p class=dw>Xdw</p><p class=or>Xor</p><p class=h>Xh</p><p class=r>Xr</p><p class=s>Xs</p><p class=l>Xl</p>`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "page.html"), []byte(page), 0o644))
	for _, c := range []struct {
		name string
		g    []Option
		opts []PageOption
		want map[string]int
	}{
		// no --viewport-size: a 0x0 viewport, whatever the page
		{
			"default", nil, nil,
			map[string]int{"mw": 2, "dw": 5, "or": 1, "h": 7, "r": 1, "s": 10, "l": 11},
		},
		{
			"landscape A3 zoomed",
			[]Option{Orientation("Landscape"), PageSize("A3")},
			[]PageOption{Zoom(2), DisableSmartShrinking(true)},
			map[string]int{"mw": 2, "dw": 5, "or": 1, "h": 7, "r": 1, "s": 10, "l": 11},
		},
		{
			"print media", nil,
			[]PageOption{PrintMediaType(true)},
			map[string]int{"mw": 2, "dw": 5, "or": 1, "h": 7, "r": 1, "s": 10, "l": 1},
		},
		{
			"viewport 800x600", nil,
			[]PageOption{ViewportSize("800x600")},
			map[string]int{"mw": 3, "dw": 5, "or": 6, "h": 8, "r": 1, "s": 13, "l": 12},
		},
		{
			"viewport 500", nil,
			[]PageOption{ViewportSize("500")},
			map[string]int{"mw": 2, "dw": 5, "or": 1, "h": 1, "r": 1, "s": 10, "l": 11},
		},
		{
			"invalid viewport", nil,
			[]PageOption{ViewportSize("800x600px")},
			map[string]int{"mw": 2, "dw": 5, "or": 1, "h": 7, "r": 1, "s": 10, "l": 11},
		},
		{
			"dpi 192",
			[]Option{DPI(192)},
			nil,
			map[string]int{"mw": 2, "dw": 5, "or": 1, "h": 7, "r": 9, "s": 10, "l": 11},
		},
		// opt-in: the page content box in CSS px (about 900x1300 for A4)
		{
			"LayoutMediaQueries", nil,
			[]PageOption{LayoutMediaQueries(true)},
			map[string]int{"mw": 3, "dw": 1, "or": 1, "h": 8, "r": 1, "s": 13, "l": 12},
		},
		{
			"LayoutMediaQueries landscape",
			[]Option{Orientation("Landscape")},
			[]PageOption{LayoutMediaQueries(true)},
			map[string]int{"mw": 3, "dw": 1, "or": 6, "h": 8, "r": 1, "s": 13, "l": 12},
		},
		{
			"LayoutMediaQueries with viewport", nil,
			[]PageOption{LayoutMediaQueries(true), ViewportSize("400x300")},
			map[string]int{"mw": 2, "dw": 4, "or": 6, "h": 1, "r": 1, "s": 10, "l": 11},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := New(c.g...)
			d.AddPage(filepath.Join(dir, "page.html"), append([]PageOption{EnableLocalFileAccess(true)}, c.opts...)...)
			st := render(t, d).objs[0]
			for sub, want := range c.want {
				assert.Equal(t, want, int(math.Round(textItem(t, st, "X"+sub).Color.R*255)), "%q matched rule", sub)
			}
		})
	}
}

func TestRGBA(t *testing.T) {
	d := New()
	d.AddHTML(`<p style="color:rgba(255,0,0,0.5)">half</p><p style="color:rgba(0, 0, 255, 0.25)">quarter</p>
		<div style="background:rgba(0,128,0,.2);border:2px solid rgba(0,0,0,0.1);height:10px"></div>
		<p style="color:#f00;color:#ff000080">hex</p><p style="color:hsla(120,100%,50%,0.3)">hsl</p>`)
	st := render(t, d).objs[0]
	check := func(sub string, r, g, b, a float64) {
		c := textItem(t, st, sub).Color
		assert.LessOrEqual(t, math.Abs(c.R-r)+math.Abs(c.G-g)+math.Abs(c.B-b)+math.Abs(c.A-a), 0.02, "%s: %+v", sub, c)
	}
	check("half", 1, 0, 0, 0.5)
	check("quarter", 0, 0, 1, 0.25)
	check("hex", 1, 0, 0, 1) // #rrggbbaa is dropped, as in QtWebKit
	check("hsl", 0, 1, 0, 0.3)
	found := false
	for _, it := range st.res.Items {
		if it.Kind == layout.IRect && math.Abs(it.Color.A-0.2) < 0.01 && it.Deco != nil && math.Abs(it.Deco.BC[0].A-0.1) < 0.01 {
			found = true
		}
	}
	assert.True(t, found, "rgba background/border not found")
	_, err := d.Bytes()
	require.NoError(t, err)
}

func TestFlexEndToEnd(t *testing.T) {
	d := New()
	// without -webkit-box: the modern model, where flex:1 is a zero basis
	d.AddHTML(`<body style="margin:0"><div style="display:-ms-flexbox;display:flex">
		<div style="-ms-flex:1;flex:1">left</div><div style="-ms-flex:1;flex:1">right</div></div>`)
	st := render(t, d).objs[0]
	l, r := textItem(t, st, "left"), textItem(t, st, "right")
	assert.InDelta(t, l.Y, r.Y, 1e-9, "flex columns share a row")
	assert.InDelta(t, st.vw/2, r.X, 0.5, "right column starts at half the viewport")
}

const testSVG = `<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg" width="120" height="60" viewBox="0 0 120 60">
	<rect width="120" height="60" fill="#369"/><circle cx="60" cy="30" r="20" fill="url(#g)"/>
	<defs><linearGradient id="g"><stop offset="0" stop-color="#fff"/><stop offset="1" stop-color="#f00"/></linearGradient></defs>
	<path d="M10 50 L30 10 A10 10 0 0 1 50 50 Z" stroke="black" fill="none"/><text x="60" y="55" text-anchor="middle">hi</text></svg>`

func TestSVG(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "a.svg"), []byte(testSVG), 0o644))
	d := New()
	d.AddHTML(`<body style="margin:0"><img src="a.svg"><img src="a.svg" width="240">
		<svg width="50" height="40" viewBox="0 0 10 8"><rect width="10" height="8" fill="currentColor"/></svg>
		<svg viewBox="0 0 20 10" style="width:100px"><circle cx="5" cy="5" r="5"/></svg>
		<div style="background:url(a.svg) no-repeat;height:60px"></div>
		<img src="data:image/svg+xml;utf8,%3Csvg xmlns='http://www.w3.org/2000/svg' width='10' height='10'%3E%3Crect width='10' height='10'/%3E%3C/svg%3E">`,
		BaseURL(dir+"/"), EnableLocalFileAccess(true))
	r := render(t, d)
	var sizes [][2]float64
	for _, it := range r.objs[0].res.Items {
		if it.Kind == layout.IImage {
			sizes = append(sizes, [2]float64{it.W, it.H})
		}
	}
	want := [][2]float64{{120, 60}, {240, 120}, {50, 40}, {100, 50}, {10, 10}}
	require.Len(t, sizes, len(want), "image items")
	for i := range want {
		assert.InDelta(t, want[i][0], sizes[i][0], 0.5, "svg %d width", i)
		assert.InDelta(t, want[i][1], sizes[i][1], 0.5, "svg %d height", i)
	}
	d.opts.NoPDFCompression = true
	data, err := d.Bytes()
	require.NoError(t, err)
	pdfPages(t, data)
	// vector output: no raster image objects, but path operators and a shading
	assert.NotContains(t, string(data), "/Subtype /Image", "SVG was rasterised")
	assert.Contains(t, string(data), "/ShadingType", "gradient not written as a PDF shading")
}

func TestBidi(t *testing.T) {
	d := New()
	d.AddHTML(`<body style="margin:0;font-family:Arial">
		<p dir="rtl">שלום עולם</p>
		<p>abc אבג def</p>
		<p dir="rtl" id="mixed">אבג abc 123</p>
		<p style="direction:rtl;text-align:left">שמאל</p>
		<p dir="rtl">(דה)</p>`)
	st := render(t, d).objs[0]
	vw := st.vw

	// pure RTL paragraph: drawn in visual order and aligned to the right
	it := textItem(t, st, "םולש")
	assert.Equal(t, "םלוע םולש", it.Text, "RTL text")
	assert.InDelta(t, vw, it.X+it.W, 0.5, "RTL paragraph right edge")
	// Hebrew embedded in an LTR paragraph keeps its place but is reversed
	a, heb, def := textItem(t, st, "abc"), textItem(t, st, "גבא"), textItem(t, st, "def")
	assert.Less(t, a.X, heb.X, "LTR mixed order: abc before hebrew")
	assert.Less(t, heb.X, def.X, "LTR mixed order: hebrew before def")
	assert.InDelta(t, 0, a.X, 1e-9, "abc starts at the left edge")
	// RTL paragraph with embedded LTR text; the number after Latin text
	// continues the left-to-right run (UAX #9 rule W7): "abc 123 גבא"
	var mixed []layout.Item
	for _, m := range st.res.Items {
		if m.Kind == layout.IText && m.Y > def.Y && m.Y < textItem(t, st, "לאמש").Y {
			mixed = append(mixed, m)
		}
	}
	var visual []string
	for len(mixed) > 0 {
		lo := 0
		for i := range mixed {
			if mixed[i].X < mixed[lo].X {
				lo = i
			}
		}
		visual = append(visual, strings.TrimSpace(mixed[lo].Text))
		mixed = append(mixed[:lo], mixed[lo+1:]...)
	}
	assert.Equal(t, "abc 123 גבא", strings.Join(strings.Fields(strings.Join(visual, " ")), " "), "RTL mixed visual order")
	assert.InDelta(t, 0, textItem(t, st, "לאמש").X, 1e-9, "text-align:left in RTL starts at the left edge")
	// brackets are mirrored
	assert.Equal(t, "(הד)", textItem(t, st, "הד").Text, "mirrored brackets")
	_, err := d.Bytes()
	require.NoError(t, err)
}

func TestBidiArabicShaping(t *testing.T) {
	d := New()
	d.AddHTML(`<p dir="rtl" style="font-family:Arial">سلام</p>`)
	st := render(t, d).objs[0]
	var got string
	for _, it := range st.res.Items {
		if it.Kind == layout.IText {
			got += it.Text
		}
	}
	require.NotEmpty(t, got, "no text")
	// with an Arabic-capable font the letters must be contextual forms, in
	// visual order: final meem, medial alef-less lam…; without one (bare CI
	// machines) the base letters are kept
	if it := textItem(t, st, ""); !it.Face.IsStandard() && it.Face.Has('\uFEB3') {
		assert.Equal(t, "\uFEE1\uFEFC\uFEB3", got, "Arabic text drawn in shaped visual order")
	}
}

func TestCSSVariablesAndCalc(t *testing.T) {
	dir := t.TempDir()
	user := filepath.Join(dir, "user.css")
	require.NoError(t, os.WriteFile(user, []byte(":root { --user-color: #00ff00 }"), 0o644))
	d := New()
	d.AddHTML(`<style>
		:root { --gutter: 40px; --accent: #0000ff }
		@media print { :root { --accent: #ff0000 } }
		body { margin: 0 }
		.box { width: calc(100% - var(--gutter)); height: 10px; background: var(--accent);
			margin-left: calc(var(--gutter) / 2) }
		.narrow { --gutter: calc(50% + 2 * 10px) }
		.label::before { content: var(--prefix, "?") " "; color: var(--user-color) }
		.label { --prefix: "Note:"; font-size: clamp(8px, 2vw, 14px) }
	</style>
	<div style="width:400px"><div class="box"></div></div>
	<div style="width:400px" class="narrow"><div class="box" style="--accent: rgb(0, 128, 0)"></div></div>
	<p class="label">body</p>`, EnableLocalFileAccess(true), UserStyleSheet(user))
	boxes := func(st *objState) []layout.Item {
		var out []layout.Item
		for _, it := range st.res.Items {
			if it.Kind == layout.IRect && it.H == 10 {
				out = append(out, it)
			}
		}
		require.Len(t, out, 2, "boxes")
		return out
	}
	st := render(t, d).objs[0]
	bs := boxes(st)
	// 400px - 40px wide, indented by 40px / 2.
	first := bs[0]
	assert.InDelta(t, 360, first.W, 0.01, "first box width")
	assert.InDelta(t, 20, first.X, 0.01, "first box x")
	assert.InDelta(t, 1, first.Color.B, 1e-9, "first box is blue")
	// --gutter is 50% + 20px, substituted unresolved and so resolved against
	// each use's own base: calc(100% - (50% + 20px)) = 180px wide and
	// calc((50% + 20px) / 2) = 110px from the left of the 400px container.
	second := bs[1]
	assert.InDelta(t, 180, second.W, 0.01, "second box width")
	assert.InDelta(t, 110, second.X, 0.01, "second box x")
	assert.InDelta(t, 128.0/255, second.Color.G, 0.01, "second box is green")
	label := textItem(t, st, "Note:")
	assert.InDelta(t, 1, label.Color.G, 1e-9, "::before color from the user style sheet")
	assert.InDelta(t, 0, label.Color.R, 1e-9, "::before color from the user style sheet")
	body := textItem(t, st, "body")
	assert.InDelta(t, min(14, max(8, st.vw*0.02)), body.Size, 0.01, "clamp() font-size")

	// Print media switches the variable.
	d.objects[0].opts.PrintMediaType = true
	printed := boxes(render(t, d).objs[0])[0]
	assert.InDelta(t, 1, printed.Color.R, 1e-9, "print box is red")
	assert.InDelta(t, 0, printed.Color.B, 1e-9, "print box is red")
}

// TestPriorDropped checks that a page's result does not keep the cell and
// row positions only a smart-shrink relayout reads, shrunk or not.
func TestPriorDropped(t *testing.T) {
	for _, w := range []int{100, 3000} {
		d := New()
		d.AddHTML(fmt.Sprintf(`<table><tr><td><div style="width:%dpx">x</div></td></tr></table>`, w))
		r := render(t, d)
		assert.Nil(t, r.objs[0].res.Prior, "width %d", w)
	}
}
