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

// Apply returns the point (x, y) transformed by m.
func (m Matrix) Apply(x, y float64) (ax, ay float64) {
	return m[0]*x + m[2]*y + m[4], m[1]*x + m[3]*y + m[5]
}

// Invert returns the inverse of m; ok is false when m is singular.
func (m Matrix) Invert() (inv Matrix, ok bool) {
	det := m[0]*m[3] - m[1]*m[2]
	if det == 0 || math.IsNaN(det) || math.IsInf(det, 0) {
		return Identity, false
	}
	return Matrix{
		m[3] / det, -m[1] / det, -m[2] / det, m[0] / det,
		(m[2]*m[5] - m[3]*m[4]) / det, (m[1]*m[4] - m[0]*m[5]) / det,
	}, true
}

type rgb struct{ r, g, b float64 }

// gstate mirrors the part of the PDF graphics state the page tracks, so that
// redundant operators can be skipped and annotations can follow the CTM.
type gstate struct {
	ctm                    Matrix // user transforms, in top-left space
	fill, stroke           rgb
	lineWidth              float64
	charSpace, wordSpace   float64
	font                   *fontRes // nil until the first Tf
	fontSize               float64
	textMode               TextRenderMode
	fillAlpha, strokeAlpha float64
	// A shading pattern, rather than fill/stroke, is the current paint.
	fillPattern, strokePattern bool
}

var initialGState = gstate{ctm: Identity, lineWidth: 1, fillAlpha: 1, strokeAlpha: 1}

type extGState struct {
	resource
	fill, stroke float64
	blend        string // the blend mode, instead of the alphas
}

