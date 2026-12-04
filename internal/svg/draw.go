package svg

import (
	"encoding/binary"
	"math"
	"slices"
	"sync"

	"github.com/PaddleHQ/go-html2pdf/internal/pdf"
)

// lineState is the stroke state last sent to the page, so that unchanged
// parameters are not repeated for every shape.
type lineState struct {
	known      bool
	cap        pdf.LineCap
	join       pdf.LineJoin
	miterLimit float64
	dash       []float64
	dashOffset float64
}

// drawer walks a render tree. Geometry is transformed to the coordinate
// system Draw was called in before it is written, which keeps full
// precision however small the SVG's user units are and avoids a matrix
// operator per element.
type drawer struct {
	doc      *pdf.Document
	pg       *pdf.Page
	line     lineState
	stack    []lineState
	images   map[*imageSrc]*pdf.Image // registered images, nil for one that failed
	reg      *imageRegistry
	shadings map[string]*pdf.Shading // keyed by geometry and stops; see shading
	key      []byte
}

// imageRegistry remembers the images of one parsed Image registered with
// each PDF document, so that drawing it on many pages hashes its image data
// once per document rather than once per Draw call.
type imageRegistry struct {
	mu   sync.Mutex
	docs map[*pdf.Document]map[*imageSrc]*pdf.Image // nil for an image that failed
}

func (r *imageRegistry) image(doc *pdf.Document, src *imageSrc) *pdf.Image {
	r.mu.Lock()
	defer r.mu.Unlock()
	if img, ok := r.docs[doc][src]; ok {
		return img
	}
	img, _ := doc.AddImage(src.data, pdf.ImageOptions{})
	if r.docs == nil {
		r.docs = map[*pdf.Document]map[*imageSrc]*pdf.Image{}
	}
	if r.docs[doc] == nil {
		r.docs[doc] = map[*imageSrc]*pdf.Image{}
	}
	r.docs[doc][src] = img
	return img
}

func (d *drawer) save() {
	d.stack = append(d.stack, d.line)
	d.pg.Save()
}

func (d *drawer) restore() {
	d.line = d.stack[len(d.stack)-1]
	d.stack = d.stack[:len(d.stack)-1]
	d.pg.Restore()
}

func (d *drawer) node(n *node, ctm pdf.Matrix, opacity float64, depth int) {
	if depth > maxTreeDepth {
		return
	}
	m := ctm
	if n.m != pdf.Identity {
		m = n.m.Mul(ctm)
	}
	if !finite(m) {
		return
	}
	if len(n.clips) > 0 {
		d.save()
		defer d.restore()
		d.clip(n.clips, m)
	}
	if n.opacity < 1 && paintCount(n, 2) > 1 {
		d.group(n, m, opacity*n.opacity, depth)
		return
	}
	d.content(n, m, opacity*n.opacity, depth)
}

// content draws n and its children, painting each object with opacity.
func (d *drawer) content(n *node, m pdf.Matrix, opacity float64, depth int) {
	switch l := n.leaf.(type) {
	case *shapeLeaf:
		d.shape(l, m, opacity)
	case *textLeaf:
		d.text(l, m, opacity)
	case *imageLeaf:
		d.image(l, m, opacity)
	}
	for _, k := range n.kids {
		d.node(k, m, opacity, depth+1)
	}
}

// group draws n as one transparency group painted with opacity, so that
// overlapping objects inside it do not show through each other.
func (d *drawer) group(n *node, m pdf.Matrix, opacity float64, depth int) {
	line := d.line
	d.pg.BeginGroup()
	d.content(n, m, 1, depth)
	d.pg.EndGroup(opacity)
	d.line = line
}

// paintCount counts the fills and strokes under n, up to limit.
func paintCount(n *node, limit int) int {
	c := 0
	switch l := n.leaf.(type) {
	case *shapeLeaf:
		c = l.paints()
	case *textLeaf:
		c = l.paints()
	case *imageLeaf:
		c = 1
	}
	for _, k := range n.kids {
		if c >= limit {
			break
		}
		c += paintCount(k, limit-c)
	}
	return c
}

// paints counts the fill and stroke the leaf paints.
func (o *paintOps) paints() int {
	c := 0
	if !o.fill.none() {
		c++
	}
	if !o.stroke.none() && o.line != nil {
		c++
	}
	return c
}

// clip intersects the clipping path with each of clips, mapped through m.
func (d *drawer) clip(clips []clip, m pdf.Matrix) {
	for _, cl := range clips {
		d.emit(cl.p, m)
		if cl.evenOdd {
			d.pg.ClipEvenOdd()
		} else {
			d.pg.Clip()
		}
	}
}

