package svg

import (
	"math"
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/css"
	"github.com/PaddleHQ/go-html2pdf/internal/pdf"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func near(a, b float64) bool { return math.Abs(a-b) <= 1e-6*max(1, math.Abs(b)) }

func TestParseNumbers(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want []float64
	}{
		{"1.5.5-2e-3", []float64{1.5, 0.5, -0.002}},
		{"10,20 30", []float64{10, 20, 30}},
		{" \n-.5+.5 1e2,1E+1 ", []float64{-0.5, 0.5, 100, 10}},
		{"3. 4", []float64{3, 4}},
		{"0 0 24 24", []float64{0, 0, 24, 24}},
		{"1 2 x 3", []float64{1, 2}},
		{"1,,2", []float64{1}},
		{"1e", []float64{1}},
		{"1e999 2", nil},
		{".", nil},
		{"", nil},
	} {
		assert.Equal(t, tc.want, parseNumbers(tc.in), "parseNumbers(%q)", tc.in)
	}
	for _, bad := range []string{"", "abc", "1 2", "1px", "--1", "NaN", "Inf", "0x10"} {
		v, ok := parseNumber(bad)
		assert.False(t, ok, "parseNumber(%q) = %v", bad, v)
	}
	for _, tc := range []struct {
		in   string
		want float64
	}{{"0.5", 0.5}, {"50%", 0.5}, {"150%", 1}, {"-1", 0}, {" 1 ", 1}} {
		got, ok := parseFraction(tc.in)
		assert.True(t, ok, "parseFraction(%q)", tc.in)
		assert.InDelta(t, tc.want, got, 1e-9, "parseFraction(%q)", tc.in)
	}
	_, ok := parseFraction("1px")
	assert.False(t, ok, "parseFraction accepted a length")
}