// Page is a single page. Drawing methods append to its content stream.
type Page struct {
	width, height float64

	doc   *Document
	id    int
	buf   bytes.Buffer
	gs    gstate
	stack []gstate

	used         map[*resource]bool
	groups       []*groupFrame // transparency groups being recorded, innermost last
	links        []link
	transparency bool

	// inText is set while a BT text object is open: consecutive DrawText
	// calls share it, and any operator not allowed inside a text object
	// closes it first. tx, ty is the start of the current line (the
	// position set by the last Tm or Td), already rounded as written.
	inText bool
	tx, ty float64
	// colorGlyphs are the color glyphs shown in the open text object, which
	// are painted as forms when it closes, as a text object cannot hold them.
	colorGlyphs []colorGlyphUse

	// formBBox is set on the scratch page a color glyph form is drawn on:
	// it has no y flip, and its groups and masks are bounded by this box.
	formBBox *[4]float64

	// tagged PDF (see structure.go): the element owning each MCID, the
	// marked-content sequences open, the ParentTree key and the element
	// that annotations added now are tied to
	mcids     []*StructElem
	marked    int
	structKey int
	annotElem *StructElem
	annotText string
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
		p.paintColorGlyphs()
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

// color returns r, g, b clamped and, in grayscale documents, converted to
// their luminance.
func (d *Document) color(r, g, b float64) rgb {
	c := rgb{Clamp01(r), Clamp01(g), Clamp01(b)}
	if d.gray {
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
	if c := p.doc.color(r, g, b); c != p.gs.fill || p.gs.fillPattern {
		p.gs.fill, p.gs.fillPattern = c, false
		p.colorOp(c, "g", "rg")
	}
}

// SetStrokeColor sets the stroke color; components are in the range 0..1.
func (p *Page) SetStrokeColor(r, g, b float64) {
	if c := p.doc.color(r, g, b); c != p.gs.stroke || p.gs.strokePattern {
		p.gs.stroke, p.gs.strokePattern = c, false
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
	g := d.gstates.get(key)
	if g == nil {
		g = &extGState{fill: fill, stroke: stroke}
		d.register(&g.resource, resExtGState)
		d.gstates.add(key, g)
	}
	p.use(&g.resource)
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

// TextRenderMode is how DrawText paints glyphs.
type TextRenderMode uint8

// Text render modes, numbered as the Tr operator takes them.
const (
	TextFill TextRenderMode = iota // the default
	TextStroke
	TextFillStroke
	TextInvisible
)

// SetTextRenderMode selects how DrawText paints glyphs. The mode is part of
// the graphics state, so Restore undoes it. An undefined mode is written as
// TextFill.
func (p *Page) SetTextRenderMode(mode TextRenderMode) {
	if mode > TextInvisible {
		mode = TextFill
	}
	p.gs.textMode = mode
	p.end(append(p.begin(4, true), byte('0'+mode), ' ', 'T', 'r'))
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

// DrawImage paints img, which must have been added to the page's document,
// into the given rectangle. An image of another document is ignored.
func (p *Page) DrawImage(img *Image, x, y, w, h float64) {
	if img == nil || img.doc != p.doc || w == 0 || h == 0 {
		return
	}
	p.use(&img.resource)
	if img.alpha != nil {
		p.transparency = true
	}
	// Image space has its origin at the bottom-left of the unit square.
	b := appendNums(append(p.begin(64, false), "q "...), w, 0, 0, -h, x, y+h)
	p.end(append(append(append(b, " cm /"...), img.name...), " Do Q"...))
}

// rect maps a rectangle given in the current (transformed, top-left) space
// to a PDF /Rect in default user space.
func (p *Page) rect(x, y, w, h float64) [4]float64 {
	x1, y1 := math.Inf(1), math.Inf(1)
	x2, y2 := math.Inf(-1), math.Inf(-1)
	for _, c := range [4][2]float64{{x, y}, {x + w, y}, {x, y + h}, {x + w, y + h}} {
		px, py := p.gs.ctm.Apply(c[0], c[1])
		x1, x2 = min(x1, px), max(x2, px)
		y1, y2 = min(y1, py), max(y2, py)
	}
	return [4]float64{x1, p.height - y2, x2, p.height - y1}
}

func (p *Page) write(w *pdfWriter) {
	for p.marked > 0 {
		p.EndMarked()
	}
	for len(p.stack) > 0 {
		p.Restore()
	}
	p.begin(0, false) // close an open text object
	contentID := w.alloc()
	w.stream(contentID, "", p.buf.Bytes(), true)

	annots := p.writeAnnots(w)
	body := fmt.Sprintf("<< /Type /Page /Parent %s /MediaBox [0 0 %s] /Resources << %s >> /Contents %s",
		ref(pagesObj), nums(p.width, p.height), p.resources(), ref(contentID))
	if p.transparency {
		body += " /Group << /Type /Group /S /Transparency /CS /DeviceRGB >>"
	}
	if len(annots) > 0 {
		body += " /Annots [" + strings.Join(annots, " ") + "]"
	}
	w.object(p.id, body+p.pageStructEntries()+" >>")
}

// writeAnnots writes the link annotations of the page and returns
// references to them and to the page's form fields, fields first.
func (p *Page) writeAnnots(w *pdfWriter) []string {
	d := p.doc
	var annots []string
	for _, f := range d.fields {
		if f.page == p {
			annots = append(annots, ref(f.id))
		}
	}
	for i := range p.links {
		l := &p.links[i]
		if l.dangling(len(d.pages)) {
			continue
		}
		id := w.alloc()
		l.id = id
		w.objectWith(id, func(o *objBuf) string {
			body := "<< /Type /Annot /Subtype /Link /Rect " + l.rect + " /F 4 /Border [0 0 0]"
			if l.uri != "" {
				body += " /A << /S /URI /URI " + o.str([]byte(l.uri)) + " >>"
			} else {
				body += " /Dest " + d.dest(l.page, l.y)
			}
			return body + l.annotStructEntries(o) + " >>"
		})
		annots = append(annots, ref(id))
	}
	return annots
}

// resources returns the contents of the page's resource dictionary.
func (p *Page) resources() string { return p.doc.resourceDict(p.used) }

// resourceDict returns the contents of a resource dictionary that lists the
// resources in used.
func (d *Document) resourceDict(used map[*resource]bool) string {
	var res strings.Builder
	res.WriteString("/ProcSet [/PDF /Text /ImageB /ImageC]")
	var byKind [len(resKinds)][]*resource
	for _, r := range d.resources {
		if used[r] {
			byKind[r.kind] = append(byKind[r.kind], r)
		}
	}
	for kind, rs := range byKind {
		if len(rs) == 0 {
			continue
		}
		res.WriteString(" /" + resKinds[kind].dictKey + " <<")
		for _, r := range rs {
			res.WriteString(" /" + r.name + " " + ref(r.id))
		}
		res.WriteString(" >>")
	}
	return res.String()
}

// dest returns an XYZ destination for a top-left y on the given page.
func (d *Document) dest(page int, y float64) string {
	p := d.pages[page]
	top := max(0, min(p.height, p.height-y))
	return fmt.Sprintf("[%s /XYZ 0 %s null]", ref(p.id), num(top))
}