// image draws a raster image. Each distinct image is registered with the
// document once, so its data is hashed once however many instances and
// draws there are.
func (d *drawer) image(l *imageLeaf, m pdf.Matrix, opacity float64) {
	img, seen := d.images[l.src]
	if !seen {
		if d.reg != nil {
			img = d.reg.image(d.doc, l.src)
		} else {
			img, _ = d.doc.AddImage(l.src.data, pdf.ImageOptions{})
		}
		if d.images == nil {
			d.images = map[*imageSrc]*pdf.Image{}
		}
		d.images[l.src] = img
	}
	if img == nil {
		return
	}
	d.save()
	d.pg.SetOpacity(opacity, opacity)
	d.pg.Transform(m[0], m[1], m[2], m[3], m[4], m[5])
	d.pg.DrawImage(img, l.box.x, l.box.y, l.box.w, l.box.h)
	d.restore()
}

// emit writes a path, mapped through m, as the current path.
func (d *drawer) emit(p path, m pdf.Matrix) {
	pg := d.pg
	for _, s := range p {
		switch s.kind {
		case segMove:
			x, y := m.Apply(s.x, s.y)
			pg.MoveTo(x, y)
		case segLine:
			x, y := m.Apply(s.x, s.y)
			pg.LineTo(x, y)
		case segCubic:
			x1, y1 := m.Apply(s.x1, s.y1)
			x2, y2 := m.Apply(s.x2, s.y2)
			x, y := m.Apply(s.x, s.y)
			pg.CurveTo(x1, y1, x2, y2, x, y)
		case segClose:
			pg.ClosePath()
		}
	}
}

// setPaint makes p the fill or stroke paint for geometry drawn under m.
// extent returns the area about to be painted, in page space. When the
// paint needs a soft mask the graphics state is saved first and the caller
// must restore it after painting.
func (d *drawer) setPaint(p paint, stroke bool, m pdf.Matrix, opacity float64, extent func() rect) (saved bool) {
	pg := d.pg
	a := p.c.A * opacity
	if p.grad == nil {
		if stroke {
			pg.SetStrokeColor(p.c.R, p.c.G, p.c.B)
		} else {
			pg.SetFillColor(p.c.R, p.c.G, p.c.B)
		}
		pg.SetOpacity(a, a)
		return false
	}
	g := p.grad
	gm := g.m.Mul(m)
	shading := func(stops []pdf.GradientStop) *pdf.Shading { return d.shading(g, stops) }
	if g.alpha != nil {
		d.save()
		saved = true
		r := extent()
		pg.SetShadingMask(shading(g.alpha), gm, r.x, r.y, r.w, r.h)
	}
	if stroke {
		pg.SetStrokeShading(shading(g.stops), gm)
	} else {
		pg.SetFillShading(shading(g.stops), gm)
	}
	pg.SetOpacity(a, a)
	return saved
}

// shading returns the shading of g with stops. Every <use> instance of a
// gradient-filled shape carries its own copy of the gradient; one shading
// serves the copies, rather than building its function per instance.
func (d *drawer) shading(g *gradient, stops []pdf.GradientStop) *pdf.Shading {
	k := d.key[:0]
	if g.radial {
		c := g.circles
		k = appendFloats(append(k, 'r'), c.fx, c.fy, c.fr, c.cx, c.cy, c.r)
	} else {
		a := g.axis
		k = appendFloats(append(k, 'a'), a.x1, a.y1, a.x2, a.y2)
	}
	for _, s := range stops {
		k = appendFloats(k, s.Offset, s.R, s.G, s.B)
	}
	d.key = k
	if sh, ok := d.shadings[string(k)]; ok {
		return sh
	}
	var sh *pdf.Shading
	if g.radial {
		c := g.circles
		sh = d.doc.NewRadialShading(c.fx, c.fy, c.fr, c.cx, c.cy, c.r, stops)
	} else {
		a := g.axis
		sh = d.doc.NewAxialShading(a.x1, a.y1, a.x2, a.y2, stops)
	}
	if d.shadings == nil {
		d.shadings = map[string]*pdf.Shading{}
	}
	d.shadings[string(k)] = sh
	return sh
}

func appendFloats(b []byte, vs ...float64) []byte {
	for _, v := range vs {
		b = binary.LittleEndian.AppendUint64(b, math.Float64bits(v))
	}
	return b
}

// setLine sends the stroke parameters, scaled by s.
func (d *drawer) setLine(l *lineStyle, s float64) {
	pg := d.pg
	pg.SetLineWidth(l.width * s)
	st := &d.line
	if !st.known || st.cap != l.cap {
		pg.SetLineCap(l.cap)
		st.cap = l.cap
	}
	if !st.known || st.join != l.join {
		pg.SetLineJoin(l.join)
		st.join = l.join
	}
	if !st.known || st.miterLimit != l.miterLimit {
		pg.SetMiterLimit(l.miterLimit)
		st.miterLimit = l.miterLimit
	}
	dash, off := scaledDash(l, s)
	if !st.known || st.dashOffset != off || !slices.Equal(st.dash, dash) {
		pg.SetDash(dash, off)
		st.dash, st.dashOffset = dash, off
	}
	st.known = true
}

// scaledDash returns the dash pattern of l scaled by s, with its phase
// reduced to the non-negative value PDF wants.
func scaledDash(l *lineStyle, s float64) (dash []float64, off float64) {
	dash, off = l.dash, l.dashOffset*s
	if len(dash) > 0 && s != 1 {
		dash = make([]float64, len(l.dash))
		for i, v := range l.dash {
			dash[i] = v * s
		}
	}
	if len(dash) == 0 {
		return dash, 0
	}
	return dash, dashPhase(dash, off)
}

