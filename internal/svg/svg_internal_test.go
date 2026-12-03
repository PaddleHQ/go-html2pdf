package svg

import (
	"bytes"
	"fmt"
	"image/png"
	"math"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/css"
	"github.com/PaddleHQ/go-html2pdf/internal/dom"
	"github.com/PaddleHQ/go-html2pdf/internal/font"
	"github.com/PaddleHQ/go-html2pdf/internal/pdf"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var testOptions = Options{Fonts: font.NewEmptyCollection(), Inherited: map[string]string{"color": "#0080ff"}}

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

// placedText is a text leaf with the transform and opacity accumulated from
// the root of the render tree.
type placedText struct {
	*textLeaf
	ctm     pdf.Matrix
	opacity float64
}

func textLeaves(im *Image) []placedText {
	var out []placedText
	var walk func(n *node, m pdf.Matrix, op float64)
	walk = func(n *node, m pdf.Matrix, op float64) {
		m = n.m.Mul(m)
		op *= n.opacity
		if t, ok := n.leaf.(*textLeaf); ok {
			out = append(out, placedText{t, m, op})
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
	for name, src := range fixtures {
		assert.True(t, IsSVG([]byte(src)), "fixture %s not recognized", name)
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
		doc := pdf.New()
		im.Draw(doc, doc.AddPage(10, 10), 0, 0, 10, 10)
	}
	var nilImage *Image
	nilImage.Draw(nil, nil, 0, 0, 1, 1)
}

func TestUseAndDefs(t *testing.T) {
	im := mustParse(t, `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" viewBox="0 0 100 100">
  <use href="#fwd" x="5" y="7" fill="red"/>
  <defs>
    <rect id="fwd" width="10" height="10"/>
    <rect id="own" width="10" height="10" fill="lime"/>
    <symbol id="sym" viewBox="0 0 2 2"><rect width="2" height="2"/></symbol>
    <symbol id="plain"><rect width="100%" height="50%"/></symbol>
    <g id="grp" fill="blue"><rect width="4" height="4"/><rect x="4" width="4" height="4" fill="inherit"/></g>
  </defs>
  <use xlink:href="#fwd" transform="translate(50) scale(2)"/>
  <use href="#own" fill="red" x="1"/>
  <use href="#sym" x="10" y="20" width="30" height="40"/>
  <use href="#sym"/>
  <use href="#plain" x="50" y="50"/>
  <g fill="yellow"><use href="#grp" y="90"/></g>
  <use href="#missing"/><use/><use href="other.svg#fwd"/>
  <use href="#self" id="self"/>
  <g id="a"><use href="#b"/></g><g id="b"><use href="#a"/></g>
  <g id="anc"><g><use href="#anc"/></g></g>
</svg>`)
	want := []struct {
		box  rect
		fill string
	}{
		{rect{5, 7, 10, 10}, "#ff0000"},    // forward reference, style from the use
		{rect{50, 0, 20, 20}, "#000000"},   // transform on the use
		{rect{1, 0, 10, 10}, "#00ff00"},    // the referenced element's own fill wins
		{rect{10, 25, 30, 30}, "#000000"},  // symbol viewBox fitted (meet, centered) into 30x40
		{rect{0, 0, 100, 100}, "#000000"},  // symbol without a size fills the viewport
		{rect{50, 50, 100, 50}, "#000000"}, // percentages inside a symbol without viewBox
		{rect{0, 90, 4, 4}, "#0000ff"},
		{rect{4, 90, 4, 4}, "#0000ff"},
	}
	got := leaves(im)
	require.Len(t, got, len(want), "shapes")
	for i, w := range want {
		b := got[i].bounds()
		assert.True(t, rectNear(b, w.box), "shape %d: bounds %v, want %v", i, b, w.box)
		assert.Equal(t, w.fill, hex(got[i].fill.c), "shape %d fill", i)
	}
}

func TestUseExpansionIsBounded(t *testing.T) {
	// Each level references the previous one twice: 2^40 rectangles if
	// expanded naively.
	var b strings.Builder
	b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg"><defs><rect id="l0" width="1" height="1"/>`)
	for i := 1; i <= 40; i++ {
		fmt.Fprintf(&b, `<g id="l%d"><use href="#l%d"/><use href="#l%d" x="1"/></g>`, i, i-1, i-1)
	}
	b.WriteString(`</defs><use href="#l40"/></svg>`)
	im := mustParse(t, b.String())
	assert.LessOrEqual(t, im.nodes, maxNodes+100, "render tree nodes")
	doc := pdf.New()
	im.Draw(doc, doc.AddPage(100, 100), 0, 0, 100, 100)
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
	assert.True(t, nested.stroke.none(), "nested rect stroke")
	assert.InDelta(t, 1, nested.fill.c.A, 1e-9, "nested rect fill alpha")
	assert.True(t, got[2].stroke.none(), "zero-width stroke kept")
	shown := got[3]
	assert.NotNil(t, shown.shapeLeaf, "visible child of hidden group")
	assert.True(t, rectNear(shown.bounds(), rect{0, 0, 5, 5}), "visible child of hidden group: %v", shown.bounds())
	l := got[4]
	assert.True(t, l.fill.none(), "line fill")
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

func TestGradientResolution(t *testing.T) {
	im := mustParse(t, `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" viewBox="0 0 200 100">
  <linearGradient id="base" gradientUnits="userSpaceOnUse" x1="10" x2="90%">
    <stop offset="10%" stop-color="red"/>
    <stop offset="0.05" stop-color="lime" stop-opacity=".5"/>
    <stop offset="2" style="stop-color: blue; stop-opacity: 0.5"/>
  </linearGradient>
  <linearGradient id="child" xlink:href="#base" y2="100%" gradientTransform="translate(5 0)"/>
  <radialGradient id="rad" href="#child" fx="2" fy="0.5"/>
  <linearGradient id="one"><stop stop-color="#0f0" stop-opacity=".5"/></linearGradient>
  <linearGradient id="none"/>
  <linearGradient id="loopA" href="#loopB"/><linearGradient id="loopB" href="#loopA"/>
  <linearGradient id="obb"><stop stop-color="red"/><stop offset="1" stop-color="currentColor"/></linearGradient>
  <linearGradient id="point" x2="0"><stop stop-color="red"/><stop offset="1" stop-color="blue"/></linearGradient>
  <pattern id="pat"/>
  <rect id="r0" width="50" height="50" fill="url(#base)"/>
  <rect id="r1" width="50" height="50" fill="url(#child)"/>
  <rect id="r2" x="20" y="40" width="50" height="20" fill="url(#rad)"/>
  <rect id="r3" width="50" height="50" fill="url(#one)"/>
  <rect id="r4" width="50" height="50" fill="url(#none) red" stroke="url(#loopA) blue"/>
  <rect id="r5" x="100" width="50" height="20" fill="url(#obb)" fill-opacity=".5"/>
  <rect id="r6" width="50" height="50" fill="url(#point)"/>
  <rect id="r7" width="50" height="50" fill="url(#pat) #010203" stroke="url(#gone)"/>
  <line id="r8" x1="0" y1="5" x2="50" y2="5" stroke="url(#obb)"/>
  <line id="r9" x1="0" y1="5" x2="50" y2="5" stroke="url(#base)"/>
</svg>`)
	got := leaves(im)
	require.Len(t, got, 9, "shapes (the line with a bounding-box gradient is not drawn)")

	g := got[0].fill.grad
	require.NotNil(t, g, "base gradient")
	require.False(t, g.radial, "base gradient radial")
	require.Equal(t, axis{10, 0, 180, 0}, g.axis, "base gradient axis")
	require.Equal(t, pdf.Identity, g.m, "base gradient matrix")
	wantStops := []pdf.GradientStop{{Offset: 0.1, R: 1}, {Offset: 0.1, G: 1}, {Offset: 1, B: 1}}
	assert.Equal(t, fmt.Sprint(wantStops), fmt.Sprint(g.stops), "stops (offsets clamped and monotonic)")
	wantAlpha := []pdf.GradientStop{{Offset: 0.1, R: 1, G: 1, B: 1}, {Offset: 0.1, R: 0.5, G: 0.5, B: 0.5}, {Offset: 1, R: 0.5, G: 0.5, B: 0.5}}
	assert.Equal(t, fmt.Sprint(wantAlpha), fmt.Sprint(g.alpha), "alpha stops")

	g = got[1].fill.grad
	if assert.NotNil(t, g, "inherited gradient") {
		assert.Equal(t, axis{10, 0, 180, 100}, g.axis, "inherited gradient axis")
		assert.Equal(t, translate(5, 0), g.m, "inherited gradient matrix")
		assert.Len(t, g.stops, 3, "inherited gradient stops")
	}

	// The radial gradient inherits units, transform and stops through two
	// links; its focal point is pulled inside the circle.
	g = got[2].fill.grad
	require.NotNil(t, g, "radial gradient")
	require.True(t, g.radial, "radial gradient radial")
	require.Len(t, g.stops, 3, "radial gradient stops")
	require.Equal(t, translate(5, 0), g.m, "radial gradient matrix")
	cx, cy, r := g.circles.cx, g.circles.cy, g.circles.r
	assert.InDelta(t, 100, cx, 1e-9, "radial cx")
	assert.InDelta(t, 50, cy, 1e-9, "radial cy")
	assert.InDelta(t, 0.5*viewport{200, 100}.diag(), r, 1e-6, "radial r")
	d := math.Hypot(g.circles.fx-cx, g.circles.fy-cy)
	assert.Less(t, d, r, "focal point distance")
	assert.GreaterOrEqual(t, d, 0.99*r, "focal point distance")

	single := got[3].fill
	assert.Nil(t, single.grad, "single-stop gradient is a solid color")
	assert.Equal(t, "#00ff00", hex(single.c), "single-stop gradient color")
	assert.InDelta(t, 0.5, single.c.A, 1e-9, "single-stop gradient alpha")
	fallbackFill, fallbackStroke := got[4].fill, got[4].stroke
	assert.Equal(t, "#ff0000", hex(fallbackFill.c), "fallback for a stopless gradient: fill")
	assert.Nil(t, fallbackFill.grad, "fallback for a stopless gradient: solid color")
	assert.Equal(t, "#0000ff", hex(fallbackStroke.c), "fallback for a stopless gradient: stroke")

	f := got[5].fill
	require.NotNil(t, f.grad, "bounding box gradient")
	require.InDelta(t, 0.5, f.c.A, 1e-9, "bounding box gradient alpha")
	require.Nil(t, f.grad.alpha, "bounding box gradient alpha stops")
	assert.Equal(t, pdf.Matrix{50, 0, 0, 20, 100, 0}, f.grad.m, "bounding box gradient matrix")
	assert.Equal(t, axis{0, 0, 1, 0}, f.grad.axis, "bounding box gradient axis")
	stop := f.grad.stops[1]
	assert.InDelta(t, 128.0/255, stop.G, 1e-9, "currentColor stop")
	assert.InDelta(t, 1, stop.B, 1e-9, "currentColor stop")

	zeroLen := got[6].fill
	assert.Nil(t, zeroLen.grad, "zero-length gradient vector should paint the last stop")
	assert.Equal(t, "#0000ff", hex(zeroLen.c), "zero-length gradient vector should paint the last stop")
	patFill, missing := got[7].fill, got[7].stroke
	assert.Equal(t, "#010203", hex(patFill.c), "pattern fallback")
	assert.True(t, missing.none(), "missing reference")
	assert.NotNil(t, got[8].stroke.grad, "user space gradient on a line")
}

func TestStopCurrentColorInherits(t *testing.T) {
	for _, src := range []string{
		`<svg viewBox="0 0 10 10" color="#00ff00"><defs><linearGradient id="g"><stop offset="0" stop-color="currentColor"/><stop offset="1" stop-color="blue"/></linearGradient></defs><rect width="10" height="10" fill="url(#g)"/></svg>`,
		`<svg viewBox="0 0 10 10"><defs><linearGradient id="g" color="#00ff00"><stop offset="0" stop-color="currentColor"/><stop offset="1" stop-color="blue"/></linearGradient></defs><rect width="10" height="10" fill="url(#g)"/></svg>`,
	} {
		got := leaves(mustParse(t, src))
		require.Len(t, got, 1, "shapes")
		require.NotNil(t, got[0].fill.grad, "gradient fill")
		s := got[0].fill.grad.stops[0]
		assert.InDelta(t, 0, s.R, 1e-9, "stop red")
		assert.InDelta(t, 1, s.G, 1e-9, "stop green")
		assert.InDelta(t, 0, s.B, 1e-9, "stop blue")
	}
}

func TestGradientNonFiniteCoords(t *testing.T) {
	im := mustParse(t, `<svg viewBox="0 0 10 10"><defs><radialGradient id="g" gradientUnits="userSpaceOnUse" cx="-1e308" fx="1e308" r="5"><stop offset="0" stop-color="red"/><stop offset="1" stop-color="blue"/></radialGradient></defs><rect width="10" height="10" fill="url(#g)"/></svg>`)
	got := leaves(im)
	require.Len(t, got, 1, "shapes")
	assert.Nil(t, got[0].fill.grad, "non-finite gradient is painted as its last stop")
	assert.Equal(t, "#0000ff", hex(got[0].fill.c), "last stop color")
}

func TestParseUsesSharedIDIndex(t *testing.T) {
	var b strings.Builder
	b.WriteString(`<html><body><svg width="0" height="0"><defs><linearGradient id="brand"><stop offset="0" stop-color="red"/><stop offset="1" stop-color="blue"/></linearGradient></defs></svg>`)
	for range 20 {
		b.WriteString(`<svg viewBox="0 0 10 10"><rect width="10" height="10" fill="url(#brand)"/></svg>`)
	}
	b.WriteString(`</body></html>`)
	doc := dom.Parse(b.String())
	index := NewIDIndex(doc)
	lookups := 0
	opts := Options{IDs: func(id string) *dom.Node {
		lookups++
		return index(id)
	}}
	icons := doc.FindAll("svg")[1:]
	for _, s := range icons {
		im, err := Parse(s, opts)
		require.NoError(t, err, "Parse")
		got := leaves(im)
		require.Len(t, got, 1, "shapes")
		assert.NotNil(t, got[0].fill.grad, "gradient from the shared index")
	}
	assert.Len(t, icons, lookups, "one lookup per icon through the shared index")
}

func TestGradientSpread(t *testing.T) {
	im := mustParse(t, `<svg viewBox="0 0 100 100">
  <linearGradient id="refl" gradientUnits="userSpaceOnUse" x1="40" x2="60" spreadMethod="reflect">
    <stop offset="0" stop-color="red"/><stop offset="1" stop-color="blue"/>
  </linearGradient>
  <linearGradient id="rep" href="#refl" spreadMethod="repeat"/>
  <linearGradient id="pad" href="#refl" spreadMethod="pad"/>
  <radialGradient id="ring" gradientUnits="userSpaceOnUse" cx="50" cy="50" r="10" spreadMethod="repeat">
    <stop offset="0" stop-color="red"/><stop offset="1" stop-color="blue"/>
  </radialGradient>
  <rect width="100" height="10" fill="url(#refl)"/>
  <rect width="100" height="10" fill="url(#rep)"/>
  <rect width="100" height="10" fill="url(#pad)"/>
  <rect width="100" height="100" fill="url(#ring)"/>
</svg>`)
	got := leaves(im)
	require.Len(t, got, 4)

	// The 40..60 vector repeats twice before and three times after to cover
	// 0..100: five periods, every other one mirrored.
	refl := got[0].fill.grad
	require.NotNil(t, refl)
	assert.Equal(t, axis{0, 0, 100, 0}, refl.axis)
	offsets := make([]float64, 0, len(refl.stops))
	blue := make([]float64, 0, len(refl.stops))
	for _, s := range refl.stops {
		offsets = append(offsets, s.Offset)
		blue = append(blue, s.B)
	}
	assert.InDeltaSlice(t, []float64{0, 0.2, 0.2, 0.4, 0.4, 0.6, 0.6, 0.8, 0.8, 1}, offsets, 1e-9)
	assert.Equal(t, []float64{0, 1, 1, 0, 0, 1, 1, 0, 0, 1}, blue, "reflect mirrors the odd periods")

	rep := got[1].fill.grad
	require.NotNil(t, rep)
	assert.Equal(t, axis{0, 0, 100, 0}, rep.axis)
	blue = blue[:0]
	for _, s := range rep.stops {
		blue = append(blue, s.B)
	}
	assert.Equal(t, []float64{0, 1, 0, 1, 0, 1, 0, 1, 0, 1}, blue, "repeat restarts every period")

	pad := got[2].fill.grad
	require.NotNil(t, pad)
	assert.Equal(t, axis{40, 0, 60, 0}, pad.axis)
	assert.Len(t, pad.stops, 2)

	// The corners are 50√2 ≈ 70.7 from the center: eight rings of 10.
	ring := got[3].fill.grad
	require.NotNil(t, ring)
	assert.Equal(t, circles{50, 50, 0, 50, 50, 80}, ring.circles)
	assert.Len(t, ring.stops, 16)
}

// Stops inset from 0 and 1 hold their colors to the period's ends, so a
// repeat switches color at the boundary instead of blending across it.
func TestGradientRepeatInsetStops(t *testing.T) {
	im := mustParse(t, `<svg viewBox="0 0 100 100">
  <linearGradient id="g" gradientUnits="userSpaceOnUse" x1="0" x2="50" spreadMethod="repeat">
    <stop offset="0.2" stop-color="red"/><stop offset="0.8" stop-color="blue"/>
  </linearGradient>
  <rect width="100" height="10" fill="url(#g)"/>
</svg>`)
	got := leaves(im)
	require.Len(t, got, 1)
	g := got[0].fill.grad
	require.NotNil(t, g)
	offsets := make([]float64, 0, len(g.stops))
	blue := make([]float64, 0, len(g.stops))
	for _, s := range g.stops {
		offsets = append(offsets, s.Offset)
		blue = append(blue, s.B)
	}
	assert.InDeltaSlice(t, []float64{0, 0.1, 0.4, 0.5, 0.5, 0.6, 0.9, 1}, offsets, 1e-9)
	assert.Equal(t, []float64{0, 0, 1, 1, 0, 0, 1, 1}, blue, "each period holds blue to its end, then switches to red")
}

func TestGradientSpreadFarFromVector(t *testing.T) {
	// The rect needs periods 10000..10010 of the 0..10 vector, not a window
	// around period 0 that never reaches it.
	im := mustParse(t, `<svg width="200000" height="10">
  <linearGradient id="g" gradientUnits="userSpaceOnUse" x1="0" x2="10" spreadMethod="repeat">
    <stop stop-color="red"/><stop offset="1" stop-color="blue"/>
  </linearGradient>
  <rect x="100000" width="100" height="10" fill="url(#g)"/>
  <rect x="100003" width="4" height="10" fill="url(#g)"/>
</svg>`)
	got := leaves(im)
	require.Len(t, got, 2)
	g := got[0].fill.grad
	require.NotNil(t, g)
	assert.Equal(t, axis{100000, 0, 100100, 0}, g.axis)
	assert.Len(t, g.stops, 20)

	// A shape inside one period needs that period only.
	g = got[1].fill.grad
	require.NotNil(t, g)
	assert.Equal(t, axis{100000, 0, 100010, 0}, g.axis)
	assert.Len(t, g.stops, 2)
}

func TestClipPaths(t *testing.T) {
	im := mustParse(t, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100">
  <clipPath id="simple"><rect x="10" y="10" width="20" height="20" clip-rule="evenodd"/></clipPath>
  <clipPath id="obb" clipPathUnits="objectBoundingBox" transform="scale(.5)"><rect width="1" height="1"/></clipPath>
  <clipPath id="many"><rect width="10" height="10"/><path d="M5 5v10h10v-10z"/><use href="#shape" x="1"/><text>ignored</text></clipPath>
  <clipPath id="nested" clip-path="url(#simple)"><circle cx="20" cy="20" r="10"/></clipPath>
  <clipPath id="empty"></clipPath>
  <clipPath id="selfish" clip-path="url(#selfish)"><rect width="10" height="10"/></clipPath>
  <defs><rect id="shape" width="3" height="3"/></defs>
  <rect id="a" width="50" height="50" clip-path="url(#simple)"/>
  <g id="b" clip-path="url(#obb)" transform="translate(40 40)"><rect x="10" y="20" width="40" height="20"/></g>
  <rect id="c" width="50" height="50" clip-path="url(#many)"/>
  <rect id="d" width="50" height="50" clip-path="url(#nested)"/>
  <rect id="e" width="50" height="50" clip-path="url(#empty)"/>
  <rect id="f" width="50" height="50" clip-path="url(#nowhere)"/>
  <rect id="g" width="50" height="50" clip-path="url(#selfish)"/>
  <use id="h" href="#shape" x="30" y="30" clip-path="url(#simple)"/>
</svg>`)
	kids := im.root.kids
	require.Len(t, kids, 7, "top-level nodes (the empty clip hides its element)")
	clipBox := func(c clip) rect {
		var b bounds
		b.addPath(c.p, pdf.Identity)
		return b.rect()
	}
	a := kids[0]
	if assert.Len(t, a.clips, 1, "simple clip") {
		assert.True(t, a.clips[0].evenOdd, "simple clip evenOdd")
		assert.Equal(t, rect{10, 10, 20, 20}, clipBox(a.clips[0]), "simple clip bounds")
	}
	// Bounding box units: the unit square scaled by the clipPath transform
	// and mapped onto the group's content box, in the group's user space.
	b := kids[1]
	if assert.Len(t, b.clips, 1, "bounding box clip") {
		cb := clipBox(b.clips[0])
		assert.True(t, rectNear(cb, rect{10, 20, 20, 10}), "bounding box clip bounds %v", cb)
	}
	assert.Equal(t, translate(40, 40), b.m, "bounding box clip matrix")
	// Several children are merged into one non-zero path with a common
	// winding direction; text is skipped.
	c := kids[2]
	require.Len(t, c.clips, 1, "merged clip")
	require.False(t, c.clips[0].evenOdd, "merged clip evenOdd")
	merged := clipBox(c.clips[0])
	require.True(t, rectNear(merged, rect{0, 0, 15, 15}), "merged clip bounds %v", merged)
	moves, start := 0, 0
	for i, s := range c.clips[0].p {
		if s.kind == segMove {
			if moves > 0 {
				assert.Positive(t, c.clips[0].p[start:i].signedArea(), "merged clip: subpath %d is wound backwards", moves)
			}
			moves, start = moves+1, i
		}
	}
	assert.Equal(t, 3, moves, "merged clip subpaths")
	assert.Len(t, kids[3].clips, 2, "clip-path on a clipPath should intersect")
	assert.Empty(t, kids[4].clips, "unresolved clip reference clipped")
	assert.Len(t, kids[5].clips, 1, "self-referencing clipPath")
	// The clip of a use is in the use's user space, not shifted by x/y.
	h := kids[6]
	if assert.Len(t, h.clips, 1, "clip on use") {
		assert.Equal(t, rect{10, 10, 20, 20}, clipBox(h.clips[0]), "clip on use bounds")
	}
	assert.Equal(t, pdf.Identity, h.m, "clip on use matrix")
}

func TestClipPathChildClipPath(t *testing.T) {
	im := mustParse(t, `<svg width="100" height="100">
  <clipPath id="small"><rect width="10" height="10"/></clipPath>
  <clipPath id="c"><rect width="100" height="100" clip-path="url(#small)"/></clipPath>
  <rect width="100" height="100" fill="red" clip-path="url(#c)"/></svg>`)
	var clips []clip
	var walk func(n *node)
	walk = func(n *node) {
		clips = append(clips, n.clips...)
		for _, k := range n.kids {
			walk(k)
		}
	}
	walk(im.root)
	require.Len(t, clips, 2, "the child's outline and its own clip")
	var b bounds
	b.addPath(clips[0].p, pdf.Identity)
	assert.Equal(t, rect{0, 0, 100, 100}, b.rect(), "child outline")
	b = bounds{}
	b.addPath(clips[1].p, pdf.Identity)
	assert.Equal(t, rect{0, 0, 10, 10}, b.rect(), "child clip-path")
}

func TestTextLayout(t *testing.T) {
	face := font.Standard("Helvetica")
	width := func(s string, size float64) float64 { return textWidth(face, size, s, 0) }
	im := mustParse(t, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 200 200" font-size="10">
  <text x="100" y="20">  Hello,
     world  </text>
  <text x="100" y="40" text-anchor="middle">mid<tspan font-weight="bold">dle</tspan></text>
  <text x="100" y="60" text-anchor="end" font-size="20">end</text>
  <text x="10 20 30" y="80">a<tspan dx="5" dy="-3">b</tspan><tspan x="50" y="90" text-anchor="end">c</tspan></text>
  <text x="10" y="100" xml:space="preserve"> a  b </text>
  <text x="10" y="120" letter-spacing="2" font-style="italic" font-family="'Times New Roman', serif">it</text>
  <text x="10" y="140"><tspan display="none">gone</tspan><textPath href="#p">path</textPath> </text>
  <text x="10" y="150" font-size="0">zero</text>
  <text x="10" y="160" fill="none">unpainted</text>
  <text x="10" y="170" style="font: italic bold 12px/1 Courier, monospace">short</text>
  <text x="10" y="180">caf&#233; &amp; &lt;b&gt; €</text>
</svg>`)
	type want struct {
		text    string
		x, y    float64
		size    float64
		ps      string
		spacing float64
	}
	wants := []want{
		{"Hello, world", 100, 20, 10, "Helvetica", 0},
		{"mid", 100 - (width("mid", 10)+textWidth(font.Standard("Helvetica-Bold"), 10, "dle", 0))/2, 40, 10, "Helvetica", 0},
		{"dle", 0, 40, 10, "Helvetica-Bold", 0},
		{"end", 100 - width("end", 20), 60, 20, "Helvetica", 0},
		{"a", 10, 80, 10, "Helvetica", 0},
		{"b", 10 + width("a", 10) + 5, 77, 10, "Helvetica", 0},
		{"c", 50 - width("c", 10), 90, 10, "Helvetica", 0},
		{" a  b ", 10, 100, 10, "Helvetica", 0},
		{"it", 10, 120, 10, "Times-Italic", 2},
		{"short", 10, 170, 12, "Courier-BoldOblique", 0},
		{"café & <b> €", 10, 180, 10, "Helvetica", 0},
	}
	wants[2].x = wants[1].x + width("mid", 10)
	got := textLeaves(im)
	if len(got) != len(wants) {
		for _, l := range got {
			t.Logf("%q", l.text)
		}
	}
	require.Len(t, got, len(wants), "text runs")
	for i, w := range wants {
		g := got[i]
		assert.Equal(t, w.text, g.text, "run %d text", i)
		assert.InDelta(t, w.x, g.x, 1e-6, "run %d x", i)
		assert.InDelta(t, w.y, g.y, 1e-6, "run %d y", i)
		assert.InDelta(t, w.size, g.size, 1e-9, "run %d size", i)
		assert.Equal(t, w.ps, g.face.PostScriptName(), "run %d face", i)
		assert.InDelta(t, w.spacing, g.spacing, 1e-9, "run %d spacing", i)
	}
	assert.InDelta(t, textWidth(font.Standard("Times-Italic"), 10, "it", 0)+4, got[8].width, 1e-6, "letter-spaced width")
}

// pageContent returns the content stream of the first page of an
// uncompressed document.
func pageContent(t testing.TB, doc *pdf.Document) string {
	t.Helper()
	var buf bytes.Buffer
	_, err := doc.WriteTo(&buf)
	require.NoError(t, err)
	return pageContentOf(t, buf.String())
}

// pageContentOf returns the content stream of the first page of an
// uncompressed PDF.
func pageContentOf(t testing.TB, s string) string {
	t.Helper()
	i := strings.Index(s, "stream\n1 0 0 -1 0 ")
	require.GreaterOrEqual(t, i, 0, "no page content stream")
	s = s[i+len("stream\n"):]
	return s[strings.Index(s, "\n")+1 : strings.Index(s, "\nendstream")]
}

func TestDrawContent(t *testing.T) {
	im := mustParse(t, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10">
  <rect x="1" y="1" width="8" height="8" fill="#f00" stroke="#00f" stroke-width="2"/>
  <g transform="scale(2 1)" opacity=".5"><path d="M0 0L2 2" fill="none" stroke="#000" stroke-dasharray="1 2" stroke-dashoffset="-1"/></g>
  <path d="M0 5H10" fill="none" stroke="#000" stroke-width="2"/>
</svg>`)
	doc := pdf.New()
	doc.SetCompression(false)
	pg := doc.AddPage(200, 200)
	pg.SetFillColor(0, 1, 0)
	im.Draw(doc, pg, 10, 10, 100, 100)
	pg.SetFillColor(0, 1, 0) // unchanged as far as the page is concerned: nothing emitted
	pg.FillRect(0, 0, 1, 1)
	got := pageContent(t, doc)
	want := `0 1 0 rg
q
10 10 100 100 re W n
1 0 0 rg
20 20 m
100 20 l
100 100 l
20 100 l
h
f
0 0 1 RG
20 w
0 J
0 j
4 M
[] 0 d
20 20 m
100 20 l
100 100 l
20 100 l
h
S
0 G
/GS1 gs
q
20 0 0 10 10 10 cm
1 w
[1 2] 2 d
0 0 m
2 2 l
S
Q
/GS2 gs
10 60 m
110 60 l
S
Q
0 0 1 1 re f
`
	assert.Equal(t, want, got, "content")
}

func TestDrawGroupOpacityIsComposited(t *testing.T) {
	im := mustParse(t, `<svg viewBox="0 0 10 10"><g opacity=".5">
  <rect width="8" height="8" fill="#f00"/><rect x="2" y="2" width="8" height="8" fill="#00f"/></g></svg>`)
	doc := pdf.New()
	doc.SetCompression(false)
	pg := doc.AddPage(100, 100)
	im.Draw(doc, pg, 0, 0, 10, 10)
	var buf bytes.Buffer
	_, err := doc.WriteTo(&buf)
	require.NoError(t, err)
	out := buf.String()
	assert.Contains(t, out, "/Group << /Type /Group /S /Transparency", "the children form a transparency group")
	assert.Contains(t, pageContentOf(t, out), "/Im1 Do", "the group is painted on the page")
	assert.NotContains(t, pageContentOf(t, out), "1 0 0 rg", "the children are not drawn on the page itself")
	assert.Contains(t, out, "/ca 0.5", "the group is painted with its opacity")
}

func TestDrawSingleObjectOpacityIsNotGrouped(t *testing.T) {
	im := mustParse(t, `<svg viewBox="0 0 10 10"><g opacity=".5"><rect width="8" height="8" fill="#f00"/></g></svg>`)
	doc := pdf.New()
	doc.SetCompression(false)
	pg := doc.AddPage(100, 100)
	im.Draw(doc, pg, 0, 0, 10, 10)
	var buf bytes.Buffer
	_, err := doc.WriteTo(&buf)
	require.NoError(t, err)
	assert.NotContains(t, buf.String(), "/Subtype /Form", "one painted object needs no group")
}

func TestDrawDeepRenderTree(t *testing.T) {
	leafNode := &node{m: identity, opacity: 1, leaf: &shapeLeaf{
		paintOps: paintOps{fill: paint{c: css.Color{R: 1, A: 1}}},
		path:     rectPath(0, 0, 10, 10, 0, 0),
	}}
	root := leafNode
	for range 3 * maxDepth {
		root = &node{m: identity, opacity: 1, kids: []*node{root}}
	}
	im := &Image{Width: 10, Height: 10, root: root, viewBox: rect{0, 0, 10, 10}, aspect: parseAspect("")}
	doc := pdf.New()
	doc.SetCompression(false)
	pg := doc.AddPage(100, 100)
	im.Draw(doc, pg, 0, 0, 10, 10)
	assert.Contains(t, pageContent(t, doc), "1 0 0 rg", "content below the old depth cap is drawn")
}

func TestDrawLeavesStateBalanced(t *testing.T) {
	for _, name := range fixtureNames {
		im := mustParse(t, fixtures[name])
		doc := pdf.New()
		doc.SetCompression(false)
		pg := doc.AddPage(300, 300)
		im.Draw(doc, pg, 10, 10, 200, 150)
		pg.FillRect(0, 0, 1, 1)
		content := pageContent(t, doc)
		depth := 0
		for line := range strings.SplitSeq(content, "\n") {
			switch {
			case line == "q":
				depth++
			case line == "Q":
				depth--
			case strings.HasPrefix(line, "q "): // DrawImage: "q ... cm /Im1 Do Q"
				assert.True(t, strings.HasSuffix(line, " Q"), "%s: unbalanced inline save: %s", name, line)
			}
			require.GreaterOrEqual(t, depth, 0, "%s: restore without save", name)
		}
		assert.Equal(t, 0, depth, "%s: unbalanced saves", name)
		assert.True(t, strings.HasPrefix(content, "q\n10 10 200 150 re W n\n") && strings.HasSuffix(content, "Q\n0 0 1 1 re f\n"), "%s: drawing is not wrapped in save, clip, restore", name)
		for _, bad := range []string{"NaN", "Inf", "e+", "e-"} {
			assert.NotContains(t, content, bad, "%s: content contains %q", name, bad)
		}
	}
}

func TestDrawDegenerateRect(t *testing.T) {
	im := mustParse(t, fixtures["shapes"])
	doc := pdf.New()
	doc.SetCompression(false)
	pg := doc.AddPage(100, 100)
	for _, r := range [][4]float64{{0, 0, 0, 10}, {0, 0, 10, -1}, {0, 0, math.NaN(), 10}, {math.Inf(1), 0, 10, 10}, {0, 0, math.Inf(1), 10}, {math.NaN(), 0, 10, 10}} {
		im.Draw(doc, pg, r[0], r[1], r[2], r[3])
	}
	im.Draw(nil, pg, 0, 0, 10, 10)
	im.Draw(doc, nil, 0, 0, 10, 10)
	assert.Empty(t, strings.TrimSpace(pageContent(t, doc)), "degenerate rectangles produced output")
}

func TestOverflowVisible(t *testing.T) {
	const body = `><circle cx="5" cy="5" r="20"/></svg>`
	for src, wantClip := range map[string]bool{
		`<svg viewBox="0 0 10 10"` + body:                           true,
		`<svg viewBox="0 0 10 10" overflow="visible"` + body:        false,
		`<svg viewBox="0 0 10 10" style="overflow: visible"` + body: false,
		`<svg viewBox="0 0 10 10" overflow="hidden"` + body:         true,
	} {
		doc := pdf.New()
		doc.SetCompression(false)
		pg := doc.AddPage(100, 100)
		mustParse(t, src).Draw(doc, pg, 10, 10, 50, 50)
		assert.Equal(t, wantClip, strings.Contains(pageContent(t, doc), "10 10 50 50 re W n"), "%s: clipped", src)
	}
}

// nasty holds inputs that have tripped up SVG renderers.
var nasty = []string{
	`<svg viewBox="0 0 1 02"width="1e308">`,
	`<svg viewBox="0 0 1e308 1e-308" height="1e300"><rect width="1" height="1"/></svg>`,
	`<svg viewBox="0 0 -1 -1"><rect width="1" height="1"/></svg>`,
	`<svg viewBox="0 0 1e308 1e308" width="1e308" height="1e-320"><rect width="1e308" height="1e308" stroke="red" stroke-width="1e308"/></svg>`,
	`<svg><path d="M 1e308 1e308 L -1e308 -1e308 A 1e308 1e308 1e308 1 1 0 0 Z" stroke="red"/></svg>`,
	`<svg><path d="M0 0A1e-300 1e-300 0 0 1 1 1A1e300 1e-300 45 1 0 5 5"/></svg>`,
	`<svg><path d="M0 0a"/><path d="M"/><path d="MZ"/><path d="M0 0zzzzL"/><path d="m1 1 1"/><path/></svg>`,
	`<svg><g transform="scale(1e308) scale(1e308)"><rect width="1" height="1"/></g></svg>`,
	`<svg><g transform="matrix(0 0 0 0 0 0)"><rect width="1" height="1"/></g><rect transform="rotate(" width="1" height="1"/></svg>`,
	`<svg><rect width="10" height="10" rx="-5" ry="1e308" stroke="red" stroke-dasharray="1e308 1e308" stroke-dashoffset="-1e308"/></svg>`,
	`<svg><rect width="10" height="10" stroke="red" stroke-dasharray="1e-320" stroke-miterlimit="0" stroke-width="-1"/></svg>`,
	`<svg><linearGradient id="g" href="#g"><stop offset="nan"/></linearGradient><rect width="1" height="1" fill="url(#g)"/></svg>`,
	`<svg><linearGradient id="g" gradientTransform="scale(0)"><stop/><stop offset="1"/></linearGradient><rect width="1" height="1" fill="url(#g)"/></svg>`,
	`<svg><radialGradient id="g" r="0" fx="1e308" fr="5"><stop/><stop offset="1" stop-opacity="0"/></radialGradient><rect width="1" height="1" fill="url(#g)" stroke="url(#g)"/></svg>`,
	`<svg><radialGradient id="g" r="1e308" cx="-1e308"><stop/><stop offset="1" stop-opacity="0"/></radialGradient><rect width="1" height="1" fill="url(#g)" stroke="url(#g)"/></svg>`,
	`<svg><clipPath id="c"><rect width="1" height="1" clip-path="url(#c)"/><use href="#u"/></clipPath><g id="u" clip-path="url(#c)"><rect width="1" height="1"/></g></svg>`,
	`<svg><clipPath id="c" clipPathUnits="objectBoundingBox"><rect width="1" height="1"/></clipPath><line x2="5" stroke="red" clip-path="url(#c)"/></svg>`,
	`<svg><use href="#s" width="-1" height="0"/><symbol id="s" viewBox="0 0 0 0"><use href="#s"/></symbol></svg>`,
	`<svg id="r"><use href="#r"/><svg><use href="#r"/></svg></svg>`,
	`<svg><text x="nan" y="1e308" font-size="1e308" dx="a b c" letter-spacing="1e308">text<tspan font-size="-5">x</tspan><tspan><tspan><tspan/></tspan></tspan></text></svg>`,
	`<svg><text font-size="10" stroke="red" fill="url(#none)" transform="skewX(90)">` + "\x00�\U0001F600 emoji ́" + `</text></svg>`,
	`<svg><style>*{fill:url(</style><style>@media{{{{</style><rect style="fill:;;;:;stroke:" width="1" height="1"/></svg>`,
	`<svg><rect width="1" height="1" fill="url(" stroke="url(#" opacity="nan" fill-opacity="1e308"/></svg>`,
	`<svg><svg><svg><svg width="0"><rect width="1" height="1"/></svg></svg></svg><svg viewBox="1 2 3"/></svg>`,
	`<svg><switch/><switch><switch><g/></switch></switch><a/><g/><defs><rect width="1" height="1"/></defs></svg>`,
	`<svg preserveAspectRatio="xMidYMid slice slice slice" viewBox="0,0,,10"><circle r="1"/></svg>`,
	`<svg width="100%" height="100%" viewBox="0 0 10 1e-300"><circle r="1"/></svg>`,
	`<svg><polygon points="0,0 1e308,1e308 -1e308,5 nan"/><polyline points="1"/><polyline points="1 2"/><line stroke="red"/></svg>`,
	`<svg><rect width="1" height="1" transform="` + strings.Repeat("rotate(1) ", 5000) + `"/></svg>`,
	`<svg>` + strings.Repeat("<g>", 3000) + `<rect width="1" height="1"/>` + strings.Repeat("</g>", 3000) + `</svg>`,
	`<svg>` + strings.Repeat(`<svg x="1">`, 600) + `<rect width="1" height="1"/>`,
	`<svg><text>` + strings.Repeat("<tspan>", 3000) + `x</text></svg>`,
	`<svg><path d="` + strings.Repeat("M0 0A5 5 0 1 1 1 1", 20000) + `"/></svg>`,
}

// exercise parses src and, when that succeeds, draws it in several ways. It
// must never panic or hang whatever the input.
func exercise(t testing.TB, src []byte, o Options) {
	im, err := ParseBytes(src, o)
	if err != nil {
		return
	}
	require.True(t, im.Width > 0 && im.Height > 0 && !math.IsInf(im.Width, 0) && !math.IsInf(im.Height, 0), "intrinsic size %v x %v for %q", im.Width, im.Height, truncate(src))
	doc := pdf.New()
	pg := doc.AddPage(200, 200)
	im.Draw(doc, pg, 10, 10, 100, 80)
	pg.Transform(0.5, 0.2, -0.3, 2, 5, 5)
	im.Draw(doc, pg, -10, -10, 1e-3, 1e6)
	_, err = doc.WriteTo(discard{})
	require.NoError(t, err, "WriteTo for %q", truncate(src))
}

type discard struct{}

func (discard) Write(p []byte) (int, error) { return len(p), nil }

func truncate(b []byte) string {
	if len(b) > 300 {
		return string(b[:300]) + "..."
	}
	return string(b)
}

func TestRobustness(t *testing.T) {
	for _, src := range nasty {
		exercise(t, []byte(src), testOptions)
	}

	// A DOM built by hand can be deeper than anything the parser produces.
	root := dom.NewElement("svg")
	cur := root
	for range 100000 {
		g := dom.NewElement("g")
		cur.AppendChild(g)
		cur = g
	}
	rect := dom.NewElement("rect")
	rect.SetAttr("width", "1")
	rect.SetAttr("height", "1")
	cur.AppendChild(rect)
	im, err := Parse(root, testOptions)
	require.NoError(t, err)
	assert.Nil(t, im.root, "content below the nesting cap was rendered")
}

// TestMutations feeds truncated and randomly corrupted fixtures through the
// whole pipeline.
func TestMutations(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	alphabet := []byte("<>/=\"' #().,-+%;:&0123456789eEzZmMaAcCxy\x00\xff\n")
	names := append([]string{}, fixtureNames...)
	inputs := map[string][]byte{}
	for _, n := range names {
		inputs[n] = []byte(fixtures[n])
	}

	step, mutations := 11, 200
	if testing.Short() {
		step, mutations = 41, 40
	}
	for _, name := range names {
		src := inputs[name]
		for cut := 0; cut < len(src); cut += step {
			exercise(t, src[:cut], testOptions)
			exercise(t, src[cut:], testOptions)
		}
		for i := 0; i < mutations; i++ {
			m := append([]byte{}, src...)
			for k := rng.Intn(4) + 1; k > 0; k-- {
				pos := rng.Intn(len(m))
				switch rng.Intn(4) {
				case 0: // overwrite
					m[pos] = alphabet[rng.Intn(len(alphabet))]
				case 1: // delete a span
					end := min(len(m), pos+rng.Intn(20))
					m = append(m[:pos], m[end:]...)
				case 2: // duplicate a span
					end := min(len(m), pos+rng.Intn(60))
					m = append(m[:end], append(append([]byte{}, m[pos:end]...), m[end:]...)...)
				case 3: // swap a number for an extreme one
					extreme := []string{"1e308", "-1e308", "0", "-0", "1e-320", "NaN", "999999999999", ".", "-"}
					m = append(m[:pos], append([]byte(extreme[rng.Intn(len(extreme))]), m[pos:]...)...)
				}
				if len(m) == 0 {
					break
				}
			}
			exercise(t, m, testOptions)
		}
	}
}

func FuzzParseBytes(f *testing.F) {
	for _, n := range fixtureNames {
		f.Add([]byte(fixtures[n]))
	}
	for _, s := range nasty[:20] {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 1<<16 {
			return
		}
		exercise(t, data, testOptions)
	})
}

func TestConcurrentDraw(t *testing.T) {
	im := mustParse(t, fixtures["gradients"])
	text := mustParse(t, fixtures["text"])
	var wg sync.WaitGroup
	outputs := make([][]byte, 8)
	for i := range outputs {
		wg.Go(func() {
			doc := pdf.New()
			pg := doc.AddPage(300, 300)
			im.Draw(doc, pg, 0, 0, 300, 200)
			text.Draw(doc, pg, 0, 200, 300, 100)
			var buf bytes.Buffer
			_, err := doc.WriteTo(&buf)
			assert.NoError(t, err)
			outputs[i] = buf.Bytes()
		})
	}
	wg.Wait()
	for i, out := range outputs {
		// Only the trailer /ID and offsets could differ, and they do not.
		assert.Equal(t, outputs[0], out, "output %d differs from output 0", i)
	}
}

// TestRasterise renders the first showcase page with the system PDF
// renderer and checks the probes against its pixels. TestRenderTree checks
// most of the same probes on every platform.
func TestRasterise(t *testing.T) {
	sips, err := exec.LookPath("sips")
	if err != nil {
		if runtime.GOOS == "darwin" {
			t.Fatalf("sips is part of macOS but was not found: %v", err)
		}
		t.Skip("sips not available")
	}
	data, cells := renderShowcase(t, font.NewEmptyCollection())
	dir := t.TempDir()
	pdfPath, pngPath := filepath.Join(dir, "showcase.pdf"), filepath.Join(dir, "showcase.png")
	require.NoError(t, os.WriteFile(pdfPath, data, 0o644))
	out, err := exec.CommandContext(t.Context(), sips, "-s", "format", "png", "-Z", "2376", pdfPath, "--out", pngPath).CombinedOutput()
	require.NoError(t, err, "sips failed: %s", out)
	f, err := os.Open(pngPath)
	require.NoError(t, err)
	defer func() { _ = f.Close() }()
	img, err := png.Decode(f)
	require.NoError(t, err)
	b := img.Bounds()
	scale := float64(b.Dy()) / 792
	sizes := map[string][2]float64{
		"shapes": {240, 160}, "icons": {120, 80}, "paths": {200, 120}, "transforms": {200, 120},
		"gradients": {300, 200}, "clip": {240, 100},
	}
	// at samples the page at a point given in a fixture's user units.
	at := func(name string, ux, uy float64) (int, int, int) {
		c, vb := cells[name], sizes[name]
		s := math.Min(c.w/vb[0], c.h/vb[1])
		x := c.x + (c.w-vb[0]*s)/2 + ux*s
		y := c.y + (c.h-vb[1]*s)/2 + uy*s
		pr, pg, pb, pa := img.At(b.Min.X+int(x*scale), b.Min.Y+int(y*scale)).RGBA()
		over := func(v uint32) int { return int((v + 0xFFFF - pa) >> 8) }
		return over(pr), over(pg), over(pb)
	}
	// The renderer color-manages DeviceRGB, which shifts saturated colors
	// noticeably; the probes only tell clearly different colors apart.
	const tolerance = 100
	for _, pr := range probes {
		r, g, bl := at(pr.fixture, pr.x, pr.y)
		assert.False(t, abs(r-pr.want[0]) > tolerance || abs(g-pr.want[1]) > tolerance || abs(bl-pr.want[2]) > tolerance,
			"%s (%v, %v) %s: got (%d, %d, %d), want about %v", pr.fixture, pr.x, pr.y, pr.what, r, g, bl, pr.want)
	}
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
