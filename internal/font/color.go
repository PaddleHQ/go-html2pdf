package font

import (
	"math"
	"slices"
	"sync"

	gotext "github.com/go-text/typesetting/font"
	ot "github.com/go-text/typesetting/font/opentype"
	"github.com/go-text/typesetting/font/opentype/tables"
)

// ColorGlyph is the color drawing of one glyph from the COLR and CPAL tables,
// converted so that the PDF writer needs nothing from go-text.
type ColorGlyph struct {
	Paint Paint
	// Clip bounds the drawing in font units (xMin, yMin, xMax, yMax): the
	// ClipList's box when the font has one, else the bounds of its outlines.
	Clip       [4]float64
	UnitsPerEm float64
}

// Paint is one node of a color glyph: one of the Paint* types.
type Paint interface{ isPaint() }

// PaintLayers paints each layer over the ones before.
type PaintLayers []Paint

// PaintGlyph paints Paint clipped to a glyph's outline.
type PaintGlyph struct {
	Outline []Segment
	Paint   Paint
}

// PaintSolid fills the clip with one color.
type PaintSolid struct{ Color Color }

// PaintLinearGradient fills the clip with a gradient along (X0, Y0)-(X1, Y1),
// perpendicular to which the color is constant.
type PaintLinearGradient struct {
	X0, Y0, X1, Y1 float64
	Line           ColorLine
}

// PaintRadialGradient fills the clip with a gradient between two circles.
type PaintRadialGradient struct {
	X0, Y0, R0, X1, Y1, R1 float64
	Line                   ColorLine
}

// PaintSweepGradient fills the clip with a gradient around (CX, CY) from
// angle Start to End, in degrees counterclockwise from the x axis.
type PaintSweepGradient struct {
	CX, CY, Start, End float64
	Line               ColorLine
}

// PaintTransform paints Paint with Matrix (a, b, c, d, e, f as PDF's cm
// takes it) applied to it.
type PaintTransform struct {
	Matrix [6]float64
	Paint  Paint
}

// PaintComposite paints Source over Backdrop with Mode.
type PaintComposite struct {
	Mode             CompositeMode
	Source, Backdrop Paint
}

func (PaintLayers) isPaint()         {}
func (PaintGlyph) isPaint()          {}
func (PaintSolid) isPaint()          {}
func (PaintLinearGradient) isPaint() {}
func (PaintRadialGradient) isPaint() {}
func (PaintSweepGradient) isPaint()  {}
func (PaintTransform) isPaint()      {}
func (PaintComposite) isPaint()      {}

// CompositeMode is how PaintComposite combines its paints, numbered as COLR
// numbers them.
type CompositeMode uint8

// The composite modes: Porter-Duff, then the separable and non-separable
// blend modes.
const (
	CompositeClear CompositeMode = iota
	CompositeSrc
	CompositeDest
	CompositeSrcOver
	CompositeDestOver
	CompositeSrcIn
	CompositeDestIn
	CompositeSrcOut
	CompositeDestOut
	CompositeSrcAtop
	CompositeDestAtop
	CompositeXor
	CompositePlus
	CompositeScreen
	CompositeOverlay
	CompositeDarken
	CompositeLighten
	CompositeColorDodge
	CompositeColorBurn
	CompositeHardLight
	CompositeSoftLight
	CompositeDifference
	CompositeExclusion
	CompositeMultiply
	CompositeHue
	CompositeSaturation
	CompositeColor
	CompositeLuminosity
)

// Color is a palette color, or the text color when Foreground is set. R, G,
// B and A are 0..1; A already includes the paint's alpha.
type Color struct {
	R, G, B, A float64
	Foreground bool
}

// ColorLine is the colors of a gradient along it, by offset.
type ColorLine struct {
	Stops  []ColorStop
	Extend Extend
}

// ColorStop is a color at an offset along a color line.
type ColorStop struct {
	Offset float64
	Color  Color
}

