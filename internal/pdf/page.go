package pdf

import (
	"bytes"
	"fmt"
	"math"
	"strings"
)

// Matrix is an affine transformation matrix [a b c d e f], mapping (x, y) to
// (a·x + c·y + e, b·x + d·y + f) as in PDF and SVG.
type Matrix [6]float64

// Identity is the matrix that leaves points unchanged.
var Identity = Matrix{1, 0, 0, 1, 0, 0}

// Mul returns the matrix that applies m first and then n.
func (m Matrix) Mul(n Matrix) Matrix {
	return Matrix{
		m[0]*n[0] + m[1]*n[2], m[0]*n[1] + m[1]*n[3],
		m[2]*n[0] + m[3]*n[2], m[2]*n[1] + m[3]*n[3],
		m[4]*n[0] + m[5]*n[2] + n[4], m[4]*n[1] + m[5]*n[3] + n[5],
	}
}

type rgb struct{ r, g, b float64 }

// gstate mirrors the part of the PDF graphics state the page tracks, so that
// redundant operators can be skipped and annotations can follow the CTM.
type gstate struct {
	ctm                    Matrix // user transforms, in top-left space
	fill, stroke           rgb
	lineWidth              float64
	fillAlpha, strokeAlpha float64
}

var initialGState = gstate{ctm: Identity, lineWidth: 1, fillAlpha: 1, strokeAlpha: 1}

type extGState struct {
	fill, stroke float64
	name         string
	id           int
}

// Page is a single page. Drawing methods append to its content stream.
type Page struct {
	width, height float64

	doc   *Document
	id    int
	buf   bytes.Buffer
	gs    gstate
	stack []gstate

	extGStates   map[*extGState]bool
	transparency bool

	// inText is set while a BT text object is open: consecutive DrawText
	// calls share it, and any operator not allowed inside a text object
	// closes it first.
	inText bool
}

// Size returns the page size in points. It is fixed at AddPage, which writes
// the y flip for the height.
func (p *Page) Size() (width, height float64) { return p.width, p.height }

// begin readies the content stream for an operator of about n bytes and
// returns a zero-length slice to append it to; p.end writes it. Operators
// that may not appear inside a text object (all but color, text state and
// text operators) pass textOK false, which closes an open one.
func (p *Page) begin(n int, textOK bool) []byte {
	if p.inText && !textOK {
		p.inText = false
		p.buf.WriteString("ET\n")
	}
	p.buf.Grow(n + 1)
	return p.buf.AvailableBuffer()
}

// end writes an operator built on the slice returned by begin.
func (p *Page) end(b []byte) { p.buf.Write(append(b, '\n')) }

func (p *Page) op(s string) { p.end(append(p.begin(len(s), false), s...)) }

// opNums writes the operands vals, then the operator.
func (p *Page) opNums(op string, vals ...float64) {
	b := appendNums(p.begin(len(vals)*10+len(op)+1, false), vals...)
	p.end(append(append(b, ' '), op...))
}

// Save pushes the graphics state (q).
func (p *Page) Save() {
	p.stack = append(p.stack, p.gs)
	p.op("q")
}

// Restore pops the graphics state (Q). Unbalanced calls are ignored.
func (p *Page) Restore() {
	if len(p.stack) == 0 {
		return
	}
	p.gs = p.stack[len(p.stack)-1]
	p.stack = p.stack[:len(p.stack)-1]
	p.op("Q")
}

// Transform concatenates a matrix, expressed in the top-left, y-down space,
// to the current transformation.
func (p *Page) Transform(a, b, c, d, e, f float64) {
	m := Matrix{a, b, c, d, e, f}
	if m == Identity {
		return
	}
	p.gs.ctm = m.Mul(p.gs.ctm)
	buf := p.begin(80, false)
	for _, v := range m[:4] {
		buf = append(appendNum(buf, v, 6), ' ')
	}
	p.end(append(appendNums(buf, e, f), " cm"...))
}

