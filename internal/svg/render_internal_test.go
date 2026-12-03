package svg

import (
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/css"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// probe is a point of a fixture whose color a correct render has.
type probe struct {
	fixture string
	x, y    float64
	want    [3]int
	what    string
}

var (
	white = [3]int{255, 255, 255}
	black = [3]int{0, 0, 0}
)

// probes are shared by TestRasterise, which looks at real pixels where a PDF
// renderer is available, and TestRenderTree, which evaluates the render tree.
var probes = []probe{
	{"shapes", 40, 30, [3]int{231, 76, 60}, "plain rect"},
	{"shapes", 115, 30, [3]int{52, 152, 219}, "rounded rect fill"},
	{"shapes", 86, 11, white, "rounded corner is cut"},
	{"shapes", 115, 10, [3]int{0, 0, 128}, "rounded rect stroke"},
	{"shapes", 190, 30, white, "unfilled dashed rect"},
	{"shapes", 40, 85, [3]int{255, 215, 0}, "circle"},
	{"shapes", 40, 63.5, black, "circle stroke"},
	{"shapes", 115, 85, [3]int{192, 128, 192}, "half-transparent ellipse"},
	{"shapes", 195, 70, black, "butt-capped line"},
	{"shapes", 162.5, 70, white, "butt cap does not extend"},
	{"shapes", 162.5, 85, black, "round cap extends"},
	{"shapes", 162.5, 100, black, "square cap extends"},
	{"shapes", 161.5, 97, black, "square cap corner"},
	{"shapes", 161.5, 82, white, "round cap corner"},
	{"shapes", 30, 115, black, "miter join tip"},
	{"shapes", 85, 115, white, "round join has no tip"},
	{"shapes", 140, 116, white, "bevel join has no tip"},
	{"shapes", 200, 140, [3]int{255, 165, 0}, "polygon"},

	{"icons", 20.8, 20.8, white, "gear hole (opposite winding)"},
	{"icons", 20.8, 11.5, [3]int{69, 90, 100}, "gear body"},
	{"icons", 7, 7, white, "outside the gear"},
	{"icons", 60.8, 22, [3]int{198, 40, 40}, "heart"},
	{"icons", 60.8, 9.5, white, "heart notch"},
	{"icons", 98.8, 20.8, white, "info stem (hole)"},
	{"icons", 90, 20.8, [3]int{21, 101, 192}, "info disc"},
	{"icons", 20, 61, white, "pentagram center, even-odd"},
	{"icons", 60, 61, [3]int{0, 128, 128}, "pentagram center, non-zero"},
	{"icons", 20, 50, [3]int{0, 128, 128}, "pentagram arm"},
	{"icons", 86, 58, [3]int{106, 27, 154}, "arc ring"},
	{"icons", 91.5, 58, white, "arc ring hole"},
	{"icons", 98, 58, [3]int{106, 27, 154}, "square inside the hole"},
	{"icons", 98, 45.5, [3]int{106, 27, 154}, "top of the ring: arcs reach the full radius"},
	{"icons", 98, 42.8, white, "just outside the ring"},

	{"paths", 30, 15, [3]int{220, 20, 60}, "quadratic crest"},
	{"paths", 70, 45, [3]int{220, 20, 60}, "smooth quadratic trough"},
	{"paths", 110, 15, [3]int{220, 20, 60}, "second smooth quadratic crest"},
	{"paths", 70, 75, [3]int{65, 105, 225}, "smooth cubic trough"},
	{"paths", 155, 30, [3]int{139, 195, 74}, "subpath with hole: body"},
	{"paths", 165, 30, white, "subpath with hole: hole"},
	{"paths", 30, 90, [3]int{0, 100, 0}, "elliptical arc top"},
	{"paths", 70, 110, [3]int{0, 100, 0}, "elliptical arc bottom"},
	{"paths", 167.5, 70, [3]int{255, 165, 0}, "line continuing from the closed subpath's start"},

	{"transforms", 50, 60, [3]int{77, 172, 245}, "rotated translucent rect"},
	{"transforms", 60, 85, white, "outside the rotated rect"},
	{"transforms", 145, 30, [3]int{76, 175, 80}, "skewed rect"},
	{"transforms", 122, 40, white, "skew moves the lower edge right"},
	{"transforms", 135, 82, [3]int{156, 39, 176}, "matrix-sheared rect"},
	{"transforms", 175, 77, [3]int{121, 85, 72}, "rect rotated about its center: top corner"},
	{"transforms", 166.5, 81.5, white, "its unrotated corner is empty"},
	{"transforms", 175, 30, white, "stroked diamond interior"},
	{"transforms", 161, 30, black, "stroke of the stretched diamond"},

	{"gradients", 13, 35, [3]int{255, 12, 0}, "linear start"},
	{"gradients", 50, 35, [3]int{255, 255, 0}, "linear middle stop"},
	{"gradients", 87, 35, [3]int{12, 12, 240}, "linear end"},
	{"gradients", 130, 35, black, "user space: first hard stop"},
	{"gradients", 152, 35, [3]int{10, 206, 10}, "user space: after the hard stop"},
	{"gradients", 188, 35, [3]int{240, 252, 240}, "user space: end"},
	{"gradients", 215, 15, [3]int{255, 30, 0}, "inherited stops, diagonal start"},
	{"gradients", 285, 55, [3]int{30, 30, 230}, "diagonal end"},
	{"gradients", 50, 78, [3]int{255, 20, 0}, "gradientTransform rotates to vertical: top"},
	{"gradients", 50, 100, [3]int{255, 255, 0}, "vertical: middle"},
	{"gradients", 50, 122, [3]int{20, 20, 240}, "vertical: bottom"},
	{"gradients", 150, 100, white, "radial center"},
	{"gradients", 187, 100, [3]int{215, 60, 60}, "radial edge follows the ellipse"},
	{"gradients", 150, 123, [3]int{215, 60, 60}, "radial edge on the short axis"},
	{"gradients", 243, 93, white, "focal point"},
	{"gradients", 268, 108, [3]int{211, 47, 47}, "far side of the focal gradient"},
	{"gradients", 10, 165, [3]int{255, 0, 0}, "gradient stroke, left edge"},
	{"gradients", 90, 165, [3]int{0, 0, 255}, "gradient stroke, right edge"},
	{"gradients", 50, 165, white, "inside the stroked rect"},
	{"gradients", 150, 143, [3]int{35, 44, 130}, "stop-opacity: opaque end"},
	{"gradients", 115, 187, white, "stop-opacity: transparent end"},
	{"gradients", 150, 165, [3]int{142, 145, 185}, "stop-opacity: half way, over the grey cross"},
	{"gradients", 250, 150, [3]int{255, 235, 59}, "user space radial center"},
	{"gradients", 213, 187, [3]int{63, 81, 181}, "user space radial beyond the radius"},
	{"gradients", 287, 187, [3]int{60, 255, 40}, "fallback color for a missing gradient"},
	{"gradients", 287, 167, [3]int{63, 81, 181}, "no fallback: nothing painted"},

	{"clip", 50, 50, [3]int{230, 81, 0}, "stripe inside the circle clip"},
	{"clip", 50, 40, [3]int{255, 224, 130}, "background inside the circle clip"},
	{"clip", 18, 18, white, "corner outside the circle clip"},
	{"clip", 93, 50, white, "stripe is cut at the circle"},
	{"clip", 130, 50, [3]int{0, 137, 123}, "bounding-box diamond center"},
	{"clip", 105, 25, white, "bounding-box diamond corner"},
	{"clip", 190, 30, [3]int{92, 107, 192}, "union clip: rect"},
	{"clip", 225, 60, [3]int{92, 107, 192}, "union clip: circle"},
	{"clip", 190, 45, [3]int{92, 107, 192}, "union clip: overlap of rect and circle"},
	{"clip", 172, 80, [3]int{92, 107, 192}, "union clip: path"},
	{"clip", 170, 55, white, "union clip: outside all three"},
	{"clip", 7, 7, [3]int{204, 0, 0}, "pattern falls back to its color"},
}

// treeCovered reports whether TestRenderTree can judge a probe: solid fills,
// strokes and clips. Gradients and line joins need a renderer.
func treeCovered(p probe) bool {
	return p.fixture != "gradients" && !strings.Contains(p.what, "join")
}

type point struct{ x, y float64 }

// subpath is a flattened subpath of a path.
type subpath struct {
	pts    []point
	closed bool
}

const (
	flattenSteps  = 24
	testCapRound  = 1
	testCapSquare = 2
)

func bezier(p0, p1, p2, p3 point, t float64) point {
	u := 1 - t
	return point{
		u*u*u*p0.x + 3*u*u*t*p1.x + 3*u*t*t*p2.x + t*t*t*p3.x,
		u*u*u*p0.y + 3*u*u*t*p1.y + 3*u*t*t*p2.y + t*t*t*p3.y,
	}
}

// flattenPath turns p into polylines.
func flattenPath(p path) []subpath {
	var out []subpath
	add := func(pt point) {
		if len(out) == 0 {
			out = append(out, subpath{})
		}
		last := &out[len(out)-1]
		last.pts = append(last.pts, pt)
	}
	for _, s := range p {
		switch s.kind {
		case segMove:
			out = append(out, subpath{pts: []point{{s.x, s.y}}})
		case segLine:
			add(point{s.x, s.y})
		case segCubic:
			if len(out) == 0 {
				continue
			}
			pts := out[len(out)-1].pts
			p0 := pts[len(pts)-1]
			for i := 1; i <= flattenSteps; i++ {
				add(bezier(p0, point{s.x1, s.y1}, point{s.x2, s.y2}, point{s.x, s.y}, float64(i)/flattenSteps))
			}
		case segClose:
			if n := len(out); n > 0 {
				out[n-1].closed = true
				out = append(out, subpath{pts: []point{out[n-1].pts[0]}})
			}
		}
	}
	return out
}

// inside reports whether (x, y) is inside the fill of subs.
func inside(subs []subpath, x, y float64, evenOdd bool) bool {
	winding := 0
	for _, sp := range subs {
		n := len(sp.pts)
		for i := range n {
			a, b := sp.pts[i], sp.pts[(i+1)%n]
			if (a.y <= y) == (b.y <= y) {
				continue
			}
			t := (y - a.y) / (b.y - a.y)
			if x < a.x+t*(b.x-a.x) {
				if b.y > a.y {
					winding++
				} else {
					winding--
				}
			}
		}
	}
	if evenOdd {
		return winding%2 != 0
	}
	return winding != 0
}

// onStroke reports whether (x, y) is on the stroke of subs, which has the
// line's caps and round joins.
func onStroke(subs []subpath, l *lineStyle, x, y float64) bool {
	hw := l.width / 2
	for _, sp := range subs {
		n := len(sp.pts)
		if n < 2 {
			continue
		}
		segs := n - 1
		if sp.closed {
			segs = n
		}
		for i := range segs {
			capA := !sp.closed && i == 0
			capB := !sp.closed && i == segs-1
			if nearSegment(sp.pts[i], sp.pts[(i+1)%n], hw, l.cap, [2]bool{capA, capB}, point{x, y}) {
				return true
			}
		}
	}
	return false
}

// nearSegment reports whether p is within half a line width of the segment
// a-b, honoring the cap style at the ends that are line ends.
func nearSegment(a, b point, hw float64, capStyle int, ends [2]bool, p point) bool {
	dx, dy := b.x-a.x, b.y-a.y
	length := math.Hypot(dx, dy)
	if length == 0 {
		return false
	}
	along := ((p.x-a.x)*dx + (p.y-a.y)*dy) / length
	across := math.Abs((p.x-a.x)*dy-(p.y-a.y)*dx) / length
	if across > hw {
		return false
	}
	lo, hi := 0.0, length
	if ends[0] && capStyle == testCapSquare {
		lo = -hw
	}
	if ends[1] && capStyle == testCapSquare {
		hi = length + hw
	}
	if along >= lo && along <= hi {
		return true
	}
	roundA := !ends[0] || capStyle == testCapRound
	roundB := !ends[1] || capStyle == testCapRound
	return (roundA && math.Hypot(p.x-a.x, p.y-a.y) <= hw) || (roundB && math.Hypot(p.x-b.x, p.y-b.y) <= hw)
}

// invertMatrix returns the inverse of m; ok is false when m is singular.
func invertMatrix(m matrix) (matrix, bool) {
	det := m.det()
	if det == 0 || math.IsNaN(det) || math.IsInf(det, 0) {
		return identity, false
	}
	return matrix{
		m[3] / det, -m[1] / det, -m[2] / det, m[0] / det,
		(m[2]*m[5] - m[3]*m[4]) / det, (m[1]*m[4] - m[0]*m[5]) / det,
	}, true
}

// clipAt is a clip with the matrix of the node that carries it.
type clipAt struct {
	clip
	m matrix
}

func inClips(clips []clipAt, x, y float64) bool {
	for _, cl := range clips {
		inv, ok := invertMatrix(cl.m)
		if !ok {
			return false
		}
		lx, ly := inv.apply(x, y)
		if !inside(flattenPath(cl.p), lx, ly, cl.evenOdd) {
			return false
		}
	}
	return true
}

// treeColor evaluates the render tree at the point (x, y) of the image's user
// space over a white page, painting solid fills, strokes and clips in order.
// ok is false when a gradient paints the point.
func treeColor(im *Image, x, y float64) (c [3]float64, ok bool) {
	c = [3]float64{255, 255, 255}
	ok = true
	blend := func(col css.Color, op float64) {
		a := col.A * op
		for i, v := range [3]float64{col.R, col.G, col.B} {
			c[i] = c[i]*(1-a) + v*255*a
		}
	}
	var walk func(n *node, m matrix, op float64, clips []clipAt)
	walk = func(n *node, m matrix, op float64, clips []clipAt) {
		m = n.m.mul(m)
		op *= n.opacity
		for _, cl := range n.clips {
			clips = append(slices.Clip(clips), clipAt{clip: cl, m: m})
		}
		if s, isShape := n.leaf.(*shapeLeaf); isShape && inClips(clips, x, y) && !paintShape(s, m, x, y, op, blend) {
			ok = false
		}
		for _, k := range n.kids {
			walk(k, m, op, clips)
		}
	}
	if im.root != nil {
		walk(im.root, identity, 1, nil)
	}
	return c, ok
}

// paintShape paints the shape s at (x, y) through blend; it returns false
// when the shape is painted with a gradient there.
func paintShape(s *shapeLeaf, m matrix, x, y, op float64, blend func(css.Color, float64)) bool {
	inv, ok := invertMatrix(m)
	if !ok {
		return true
	}
	px, py := inv.apply(x, y)
	subs := flattenPath(s.path)
	supported := true
	fill := func() {
		if s.fill.none() || !inside(subs, px, py, s.evenOdd) {
			return
		}
		supported = supported && s.fill.grad == nil
		blend(s.fill.c, op)
	}
	stroke := func() {
		if s.stroke.none() || s.line == nil || !onStroke(subs, s.line, px, py) {
			return
		}
		supported = supported && s.stroke.grad == nil
		blend(s.stroke.c, op)
	}
	if s.strokeFirst {
		stroke()
		fill()
	} else {
		fill()
		stroke()
	}
	return supported
}

// TestRenderTree checks the probes that do not need a renderer against the
// render tree, so that wrong geometry, winding or clipping fails on every
// platform and not only where TestRasterise can run.
func TestRenderTree(t *testing.T) {
	images := map[string]*Image{}
	checked := 0
	for _, pr := range probes {
		if !treeCovered(pr) {
			continue
		}
		im := images[pr.fixture]
		if im == nil {
			im = mustParse(t, fixtures[pr.fixture])
			images[pr.fixture] = im
		}
		c, ok := treeColor(im, pr.x, pr.y)
		require.True(t, ok, "%s (%v, %v) %s: a gradient paints the point", pr.fixture, pr.x, pr.y, pr.what)
		for i := range c {
			assert.InDelta(t, float64(pr.want[i]), c[i], 40, "%s (%v, %v) %s: got %v, want about %v", pr.fixture, pr.x, pr.y, pr.what, c, pr.want)
		}
		checked++
	}
	assert.Greater(t, checked, 50, "probes checked")
}