// Extend is how a gradient continues beyond its first and last stops.
type Extend uint8

// The extend modes.
const (
	ExtendPad Extend = iota
	ExtendRepeat
	ExtendReflect
)

// SegmentOp is the operation of a Segment.
type SegmentOp uint8

// The segment operations; quadratic curves are converted to cubic ones.
const (
	MoveTo SegmentOp = iota
	LineTo
	CubeTo
)

// Segment is one step of a glyph outline, in font units with y up: Pts[0]
// for MoveTo and LineTo, all three for CubeTo.
type Segment struct {
	Op  SegmentOp
	Pts [3][2]float64
}

// Budgets for one color glyph: the font is untrusted, and layers can share
// paints, so a small table can describe a graph exponentially larger.
const (
	maxColorDepth    = 64
	maxColorPaints   = 1 << 15
	maxColorSegments = 1 << 18
)

// colorTables is a face's parsed COLR and CPAL tables, and its outlines.
type colorTables struct {
	font *gotext.Font

	mu     sync.Mutex
	glyphs map[uint16]*ColorGlyph // nil entries are glyphs with no color drawing
}

// HasColorGlyphs reports whether the face has a COLR table, so that some of
// its glyphs are drawn in color (see ColorGlyph).
func (f *Face) HasColorGlyphs() bool { return f.colorLayers }

// ColorGlyph returns the color drawing of glyph gid, or nil if the face has
// none for it or it is malformed or too large to draw.
func (f *Face) ColorGlyph(gid uint16) *ColorGlyph {
	if !f.colorLayers || f.src == nil {
		return nil
	}
	ct := f.src.colorTables()
	if ct == nil {
		return nil
	}
	ct.mu.Lock()
	defer ct.mu.Unlock()
	if g, ok := ct.glyphs[gid]; ok {
		return g
	}
	g := ct.convert(gid)
	ct.glyphs[gid] = g
	return g
}

// colorTables parses the face for go-text on first use, or returns nil if
// it has no usable COLR and CPAL tables.
func (s *source) colorTables() *colorTables {
	s.colorOnce.Do(func() {
		ft := s.goTextFont()
		if ft == nil || ft.COLR == nil || len(ft.CPAL) == 0 || ft.Upem() == 0 {
			return
		}
		s.color = &colorTables{font: ft, glyphs: map[uint16]*ColorGlyph{}}
	})
	return s.color
}

// convert builds the color glyph of gid, or nil. It recovers from a panic
// in go-text's handling of a malformed table, as the font is untrusted.
func (ct *colorTables) convert(gid uint16) (g *ColorGlyph) {
	defer func() {
		if recover() != nil {
			g = nil
		}
	}()
	pt, ok := ct.font.COLR.Search(gid)
	if !ok {
		return nil
	}
	c := colorConverter{ct: ct, face: gotext.NewFace(ct.font), outlines: map[uint16][]Segment{}}
	paint := c.paint(pt, 0)
	if paint == nil || c.failed {
		return nil
	}
	g = &ColorGlyph{Paint: paint, UnitsPerEm: float64(ct.font.Upem())}
	if box, ok := ct.font.COLR.ClipList.Search(gid); ok {
		g.Clip = clipBox(box)
	} else if b, ok := paintBounds(paint); ok {
		g.Clip = b
	} else {
		return nil
	}
	return g
}

func clipBox(b tables.ClipBox) [4]float64 {
	switch b := b.(type) {
	case tables.ClipBoxFormat1:
		return [4]float64{float64(b.XMin), float64(b.YMin), float64(b.XMax), float64(b.YMax)}
	case tables.ClipBoxFormat2:
		return [4]float64{float64(b.XMin), float64(b.YMin), float64(b.XMax), float64(b.YMax)}
	}
	return [4]float64{}
}

// colorConverter converts one color glyph, counting what it builds.
type colorConverter struct {
	ct       *colorTables
	face     *gotext.Face
	outlines map[uint16][]Segment
	paints   int
	segments int
	failed   bool
	colrRefs []uint16 // the PaintColrGlyph references being expanded, to stop cycles
}

