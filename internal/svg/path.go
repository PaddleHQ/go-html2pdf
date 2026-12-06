package svg

import (
	"math"

	"github.com/PaddleHQ/go-html2pdf/internal/ascii"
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

// quadTo appends a quadratic Bézier from (x0, y0), raised to a cubic.
func (p *path) quadTo(x0, y0, qx, qy, x, y float64) {
	p.CurveTo(x0+2.0/3*(qx-x0), y0+2.0/3*(qy-y0), x+2.0/3*(qx-x), y+2.0/3*(qy-y), x, y)
}

// endpointArc is an elliptical arc as path data gives it: from (x0, y0) to
// (x, y) on an ellipse with radii rx and ry rotated by rotation degrees.
type endpointArc struct {
	x0, y0, x, y float64
	rx, ry       float64
	rotation     float64
	large, sweep bool
}

// arcTo appends an SVG elliptical arc as cubic Béziers of at most a quarter
// turn each (SVG implementation notes F.6).
func (p *path) arcTo(a endpointArc) {
	if a.x0 == a.x && a.y0 == a.y {
		return
	}
	a.rx, a.ry = math.Abs(a.rx), math.Abs(a.ry)
	if a.rx == 0 || a.ry == 0 || !a.large && a.isChord() {
		p.LineTo(a.x, a.y)
		return
	}
	c := a.center()
	if math.IsNaN(c.delta) || math.IsNaN(c.cx) || math.IsNaN(c.cy) {
		p.LineTo(a.x, a.y)
		return
	}
	p.arcCubics(c, a.x, a.y)
}

// isChord reports whether the radii dwarf the chord so far that the small
// arc is a straight line; its center would lose all precision or overflow.
func (a endpointArc) isChord() bool {
	sinPhi, cosPhi := math.Sincos(a.rotation * math.Pi / 180)
	u := (cosPhi*(a.x0-a.x) + sinPhi*(a.y0-a.y)) / (2 * a.rx)
	v := (-sinPhi*(a.x0-a.x) + cosPhi*(a.y0-a.y)) / (2 * a.ry)
	return u*u+v*v < 1e-12
}

// centeredArc is an elliptical arc in center parameterization.
type centeredArc struct {
	cx, cy, rx, ry float64
	sinPhi, cosPhi float64 // the ellipse's rotation
	theta, delta   float64 // start angle and sweep, in radians
}

// center converts a to center parameterization.
func (a endpointArc) center() centeredArc {
	x0, y0, x, y, rx, ry := a.x0, a.y0, a.x, a.y, a.rx, a.ry
	sinPhi, cosPhi := math.Sincos(a.rotation * math.Pi / 180)
	dx, dy := (x0-x)/2, (y0-y)/2
	x1 := cosPhi*dx + sinPhi*dy
	y1 := -sinPhi*dx + cosPhi*dy
	// Radii too small to span the end points are scaled up uniformly.
	if l := x1*x1/(rx*rx) + y1*y1/(ry*ry); l > 1 {
		s := math.Sqrt(l)
		rx, ry = rx*s, ry*s
	}
	coef := arcCenterCoef(rx, ry, x1, y1, a.large == a.sweep)
	cxp, cyp := coef*rx*y1/ry, -coef*ry*x1/rx
	cx := cosPhi*cxp - sinPhi*cyp + (x0+x)/2
	cy := sinPhi*cxp + cosPhi*cyp + (y0+y)/2
	theta := math.Atan2((y1-cyp)/ry, (x1-cxp)/rx)
	delta := math.Atan2((-y1-cyp)/ry, (-x1-cxp)/rx) - theta
	switch {
	case a.sweep && delta < 0:
		delta += 2 * math.Pi
	case !a.sweep && delta > 0:
		delta -= 2 * math.Pi
	}
	return centeredArc{cx, cy, rx, ry, sinPhi, cosPhi, theta, delta}
}

// arcCenterCoef is the signed factor that places the center of the ellipse
// relative to the midpoint of the chord, in the rotated frame.
func arcCenterCoef(rx, ry, x1, y1 float64, negate bool) float64 {
	num := rx*rx*ry*ry - rx*rx*y1*y1 - ry*ry*x1*x1
	den := rx*rx*y1*y1 + ry*ry*x1*x1
	coef := 0.0
	if den != 0 && num > 0 {
		coef = math.Sqrt(num / den)
	}
	if negate {
		coef = -coef
	}
	return coef
}

// arcCubics appends the cubics of a, ending exactly on (x, y).
func (p *path) arcCubics(a centeredArc, x, y float64) {
	cx, cy, rx, ry, sinPhi, cosPhi := a.cx, a.cy, a.rx, a.ry, a.sinPhi, a.cosPhi
	theta, delta := a.theta, a.delta
	n := int(math.Ceil(math.Abs(delta)/(math.Pi/2) - 1e-9))
	n = max(1, min(n, 4))
	step := delta / float64(n)
	t := 4.0 / 3 * math.Tan(step/4)
	// point maps a position on the unit circle to the rotated ellipse.
	point := func(u, v float64) (float64, float64) {
		return cx + rx*cosPhi*u - ry*sinPhi*v, cy + rx*sinPhi*u + ry*cosPhi*v
	}
	for i := range n {
		s0, c0 := math.Sincos(theta)
		theta += step
		s1, c1 := math.Sincos(theta)
		ax, ay := point(c0-t*s0, s0+t*c0)
		bx, by := point(c1+t*s1, s1-t*c1)
		ex, ey := point(c1, s1)
		if i == n-1 {
			ex, ey = x, y // land exactly on the requested end point
		}
		p.CurveTo(ax, ay, bx, by, ex, ey)
	}
}

// maxPathSegs bounds the size of a single parsed path.
const maxPathSegs = 1 << 20

// pathParser is the state of parsePath.
type pathParser struct {
	d      string
	i      int
	p      path
	cx, cy float64 // current point
	sx, sy float64 // start of the current subpath
	px, py float64 // previous control point, for S and T
	prev   byte    // previous command, upper-cased
	cmd    byte
	closed bool       // a close has just been emitted: drawing needs a fresh move
	v      [6]float64 // the numbers read by nums
}

// parsePath parses SVG path data. As the specification requires, an error
// ends the path but everything before it is kept.
func parsePath(d string) path {
	pp := pathParser{d: d}
	for pp.i < len(d) && ascii.IsSpace(d[pp.i]) {
		pp.i++
	}
	for len(pp.p) < maxPathSegs {
		if !pp.step() {
			break
		}
	}
	return pp.p
}

// step parses one command's worth of data. It reports false at the end of
// the data or at an error.
func (pp *pathParser) step() bool {
	pp.i = skipSep(pp.d, pp.i)
	if pp.i >= len(pp.d) || !pp.nextCommand() {
		return false
	}
	if len(pp.p) == 0 && pp.cmd|0x20 != 'm' {
		return false
	}
	rel := pp.cmd >= 'a'
	up := pp.cmd &^ 0x20
	ox, oy := 0.0, 0.0
	if rel {
		ox, oy = pp.cx, pp.cy
	}
	n := len(pp.p)
	if draw, ok := commands[up]; !ok || !draw(pp, ox, oy) {
		return false
	}
	if !pp.p[n:].finite() {
		// Relative sums and reflected control points can overflow; end the
		// path there as for an error.
		pp.p = pp.p[:n]
		return false
	}
	pp.prev = up
	return true
}

// nextCommand reads a command letter, or works out the implicit command of
// further coordinates. It reports false when the data cannot continue.
func (pp *pathParser) nextCommand() bool {
	c := pp.d[pp.i]
	isCmd := ascii.IsLetter(c) && c|0x20 != 'e'
	switch {
	case isCmd:
		pp.cmd = c
		pp.i++
	case pp.cmd == 0:
		return false // data must begin with a command
	case pp.cmd == 'M':
		pp.cmd = 'L' // further coordinate pairs after a move are lines
	case pp.cmd == 'm':
		pp.cmd = 'l'
	case pp.cmd|0x20 == 'z':
		return false // numbers cannot follow a close
	}
	return true
}

// commands draws one segment of each upper-cased path command, with (ox,
// oy) the offset of relative coordinates. A command reports false on
// malformed data.
var commands = map[byte]func(pp *pathParser, ox, oy float64) bool{
	'M': (*pathParser).move,
	'Z': (*pathParser).closePath,
	'L': (*pathParser).line,
	'H': (*pathParser).horizontal,
	'V': (*pathParser).vertical,
	'C': (*pathParser).cubic,
	'S': (*pathParser).smoothCubic,
	'Q': (*pathParser).quad,
	'T': (*pathParser).smoothQuad,
	'A': (*pathParser).arc,
}

func (pp *pathParser) num() (float64, bool) {
	pp.i = skipSep(pp.d, pp.i)
	v, n, ok := scanNumber(pp.d, pp.i)
	pp.i = n
	return v, ok
}

func (pp *pathParser) flag() (value, ok bool) {
	pp.i = skipSep(pp.d, pp.i)
	if pp.i < len(pp.d) && (pp.d[pp.i] == '0' || pp.d[pp.i] == '1') {
		pp.i++
		return pp.d[pp.i-1] == '1', true
	}
	return false, false
}

// nums reads n numbers into v.
func (pp *pathParser) nums(n int) bool {
	for k := range n {
		x, ok := pp.num()
		if !ok {
			return false
		}
		pp.v[k] = x
	}
	return true
}

// reopen starts a new subpath where the previous one was closed.
func (pp *pathParser) reopen() {
	if pp.closed {
		pp.p.MoveTo(pp.cx, pp.cy)
		pp.closed = false
	}
}

func (pp *pathParser) move(ox, oy float64) bool {
	if !pp.nums(2) {
		return false
	}
	pp.cx, pp.cy = pp.v[0]+ox, pp.v[1]+oy
	pp.sx, pp.sy = pp.cx, pp.cy
	pp.p.MoveTo(pp.cx, pp.cy)
	pp.closed = false
	return true
}

func (pp *pathParser) closePath(_, _ float64) bool {
	if !pp.closed {
		pp.p.ClosePath()
	}
	pp.cx, pp.cy = pp.sx, pp.sy
	pp.closed = true
	return true
}

func (pp *pathParser) line(ox, oy float64) bool {
	if !pp.nums(2) {
		return false
	}
	pp.reopen()
	pp.cx, pp.cy = pp.v[0]+ox, pp.v[1]+oy
	pp.p.LineTo(pp.cx, pp.cy)
	return true
}

func (pp *pathParser) horizontal(ox, _ float64) bool {
	if !pp.nums(1) {
		return false
	}
	pp.reopen()
	pp.cx = pp.v[0] + ox
	pp.p.LineTo(pp.cx, pp.cy)
	return true
}

func (pp *pathParser) vertical(_, oy float64) bool {
	if !pp.nums(1) {
		return false
	}
	pp.reopen()
	pp.cy = pp.v[0] + oy
	pp.p.LineTo(pp.cx, pp.cy)
	return true
}

func (pp *pathParser) cubic(ox, oy float64) bool {
	if !pp.nums(6) {
		return false
	}
	pp.reopen()
	v := &pp.v
	pp.px, pp.py = v[2]+ox, v[3]+oy
	pp.p.CurveTo(v[0]+ox, v[1]+oy, pp.px, pp.py, v[4]+ox, v[5]+oy)
	pp.cx, pp.cy = v[4]+ox, v[5]+oy
	return true
}

func (pp *pathParser) smoothCubic(ox, oy float64) bool {
	if !pp.nums(4) {
		return false
	}
	pp.reopen()
	v := &pp.v
	x1, y1 := pp.cx, pp.cy
	if pp.prev == 'C' || pp.prev == 'S' {
		x1, y1 = 2*pp.cx-pp.px, 2*pp.cy-pp.py
	}
	pp.px, pp.py = v[0]+ox, v[1]+oy
	pp.p.CurveTo(x1, y1, pp.px, pp.py, v[2]+ox, v[3]+oy)
	pp.cx, pp.cy = v[2]+ox, v[3]+oy
	return true
}

func (pp *pathParser) quad(ox, oy float64) bool {
	if !pp.nums(4) {
		return false
	}
	pp.reopen()
	v := &pp.v
	pp.px, pp.py = v[0]+ox, v[1]+oy
	pp.p.quadTo(pp.cx, pp.cy, pp.px, pp.py, v[2]+ox, v[3]+oy)
	pp.cx, pp.cy = v[2]+ox, v[3]+oy
	return true
}

func (pp *pathParser) smoothQuad(ox, oy float64) bool {
	if !pp.nums(2) {
		return false
	}
	pp.reopen()
	v := &pp.v
	if pp.prev == 'Q' || pp.prev == 'T' {
		pp.px, pp.py = 2*pp.cx-pp.px, 2*pp.cy-pp.py
	} else {
		pp.px, pp.py = pp.cx, pp.cy
	}
	pp.p.quadTo(pp.cx, pp.cy, pp.px, pp.py, v[0]+ox, v[1]+oy)
	pp.cx, pp.cy = v[0]+ox, v[1]+oy
	return true
}

func (pp *pathParser) arc(ox, oy float64) bool {
	if !pp.nums(3) {
		return false
	}
	large, ok1 := pp.flag()
	sweep, ok2 := pp.flag()
	if !ok1 || !ok2 {
		return false
	}
	a := endpointArc{x0: pp.cx, y0: pp.cy, rx: pp.v[0], ry: pp.v[1], rotation: pp.v[2], large: large, sweep: sweep}
	if !pp.nums(2) {
		return false
	}
	pp.reopen()
	a.x, a.y = pp.v[0]+ox, pp.v[1]+oy
	pp.p.arcTo(a)
	pp.cx, pp.cy = a.x, a.y
	return true
}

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
	if !p.finite() {
		return nil
	}
	return p
}