// dashPhase reduces off to [0, period): the pattern repeats every sum (or
// twice that for an odd count).
func dashPhase(dash []float64, off float64) float64 {
	period := 0.0
	for _, v := range dash {
		period += v
	}
	if len(dash)%2 == 1 {
		period *= 2
	}
	if period > 0 {
		off = math.Mod(off, period)
		if off < 0 {
			off += period
		}
	}
	return off
}

// strokeExtent is how far a stroke can reach beyond the geometry.
func strokeExtent(l *lineStyle) float64 {
	if l == nil {
		return 0
	}
	return l.width / 2 * max(l.miterLimit, 1.5)
}

func (d *drawer) shape(n *shapeLeaf, m pdf.Matrix, opacity float64) {
	if len(n.path) < 2 {
		return
	}
	extent := func() rect {
		var b bounds
		b.addPath(n.path, m)
		pad := strokeExtent(n.line) * max(math.Hypot(m[0], m[1]), math.Hypot(m[2], m[3]))
		return rect{b.x0 - pad, b.y0 - pad, b.x1 - b.x0 + 2*pad, b.y1 - b.y0 + 2*pad}
	}
	if n.strokeFirst {
		d.strokeShape(n, m, opacity, extent)
		d.fillShape(n, m, opacity, extent)
	} else {
		d.fillShape(n, m, opacity, extent)
		d.strokeShape(n, m, opacity, extent)
	}
}

func (d *drawer) fillShape(n *shapeLeaf, m pdf.Matrix, opacity float64, extent func() rect) {
	if n.fill.none() {
		return
	}
	saved := d.setPaint(n.fill, false, m, opacity, extent)
	d.emit(n.path, m)
	if n.evenOdd {
		d.pg.FillEvenOdd()
	} else {
		d.pg.Fill()
	}
	if saved {
		d.restore()
	}
}

func (d *drawer) strokeShape(n *shapeLeaf, m pdf.Matrix, opacity float64, extent func() rect) {
	if n.stroke.none() || n.line == nil {
		return
	}
	pg := d.pg
	saved := d.setPaint(n.stroke, true, m, opacity, extent)
	if scale, uniform := similarity(m); uniform {
		if scale > 0 {
			d.setLine(n.line, scale)
			d.emit(n.path, m)
			pg.Stroke()
		}
	} else {
		// The pen is distorted by the transform, so the stroke has
		// to be drawn in the element's own coordinate system.
		d.save()
		pg.Transform(m[0], m[1], m[2], m[3], m[4], m[5])
		d.setLine(n.line, 1)
		d.emit(n.path, pdf.Identity)
		pg.Stroke()
		d.restore()
	}
	if saved {
		d.restore()
	}
}

func (d *drawer) text(n *textLeaf, m pdf.Matrix, opacity float64) {
	extent := func() rect {
		var b bounds
		box := n.box()
		pad := strokeExtent(n.line) + n.size/2
		b.addRect(rect{box.x - pad, box.y - pad, box.w + 2*pad, box.h + 2*pad}, m)
		return b.rect()
	}
	if n.strokeFirst {
		d.strokeText(n, m, opacity, extent)
		d.fillText(n, m, opacity, extent)
	} else {
		d.fillText(n, m, opacity, extent)
		d.strokeText(n, m, opacity, extent)
	}
}

func (d *drawer) fillText(n *textLeaf, m pdf.Matrix, opacity float64, extent func() rect) {
	if n.fill.none() {
		return
	}
	saved := d.setPaint(n.fill, false, m, opacity, extent)
	d.showText(n, m, pdf.TextFill)
	if saved {
		d.restore()
	}
}

func (d *drawer) strokeText(n *textLeaf, m pdf.Matrix, opacity float64, extent func() rect) {
	if n.stroke.none() || n.line == nil {
		return
	}
	saved := d.setPaint(n.stroke, true, m, opacity, extent)
	d.showText(n, m, pdf.TextStroke)
	if saved {
		d.restore()
	}
}

// showText draws a text run under m with the given text render mode.
func (d *drawer) showText(n *textLeaf, m pdf.Matrix, mode pdf.TextRenderMode) {
	pg := d.pg
	// Upright, uniformly scaled text needs no matrix of its own.
	plain := m[1] == 0 && m[2] == 0 && m[0] == m[3] && m[0] > 0
	if plain && mode == pdf.TextFill {
		x, y := m.Apply(n.x, n.y)
		pg.DrawText(n.face, n.size*m[0], x, y, n.text, n.spacing*m[0], 0)
		return
	}
	d.save()
	pg.Transform(m[0], m[1], m[2], m[3], m[4], m[5])
	if mode != pdf.TextFill {
		pg.SetTextRenderMode(mode)
		d.setLine(n.line, 1)
	}
	pg.DrawText(n.face, n.size, n.x, n.y, n.text, n.spacing, 0)
	d.restore()
}