func f214(v tables.Fixed214) float64 { return float64(v) / 16384 }

func (c *colorConverter) paint(pt tables.PaintTable, depth int) Paint {
	if c.failed {
		return nil
	}
	c.paints++
	if depth > maxColorDepth || c.paints > maxColorPaints {
		c.failed = true
		return nil
	}
	if p := c.structure(pt, depth+1); p != nil {
		return p
	}
	if p := c.fill(pt); p != nil {
		return p
	}
	for _, of := range []func(tables.PaintTable) ([6]float64, tables.PaintTable, bool){affineOf, scaleOf, rotateSkewOf} {
		if m, child, ok := of(pt); ok {
			return PaintTransform{Matrix: m, Paint: c.paint(child, depth+1)}
		}
	}
	c.failed = true
	return nil
}

// structure converts the paints that hold others: layers, glyph clips,
// references to color glyphs and composites. It returns nil for others.
func (c *colorConverter) structure(pt tables.PaintTable, depth int) Paint {
	switch p := pt.(type) {
	case tables.PaintColrLayersResolved: // COLR version 0
		if c.paints += len(p); c.paints > maxColorPaints {
			c.failed = true
			return nil
		}
		out := make(PaintLayers, 0, len(p))
		for _, l := range p {
			out = append(out, PaintGlyph{Outline: c.outline(l.GlyphID), Paint: PaintSolid{c.color(l.PaletteIndex, 1)}})
		}
		return out
	case tables.PaintColrLayers:
		layers, err := c.ct.font.COLR.LayerList.Resolve(p)
		if err != nil {
			c.failed = true
			return nil
		}
		out := make(PaintLayers, 0, len(layers))
		for _, l := range layers {
			out = append(out, c.paint(l, depth))
		}
		return out
	case tables.PaintGlyph:
		return PaintGlyph{Outline: c.outline(p.GlyphID), Paint: c.paint(p.Paint, depth)}
	case tables.PaintColrGlyph:
		return c.colrGlyph(p.GlyphID, depth)
	case tables.PaintComposite:
		return PaintComposite{
			Mode:     CompositeMode(p.CompositeMode),
			Source:   c.paint(p.SourcePaint, depth),
			Backdrop: c.paint(p.BackdropPaint, depth),
		}
	}
	return nil
}

// fill converts the paints that fill: solid colors and gradients. It
// returns nil for others.
func (c *colorConverter) fill(pt tables.PaintTable) Paint {
	switch p := pt.(type) {
	case tables.PaintSolid:
		return PaintSolid{c.color(p.PaletteIndex, f214(p.Alpha))}
	case tables.PaintVarSolid:
		return PaintSolid{c.color(p.PaletteIndex, f214(p.Alpha))}
	case tables.PaintLinearGradient:
		return c.linear(p.X0, p.Y0, p.X1, p.Y1, p.X2, p.Y2, c.colorLine(p.ColorLine))
	case tables.PaintVarLinearGradient:
		return c.linear(p.X0, p.Y0, p.X1, p.Y1, p.X2, p.Y2, c.varColorLine(p.ColorLine))
	case tables.PaintRadialGradient:
		return PaintRadialGradient{
			float64(p.X0), float64(p.Y0), float64(p.Radius0),
			float64(p.X1), float64(p.Y1), float64(p.Radius1), c.colorLine(p.ColorLine),
		}
	case tables.PaintVarRadialGradient:
		return PaintRadialGradient{
			float64(p.X0), float64(p.Y0), float64(p.Radius0),
			float64(p.X1), float64(p.Y1), float64(p.Radius1), c.varColorLine(p.ColorLine),
		}
	case tables.PaintSweepGradient:
		return PaintSweepGradient{
			float64(p.CenterX), float64(p.CenterY),
			sweepAngle(p.StartAngle), sweepAngle(p.EndAngle), c.colorLine(p.ColorLine),
		}
	case tables.PaintVarSweepGradient:
		return PaintSweepGradient{
			float64(p.CenterX), float64(p.CenterY),
			sweepAngle(p.StartAngle), sweepAngle(p.EndAngle), c.varColorLine(p.ColorLine),
		}
	}
	return nil
}