func TestParseLength(t *testing.T) {
	base := lengthBase{em: 10, rem: 16, vw: 300, vh: 400}
	for _, tc := range []struct {
		in   string
		want float64 // resolved with 100% = 200 and base
		ok   bool
	}{
		{"10", 10, true},
		{"10px", 10, true},
		{" 12pt ", 16, true},
		{"1in", 96, true},
		{"2.54cm", 96, true},
		{"25.4mm", 96, true},
		{"1pc", 16, true},
		{"50%", 100, true},
		{"2em", 20, true},
		{"2ex", 10, true},
		{"2ch", 10, true},
		{"2rem", 32, true},
		{"2REM", 32, true},
		{"10vw", 30, true},
		{"10vh", 40, true},
		{"10vmin", 30, true},
		{"10vmax", 40, true},
		{"1q", 96 / 101.6, true},
		{"1e1", 10, true},
		{"1E1PX", 10, true},
		{"-5", -5, true},
		{".5em", 5, true},
		{"", 0, false},
		{"px", 0, false},
		{"10 px", 0, false},
		{"10furlongs", 0, false},
		{"auto", 0, false},
	} {
		l, ok := parseLength(tc.in)
		assert.Equal(t, tc.ok, ok, "parseLength(%q) ok", tc.in)
		if ok {
			got := l.resolve(200, base)
			assert.True(t, near(got, tc.want), "parseLength(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestParsePaint(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want paintSpec
		ok   bool
	}{
		{"none", paintSpec{}, true},
		{"currentColor", paintSpec{current: true}, true},
		{"#00f", paintSpec{c: css.Color{B: 1, A: 1}}, true},
		{"url(#Grad)", paintSpec{ref: "Grad"}, true},
		{`url("#g") red`, paintSpec{ref: "g", c: css.Color{R: 1, A: 1}}, true},
		{"url( '#g' ) currentColor", paintSpec{ref: "g", current: true}, true},
		{"url(other.svg#g) none", paintSpec{}, true},
		{`url("#a)b")`, paintSpec{ref: "a)b"}, true},
		{`url(#a\)b) blue`, paintSpec{ref: "a)b", c: css.Color{B: 1, A: 1}}, true},
		{`url("#g"`, paintSpec{ref: "g"}, true},
		{"url(#a b)", paintSpec{}, false},
		{"context-fill", paintSpec{}, false},
		{"", paintSpec{}, false},
	} {
		got, ok := parsePaint(tc.in)
		assert.Equal(t, tc.ok, ok, "parsePaint(%q) ok", tc.in)
		assert.Equal(t, tc.want, got, "parsePaint(%q)", tc.in)
	}
}

// ends lists the kinds and end points of a path, e.g. "M0,0 L1,2 C3,4 Z".
func ends(p path) []seg {
	out := make([]seg, len(p))
	for i, s := range p {
		out[i] = seg{kind: s.kind, x: s.x, y: s.y}
	}
	return out
}

func TestParsePath(t *testing.T) {
	M := func(x, y float64) seg { return seg{kind: segMove, x: x, y: y} }
	L := func(x, y float64) seg { return seg{kind: segLine, x: x, y: y} }
	C := func(x, y float64) seg { return seg{kind: segCubic, x: x, y: y} }
	Z := seg{kind: segClose}
	for _, tc := range []struct {
		name, d string
		want    []seg
	}{
		{"absolute lines", "M10 20 L30 40 H50 V60 Z", []seg{M(10, 20), L(30, 40), L(50, 40), L(50, 60), Z}},
		{"relative lines", "m10 20 l30 40 h50 v60 z", []seg{M(10, 20), L(40, 60), L(90, 60), L(90, 120), Z}},
		{"implicit lineto after moveto", "M1 2 3 4 5 6", []seg{M(1, 2), L(3, 4), L(5, 6)}},
		{"implicit relative lineto", "m1 2 3 4 5 6", []seg{M(1, 2), L(4, 6), L(9, 12)}},
		{"implicit repeats", "M0 0h1 2v3 4l1 1 1 1", []seg{M(0, 0), L(1, 0), L(3, 0), L(3, 3), L(3, 7), L(4, 8), L(5, 9)}},
		{"compact numbers", "M1.5.5-2e-3-4", []seg{M(1.5, 0.5), L(-0.002, -4)}},
		{"no separators", "M10-20L-30-40", []seg{M(10, -20), L(-30, -40)}},
		{"commas and newlines", "M 10,20\n\tL 30 , 40", []seg{M(10, 20), L(30, 40)}},
		{"cubic", "M0 0C1 2 3 4 5 6c1 1 2 2 3 3", []seg{M(0, 0), C(5, 6), C(8, 9)}},
		{"smooth cubic", "M0 0S3 4 5 6s2 2 3 3", []seg{M(0, 0), C(5, 6), C(8, 9)}},
		{"quadratics", "M0 0Q5 5 10 0T20 0t10 0q1 1 2 0", []seg{M(0, 0), C(10, 0), C(20, 0), C(30, 0), C(32, 0)}},
		{"move after close starts at subpath start", "M10 10h10v10zl-5 -5", []seg{M(10, 10), L(20, 10), L(20, 20), Z, M(10, 10), L(5, 5)}},
		{"relative move after close", "M10 10h10zm5 5h1", []seg{M(10, 10), L(20, 10), Z, M(15, 15), L(16, 15)}},
		{"repeated close", "M0 0h1zzZ", []seg{M(0, 0), L(1, 0), Z}},
		{"arc flags without separators", "M0 0a5 5 0 1010 0", []seg{M(0, 0), C(5, 5), C(10, 0)}},
		{"arc flags packed against a negative", "M10 0a5 5 0 01-10 0", []seg{M(10, 0), C(5, 5), C(0, 0)}},
		{"arc with zero radius is a line", "M0 0A0 5 0 0 1 10 10", []seg{M(0, 0), L(10, 10)}},
		{"arc to the same point is dropped", "M5 5A3 3 0 1 1 5 5L6 6", []seg{M(5, 5), L(6, 6)}},
		{"error keeps what came before", "M0 0L10 10L20", []seg{M(0, 0), L(10, 10)}},
		{"bad arc flag", "M0 0L1 1A5 5 0 2 1 10 10", []seg{M(0, 0), L(1, 1)}},
		{"unknown command", "M0 0L1 1X5 5L9 9", []seg{M(0, 0), L(1, 1)}},
		{"must start with a move", "L10 10M0 0", nil},
		{"numbers before any command", "10 10M0 0", nil},
		{"numbers after close", "M0 0h5z 1 2", []seg{M(0, 0), L(5, 0), Z}},
		{"empty", "  ", nil},
		{"truncated move", "M10", nil},
		{"overflowing number", "M0 0L1e999 0L5 5", []seg{M(0, 0)}},
		{"overflowing relative sum ends the path", "M0 0 h1e308 h1e308 h1", []seg{M(0, 0), L(1e308, 0)}},
		{"overflowing relative cubic", "M0 0c1e308 0 1e308 0 1e308 0c1e308 0 1e308 0 1e308 0", []seg{M(0, 0), C(1e308, 0)}},
	} {
		got := ends(parsePath(tc.d))
		if len(got) == 0 {
			got = nil
		}
		ok := len(got) == len(tc.want)
		for i := 0; ok && i < len(got); i++ {
			ok = got[i].kind == tc.want[i].kind && near(got[i].x, tc.want[i].x) && near(got[i].y, tc.want[i].y)
		}
		assert.True(t, ok, "%s: parsePath(%q) = %v, want %v", tc.name, tc.d, got, tc.want)
	}
	// Reflected and quadratic control points can overflow where the end
	// points do not.
	for _, d := range []string{"M0 0Q1e308 1e308 -1e308 -1e308", "M0 0C0 0 -1e308 0 1e308 0S1 1 1 1"} {
		assert.True(t, parsePath(d).finite(), "parsePath(%q) is finite", d)
	}
}

func TestPathControlPoints(t *testing.T) {
	// A quadratic raised to a cubic: control points at 2/3 towards Q.
	p := parsePath("M0 0Q30 60 60 0")
	want := seg{segCubic, 20, 40, 40, 40, 60, 0}
	if assert.Len(t, p, 2, "quadratic") {
		assert.Equal(t, want, p[1], "quadratic")
	}
	// S reflects the previous cubic's second control point, T the previous
	// quadratic's; after anything else they start at the current point.
	p = parsePath("M0 0C0 10 10 10 10 0S20 -10 20 0")
	got := p[2]
	assert.InDelta(t, 10, got.x1, 1e-9, "S after C: first control point x")
	assert.InDelta(t, -10, got.y1, 1e-9, "S after C: first control point y")
	p = parsePath("M0 0L10 0S20 -10 20 0")
	got = p[2]
	assert.InDelta(t, 10, got.x1, 1e-9, "S after L: first control point x")
	assert.InDelta(t, 0, got.y1, 1e-9, "S after L: first control point y")
	p = parsePath("M0 0Q15 30 30 0T60 0")
	// Reflected control point is (45, -30); raised: 30 + 2/3·15, 0 + 2/3·(-30).
	got = p[2]
	assert.InDelta(t, 40, got.x1, 1e-6, "T after Q: x1")
	assert.InDelta(t, -20, got.y1, 1e-6, "T after Q: y1")
	assert.InDelta(t, 50, got.x2, 1e-6, "T after Q: x2")
	assert.InDelta(t, -20, got.y2, 1e-6, "T after Q: y2")
	p = parsePath("M0 0L30 0T60 0")
	got = p[2]
	assert.InDelta(t, 30, got.x1, 1e-6, "T after L: x1")
	assert.InDelta(t, 0, got.y1, 1e-6, "T after L: y1")
}

// flatten samples every curve of p.
func flatten(p path) [][2]float64 {
	var pts [][2]float64
	var cx, cy float64
	for _, s := range p {
		switch s.kind {
		case segMove, segLine:
			cx, cy = s.x, s.y
			pts = append(pts, [2]float64{cx, cy})
		case segCubic:
			for i := 1; i <= 16; i++ {
				t := float64(i) / 16
				pts = append(pts, [2]float64{cubicAt(cx, s.x1, s.x2, s.x, t), cubicAt(cy, s.y1, s.y2, s.y, t)})
			}
			cx, cy = s.x, s.y
		}
	}
	return pts
}

func TestArcs(t *testing.T) {
	// Arcs of the circle of radius 50 around (100, 100), in every flag
	// combination that keeps that center.
	for _, tc := range []struct {
		name, d    string
		ex, ey     float64
		cubics     int
		wantLength float64 // of the arc, as a fraction of the full circle
	}{
		{"quarter, sweep", "M150 100A50 50 0 0 1 100 150", 100, 150, 1, 0.25},
		{"three quarters, large", "M150 100A50 50 0 1 0 100 150", 100, 150, 3, 0.75},
		{"half", "M50 100A50 50 0 0 1 150 100", 150, 100, 2, 0.5},
		{"half, other way", "M50 100A50 50 0 0 0 150 100", 150, 100, 2, 0.5},
		{"relative with packed flags", "M150 100a50 50 0 01-50 50", 100, 150, 1, 0.25},
		{"rotation is irrelevant for a circle", "M150 100A50 50 73 0 1 100 150", 100, 150, 1, 0.25},
		{"small sliver", "M150 100A50 50 0 0 1 149.9 103.16", 149.9, 103.16, 1, 0.01},
		{"negative radii", "M150 100A-50 -50 0 0 1 100 150", 100, 150, 1, 0.25},
	} {
		p := parsePath(tc.d)
		if !assert.Len(t, p, tc.cubics+1, "%s: segments", tc.name) {
			continue
		}
		last := p[len(p)-1]
		assert.InDelta(t, tc.ex, last.x, 1e-9, "%s: end x", tc.name)
		assert.InDelta(t, tc.ey, last.y, 1e-9, "%s: end y", tc.name)
		pts := flatten(p)
		length := 0.0
		for i, pt := range pts {
			if !assert.InDelta(t, 50, math.Hypot(pt[0]-100, pt[1]-100), 50*0.005, "%s: point (%v, %v) from the center", tc.name, pt[0], pt[1]) {
				break
			}
			if i > 0 {
				length += math.Hypot(pt[0]-pts[i-1][0], pt[1]-pts[i-1][1])
			}
		}
		want := tc.wantLength * 2 * math.Pi * 50
		assert.InDelta(t, want, length, 0.02*want+0.1, "%s: arc length", tc.name)
	}

	// Radii too small for the chord are scaled up to a half circle on it.
	p := parsePath("M0 0A1 1 0 0 1 100 0")
	for _, pt := range flatten(p) {
		require.InDelta(t, 50, math.Hypot(pt[0]-50, pt[1]), 0.25, "scaled-up arc: point %v from (50, 0)", pt)
	}
	// A rotated ellipse: every point satisfies the ellipse equation.
	p = parsePath("M0 0A40 20 30 1 1 30 30")
	last := p[len(p)-1]
	assert.InDelta(t, 30, last.x, 1e-9, "ellipse arc end x")
	assert.InDelta(t, 30, last.y, 1e-9, "ellipse arc end y")
	var b bounds
	b.addPath(p, pdf.Identity)
	assert.GreaterOrEqual(t, b.x1-b.x0, 40.0, "ellipse arc width")
	assert.LessOrEqual(t, b.x1-b.x0, 80.0, "ellipse arc width")
	assert.GreaterOrEqual(t, b.y1-b.y0, 20.0, "ellipse arc height")
	assert.LessOrEqual(t, b.y1-b.y0, 80.0, "ellipse arc height")
}

func TestArcHugeRadiusIsChord(t *testing.T) {
	for _, d := range []string{
		"M0 0 A1e16 1e16 0 0 1 10 0",
		"M0 0 A1e160 1e160 0 0 1 10 0",
		"M0 0 A1e160 1e160 30 0 0 10 0",
	} {
		var b bounds
		b.addPath(parsePath(d), pdf.Identity)
		r := b.rect()
		assert.InDelta(t, 0, r.x, 1e-6, "%s: x", d)
		assert.InDelta(t, 10, r.w, 1e-6, "%s: width", d)
		assert.InDelta(t, 0, r.h, 1e-6, "%s: height", d)
	}
}

func TestShapePaths(t *testing.T) {
	bbox := func(p path) rect {
		var b bounds
		b.addPath(p, pdf.Identity)
		return b.rect()
	}
	assert.Equal(t, rect{10, 20, 30, 40}, bbox(rectPath(10, 20, 30, 40, 0, 0)), "rect bounds")
	// Radii are clamped to half the sides; the bounds do not change.
	r := rectPath(0, 0, 20, 10, 100, 100)
	got := bbox(r)
	assert.InDelta(t, 20, got.w, 1e-6, "rounded rect width")
	assert.InDelta(t, 10, got.h, 1e-6, "rounded rect height")
	assert.Len(t, r, 10, "rounded rect segments")
	degenerate := []path{
		rectPath(0, 0, -1, 5, 0, 0), rectPath(0, 0, 5, 0, 0, 0), ellipsePath(0, 0, 0, 5), ellipsePath(0, 0, 5, -1),
		polyPath("1", true), polyPath("", false), rectPath(1e308, 0, 1e308, 1, 0, 0), ellipsePath(1e308, 0, 1e308, 1),
	}
	for _, p := range degenerate {
		assert.Nil(t, p, "degenerate shape")
	}
	// The exact bounds of a circle come from the curve extrema, not the
	// control points.
	got = bbox(ellipsePath(50, 50, 10, 20))
	assert.InDelta(t, 40, got.x, 1e-6, "ellipse x")
	assert.InDelta(t, 30, got.y, 1e-6, "ellipse y")
	assert.InDelta(t, 20, got.w, 1e-6, "ellipse width")
	assert.InDelta(t, 40, got.h, 1e-6, "ellipse height")
	for _, pt := range flatten(ellipsePath(0, 0, 10, 10)) {
		require.InDelta(t, 10, math.Hypot(pt[0], pt[1]), 0.005*10, "circle point %v", pt)
	}
	poly := ends(polyPath("0,0 10,0 10,10 5", true))
	if assert.Len(t, poly, 4, "polygon with odd coordinate") {
		assert.Equal(t, segClose, poly[3].kind, "polygon with odd coordinate")
	}

	sq := parsePath("M0 0H10V10H0Z")
	assert.InDelta(t, 100, sq.signedArea(), 1e-9, "signed area")
	rev := sq.reversed()
	assert.InDelta(t, -100, rev.signedArea(), 1e-9, "reversed area")
	assert.Equal(t, rect{0, 0, 10, 10}, bbox(rev), "reversed bounds")
	curve := parsePath("M0 0C0 10 10 10 10 0")
	assert.Equal(t, seg{segCubic, 10, 10, 0, 10, 0, 0}, curve.reversed()[1], "reversed cubic")
}

func TestParseTransform(t *testing.T) {
	for _, tc := range []struct {
		in     string
		px, py float64 // image of the point (1, 2)
		ok     bool
	}{
		{"", 1, 2, true},
		{"none", 1, 2, true},
		{"translate(10)", 11, 2, true},
		{"translate(10, 20)", 11, 22, true},
		{"translate(10 20)", 11, 22, true},
		{"scale(2)", 2, 4, true},
		{"scale(2, 3)", 2, 6, true},
		{"rotate(90)", -2, 1, true},
		{"rotate(90, 1, 2)", 1, 2, true},
		{"rotate(180 0 0)", -1, -2, true},
		{"rotate(90 10 10)", 18, 1, true},
		{"skewX(45)", 3, 2, true},
		{"skewY(45)", 1, 3, true},
		{"matrix(1 2 3 4 5 6)", 1 + 6 + 5, 2 + 8 + 6, true},
		{"matrix(1,0,0,1,5,5)", 6, 7, true},
		// Chains apply right to left: scale first, then translate.
		{"translate(10,20) scale(2)", 12, 24, true},
		{"scale(2) translate(10,20)", 22, 44, true},
		{"translate(10,20),rotate(90)\n scale(2)", 6, 22, true},
		{" TRANSLATE ( 1e1 , -2 ) ", 11, 0, true},
		{"translate(10px, 20px) rotate(0.25turn)", 8, 21, true},
		{"rotate(1.5707963267948966rad)", -2, 1, true},
		// Errors: what parsed before the error is kept.
		{"translate(10,20) bogus(1)", 11, 22, true},
		{"translate(10,20) scale(", 11, 22, true},
		{"translate(10,20) scale(a)", 11, 22, true},
		{"scale(1 2 3)", 1, 2, false},
		{"rotate(1 2)", 1, 2, false},
		{"matrix(1 2 3)", 1, 2, false},
		{"translateX(1 2)", 1, 2, false},
		{"skewY()", 1, 2, false},
		{"matrix(1 2 3 4 5 6 7)", 1, 2, false},
		{"garbage", 1, 2, false},
		{"translate(1e999)", 1, 2, false},
	} {
		m, ok := parseTransform(tc.in)
		x, y := m.Apply(1, 2)
		assert.Equal(t, tc.ok, ok, "parseTransform(%q) ok", tc.in)
		assert.InDelta(t, tc.px, x, 1e-9, "parseTransform(%q) x", tc.in)
		assert.InDelta(t, tc.py, y, 1e-9, "parseTransform(%q) y", tc.in)
	}

	s, ok := similarity(pdf.Matrix{0, 3, -3, 0, 5, 5})
	assert.True(t, ok, "rotation+scale: similarity")
	assert.InDelta(t, 3, s, 1e-6, "rotation+scale: similarity")
	s, ok = similarity(pdf.Matrix{-2, 0, 0, 2, 0, 0})
	assert.True(t, ok, "reflection: similarity")
	assert.InDelta(t, 2, s, 1e-6, "reflection: similarity")
	for _, m := range []pdf.Matrix{{1, 0, 0, 2, 0, 0}, {1, 0, 0.5, 1, 0, 0}} {
		_, ok := similarity(m)
		assert.False(t, ok, "%v reported as a similarity", m)
	}
}

func TestViewBoxMatrix(t *testing.T) {
	vb := rect{10, 20, 100, 50}
	wide := rect{0, 0, 400, 100} // scale 4 by width, 2 by height
	tall := rect{5, 5, 100, 200} // scale 1 by width, 4 by height
	for _, tc := range []struct {
		aspect string
		vp     rect
		want   pdf.Matrix
	}{
		{"none", wide, pdf.Matrix{4, 0, 0, 2, -40, -40}},
		{"", wide, pdf.Matrix{2, 0, 0, 2, 100 - 20, -40}},
		{"xMidYMid meet", wide, pdf.Matrix{2, 0, 0, 2, 80, -40}},
		{"xMinYMin meet", wide, pdf.Matrix{2, 0, 0, 2, -20, -40}},
		{"xMaxYMax", wide, pdf.Matrix{2, 0, 0, 2, 180, -40}},
		{"xMinYMid meet", wide, pdf.Matrix{2, 0, 0, 2, -20, -40}},
		{"xMinYMin slice", wide, pdf.Matrix{4, 0, 0, 4, -40, -80}},
		{"xMidYMid slice", wide, pdf.Matrix{4, 0, 0, 4, -40, -130}},
		{"xMaxYMax slice", wide, pdf.Matrix{4, 0, 0, 4, -40, -180}},
		{"xMinYMin meet", tall, pdf.Matrix{1, 0, 0, 1, -5, -15}},
		{"xMidYMid meet", tall, pdf.Matrix{1, 0, 0, 1, -5, 60}},
		{"xMinYMax meet", tall, pdf.Matrix{1, 0, 0, 1, -5, 135}},
		{"xMaxYMin slice", tall, pdf.Matrix{4, 0, 0, 4, 5 - 40 - 300, -75}},
		{"xMidYMin slice", tall, pdf.Matrix{4, 0, 0, 4, 5 - 40 - 150, -75}},
		{"defer xMinYMin", wide, pdf.Matrix{2, 0, 0, 2, -20, -40}},
		{"nonsense", wide, pdf.Matrix{2, 0, 0, 2, 80, -40}},
		{"xFooYBar meet", wide, pdf.Matrix{2, 0, 0, 2, 80, -40}},
	} {
		got := viewBoxMatrix(vb, parseAspect(tc.aspect), tc.vp)
		for i := range got {
			if !assert.InDelta(t, tc.want[i], got[i], 1e-6, "%q into %v, element %d", tc.aspect, tc.vp, i) {
				break
			}
		}
	}
	// All nine alignments place the viewBox inside the viewport when
	// meeting and cover it when slicing.
	for _, ax := range []string{"Min", "Mid", "Max"} {
		for _, ay := range []string{"Min", "Mid", "Max"} {
			for _, vp := range []rect{wide, tall} {
				m := viewBoxMatrix(vb, parseAspect("x"+ax+"Y"+ay+" meet"), vp)
				x0, y0 := m.Apply(vb.x, vb.y)
				x1, y1 := m.Apply(vb.x+vb.w, vb.y+vb.h)
				assert.False(t, x0 < vp.x-1e-9 || y0 < vp.y-1e-9 || x1 > vp.x+vp.w+1e-9 || y1 > vp.y+vp.h+1e-9, "x%sY%s meet: viewBox maps outside %v", ax, ay, vp)
				m = viewBoxMatrix(vb, parseAspect("x"+ax+"Y"+ay+" slice"), vp)
				x0, y0 = m.Apply(vb.x, vb.y)
				x1, y1 = m.Apply(vb.x+vb.w, vb.y+vb.h)
				assert.False(t, x0 > vp.x+1e-9 || y0 > vp.y+1e-9 || x1 < vp.x+vp.w-1e-9 || y1 < vp.y+vp.h-1e-9, "x%sY%s slice: viewBox does not cover %v", ax, ay, vp)
			}
		}
	}
	_, ok := parseViewBox("0 0 10")
	assert.False(t, ok, "three-number viewBox accepted")
	zero, ok := parseViewBox("0,0,0,10")
	assert.True(t, ok, "zero-width viewBox should parse")
	assert.True(t, zero.empty(), "zero-width viewBox should be empty")
	got, ok := parseViewBox(" -5 -5 10 10 ")
	assert.True(t, ok, "viewBox should parse")
	assert.Equal(t, rect{-5, -5, 10, 10}, got, "viewBox")
}
