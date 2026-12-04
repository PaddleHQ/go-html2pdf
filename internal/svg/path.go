package svg

import (
	"math"

	"github.com/PaddleHQ/go-html2pdf/internal/pdf"
)

type segKind uint8

const (
	segMove segKind = iota
	segLine
	segCubic
	segClose
)

// seg is one path segment ending at (x, y); cubics carry two control points.
type seg struct {
	kind           segKind
	x1, y1, x2, y2 float64
	x, y           float64
}

// path is absolute geometry reduced to moves, lines, cubic Béziers and
// closes: exactly what PDF can draw.
type path []seg

var _ pdf.PathBuilder = (*path)(nil)

// MoveTo starts a subpath at (x, y).
func (p *path) MoveTo(x, y float64) { *p = append(*p, seg{kind: segMove, x: x, y: y}) }

// LineTo appends a straight line to (x, y).
func (p *path) LineTo(x, y float64) { *p = append(*p, seg{kind: segLine, x: x, y: y}) }

// CurveTo appends a cubic Bézier curve to (x, y).
func (p *path) CurveTo(x1, y1, x2, y2, x, y float64) {
	*p = append(*p, seg{segCubic, x1, y1, x2, y2, x, y})
}

// ClosePath closes the current subpath.
func (p *path) ClosePath() { *p = append(*p, seg{kind: segClose}) }

func ellipsePath(cx, cy, rx, ry float64) path {
	var p path
	pdf.Ellipse(&p, cx, cy, rx, ry)
	return p.finiteOrNil()
}

// rectPath builds a rectangle with optional rounded corners; radii are
// clamped to half the side (SVG 2 §10.2).
func rectPath(x, y, w, h, rx, ry float64) path {
	r := [2]float64{min(max(rx, 0), w/2), min(max(ry, 0), h/2)}
	var p path
	pdf.RoundedRect(&p, x, y, w, h, pdf.CornerRadii{r, r, r, r})
	return p.finiteOrNil()
}

// finiteOrNil drops a shape whose coordinates overflowed: the PDF writer would
// write ±Inf as a clamped number and draw an edge far off the page.
func (p path) finiteOrNil() path {
	for _, s := range p {
		for _, v := range [...]float64{s.x1, s.y1, s.x2, s.y2, s.x, s.y} {
			if math.IsInf(v, 0) || math.IsNaN(v) {
				return nil
			}
		}
	}
	return p
}

// polyPath builds a polyline or polygon from a points list. An odd trailing
// coordinate is dropped.
func polyPath(points string, closed bool) path {
	v := parseNumbers(points)
	if len(v) < 2 {
		return nil
	}
	var p path
	p.MoveTo(v[0], v[1])
	for i := 2; i+1 < len(v); i += 2 {
		p.LineTo(v[i], v[i+1])
	}
	if closed {
		p.ClosePath()
	}
	return p
}

// bounds accumulates a bounding box.
type bounds struct {
	x0, y0, x1, y1 float64
	ok             bool
}

func (b *bounds) add(x, y float64) {
	if math.IsNaN(x) || math.IsNaN(y) {
		return
	}
	if !b.ok {
		*b = bounds{x, y, x, y, true}
		return
	}
	b.x0, b.x1 = min(b.x0, x), max(b.x1, x)
	b.y0, b.y1 = min(b.y0, y), max(b.y1, y)
}

func (b *bounds) rect() rect { return rect{b.x0, b.y0, b.x1 - b.x0, b.y1 - b.y0} }

// addPath extends b by the exact extent of p mapped through m, including
// the extrema of curves.
func (b *bounds) addPath(p path, m pdf.Matrix) {
	var cx, cy float64
	for _, s := range p {
		switch s.kind {
		case segMove, segLine:
			cx, cy = m.Apply(s.x, s.y)
			b.add(cx, cy)
		case segCubic:
			x1, y1 := m.Apply(s.x1, s.y1)
			x2, y2 := m.Apply(s.x2, s.y2)
			x3, y3 := m.Apply(s.x, s.y)
			b.add(x3, y3)
			for _, t := range cubicExtrema(cx, x1, x2, x3) {
				b.add(cubicAt(cx, x1, x2, x3, t), cubicAt(cy, y1, y2, y3, t))
			}
			for _, t := range cubicExtrema(cy, y1, y2, y3) {
				b.add(cubicAt(cx, x1, x2, x3, t), cubicAt(cy, y1, y2, y3, t))
			}
			cx, cy = x3, y3
		case segClose:
			// A close returns to a point already added.
		}
	}
}

func cubicAt(p0, p1, p2, p3, t float64) float64 {
	u := 1 - t
	return u*u*u*p0 + 3*u*u*t*p1 + 3*u*t*t*p2 + t*t*t*p3
}

// cubicExtrema returns the parameters in (0, 1) where the derivative of a
// one-dimensional cubic Bézier is zero.
func cubicExtrema(p0, p1, p2, p3 float64) []float64 {
	a := -p0 + 3*p1 - 3*p2 + p3
	b := 2 * (p0 - 2*p1 + p2)
	c := p1 - p0
	var out []float64
	add := func(t float64) {
		if t > 0 && t < 1 {
			out = append(out, t)
		}
	}
	if math.Abs(a) < 1e-12 {
		if b != 0 {
			add(-c / b)
		}
		return out
	}
	disc := b*b - 4*a*c
	if disc < 0 {
		return nil
	}
	r := math.Sqrt(disc)
	add((-b + r) / (2 * a))
	add((-b - r) / (2 * a))
	return out
}
