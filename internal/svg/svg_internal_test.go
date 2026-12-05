package svg

import (
	"math"
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/dom"
	"github.com/PaddleHQ/go-html2pdf/internal/pdf"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var testOptions = Options{CurrentColor: [3]float64{0, 0.5, 1}}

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