// affineOf, scaleOf and rotateSkewOf return the matrix and paint of a paint
// that transforms another, by kind of transform.
func affineOf(pt tables.PaintTable) (m [6]float64, child tables.PaintTable, ok bool) {
	switch p := pt.(type) {
	case tables.PaintTransform:
		t := p.Transform
		return [6]float64{float64(t.Xx), float64(t.Yx), float64(t.Xy), float64(t.Yy), float64(t.Dx), float64(t.Dy)}, p.Paint, true
	case tables.PaintVarTransform:
		t := p.Transform
		return [6]float64{float64(t.Xx), float64(t.Yx), float64(t.Xy), float64(t.Yy), float64(t.Dx), float64(t.Dy)}, p.Paint, true
	case tables.PaintTranslate:
		return translate(float64(p.Dx), float64(p.Dy)), p.Paint, true
	case tables.PaintVarTranslate:
		return translate(float64(p.Dx), float64(p.Dy)), p.Paint, true
	}
	return m, nil, false
}

func scaleOf(pt tables.PaintTable) (m [6]float64, child tables.PaintTable, ok bool) {
	switch p := pt.(type) {
	case tables.PaintScale:
		return scale(f214(p.ScaleX), f214(p.ScaleY)), p.Paint, true
	case tables.PaintVarScale:
		return scale(f214(p.ScaleX), f214(p.ScaleY)), p.Paint, true
	case tables.PaintScaleAroundCenter:
		return around(scale(f214(p.ScaleX), f214(p.ScaleY)), p.CenterX, p.CenterY), p.Paint, true
	case tables.PaintVarScaleAroundCenter:
		return around(scale(f214(p.ScaleX), f214(p.ScaleY)), p.CenterX, p.CenterY), p.Paint, true
	case tables.PaintScaleUniform:
		return scale(f214(p.Scale), f214(p.Scale)), p.Paint, true
	case tables.PaintVarScaleUniform:
		return scale(f214(p.Scale), f214(p.Scale)), p.Paint, true
	case tables.PaintScaleUniformAroundCenter:
		return around(scale(f214(p.Scale), f214(p.Scale)), p.CenterX, p.CenterY), p.Paint, true
	case tables.PaintVarScaleUniformAroundCenter:
		return around(scale(f214(p.Scale), f214(p.Scale)), p.CenterX, p.CenterY), p.Paint, true
	}
	return m, nil, false
}

func rotateSkewOf(pt tables.PaintTable) (m [6]float64, child tables.PaintTable, ok bool) {
	switch p := pt.(type) {
	case tables.PaintRotate:
		return rotate(f214(p.Angle)), p.Paint, true
	case tables.PaintVarRotate:
		return rotate(f214(p.Angle)), p.Paint, true
	case tables.PaintRotateAroundCenter:
		return around(rotate(f214(p.Angle)), p.CenterX, p.CenterY), p.Paint, true
	case tables.PaintVarRotateAroundCenter:
		return around(rotate(f214(p.Angle)), p.CenterX, p.CenterY), p.Paint, true
	case tables.PaintSkew:
		return skew(f214(p.XSkewAngle), f214(p.YSkewAngle)), p.Paint, true
	case tables.PaintVarSkew:
		return skew(f214(p.XSkewAngle), f214(p.YSkewAngle)), p.Paint, true
	case tables.PaintSkewAroundCenter:
		return around(skew(f214(p.XSkewAngle), f214(p.YSkewAngle)), p.CenterX, p.CenterY), p.Paint, true
	case tables.PaintVarSkewAroundCenter:
		return around(skew(f214(p.XSkewAngle), f214(p.YSkewAngle)), p.CenterX, p.CenterY), p.Paint, true
	}
	return m, nil, false
}

