package layout

import (
	"fmt"
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/css"
	"github.com/PaddleHQ/go-html2pdf/internal/dom"
	"github.com/PaddleHQ/go-html2pdf/internal/font"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// run lays out HTML with the standard (metric-only) fonts so results do
// not depend on the fonts installed on the machine.
func run(t *testing.T, html string, width, pageH float64) *Result {
	t.Helper()
	doc := dom.Parse(html)
	cas := css.NewCascade()
	cas.Add(css.DefaultUA(), css.OriginUA)
	doc.Walk(func(n *dom.Node) bool {
		if n.Type == dom.ElementNode && n.Tag == "style" {
			cas.Add(css.Parse(n.Text(), css.Options{Media: "screen", ViewportWidth: width}), css.OriginAuthor)
		}
		return true
	})
	return Layout(doc, Config{Width: width, PageHeight: pageH, Fonts: font.NewEmptyCollection(), Cascade: cas})
}

func rects(r *Result, c Color) []Item {
	var out []Item
	for i := range r.Items {
		if it := &r.Items[i]; it.Kind == IRect && it.Color == c {
			out = append(out, *it)
		}
	}
	return out
}

var (
	red  = Color{R: 1, A: 1}
	blue = Color{B: 1, A: 1}
)

const reset = `<style>body{margin:0;font:10px/20px Helvetica} p{margin:0}</style>`

func TestBlockFlowAndMarginCollapsing(t *testing.T) {
	r := run(t, reset+`<div style="margin-bottom:30px;height:10px;background:red"></div>
		<div style="margin-top:20px;height:10px;background:blue"></div>
		<div><div style="margin-top:15px;height:5px;background:red"></div></div>`, 400, 0)
	rd, bl := rects(r, red), rects(r, blue)
	require.Len(t, rd, 2, "red rects")
	require.Len(t, bl, 1, "blue rects")
	assert.InDelta(t, 0, rd[0].Y, 0.01, "first block y")
	assert.InDelta(t, 400, rd[0].W, 0.01, "first block w")
	assert.InDelta(t, 40, bl[0].Y, 0.01, "second block y") // margins collapse to max(30, 20)
	assert.InDelta(t, 65, rd[1].Y, 0.01, "nested block y") // child margin collapses through its parent
	assert.InDelta(t, 70, r.Height, 0.01, "height")
}

func TestWebkitAlignBlocks(t *testing.T) {
	for align, want := range map[string]float64{"-webkit-center": 150, "-webkit-right": 300, "-webkit-left": 0, "center": 0} {
		html := fmt.Sprintf(`<div style="text-align:%s"><div style="width:100px;height:10px;background:red"></div></div>`, align)
		r := run(t, reset+html, 400, 0)
		rd := rects(r, red)
		if assert.Len(t, rd, 1, "text-align: %s", align) {
			assert.InDelta(t, want, rd[0].X, 0.01, "text-align: %s", align)
		}
	}
}

func TestValues(t *testing.T) {
	colors := map[string]Color{
		"#f00": red, "#0000ff": blue, "rgb(255, 0, 0)": red, "rgba(0,0,255,1)": blue, "red": red,
		"hsl(240, 100%, 50%)": blue, "transparent": {},
	}
	for in, want := range colors {
		got, ok := css.ParseColor(in)
		if assert.True(t, ok, "ParseColor(%q)", in) {
			assert.InDelta(t, want.R, got.R, 0.01, "ParseColor(%q) R", in)
			assert.InDelta(t, want.G, got.G, 0.01, "ParseColor(%q) G", in)
			assert.InDelta(t, want.B, got.B, 0.01, "ParseColor(%q) B", in)
			assert.InDelta(t, want.A, got.A, 0.01, "ParseColor(%q) A", in)
		}
	}
	for _, in := range []string{"nonsense", "rgb(nan, 0, 0)", "hsl(inf, 100%, 50%)", "rgb(1, 2, 3, 4, 5)"} {
		_, ok := css.ParseColor(in)
		assert.False(t, ok, "ParseColor(%q)", in)
	}
	lc := lenCtx{em: 10, rem: 16, vw: 200, vh: 100}
	lengths := map[string]Length{
		"12px": {V: 12}, "2em": {V: 20}, "1rem": {V: 16}, "50%": {V: 50, U: UPct},
		"1in": {V: 96}, "72pt": {V: 96}, "10vw": {V: 20}, "0": {},
		"1e1px": {V: 10}, "1E1px": {V: 10}, "5e-1em": {V: 5}, "+.5in": {V: 48}, "4q": {V: 3.78},
	}
	for in, want := range lengths {
		got, ok := parseLength(in, lc)
		if assert.True(t, ok, "parseLength(%q)", in) {
			assert.InDelta(t, want.V, got.V, 0.01, "parseLength(%q) value", in)
			assert.Equal(t, want.U, got.U, "parseLength(%q) unit", in)
		}
	}
	for _, in := range []string{"nanpx", "infpx", "0x10px", "1.px", "px", "1e999px", "3furlongs"} {
		_, ok := parseLength(in, lc)
		assert.False(t, ok, "parseLength(%q)", in)
	}
}

func TestUnitlessLengthsAreQuirks(t *testing.T) {
	quirks, strict := lenCtx{em: 10}, lenCtx{em: 10, strict: true}
	got, ok := parseLength("200", quirks)
	assert.True(t, ok, "quirks mode takes a number as px")
	assert.Equal(t, Length{V: 200}, got)
	_, ok = parseLength("200", strict)
	assert.False(t, ok, "standards mode wants a unit")
	for _, in := range []string{"0", "-0", "+0.0", "0px"} {
		got, ok = parseLength(in, strict)
		assert.True(t, ok, "parseLength(%q) in standards mode", in)
		assert.Zero(t, got.V, in)
	}
}

func TestOverflowingLengthsAreClamped(t *testing.T) {
	lc := lenCtx{em: 1e300, rem: 16, vw: 1e300, vh: 100}
	for in, want := range map[string]Length{
		"1e308in": {V: maxLength}, "-1e308in": {V: -maxLength}, "1e300px": {V: maxLength},
		"1e10em": {V: maxLength}, "1e10vw": {V: maxLength}, "1e308%": {V: maxLength, U: UPct},
	} {
		got, ok := parseLength(in, lc)
		if assert.True(t, ok, "parseLength(%q)", in) {
			assert.Equal(t, want, got, "parseLength(%q)", in)
		}
	}
}

func TestUnitlessLengthsOnlyInQuirksMode(t *testing.T) {
	const body = `<div style="width:200;height:10px;background:red"></div>`
	quirks := rects(run(t, reset+body, 400, 1000), red)
	require.Len(t, quirks, 1)
	assert.InDelta(t, 200, quirks[0].W, 0.01, "quirks mode takes 200 as px")
	strict := rects(run(t, "<!DOCTYPE html>"+reset+body, 400, 1000), red)
	require.Len(t, strict, 1)
	assert.InDelta(t, 400, strict[0].W, 0.01, "standards mode drops width: 200")
}

// In quirks mode QtWebKit drops the user-agent sheet's quirky margins (the
// top margin of headings, paragraphs and lists, the bottom margin of
// paragraphs) at the start and end of the body or a table cell. Author
// margins stay.
func TestQuirkyMarginsAtBodyEdges(t *testing.T) {
	const style = `<style>body{margin:0} h3,p{height:10px;font-size:10px}</style>`
	tests := []struct {
		name, html  string
		red, height float64
	}{
		{"quirks", style + `<h3 style="background:red"></h3><p style="background:blue"></p>`, 0, 30},
		{"standards", `<!DOCTYPE html>` + style + `<h3 style="background:red"></h3><p style="background:blue"></p>`, 10, 50},
		{"author margins", style + `<h3 style="background:red;margin-top:10px"></h3><p style="background:blue;margin-bottom:5px"></p>`, 10, 45},
		{"through a div", style + `<div><h3 style="background:red"></h3><p style="background:blue"></p></div>`, 0, 30},
		{"heading bottom stays", style + `<p style="background:red"></p><h3 style="background:blue"></h3>`, 0, 40},
		{"empty block after", style + `<h3 style="background:red"></h3><p style="background:blue"></p><div></div>`, 0, 30},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := run(t, tt.html, 400, 0)
			rd := rects(r, red)
			require.Len(t, rd, 1)
			assert.InDelta(t, tt.red, rd[0].Y, 0.01, "red y")
			assert.InDelta(t, tt.height, r.Height, 0.01, "height")
		})
	}
}

