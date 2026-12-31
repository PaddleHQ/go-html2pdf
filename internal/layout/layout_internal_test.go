package layout

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/css"
	"github.com/PaddleHQ/go-html2pdf/internal/dom"
	"github.com/PaddleHQ/go-html2pdf/internal/font"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// run lays out HTML with the standard (metric-only) fonts so results do
// not depend on the fonts installed on the machine.
func run(t testing.TB, html string, width, pageH float64) *Result {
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

func find(t *testing.T, r *Result, text string) Item {
	t.Helper()
	for i := range r.Items {
		if it := &r.Items[i]; it.Kind == IText && strings.Contains(it.Text, text) {
			return *it
		}
	}
	require.Failf(t, "text item not found", "no text item containing %q", text)
	return Item{}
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

func TestBoxModel(t *testing.T) {
	r := run(t, reset+`<div style="width:50%;padding:10px;border:5px solid blue;margin:0 auto;background:red">x</div>
		<div style="width:100px;padding:10px;box-sizing:border-box;background:blue;height:30px"></div>`, 400, 0)
	a := rects(r, red)[0]
	assert.InDelta(t, 230, a.W, 0.01, "content-box div w")
	assert.InDelta(t, 85, a.X, 0.01, "content-box div x")
	assert.InDelta(t, 50, a.H, 0.01, "content-box div h")
	assert.InDelta(t, 100, find(t, r, "x").X, 0.01, "text x")
	b := rects(r, blue)[0]
	assert.InDelta(t, 100, b.W, 0.01, "border-box div w")
	assert.InDelta(t, 30, b.H, 0.01, "border-box div h")
	assert.InDelta(t, 50, b.Y, 0.01, "border-box div y")
}

func TestLineBreakingAndAlignment(t *testing.T) {
	// Helvetica at 10px: "aaaa" is 22.24px wide, a space 2.78px.
	r := run(t, reset+`<p style="width:60px">aaaa aaaa aaaa</p><p style="text-align:right;width:100px">zz</p>
		<p style="white-space:nowrap;width:30px">bb bb bb</p><p>c<br>d</p>`, 400, 0)
	var lines []Item
	for _, it := range r.Items {
		if it.Kind == IText && strings.HasPrefix(it.Text, "aaaa") {
			lines = append(lines, it)
		}
	}
	require.Len(t, lines, 2, "wrapped lines")
	require.Equal(t, "aaaa aaaa", lines[0].Text, "first wrapped line")
	require.Equal(t, "aaaa", lines[1].Text, "second wrapped line")
	assert.InDelta(t, 20, lines[1].Base-lines[0].Base, 0.01, "line pitch")
	z := find(t, r, "zz")
	assert.InDelta(t, 100, z.X+z.W, 0.01, "right aligned text end")
	assert.Equal(t, "bb bb bb", find(t, r, "bb").Text, "nowrap text")
	c, d := find(t, r, "c"), find(t, r, "d")
	assert.InDelta(t, 20, d.Base-c.Base, 0.01, "br did not break the line")
}

func TestFloats(t *testing.T) {
	r := run(t, reset+`<div style="float:left;width:100px;height:50px;background:red"></div>
		<div style="float:right;width:50px;height:30px;background:blue"></div>
		<p>text</p><p style="clear:both">below</p>`, 400, 0)
	f := rects(r, blue)[0]
	assert.InDelta(t, 350, f.X, 0.01, "right float x")
	assert.InDelta(t, 0, f.Y, 0.01, "right float y")
	assert.InDelta(t, 100, find(t, r, "text").X, 0.01, "text beside float start")
	b := find(t, r, "below")
	assert.GreaterOrEqual(t, b.Y, 50.0, "cleared text y")
	assert.InDelta(t, 0, b.X, 0.01, "cleared text x")
	// a float's container with overflow:hidden grows to contain it
	r = run(t, reset+`<div style="overflow:hidden;background:red"><div style="float:left;width:10px;height:44px"></div></div>`, 400, 0)
	assert.InDelta(t, 44, rects(r, red)[0].H, 0.01, "clearfix height")
}

func TestInlineBlockAndAbsolute(t *testing.T) {
	r := run(t, reset+`<div><span style="display:inline-block;width:80px;height:40px;background:red"></span><span
		style="display:inline-block;width:80px;height:40px;background:blue"></span></div>
		<div style="position:relative;height:100px"><div style="position:absolute;right:10px;bottom:5px;width:20px;height:20px;background:red"></div></div>`, 400, 0)
	a, b := rects(r, red)[0], rects(r, blue)[0]
	assert.InDelta(t, 0, a.X, 0.01, "first inline-block x")
	assert.InDelta(t, 80, b.X, 0.01, "second inline-block x")
	assert.InDelta(t, a.Y, b.Y, 0.01, "inline-blocks y")
	abs := rects(r, red)[1]
	assert.InDelta(t, 370, abs.X, 0.01, "absolute box x")
	assert.InDelta(t, r.Height-25, abs.Y, 0.01, "absolute box y")
}

func TestAbsoluteTopBottomStretch(t *testing.T) {
	// Basic top+bottom stretch with height:auto.
	r := run(t, reset+`<div style="position:relative;height:100px">
		<div style="position:absolute;top:10px;bottom:20px;left:0;right:0;background:red"></div>
	</div>`, 400, 0)
	box := rects(r, red)[0]
	assert.InDelta(t, 10, box.Y, 0.01, "stretched box y")
	assert.InDelta(t, 70, box.H, 0.01, "stretched box height")

	// With margin, padding, and border (content-box and border-box).
	r = run(t, reset+`<div style="position:relative;height:100px">
		<div style="position:absolute;top:10px;bottom:10px;left:0;width:50px;margin:5px 0;padding:6px 0;border-top:2px solid black;border-bottom:2px solid black;background:red"></div>
		<div style="position:absolute;top:10px;bottom:10px;left:60px;width:50px;margin:5px 0;padding:6px 0;border-top:2px solid black;border-bottom:2px solid black;box-sizing:border-box;background:blue"></div>
	</div>`, 400, 0)
	cb, bb := rects(r, red)[0], rects(r, blue)[0]
	assert.InDelta(t, 15, cb.Y, 0.01, "content-box y")
	assert.InDelta(t, 70, cb.H, 0.01, "content-box border-box height")
	assert.InDelta(t, 15, bb.Y, 0.01, "border-box y")
	assert.InDelta(t, 70, bb.H, 0.01, "border-box height")

	// Explicit height wins over top+bottom stretch.
	r = run(t, reset+`<div style="position:relative;height:100px">
		<div style="position:absolute;top:10px;bottom:10px;left:0;width:50px;height:30px;background:red"></div>
	</div>`, 400, 0)
	box = rects(r, red)[0]
	assert.InDelta(t, 10, box.Y, 0.01, "explicit height y")
	assert.InDelta(t, 30, box.H, 0.01, "explicit height wins")

	// max-height clamps stretched height, and negative available height clamps to 0.
	r = run(t, reset+`<div style="position:relative;height:100px">
		<div style="position:absolute;top:10px;bottom:10px;left:0;width:50px;max-height:40px;background:red"></div>
		<div style="position:absolute;top:60px;bottom:60px;left:60px;width:50px;background:blue"></div>
	</div>`, 400, 0)
	assert.InDelta(t, 40, rects(r, red)[0].H, 0.01, "max-height clamps stretched height")
	assert.InDelta(t, 0, rects(r, blue)[0].H, 0.01, "over-constrained insets clamp to 0")

	// Flex container with top+bottom stretch gets definite height.
	r = run(t, reset+`<div style="position:relative;height:100px">
		<div style="position:absolute;top:10px;bottom:10px;left:0;width:50px;display:flex;align-items:flex-end;background:red">
			<div style="width:20px;height:20px;background:blue"></div>
		</div>
	</div>`, 400, 0)
	assert.InDelta(t, 80, rects(r, red)[0].H, 0.01, "flex container stretched height")
	assert.InDelta(t, 70, rects(r, blue)[0].Y, 0.01, "flex item aligned to stretched bottom")

	// Only top set (bottom auto) keeps content height.
	r = run(t, reset+`<div style="position:relative;height:100px">
		<div style="position:absolute;top:10px;left:0;width:50px;background:red"></div>
	</div>`, 400, 0)
	assert.InDelta(t, 0, rects(r, red)[0].H, 0.01, "top-only auto height unchanged")
}

func TestTable(t *testing.T) {
	r := run(t, reset+`<style>table{border-spacing:0;width:300px} td{padding:0}</style>
		<table><tr><td style="width:100px;background:red">a</td><td style="background:blue">b</td></tr>
		<tr><td colspan="2" style="background:red;height:40px;vertical-align:bottom">wide</td></tr></table>`, 400, 0)
	rd, bl := rects(r, red), rects(r, blue)
	assert.InDelta(t, 100, rd[0].W, 0.01, "columns: red w")
	assert.InDelta(t, 100, bl[0].X, 0.01, "columns: blue x")
	assert.InDelta(t, 200, bl[0].W, 0.01, "columns: blue w")
	assert.InDelta(t, 300, rd[1].W, 0.01, "spanning cell w")
	assert.InDelta(t, 40, rd[1].H, 0.01, "spanning cell h")
	assert.InDelta(t, 20, rd[1].Y, 0.01, "spanning cell y")
	w := find(t, r, "wide")
	assert.InDelta(t, 60, w.Y+w.H, 0.01, "bottom-aligned text end")
	// auto table shrinks to its content
	r = run(t, reset+`<style>table{border-spacing:0} td{padding:0;background:red}</style><table><tr><td>aaaa</td></tr></table>`, 400, 0)
	// "aaaa" is 22.25px, 22 in whole pixels
	assert.InDelta(t, 22, rects(r, red)[0].W, 0.01, "auto table cell width")
}

func TestPaginationKeepsBoxesWhole(t *testing.T) {
	// 5 lines of 20px on 50px pages: two lines per page, none straddling.
	r := run(t, reset+`<p>l1<br>l2<br>l3<br>l4<br>l5</p>`, 400, 50)
	for i, want := range []float64{0, 20, 50, 70, 100} {
		it := find(t, r, "l"+string(rune('1'+i)))
		top := it.Base - (it.Base - it.Y)
		assert.InDelta(t, math.Floor(want/50), math.Floor(it.Base/50), 1e-9, "line %d page", i+1)
		assert.InDelta(t, want, top, 6, "line %d y, want about %v", i+1, want)
	}
	// an unbreakable block moves to the next page; a breakable one does not
	r = run(t, reset+`<div style="height:30px"></div><div style="height:40px;background:red;page-break-inside:avoid"></div>
		<div style="height:30px;background:blue"></div>`, 400, 50)
	assert.InDelta(t, 50, rects(r, red)[0].Y, 0.01, "avoid block y")
	assert.InDelta(t, 90, rects(r, blue)[0].Y, 0.01, "following block y")
	// table header rows repeat after a page break
	r = run(t, reset+`<style>table{border-spacing:0} td,th{padding:0}</style><table><thead><tr><th>HEAD</th></tr></thead>
		<tbody><tr><td>r1</td></tr><tr><td>r2</td></tr></tbody></table>`, 400, 50)
	heads := 0
	for _, it := range r.Items {
		if it.Kind == IText && it.Text == "HEAD" {
			heads++
		}
	}
	// r2 keeps the 27px it takes at its screen-layout offset, 40, where its
	// glyphs cross 50: it ends at 97, short of the third page.
	assert.Equal(t, 2, heads, "header draw count")
}

func TestLinksAnchorsHeadings(t *testing.T) {
	r := run(t, reset+`<h2 id="top">Title <b>here</b></h2><p><a href="#top">go</a> <a name="n"></a></p>`, 400, 0)
	var link, anchors, heading int
	for _, it := range r.Items {
		switch it.Kind {
		case ILink:
			link++
			assert.Equal(t, "#top", it.URL, "link url")
			assert.Positive(t, it.W, "link width")
			assert.Positive(t, it.H, "link height")
		case IAnchor:
			anchors++
		case IHeading:
			heading++
			assert.Equal(t, 2, it.Heading, "heading level")
			assert.Equal(t, "Title here", it.Text, "heading text")
		}
	}
	assert.Equal(t, 1, link, "links")
	assert.Equal(t, 2, anchors, "anchors")
	assert.Equal(t, 1, heading, "headings")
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
	m, k := listMarker(listUpperRoman, 14)
	assert.Equal(t, "XIV.", m, "roman marker")
	assert.Equal(t, markerText, k, "roman marker kind")
	m, _ = listMarker(listLowerAlpha, 28)
	assert.Equal(t, "ab.", m, "alpha marker")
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

func TestMinContentBreaksLikeLines(t *testing.T) {
	// no break opportunity in any of these, so the min-content width of a
	// float in a 1px container equals its max-content width
	for _, text := range []string{"aa\u00a0bb", "-abc", "a\u2002b", "中\u0301x"} {
		width := func(cw float64) float64 {
			html := fmt.Sprintf(`<div style="width:%gpx"><div style="float:left;background:red">%s</div></div>`, cw, text)
			rd := rects(run(t, reset+html, 400, 0), red)
			require.Len(t, rd, 1, "float in %gpx: %q", cw, text)
			return rd[0].W
		}
		assert.InDelta(t, width(400), width(1), 0.01, "min-content of %q", text)
	}
}

func TestMinContentBreaksAtZeroWidthSpace(t *testing.T) {
	width := func(cw float64, text string) float64 {
		html := fmt.Sprintf(`<div style="width:%gpx"><div style="float:left;background:red">%s</div></div>`, cw, text)
		rd := rects(run(t, reset+html, 400, 1000), red)
		require.Len(t, rd, 1, "float in %gpx: %q", cw, text)
		return rd[0].W
	}
	assert.InDelta(t, width(400, "WWWW"), width(1, "WWWW\u200bWWWW"), 0.01, "min-content breaks at U+200B")
	assert.InDelta(t, width(400, "WWWW"), width(1, "WW\u200bWWWW\u200b"), 0.01, "U+200B adds no width")
}

func TestCSSString(t *testing.T) {
	attr := func(name string) string { return "<" + name + ">" }
	assert.Equal(t, "aA-<title>z", cssString(`"a\41 -" attr( title ) 'z'`, attr))
	assert.Equal(t, "x", cssString(`"x" attr(open`, attr), "unclosed attr()")
	assert.Equal(t, "�", cssString(`"\0"`, attr), "NUL escape")
}

func TestInlineSVGGetsAncestorCustomProperties(t *testing.T) {
	doc := dom.Parse(`<html style="--a:1;--b:2"><body style="--b:3"><p style="--c:4"><svg></svg></p></body></html>`)
	cas := css.NewCascade()
	cas.Add(css.DefaultUA(), css.OriginUA)
	var inherited map[string]string
	Layout(doc, Config{
		Width: 400, Fonts: font.NewEmptyCollection(), Cascade: cas,
		InlineSVG: func(_ *dom.Node, inh map[string]string, _ float64) (string, float64, float64, bool) {
			inherited = inh
			return "svg1", 30, 15, true
		},
	})
	for name, want := range map[string]string{"--a": "1", "--b": "3", "--c": "4"} {
		assert.Equal(t, want, inherited[name], name)
	}
}

func TestInlineSVGGetsParentAndRootFontSize(t *testing.T) {
	doc := dom.Parse(`<html style="font-size:20px"><body><p style="font-size:10px;color:red"><svg></svg></p></body></html>`)
	cas := css.NewCascade()
	cas.Add(css.DefaultUA(), css.OriginUA)
	var inherited map[string]string
	var root float64
	r := Layout(doc, Config{
		Width: 400, Fonts: font.NewEmptyCollection(), Cascade: cas,
		InlineSVG: func(_ *dom.Node, inh map[string]string, rootFontSize float64) (string, float64, float64, bool) {
			inherited, root = inh, rootFontSize
			return "svg1", 30, 15, true
		},
	})
	assert.InDelta(t, 20, root, 1e-9, "root font size")
	assert.Equal(t, "10px", inherited["font-size"], "parent font size")
	assert.Equal(t, "rgba(255,0,0,1)", inherited["color"], "parent color")
	var img []Item
	for i := range r.Items {
		if r.Items[i].Kind == IImage {
			img = append(img, r.Items[i])
		}
	}
	require.Len(t, img, 1, "image items")
	assert.Equal(t, "svg1", img[0].Src)
	assert.InDelta(t, 30, img[0].W, 1e-9, "image width")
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

// QtWebKit's font metrics come from FreeType rounded to whole pixels:
// ascent and descent each round up, so line-height: normal is their sum.
func TestLineHeightNormalRoundsMetrics(t *testing.T) {
	r := run(t, `<style>body{margin:0;font:10px Helvetica}</style>aaaa<br>bbbb<br>cccc`, 400, 0)
	f := font.Standard("Helvetica")
	want := math.Ceil(f.Ascent()/100) + math.Ceil(f.Descent()/100)
	assert.InDelta(t, 3*want, r.Height, 0.01, "three lines")
	a, b := find(t, r, "aaaa"), find(t, r, "bbbb")
	assert.InDelta(t, want, b.Y-a.Y, 0.01, "line pitch")
}

// QtWebKit's line metrics are whole pixels: a numeric line-height
// multiplies the rounded font size and truncates, and the half-leading
// above the text is truncated.
func TestLineMetricsAreWholePixels(t *testing.T) {
	c := &ctx{cfg: Config{Width: 800, Fonts: font.NewEmptyCollection()}, remSize: 16, faces: map[faceKey]*font.Selection{}}
	root := c.computeStyle(nil, nil)
	for _, tc := range []struct {
		size, lineHeight string
		asc, desc, lh    float64
	}{
		{"10px", "20px", 13, 7, 20},  // ascent 10, descent 3: 3.5 above truncates
		{"10px", "21px", 14, 7, 21},  // 4 above and below
		{"11px", "1.15", 10, 2, 12},  // 12.65 truncates; -1 above
		{"13.5px", "1.5", 15, 6, 21}, // 14 × 1.5
	} {
		st := c.computeStyle(cascaded(map[string]string{
			"font-family": "Helvetica", "font-size": tc.size, "line-height": tc.lineHeight,
		}), root)
		asc, desc, lh := c.metrics(st)
		assert.InDelta(t, tc.lh, lh, 0.001, "%s/%s line height", tc.size, tc.lineHeight)
		assert.InDelta(t, tc.asc, asc, 0.001, "%s/%s ascent", tc.size, tc.lineHeight)
		assert.InDelta(t, tc.desc, desc, 0.001, "%s/%s descent", tc.size, tc.lineHeight)
	}
}

// In quirks mode a line of atoms with no text leaves out the block's strut,
// so it is only as tall as the atoms; in standards mode the strut stays.
func TestAtomOnlyLinesInQuirksMode(t *testing.T) {
	const body = `<div><span style="display:inline-block;width:10px;height:10px;background:red"></span></div>` +
		`<div style="height:5px;background:blue"></div>`
	bl := rects(run(t, reset+body, 400, 0), blue)
	require.Len(t, bl, 1)
	assert.InDelta(t, 10, bl[0].Y, 0.01, "quirks: the line is the atom's height")
	bl = rects(run(t, "<!DOCTYPE html>"+reset+body, 400, 0), blue)
	require.Len(t, bl, 1)
	assert.Greater(t, bl[0].Y, 10.0, "standards: the strut adds to the line")
	bl = rects(run(t, reset+`<div><span style="display:inline-block;width:10px;height:10px"></span>x</div>`+
		`<div style="height:5px;background:blue"></div>`, 400, 0), blue)
	require.Len(t, bl, 1)
	assert.InDelta(t, 20, bl[0].Y, 0.01, "quirks: text keeps the strut")
}

// TestIntrinsicWidthsInWholePixelWords checks QtWebKit's simple text
// measure, as wkhtmltopdf 0.12.6 lays shrink-to-fit boxes out: intrinsic
// widths take each word and each space in whole pixels, while line breaking
// rounds a word together with the space before it, so text set at its
// max-content width wraps when that comes out a pixel wider.
func TestIntrinsicWidthsInWholePixelWords(t *testing.T) {
	float := func(size int, text string) *Result {
		return run(t, reset+fmt.Sprintf(`<div style="float:left;background:red;font-size:%dpx">%s</div>`, size, text), 400, 0)
	}
	// At 10px W is 9.44 (28.31 for three), a space 2.78: 28+3+28 either way.
	r := float(10, "WWW WWW")
	rd := rects(r, red)
	require.Len(t, rd, 1)
	assert.InDelta(t, 59, rd[0].W, 0.01, "words and space in whole pixels")
	assert.InDelta(t, 20, rd[0].H, 0.01, "one line")
	// At 12px "aa" is 13.34, a space 3.33: 13+3+13 is 29, but the space and
	// the second word together are 16.67, 17.
	r = float(12, "aa aa")
	rd = rects(r, red)
	require.Len(t, rd, 1)
	assert.InDelta(t, 29, rd[0].W, 0.01, "max-content width")
	assert.InDelta(t, 40, rd[0].H, 0.01, "the second word wraps")
	rd = rects(float(10, "WWWWW"), red)
	require.Len(t, rd, 1)
	assert.InDelta(t, 47, rd[0].W, 0.01, "a word's width in whole pixels")
}

// TestPreformattedIntrinsicWidth checks that preserved text is measured for
// intrinsic widths as it is laid out, word by word in whole pixels, so a
// shrink-to-fit box holds it.
func TestPreformattedIntrinsicWidth(t *testing.T) {
	for _, ws := range []string{"pre", "pre-wrap"} {
		r := run(t, reset+`<div style="float:left;background:red;font-size:12px;white-space:`+ws+`">aa  aa	aa</div>`, 400, 0)
		rd := rects(r, red)
		require.Len(t, rd, 1)
		// 13 + 2×3 + 13 + 8×3 + 13
		assert.InDelta(t, 69, rd[0].W, 0.01, "%s width", ws)
		assert.InDelta(t, 20, rd[0].H, 0.01, "%s on one line", ws)
	}
}

// TestTextRunsStartOnWholePixels checks that a run of text after another
// starts where the words and spaces before it end in whole pixels, as in
// wkhtmltopdf 0.12.6, not where their exact advances do.
func TestTextRunsStartOnWholePixels(t *testing.T) {
	// At 12px "aa" is 13.34 and a space 3.33: 13 and 3.
	r := run(t, reset+`<p style="font-size:12px"><span>aa aa </span><b>bb</b></p>`, 400, 0)
	assert.InDelta(t, 32, find(t, r, "bb").X, 0.01)
}

// QtWebKit sizes an image that failed to load to its alt text, draws a
// light gray outline in its content box, and draws the alt text only where
// it fits inside that outline.
func TestBrokenImageOutline(t *testing.T) {
	gray := Color{R: 0xc0 / 255.0, G: 0xc0 / 255.0, B: 0xc0 / 255.0, A: 1}
	outline := func(r *Result) (x0, y0, x1, y1 float64) {
		rs := rects(r, gray)
		require.Len(t, rs, 4, "outline sides")
		x0, y0 = rs[0].X, rs[0].Y
		for _, it := range rs {
			x0, y0 = min(x0, it.X), min(y0, it.Y)
			x1, y1 = max(x1, it.X+it.W), max(y1, it.Y+it.H)
		}
		return x0, y0, x1, y1
	}
	text := func(r *Result) bool {
		for _, it := range r.Items {
			if it.Kind == IText && strings.Contains(it.Text, "Seller") {
				return true
			}
		}
		return false
	}
	st := &Style{FontSize: 10, Family: []string{"Helvetica"}, Weight: 400}
	c := &ctx{cfg: Config{Fonts: font.NewEmptyCollection()}, faces: map[faceKey]*font.Selection{}}
	altW := c.textWidth(st, c.face(st), "Seller Inc.")

	r := run(t, reset+`<img alt="Seller Inc." src="missing.png" style="height:45px">`, 400, 0)
	x0, y0, x1, y1 := outline(r)
	assert.InDelta(t, math.Round(altW), x1-x0, 0.01, "width is the alt text's, rounded, not the aspect ratio's")
	assert.InDelta(t, 45, y1-y0, 0.01, "height")
	assert.False(t, text(r), "alt text does not fit inside the outline")

	r = run(t, reset+`<img alt="Seller Inc." src="missing.png" style="width:200px;height:45px">`, 400, 0)
	x0, _, x1, _ = outline(r)
	assert.InDelta(t, 200, x1-x0, 0.01, "width")
	assert.True(t, text(r), "alt text fits")
}

// QtWebKit's tables take no max-width or min-width (RenderTable sizes
// itself from width and its columns only), so a table with width 100% and
// max-width 300px fills the page in wkhtmltopdf.
func TestTablesIgnoreMinAndMaxWidth(t *testing.T) {
	for _, tc := range []struct{ style, inline string }{
		{"max-width:300px", ""}, {"min-width:500px", ""}, {"max-width:300px", "display:inline-table;"},
	} {
		html := `<table width="100%" style="` + tc.inline + tc.style + `;background:red" cellspacing=0><tr><td>x</td></tr></table>`
		rd := rects(run(t, reset+html, 400, 0), red)
		require.NotEmpty(t, rd, tc.style)
		assert.InDelta(t, 400, rd[0].W, 0.01, "%s%s", tc.inline, tc.style)
	}
	rd := rects(run(t, reset+`<div style="max-width:300px;background:red">x</div>`, 400, 0), red)
	require.Len(t, rd, 1)
	assert.InDelta(t, 300, rd[0].W, 0.01, "blocks keep max-width")
}

// A lone display: table-cell inside <td align=right> gets an anonymous
// table, which shrinks to its content and takes the cell's -webkit-right
// alignment as QtWebKit's anonymous tables do.
func TestAnonymousTableTakesWebkitAlign(t *testing.T) {
	html := `<table width="400" cellspacing=0 cellpadding=0><tr><td align=right>` +
		`<div style="display:table-cell;background:red">Monthly Statement</div></td></tr></table>`
	rd := rects(run(t, reset+html, 400, 0), red)
	require.Len(t, rd, 1)
	assert.Less(t, rd[0].W, 300.0, "shrinks to its content")
	assert.InDelta(t, 400, rd[0].X+rd[0].W, 0.01, "right-aligned")
}

// QtWebKit takes a table cell's height as its border-box height in quirks
// mode and as its content height in standards mode.
func TestCellHeightIsTheBorderBoxInQuirksMode(t *testing.T) {
	const body = `<table style="border-spacing:0"><tr><td style="height:30px;padding:5px;border:2px solid;background:red"></td></tr></table>`
	rd := rects(run(t, reset+body, 400, 0), red)
	require.Len(t, rd, 1)
	assert.InDelta(t, 30, rd[0].H, 0.01, "quirks")
	rd = rects(run(t, "<!DOCTYPE html>"+reset+body, 400, 0), red)
	require.Len(t, rd, 1)
	assert.InDelta(t, 44, rd[0].H, 0.01, "standards")
}

// QtWebKit moves a table row that would straddle a page to the next page,
// the first row too, when it fits on one.
func TestFirstTableRowMovesToTheNextPage(t *testing.T) {
	r := run(t, reset+`<div style="height:80px"></div><table style="border-spacing:0"><tr><td style="padding:0">
		<div style="height:40px;background:red"></div></td></tr></table>`, 400, 100)
	rd := rects(r, red)
	require.Len(t, rd, 1)
	assert.InDelta(t, 100, rd[0].Y, 0.01, "the row starts the next page")
}

// When QtWebKit moves a row to the next page, the struts rows of a table
// inside it got where it was first laid out stay, below the row.
func TestMovedRowKeepsNestedRowStruts(t *testing.T) {
	const row = `<tr><td style="padding:0"><div style="height:25px"></div></td></tr>`
	r := run(t, reset+`<style>table{border-spacing:0} td{padding:0}</style><div style="height:45px"></div>
		<table><tr><td><table>`+row+row+row+`</table></td></tr>
		<tr><td><div style="height:5px;background:red"></div></td></tr></table>`, 400, 100)
	rd := rects(r, red)
	require.Len(t, rd, 1)
	// the third inner row straddled at 95 and moved down 5px
	assert.InDelta(t, 180, rd[0].Y, 0.01, "the next row")
}
