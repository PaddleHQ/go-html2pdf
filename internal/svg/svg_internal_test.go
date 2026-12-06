package svg

import (
	"fmt"
	"math"
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/css"
	"github.com/PaddleHQ/go-html2pdf/internal/dom"
	"github.com/PaddleHQ/go-html2pdf/internal/pdf"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var testOptions = Options{Inherited: map[string]string{"color": "#0080ff"}}

func TestInlineSVGUsesPageCascade(t *testing.T) {
	doc := dom.Parse(`<!doctype html><html><head><style>
  .icon path { fill: #ff0000 }
  .icon circle { fill: var(--brand) }
</style></head><body>
<svg class="icon" viewBox="0 0 10 10"><path d="M0 0H10V10Z"/><circle r="3" cx="5" cy="5"/><rect style="--c: #0000ff; fill: var(--c)" width="5" height="5"/></svg>
</body></html>`)
	cas := css.NewCascade()
	for _, s := range doc.FindAll("style") {
		cas.Add(css.Parse(s.Text(), css.Options{Media: "print"}), css.OriginAuthor)
	}
	im, err := Parse(doc.FindAll("svg")[0], Options{Cascade: cas, Inherited: map[string]string{"--brand": "#00ff00"}})
	require.NoError(t, err, "Parse")
	got := leaves(im)
	require.Len(t, got, 3, "shapes")
	for i, want := range []string{"#ff0000", "#00ff00", "#0000ff"} {
		assert.Equal(t, want, hex(got[i].fill.c), "shape %d fill", i)
	}
}

func mustParse(t testing.TB, src string) *Image {
	t.Helper()
	im, err := ParseBytes([]byte(src), testOptions)
	require.NoError(t, err, "ParseBytes")
	return im
}

// placed is a shape leaf with the transform and opacity accumulated from
// the root of the render tree.
type placed struct {
	*shapeLeaf
	ctm     pdf.Matrix
	opacity float64
}

func (l placed) bounds() rect {
	var b bounds
	b.addPath(l.path, l.ctm)
	return b.rect()
}

func leaves(im *Image) []placed {
	var out []placed
	var walk func(n *node, m pdf.Matrix, op float64)
	walk = func(n *node, m pdf.Matrix, op float64) {
		m = n.m.Mul(m)
		op *= n.opacity
		if s, ok := n.leaf.(*shapeLeaf); ok {
			out = append(out, placed{s, m, op})
		}
		for _, k := range n.kids {
			walk(k, m, op)
		}
	}
	if im.root != nil {
		walk(im.root, pdf.Identity, 1)
	}
	return out
}

func rectNear(a, b rect) bool {
	return near(a.x, b.x) && near(a.y, b.y) && near(a.w, b.w) && near(a.h, b.h)
}

func TestParseBytesLowerCasesNames(t *testing.T) {
	im := mustParse(t, `<SVG ViewBox="0 0 24 12"><RECT Width="5" HEIGHT="5"/></SVG>`)
	assert.InDelta(t, 24, im.Width, 1e-9, "width")
	assert.InDelta(t, 12, im.Height, 1e-9, "height")
	assert.Len(t, leaves(im), 1, "shapes")
}

func hex(c css.Color) string {
	return fmt.Sprintf("#%02x%02x%02x", int(math.Round(c.R*255)), int(math.Round(c.G*255)), int(math.Round(c.B*255)))
}

func TestIntrinsicSize(t *testing.T) {
	for _, tc := range []struct {
		attrs string
		w, h  float64
	}{
		{``, 300, 150},
		{`width="40" height="30"`, 40, 30},
		{`width="40px" height="1in"`, 40, 96},
		{`width="72pt" height="25.4mm"`, 96, 96},
		{`width="2.54cm" height="2em"`, 96, 32},
		{`viewBox="0 0 24 12"`, 24, 12},
		{`viewBox="0 0 24 12" width="48"`, 48, 24},
		{`viewBox="0 0 24 12" height="48"`, 96, 48},
		{`viewBox="0 0 24 12" width="100%" height="100%"`, 24, 12},
		{`width="100%"`, 300, 150},
		{`width="50"`, 50, 150},
		{`height="50"`, 300, 50},
		{`width="-5" height="0"`, 300, 150},
		{`width="abc" height="1e999"`, 300, 150},
		{`viewBox="0 0 0 10" width="20" height="10"`, 20, 10},
		{`viewBox="garbage"`, 300, 150},
	} {
		im := mustParse(t, `<svg xmlns="http://www.w3.org/2000/svg" `+tc.attrs+`><rect width="5" height="5"/></svg>`)
		assert.InDelta(t, tc.w, im.Width, 1e-9, "<svg %s>: width", tc.attrs)
		assert.InDelta(t, tc.h, im.Height, 1e-9, "<svg %s>: height", tc.attrs)
	}
}

func TestIsSVG(t *testing.T) {
	for in, want := range map[string]bool{
		`<svg xmlns="http://www.w3.org/2000/svg"/>`: true,
		"\xEF\xBB\xBF  \n<svg>":                     true,
		`<?xml version="1.0"?><svg>`:                true,
		"<?xml version='1.0'?>\n<!-- c -->\n<!DOCTYPE svg PUBLIC \"x\" \"y\">\n<svg\n>": true,
		`<!DOCTYPE svg [ <!ENTITY a "b>"> ]><svg/>`:                                     true,
		"<!DOCTYPE svg [ <!ENTITY a \"]\"> ]\n ><svg/>":                                 true,
		`<!-- <html> --><SVG width="1">`:                                                true,
		`<svg:svg xmlns:svg="http://www.w3.org/2000/svg">`:                              true,
		`<svg/>`:                         true,
		`<svg`:                           false,
		`<svgfoo>`:                       false,
		`<html><svg></svg></html>`:       false,
		`<?xml version="1.0"?><root/>`:   false,
		"\x89PNG\r\n\x1a\n":              false,
		`<!-- unterminated <svg>`:        false,
		`<?xml unterminated <svg>`:       false,
		`<!DOCTYPE svg [ unterminated`:   false,
		`<!DOCTYPE svg [ ] x`:            false,
		``:                               false,
		`text <svg>`:                     false,
		`<!DOCTYPE html><html></html>`:   false,
		`<?xml version="1.0"?><!DOCTYPE`: false,
	} {
		assert.Equal(t, want, IsSVG([]byte(in)), "IsSVG(%q)", in)
	}
}

func TestParseErrors(t *testing.T) {
	_, err := Parse(nil, testOptions)
	assert.Error(t, err, "Parse(nil)")
	_, err = Parse(dom.NewElement("div"), testOptions)
	assert.Error(t, err, "Parse(<div>)")
	_, err = Parse(dom.NewText("svg"), testOptions)
	assert.Error(t, err, "Parse(text)")
	for _, src := range []string{"", "plain text", "<html><body><p>no svg</p></body></html>", "\x00\x01\x02"} {
		_, err := ParseBytes([]byte(src), testOptions)
		assert.Error(t, err, "ParseBytes(%q)", src)
	}
	// An empty or unrenderable document is fine and draws nothing.
	for _, src := range []string{`<svg/>`, `<svg viewBox="0 0 0 0"><rect width="1" height="1"/></svg>`, `<svg display="none"><rect width="1" height="1"/></svg>`} {
		im := mustParse(t, src)
		assert.Nil(t, im.root, "%s: has content", src)
	}
}

func TestStylePrecedence(t *testing.T) {
	im := mustParse(t, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10">
  <style>
    .c { fill: #0000ff }
    #i { fill: #00ff00 }
    rect { stroke-width: 3 }
    g.grp > rect { fill: #ff00ff }
    .imp { fill: #00ffff !important }
    @media print { .print { fill: #123456 } }
    @media screen { .print { fill: #654321 } }
  </style>
  <rect width="1" height="1"/>
  <rect width="1" height="1" fill="red"/>
  <rect width="1" height="1" fill="red" class="c"/>
  <rect width="1" height="1" fill="red" class="c" id="i"/>
  <rect width="1" height="1" fill="red" class="c" style="fill:#ffff00"/>
  <rect width="1" height="1" fill="red" class="imp" style="fill:#ffff00"/>
  <g fill="red"><rect width="1" height="1"/></g>
  <g style="fill:red"><rect width="1" height="1" class="c"/></g>
  <g class="grp" fill="red"><rect width="1" height="1" fill="white"/></g>
  <g fill="red"><g fill="inherit"><rect width="1" height="1" style="fill: inherit"/></g></g>
  <rect width="1" height="1" fill="bogus"/>
  <g fill="red"><rect width="1" height="1" fill="bogus"/></g>
  <rect width="1" height="1" fill="currentColor"/>
  <g color="#102030"><rect width="1" height="1" fill="currentColor"/></g>
  <rect width="1" height="1" class="print"/>
  <rect width="1" height="1" FILL="#AbCdEf"/>
</svg>`)
	want := []string{
		"#000000", // default fill
		"#ff0000", // presentation attribute
		"#0000ff", // a style sheet rule beats the attribute
		"#00ff00", // the more specific rule wins
		"#ffff00", // the style attribute beats rules
		"#00ffff", // !important beats the style attribute
		"#ff0000", // inherited
		"#0000ff", // a rule on the element beats an inherited style attribute
		"#ff00ff", // child combinator
		"#ff0000", // explicit inherit
		"#000000", // an invalid value is ignored: initial value at the root
		"#ff0000", // ... and the inherited value elsewhere
		"#0080ff", // currentColor from Options
		"#102030", // currentColor from the color property
		"#123456", // print media
		"#abcdef", // attribute names are case-insensitive after HTML parsing
	}
	got := leaves(im)
	require.Len(t, got, len(want), "shapes")
	for i, w := range want {
		assert.Equal(t, w, hex(got[i].fill.c), "rect %d fill", i)
	}
}

func TestInheritanceAndPainting(t *testing.T) {
	im := mustParse(t, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100">
  <g stroke="#f00" stroke-width="4" stroke-linecap="round" stroke-linejoin="bevel" stroke-miterlimit="7"
     stroke-dasharray="1,2 3" stroke-dashoffset="5" fill-rule="evenodd" opacity="0.5" transform="translate(10 10)">
    <path d="M0 0h10v10z" fill-opacity="50%" stroke-opacity=".25"/>
    <g opacity=".5"><rect width="5" height="5" stroke="none"/></g>
  </g>
  <rect width="5" height="5" stroke="blue" stroke-width="0"/>
  <rect width="5" height="5" fill="none"/>
  <rect width="5" height="5" fill="rgba(255,0,0,0)"/>
  <rect width="5" height="5" visibility="hidden"/>
  <g visibility="hidden"><rect width="5" height="5" visibility="visible"/></g>
  <rect width="5" height="5" display="none"/>
  <rect width="5" height="5" opacity="0"/>
  <rect width="0" height="5"/><rect width="5" height="-5"/><circle r="0"/><ellipse rx="5"/><path d=""/><polygon/>
  <line x1="0" y1="0" x2="10" y2="10" fill="red"/>
  <line x1="0" y1="0" x2="10" y2="10" stroke="black" stroke-width="2%" paint-order="stroke"/>
  <rect width="5" height="5" transform="scale(0)"/>
  <rect width="5" height="5" stroke="black" stroke-dasharray="0 0"/>
  <rect width="5" height="5" stroke="black" stroke-dasharray="4 -1" stroke-width="2em" font-size="5"/>
  <unknown><rect width="5" height="5"/></unknown>
  <title>t</title><desc><rect width="5" height="5"/></desc><metadata><rect width="5" height="5"/></metadata>
  <switch><foreignObject><p>html</p></foreignObject><rect width="7" height="7"/><rect width="8" height="8"/></switch>
  <a href="x"><rect width="9" height="9"/></a>
</svg>`)
	got := leaves(im)
	require.Len(t, got, 9, "shapes")
	p := got[0]
	assert.InDelta(t, 0.5, p.opacity, 1e-9, "path opacity")
	assert.InDelta(t, 0.5, p.fill.c.A, 1e-9, "path fill alpha")
	assert.InDelta(t, 0.25, p.stroke.c.A, 1e-9, "path stroke alpha")
	assert.True(t, p.evenOdd, "path evenOdd")
	wantLine := lineStyle{width: 4, cap: pdf.CapRound, join: pdf.JoinBevel, miterLimit: 7, dash: []float64{1, 2, 3}, dashOffset: 5}
	if assert.NotNil(t, p.line, "path line style") {
		assert.InDelta(t, wantLine.width, p.line.width, 1e-9, "path line width")
		assert.Equal(t, wantLine.cap, p.line.cap, "path line cap")
		assert.Equal(t, wantLine.join, p.line.join, "path line join")
		assert.InDelta(t, wantLine.miterLimit, p.line.miterLimit, 1e-9, "path line miter limit")
		assert.Equal(t, wantLine.dash, p.line.dash, "path line dash")
		assert.InDelta(t, wantLine.dashOffset, p.line.dashOffset, 1e-9, "path line dash offset")
	}
	b := p.bounds()
	assert.True(t, rectNear(b, rect{10, 10, 10, 10}), "path bounds %v", b)
	// Opacity multiplies down the tree but is not inherited as a property.
	nested := got[1]
	assert.InDelta(t, 0.25, nested.opacity, 1e-9, "nested rect opacity")
	assert.Equal(t, paintNone, nested.stroke.kind, "nested rect stroke")
	assert.InDelta(t, 1, nested.fill.c.A, 1e-9, "nested rect fill alpha")
	assert.Equal(t, paintNone, got[2].stroke.kind, "zero-width stroke kept")
	shown := got[3]
	assert.NotNil(t, shown.shapeLeaf, "visible child of hidden group")
	assert.True(t, rectNear(shown.bounds(), rect{0, 0, 5, 5}), "visible child of hidden group: %v", shown.bounds())
	l := got[4]
	assert.Equal(t, paintNone, l.fill.kind, "line fill")
	if assert.NotNil(t, l.line, "line style") {
		assert.InDelta(t, 2, l.line.width, 1e-6, "line width")
	}
	assert.True(t, l.strokeFirst, "line paint order")
	zeroDash := got[5]
	if assert.NotNil(t, zeroDash.line, "all-zero dash array line style") {
		assert.Nil(t, zeroDash.line.dash, "all-zero dash array should be solid")
	}
	negDash := got[6]
	if assert.NotNil(t, negDash.line, "negative dash line style") {
		assert.Nil(t, negDash.line.dash, "negative dash should be ignored")
		assert.InDelta(t, 10, negDash.line.width, 1e-9, "em width resolved")
	}
	for i, w := range []float64{7, 9} {
		assert.InDelta(t, w, got[7+i].bounds().w, 1e-9, "shape %d width", 7+i)
	}
}

func TestUnitsAndViewports(t *testing.T) {
	im := mustParse(t, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 200 100">
  <rect x="10%" y="10%" width="50%" height="50%"/>
  <circle cx="50%" cy="50%" r="10%"/>
  <rect x="1in" y="1em" width="1cm" height="12pt" font-size="20"/>
  <svg x="100" y="0" width="100" height="100" viewBox="0 0 10 10">
    <rect width="100%" height="50%"/>
    <svg width="50%" height="50%"><rect x="50%" width="50%" height="100%"/></svg>
  </svg>
  <svg x="20" y="20" width="0" height="10"><rect width="5" height="5"/></svg>
  <svg viewBox="0 0 0 0"><rect width="5" height="5"/></svg>
</svg>`)
	r := 0.1 * math.Sqrt((200*200+100*100)/2.0)
	want := []rect{
		{20, 10, 100, 50},
		{100 - r, 50 - r, 2 * r, 2 * r},
		{96, 20, 96 / 2.54, 16},
		{100, 0, 100, 50},
		{125, 0, 25, 50},
	}
	got := leaves(im)
	require.Len(t, got, len(want), "shapes")
	for i, w := range want {
		b := got[i].bounds()
		assert.True(t, rectNear(b, w), "shape %d: bounds %v, want %v", i, b, w)
	}
}

func TestRootRelativeUnits(t *testing.T) {
	im := mustParse(t, `<svg width="200" height="100" viewBox="0 0 400 200" font-size="20">
		<g font-size="10"><rect width="2rem" height="1em"/></g>
		<rect y="50" width="50vw" height="10vh"/></svg>`)
	ls := leaves(im)
	require.Len(t, ls, 2)
	assert.True(t, rectNear(rect{0, 0, 40, 10}, ls[0].bounds()), "rem and em: %+v", ls[0].bounds())
	// vw and vh are of the 200x100 viewport, taken as user units.
	assert.True(t, rectNear(rect{0, 50, 100, 10}, ls[1].bounds()), "vw and vh: %+v", ls[1].bounds())

	// rem in the root's own font-size is the initial 16px.
	im = mustParse(t, `<svg font-size="2rem"><rect width="1rem" height="0.5em"/></svg>`)
	assert.True(t, rectNear(rect{0, 0, 32, 16}, leaves(im)[0].bounds()), "%+v", leaves(im)[0].bounds())
}

func TestNonFiniteGeometryIsDropped(t *testing.T) {
	finite := func(m pdf.Matrix) bool {
		for _, v := range m {
			if math.IsInf(v, 0) || math.IsNaN(v) {
				return false
			}
		}
		return true
	}
	for _, src := range []string{
		`<svg width="10" height="10"><rect x="1e308" width="1e308" height="1"/><rect width="1" height="1"/></svg>`,
		`<svg width="10" height="10"><svg x="1e308" overflow="visible" transform="translate(1e308)"><rect width="1" height="1"/></svg><rect width="1" height="1"/></svg>`,
		`<svg width="10" height="10"><svg width="1e308" height="1e308" viewBox="0 0 1e-308 1e-308" preserveAspectRatio="none"><rect width="1" height="1"/></svg><rect width="1" height="1"/></svg>`,
	} {
		ls := leaves(mustParse(t, src))
		assert.Len(t, ls, 1, "%s: only the finite rect is kept", src)
		for _, l := range ls {
			assert.True(t, finite(l.ctm) && l.path.finite(), "%s: leaf %v", src, l.ctm)
		}
	}
}

func TestRemOnTheRootElement(t *testing.T) {
	// The root's own properties use its font size for rem, as its
	// descendants do.
	im := mustParse(t, `<svg font-size="20" stroke="red" stroke-width="0.5rem"><rect width="1" height="1"/></svg>`)
	ls := leaves(im)
	require.Len(t, ls, 1)
	require.NotNil(t, ls[0].line)
	assert.InDelta(t, 10, ls[0].line.width, 1e-9)

	// An inline <svg> resolves rem against the HTML root's font size.
	doc := dom.Parse(`<svg font-size="20"><rect width="2rem" height="1rem"/></svg>`)
	root := doc.FindAll("svg")[0]
	im, err := Parse(root, Options{RootFontSize: 10})
	require.NoError(t, err)
	assert.True(t, rectNear(rect{0, 0, 20, 10}, leaves(im)[0].bounds()), "%+v", leaves(im)[0].bounds())
}
