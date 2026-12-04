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

func (p *path) moveTo(x, y float64) { *p = append(*p, seg{kind: segMove, x: x, y: y}) }
func (p *path) lineTo(x, y float64) { *p = append(*p, seg{kind: segLine, x: x, y: y}) }
func (p *path) cubicTo(x1, y1, x2, y2, x, y float64) {
	*p = append(*p, seg{segCubic, x1, y1, x2, y2, x, y})
}
func (p *path) close() { *p = append(*p, seg{kind: segClose}) }

// kappa is the control point distance approximating a quarter circle.
const kappa = 0.5522847498307936

func ellipsePath(cx, cy, rx, ry float64) path {
	if !(rx > 0) || !(ry > 0) {
		return nil
	}
	kx, ky := rx*kappa, ry*kappa
	var p path
	p.moveTo(cx+rx, cy)
	p.cubicTo(cx+rx, cy+ky, cx+kx, cy+ry, cx, cy+ry)
	p.cubicTo(cx-kx, cy+ry, cx-rx, cy+ky, cx-rx, cy)
	p.cubicTo(cx-rx, cy-ky, cx-kx, cy-ry, cx, cy-ry)
	p.cubicTo(cx+kx, cy-ry, cx+rx, cy-ky, cx+rx, cy)
	p.close()
	return p
}

// rectPath builds a rectangle with optional rounded corners; radii are
// clamped to half the side.
func rectPath(x, y, w, h, rx, ry float64) path {
	if !(w > 0) || !(h > 0) {
		return nil
	}
	rx, ry = math.Min(math.Max(rx, 0), w/2), math.Min(math.Max(ry, 0), h/2)
	var p path
	if rx == 0 || ry == 0 {
		p.moveTo(x, y)
		p.lineTo(x+w, y)
		p.lineTo(x+w, y+h)
		p.lineTo(x, y+h)
		p.close()
		return p
	}
	kx, ky := rx*(1-kappa), ry*(1-kappa)
	p.moveTo(x+rx, y)
	p.lineTo(x+w-rx, y)
	p.cubicTo(x+w-kx, y, x+w, y+ky, x+w, y+ry)
	p.lineTo(x+w, y+h-ry)
	p.cubicTo(x+w, y+h-ky, x+w-kx, y+h, x+w-rx, y+h)
	p.lineTo(x+rx, y+h)
	p.cubicTo(x+kx, y+h, x, y+h-ky, x, y+h-ry)
	p.lineTo(x, y+ry)
	p.cubicTo(x, y+ky, x+kx, y, x+rx, y)
	p.close()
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
	p.moveTo(v[0], v[1])
	for i := 2; i+1 < len(v); i += 2 {
		p.lineTo(v[i], v[i+1])
	}
	if closed {
		p.close()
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
	b.x0, b.x1 = math.Min(b.x0, x), math.Max(b.x1, x)
	b.y0, b.y1 = math.Min(b.y0, y), math.Max(b.y1, y)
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