// colrGlyph expands a reference to another color glyph's paint.
func (c *colorConverter) colrGlyph(gid uint16, depth int) Paint {
	if slices.Contains(c.colrRefs, gid) {
		c.failed = true
		return nil
	}
	pt, ok := c.ct.font.COLR.Search(gid)
	if !ok {
		c.failed = true
		return nil
	}
	c.colrRefs = append(c.colrRefs, gid)
	p := c.paint(pt, depth)
	c.colrRefs = c.colrRefs[:len(c.colrRefs)-1]
	return p
}

// linear converts COLR's three-point linear gradient to two points: the
// color is constant along lines parallel to p0p2, so the gradient runs from
// p0 to p1 projected onto the perpendicular to p0p2 through p0.
func (c *colorConverter) linear(x0, y0, x1, y1, x2, y2 int16, line ColorLine) Paint {
	p0x, p0y := float64(x0), float64(y0)
	dx, dy := float64(x1)-p0x, float64(y1)-p0y
	nx, ny := float64(y2-y0), -float64(x2-x0) // perpendicular to p0p2
	if n := nx*nx + ny*ny; n != 0 {
		t := (dx*nx + dy*ny) / n
		dx, dy = nx*t, ny*t
	}
	return PaintLinearGradient{X0: p0x, Y0: p0y, X1: p0x + dx, Y1: p0y + dy, Line: line}
}

// sweepAngle converts an angle in half turns, offset as COLR stores it, to
// degrees.
func sweepAngle(v tables.Fixed214) float64 { return f214(v)*180 + 180 }

func translate(dx, dy float64) [6]float64 { return [6]float64{1, 0, 0, 1, dx, dy} }
func scale(sx, sy float64) [6]float64     { return [6]float64{sx, 0, 0, sy, 0, 0} }

// rotate rotates counterclockwise by angle half turns.
func rotate(angle float64) [6]float64 {
	s, c := math.Sincos(angle * math.Pi)
	return [6]float64{c, s, -s, c, 0, 0}
}

// skew skews by angles in half turns: x counterclockwise from the y axis,
// y counterclockwise from the x axis.
func skew(x, y float64) [6]float64 {
	return [6]float64{1, math.Tan(y * math.Pi), -math.Tan(x * math.Pi), 1, 0, 0}
}

// around applies m around (cx, cy) rather than the origin.
func around(m [6]float64, cx, cy int16) [6]float64 {
	x, y := float64(cx), float64(cy)
	m[4] += x - (m[0]*x + m[2]*y)
	m[5] += y - (m[1]*x + m[3]*y)
	return m
}

// color returns palette entry i of the default palette scaled by alpha, or
// the text color for 0xFFFF.
func (c *colorConverter) color(i uint16, alpha float64) Color {
	alpha = min(max(alpha, 0), 1)
	if i == 0xFFFF {
		return Color{A: alpha, Foreground: true}
	}
	pal := c.ct.font.CPAL[0]
	if int(i) >= len(pal) {
		c.failed = true
		return Color{}
	}
	r := pal[i]
	return Color{R: float64(r.Red) / 255, G: float64(r.Green) / 255, B: float64(r.Blue) / 255, A: float64(r.Alpha) / 255 * alpha}
}

func (c *colorConverter) colorLine(l tables.ColorLine) ColorLine {
	out := ColorLine{Extend: Extend(min(uint8(l.Extend), uint8(ExtendReflect))), Stops: make([]ColorStop, 0, len(l.ColorStops))}
	for _, s := range l.ColorStops {
		out.Stops = append(out.Stops, ColorStop{Offset: f214(s.StopOffset), Color: c.color(s.PaletteIndex, f214(s.Alpha))})
	}
	return out
}

