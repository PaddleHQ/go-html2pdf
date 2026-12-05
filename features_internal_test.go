package html2pdf

import (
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