func (p path) finite() bool {
	for _, s := range p {
		for _, v := range [...]float64{s.x1, s.y1, s.x2, s.y2, s.x, s.y} {
			if math.IsInf(v, 0) || math.IsNaN(v) {
				return false
			}
		}
	}
	return true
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

// transform returns the path mapped through m.
func (p path) transform(m pdf.Matrix) path {
	if m == pdf.Identity {
		return p
	}
	out := make(path, len(p))
	for i, s := range p {
		t := seg{kind: s.kind}
		switch s.kind {
		case segCubic:
			t.x1, t.y1 = m.Apply(s.x1, s.y1)
			t.x2, t.y2 = m.Apply(s.x2, s.y2)
			fallthrough
		case segMove, segLine:
			t.x, t.y = m.Apply(s.x, s.y)
		case segClose:
			// A close carries no coordinates.
		}
		out[i] = t
	}
	return out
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

func (b *bounds) addRect(r rect, m pdf.Matrix) {
	for _, c := range [4][2]float64{{r.x, r.y}, {r.x + r.w, r.y}, {r.x, r.y + r.h}, {r.x + r.w, r.y + r.h}} {
		b.add(m.Apply(c[0], c[1]))
	}
}

func (b *bounds) rect() rect { return rect{b.x0, b.y0, b.x1 - b.x0, b.y1 - b.y0} }

// bbox returns the bounding box of p; ok is false when p has no points.
func (p path) bbox() (r rect, ok bool) {
	var b bounds
	b.addPath(p, pdf.Identity)
	return b.rect(), b.ok
}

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

// signedArea approximates the enclosed area (control polygon shoelace); its
// sign gives the winding direction.
func (p path) signedArea() float64 {
	var area, sx, sy, cx, cy float64
	edge := func(x, y float64) {
		area += cx*y - x*cy
		cx, cy = x, y
	}
	for _, s := range p {
		switch s.kind {
		case segMove:
			edge(sx, sy)
			sx, sy, cx, cy = s.x, s.y, s.x, s.y
		case segLine:
			edge(s.x, s.y)
		case segCubic:
			edge(s.x1, s.y1)
			edge(s.x2, s.y2)
			edge(s.x, s.y)
		case segClose:
			edge(sx, sy)
		}
	}
	edge(sx, sy)
	return area / 2
}

// reversed returns the path with every subpath traced backwards, flipping
// its winding direction.
func (p path) reversed() path {
	out := make(path, 0, len(p))
	for start := 0; start < len(p); {
		end := start + 1
		for end < len(p) && p[end].kind != segMove {
			end++
		}
		sub := p[start:end]
		start = end
		if sub[0].kind != segMove {
			continue
		}
		out = appendReversed(out, sub)
	}
	return out
}

// appendReversed appends the subpath sub, which starts with a move, traced
// backwards.
func appendReversed(out, sub path) path {
	closed := false
	pts := sub
	if pts[len(pts)-1].kind == segClose {
		closed = true
		pts = pts[:len(pts)-1]
	}
	last := pts[len(pts)-1]
	out = append(out, seg{kind: segMove, x: last.x, y: last.y})
	for i := len(pts) - 1; i > 0; i-- {
		s, to := pts[i], pts[i-1]
		switch s.kind {
		case segLine:
			out = append(out, seg{kind: segLine, x: to.x, y: to.y})
		case segCubic:
			out = append(out, seg{segCubic, s.x2, s.y2, s.x1, s.y1, to.x, to.y})
		case segMove, segClose:
			// Only the first segment of a subpath is a move and a
			// trailing close was removed above.
		}
	}
	if closed {
		out = append(out, seg{kind: segClose})
	}
	return out
}