func (c *colorConverter) varColorLine(l tables.VarColorLine) ColorLine {
	out := ColorLine{Extend: Extend(min(uint8(l.Extend), uint8(ExtendReflect))), Stops: make([]ColorStop, 0, len(l.ColorStops))}
	for _, s := range l.ColorStops {
		out.Stops = append(out.Stops, ColorStop{Offset: f214(s.StopOffset), Color: c.color(s.PaletteIndex, f214(s.Alpha))})
	}
	return out
}

// outline returns glyph gid's outline, cubic curves only, shared between the
// layers that clip to it.
func (c *colorConverter) outline(gid uint16) []Segment {
	if o, ok := c.outlines[gid]; ok {
		return o
	}
	data, _ := c.face.GlyphDataOutline(gotext.GID(gid))
	c.segments += len(data.Segments)
	if c.segments > maxColorSegments {
		c.failed = true
		return nil
	}
	out := make([]Segment, 0, len(data.Segments))
	var cur [2]float64
	for _, s := range data.Segments {
		pt := func(i int) [2]float64 { return [2]float64{float64(s.Args[i].X), float64(s.Args[i].Y)} }
		switch s.Op {
		case ot.SegmentOpMoveTo:
			cur = pt(0)
			out = append(out, Segment{Op: MoveTo, Pts: [3][2]float64{cur}})
		case ot.SegmentOpLineTo:
			cur = pt(0)
			out = append(out, Segment{Op: LineTo, Pts: [3][2]float64{cur}})
		case ot.SegmentOpQuadTo:
			q, end := pt(0), pt(1)
			c1 := [2]float64{cur[0] + 2.0/3*(q[0]-cur[0]), cur[1] + 2.0/3*(q[1]-cur[1])}
			c2 := [2]float64{end[0] + 2.0/3*(q[0]-end[0]), end[1] + 2.0/3*(q[1]-end[1])}
			out = append(out, Segment{Op: CubeTo, Pts: [3][2]float64{c1, c2, end}})
			cur = end
		case ot.SegmentOpCubeTo:
			cur = pt(2)
			out = append(out, Segment{Op: CubeTo, Pts: [3][2]float64{pt(0), pt(1), cur}})
		}
	}
	c.outlines[gid] = out
	return out
}

// paintBounds returns the bounds of the outlines a paint draws, through the
// transforms above them, for a glyph the ClipList does not bound.
func paintBounds(p Paint) (b [4]float64, ok bool) {
	b = [4]float64{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
	addPaintBounds(&b, p, [6]float64{1, 0, 0, 1, 0, 0})
	return b, b[0] <= b[2] && b[1] <= b[3]
}

func addPaintBounds(b *[4]float64, p Paint, m [6]float64) {
	switch p := p.(type) {
	case PaintLayers:
		for _, l := range p {
			addPaintBounds(b, l, m)
		}
	case PaintGlyph:
		for _, s := range p.Outline {
			n := 1
			if s.Op == CubeTo {
				n = 3
			}
			for _, pt := range s.Pts[:n] {
				x, y := m[0]*pt[0]+m[2]*pt[1]+m[4], m[1]*pt[0]+m[3]*pt[1]+m[5]
				b[0], b[1] = min(b[0], x), min(b[1], y)
				b[2], b[3] = max(b[2], x), max(b[3], y)
			}
		}
	case PaintTransform:
		addPaintBounds(b, p.Paint, mul(p.Matrix, m))
	case PaintComposite:
		addPaintBounds(b, p.Source, m)
		addPaintBounds(b, p.Backdrop, m)
	}
}

// mul returns the matrix applying n, then m.
func mul(n, m [6]float64) [6]float64 {
	return [6]float64{
		n[0]*m[0] + n[1]*m[2], n[0]*m[1] + n[1]*m[3],
		n[2]*m[0] + n[3]*m[2], n[2]*m[1] + n[3]*m[3],
		n[4]*m[0] + n[5]*m[2] + m[4], n[4]*m[1] + n[5]*m[3] + m[5],
	}
}