// boxFor returns the first box in b's subtree built for an element with the
// tag.
func boxFor(b *Box, tag string) *Box {
	if b.Node != nil && b.Node.Tag == tag {
		return b
	}
	for _, k := range b.Kids {
		if f := boxFor(k, tag); f != nil {
			return f
		}
	}
	return nil
}

func TestWebkitTextIsTheBodyColor(t *testing.T) {
	cas := css.NewCascade()
	cas.Add(css.DefaultUA(), css.OriginUA)
	c := &ctx{cfg: Config{Width: 400, Fonts: font.NewEmptyCollection(), Cascade: cas}, remSize: 16}
	root := c.buildRoot(dom.Parse(`<body style="color:red"><div style="color:blue"><p style="color:-webkit-text">x`))
	p := boxFor(root, "p")
	require.NotNil(t, p)
	assert.Equal(t, red, p.St.Color, "-webkit-text is the body's color, not the parent's")
}

func TestMarginsCollapseThroughEmptyBlocks(t *testing.T) {
	r := run(t, reset+`<div style="margin-bottom:20px;height:10px;background:red"></div>
		<div style="margin:30px 0"></div><div style="margin:5px 0"></div>
		<div style="margin-top:10px;height:10px;background:blue"></div>`, 400, 0)
	bl := rects(r, blue)
	require.Len(t, bl, 1)
	assert.InDelta(t, 40, bl[0].Y, 0.01, "the empty blocks' margins collapse with their siblings'")
	r = run(t, reset+`<div style="height:10px;background:red"></div><div style="margin:30px 0;padding-top:1px"></div>
		<div style="margin-top:10px;height:10px;background:blue"></div>`, 400, 0)
	bl = rects(r, blue)
	require.Len(t, bl, 1)
	assert.InDelta(t, 71, bl[0].Y, 0.01, "padding keeps a block's margins apart")
}