// Translate moves the origin.
func (p *Page) Translate(x, y float64) { p.Transform(1, 0, 0, 1, x, y) }

// Scale scales the coordinate system.
func (p *Page) Scale(sx, sy float64) { p.Transform(sx, 0, 0, sy, 0, 0) }

// ClipRect intersects the clip region with a rectangle.
func (p *Page) ClipRect(x, y, w, h float64) { p.opNums("re W n", x, y, w, h) }

// Clamp01 limits v to the range 0..1 of color components and opacities; NaN
// becomes 0.
func Clamp01(v float64) float64 {
	if !(v > 0) {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func (p *Page) color(r, g, b float64) rgb {
	c := rgb{Clamp01(r), Clamp01(g), Clamp01(b)}
	if p.doc.gray {
		l := math.Round((0.299*c.r+0.587*c.g+0.114*c.b)*1000) / 1000
		c = rgb{l, l, l}
	}
	return c
}

// colorOp writes a color operator. Color operators are allowed inside a
// text object, so it does not close one.
func (p *Page) colorOp(c rgb, grayOp, rgbOp string) {
	b := p.begin(32, true)
	if c.r == c.g && c.g == c.b {
		b = append(append(appendNum(b, c.r, 3), ' '), grayOp...)
	} else {
		b = append(append(appendNums(b, c.r, c.g, c.b), ' '), rgbOp...)
	}
	p.end(b)
}

// SetFillColor sets the fill color; components are in the range 0..1.
func (p *Page) SetFillColor(r, g, b float64) {
	if c := p.color(r, g, b); c != p.gs.fill {
		p.gs.fill = c
		p.colorOp(c, "g", "rg")
	}
}

// SetStrokeColor sets the stroke color; components are in the range 0..1.
func (p *Page) SetStrokeColor(r, g, b float64) {
	if c := p.color(r, g, b); c != p.gs.stroke {
		p.gs.stroke = c
		p.colorOp(c, "G", "RG")
	}
}

// SetOpacity sets the fill and stroke alpha (0..1).
func (p *Page) SetOpacity(fill, stroke float64) {
	fill, stroke = Clamp01(fill), Clamp01(stroke)
	if fill == p.gs.fillAlpha && stroke == p.gs.strokeAlpha {
		return
	}
	p.gs.fillAlpha, p.gs.strokeAlpha = fill, stroke
	d := p.doc
	key := [2]float64{fill, stroke}
	g := d.extGStates[key]
	if g == nil {
		g = &extGState{fill: fill, stroke: stroke, name: fmt.Sprintf("GS%d", len(d.extGStateList)+1)}
		d.extGStates[key] = g
		d.extGStateList = append(d.extGStateList, g)
	}
	if p.extGStates == nil {
		p.extGStates = map[*extGState]bool{}
	}
	p.extGStates[g] = true
	p.transparency = true
	p.op("/" + g.name + " gs")
}

// SetLineWidth sets the stroke width.
func (p *Page) SetLineWidth(w float64) {
	if w < 0 {
		w = 0
	}
	if w != p.gs.lineWidth {
		p.gs.lineWidth = w
		p.opNums("w", w)
	}
}

// SetDash sets the dash pattern; nil or an unusable pattern means solid.
func (p *Page) SetDash(pattern []float64, phase float64) {
	sum := 0.0
	for _, v := range pattern {
		if v < 0 || math.IsNaN(v) {
			sum = 0
			break
		}
		sum += v
	}
	if sum <= 0 {
		p.op("[] 0 d")
		return
	}
	b := append(p.begin(len(pattern)*10+16, false), '[')
	b = append(appendNums(b, pattern...), "] "...)
	p.end(append(appendNum(b, phase, 3), " d"...))
}

// LineCap is the shape of the ends of open stroked subpaths.
type LineCap uint8

// Line cap styles, numbered as the J operator takes them.
const (
	CapButt LineCap = iota
	CapRound
	CapSquare
)

// LineJoin is the shape of the corners of stroked paths.
type LineJoin uint8

// Line join styles, numbered as the j operator takes them.
const (
	JoinMiter LineJoin = iota
	JoinRound
	JoinBevel
)

// SetLineCap sets the line cap style. An undefined style is written as butt.
func (p *Page) SetLineCap(c LineCap) {
	if c > CapSquare {
		c = CapButt
	}
	p.end(append(p.begin(3, false), byte('0'+c), ' ', 'J'))
}

// SetLineJoin sets the line join style. An undefined style is written as
// miter.
func (p *Page) SetLineJoin(j LineJoin) {
	if j > JoinBevel {
		j = JoinMiter
	}
	p.end(append(p.begin(3, false), byte('0'+j), ' ', 'j'))
}

// SetMiterLimit sets the ratio of miter length to line width beyond which
// miter joins are beveled. Values below 1 are raised to 1.
func (p *Page) SetMiterLimit(limit float64) {
	if !(limit >= 1) {
		limit = 1
	}
	p.opNums("M", limit)
}

// MoveTo starts a new subpath.
func (p *Page) MoveTo(x, y float64) { p.opNums("m", x, y) }

// LineTo appends a straight segment.
func (p *Page) LineTo(x, y float64) { p.opNums("l", x, y) }

// CurveTo appends a cubic Bézier segment.
func (p *Page) CurveTo(x1, y1, x2, y2, x3, y3 float64) {
	p.opNums("c", x1, y1, x2, y2, x3, y3)
}

// ClosePath closes the current subpath.
func (p *Page) ClosePath() { p.op("h") }

// Fill fills the current path using the non-zero winding rule.
func (p *Page) Fill() { p.op("f") }

// FillEvenOdd fills the current path using the even-odd rule.
func (p *Page) FillEvenOdd() { p.op("f*") }

// Stroke strokes the current path.
func (p *Page) Stroke() { p.op("S") }

// Clip intersects the clip region with the current path and discards it.
func (p *Page) Clip() { p.op("W n") }

// ClipEvenOdd is Clip with the even-odd rule.
func (p *Page) ClipEvenOdd() { p.op("W* n") }

// FillRect fills a rectangle.
func (p *Page) FillRect(x, y, w, h float64) { p.opNums("re f", x, y, w, h) }

// StrokeRect strokes the outline of a rectangle.
func (p *Page) StrokeRect(x, y, w, h float64) { p.opNums("re S", x, y, w, h) }

// Line strokes a straight line.
func (p *Page) Line(x1, y1, x2, y2 float64) {
	b := append(appendNums(p.begin(48, false), x1, y1), " m "...)
	p.end(append(appendNums(b, x2, y2), " l S"...))
}

func (p *Page) write(w *pdfWriter) {
	for len(p.stack) > 0 {
		p.Restore()
	}
	p.begin(0, false) // close an open text object
	contentID := w.alloc()
	w.stream(contentID, "", p.buf.Bytes(), true)

	body := fmt.Sprintf("<< /Type /Page /Parent %s /MediaBox [0 0 %s] /Resources << %s >> /Contents %s",
		ref(pagesObj), nums(p.width, p.height), p.resources(), ref(contentID))
	if p.transparency {
		body += " /Group << /Type /Group /S /Transparency /CS /DeviceRGB >>"
	}
	w.object(p.id, body+" >>")
}

// resources returns the contents of the page's resource dictionary.
func (p *Page) resources() string {
	var res strings.Builder
	res.WriteString("/ProcSet [/PDF /Text /ImageB /ImageC]")
	if len(p.extGStates) > 0 {
		res.WriteString(" /ExtGState <<")
		p.extGStateResources(&res)
		res.WriteString(" >>")
	}
	return res.String()
}

// extGStateResources writes the /ExtGState resource entries of the page's
// opacity states, each preceded by a space.
func (p *Page) extGStateResources(b *strings.Builder) {
	for _, g := range p.doc.extGStateList {
		if p.extGStates[g] {
			b.WriteString(" /" + g.name + " " + ref(g.id))
		}
	}
}
