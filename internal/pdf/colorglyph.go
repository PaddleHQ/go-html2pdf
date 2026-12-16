package pdf

import (
	"math"
	"slices"

	"github.com/PaddleHQ/go-html2pdf/internal/font"
)

// A color glyph is drawn once into a form in font units and painted where the
// text shows it; the glyph itself is shown invisibly, so the text extracts.

// colorGlyphKey identifies a color glyph form. The text color is part of it
// only for a glyph that paints with it.
type colorGlyphKey struct {
	face *font.Face
	gid  uint16
	fg   rgb
}

// colorGlyphUse is a color glyph shown in the open text object: its form and
// the matrix placing it.
type colorGlyphUse struct {
	form *transparencyGroup
	m    Matrix
}

// colorGlyphForm returns the form drawing glyph gid of f in color with fg as
// the text color, or nil if the glyph has no color drawing.
func (d *Document) colorGlyphForm(f *font.Face, gid uint16, fg rgb) *transparencyGroup {
	if !f.HasColorGlyphs() {
		return nil
	}
	cg := f.ColorGlyph(gid)
	if cg == nil {
		return nil
	}
	key := colorGlyphKey{face: f, gid: gid}
	if usesForeground(cg.Paint) {
		key.fg = fg
	}
	if g, ok := d.colorGlyphs[key]; ok {
		return g
	}
	if d.colorGlyphs == nil {
		d.colorGlyphs = map[colorGlyphKey]*transparencyGroup{}
	}
	g := d.drawColorGlyph(cg, fg)
	d.colorGlyphs[key] = g
	return g
}

// Budgets for drawing color glyphs, in paints visited and path segments
// written: composites repaint their paints as masks and layers share
// outlines, so a small graph in an untrusted font can draw exponentially more.
const (
	maxColorGlyphWork = 1 << 18 // one glyph; the largest of Noto Color Emoji takes 97,000
	maxColorWork      = 1 << 23 // every color glyph of a document
)

// drawColorGlyph draws cg on a scratch page and records it as a form, or
// returns nil if it draws nothing or exceeds its budget.
func (d *Document) drawColorGlyph(cg *font.ColorGlyph, fg rgb) *transparencyGroup {
	clip := cg.Clip
	sp := &Page{doc: d, gs: initialGState, formBBox: &clip}
	groups := len(d.groups)
	c := &colorPainter{p: sp, fg: fg, budget: min(maxColorGlyphWork, maxColorWork-d.colorWork)}
	c.paint(cg.Paint)
	d.colorWork += min(c.work, c.budget)
	if c.over {
		d.groups = d.groups[:groups] // the groups and masks drawn so far
		return nil
	}
	sp.begin(0, false)
	if sp.buf.Len() == 0 {
		return nil
	}
	g := &transparencyGroup{content: slices.Clone(sp.buf.Bytes()), bbox: nums(clip[0], clip[1], clip[2], clip[3]), used: sp.used}
	if g.used == nil {
		g.used = map[*resource]bool{}
	}
	g.transparency = sp.transparency
	d.register(&g.resource, resXObject)
	d.groups = append(d.groups, g)
	return g
}

// showColorGlyph records that glyph gid of f is shown at (x, y), the pen
// position in top-left page space, at size, and reports whether it is a color
// glyph, which the text then shows invisibly.
func (p *Page) showColorGlyph(f *font.Face, gid uint16, size, x, y float64) bool {
	g := p.doc.colorGlyphForm(f, gid, p.gs.fill)
	if g == nil {
		return false
	}
	s := size / f.ColorGlyph(gid).UnitsPerEm
	p.colorGlyphs = append(p.colorGlyphs, colorGlyphUse{form: g, m: Matrix{s, 0, 0, -s, x, y}})
	return true
}

// paintColorGlyphs paints the color glyphs of the text object just closed.
// In a tagged document, outside a marked-content sequence of their text,
// they are an artifact: the text carries their meaning.
func (p *Page) paintColorGlyphs() {
	uses := p.colorGlyphs
	if len(uses) == 0 {
		return
	}
	p.colorGlyphs = nil
	artifact := p.doc.tags.on && p.marked == 0
	if artifact {
		p.BeginArtifact(ArtifactPlain)
	}
	for _, u := range uses {
		p.use(&u.form.resource)
		if u.form.transparency {
			p.transparency = true
		}
		p.Save()
		m := u.m
		p.Transform(m[0], m[1], m[2], m[3], m[4], m[5])
		p.op("/" + u.form.name + " Do")
		p.Restore()
	}
	if artifact {
		p.EndMarked()
	}
}

// usesForeground reports whether a paint uses the text color.
func usesForeground(pt font.Paint) bool {
	switch pt := pt.(type) {
	case font.PaintLayers:
		return slices.ContainsFunc(pt, usesForeground)
	case font.PaintGlyph:
		return usesForeground(pt.Paint)
	case font.PaintSolid:
		return pt.Color.Foreground
	case font.PaintLinearGradient:
		return lineUsesForeground(pt.Line)
	case font.PaintRadialGradient:
		return lineUsesForeground(pt.Line)
	case font.PaintSweepGradient:
		return lineUsesForeground(pt.Line)
	case font.PaintTransform:
		return usesForeground(pt.Paint)
	case font.PaintComposite:
		return usesForeground(pt.Source) || usesForeground(pt.Backdrop)
	}
	return false
}

func lineUsesForeground(l font.ColorLine) bool {
	return slices.ContainsFunc(l.Stops, func(s font.ColorStop) bool { return s.Color.Foreground })
}

// colorPainter draws a color glyph's paints on a page whose current space is
// the glyph's font units, y up, transformed by the paints above.
type colorPainter struct {
	p     *Page
	fg    rgb
	black bool // paint black, keeping alpha: the inverse masks of composites

	work, budget int // see maxColorGlyphWork
	over         bool
}

// charge counts n units of work and reports whether the budget still holds.
func (c *colorPainter) charge(n int) bool {
	if c.work += n; c.work > c.budget {
		c.over = true
	}
	return !c.over
}

func (c *colorPainter) paint(pt font.Paint) {
	if !c.charge(1) {
		return
	}
	pg := c.p
	switch pt := pt.(type) {
	case font.PaintLayers:
		for _, l := range pt {
			c.paint(l)
		}
	case font.PaintGlyph:
		c.glyph(pt)
	case font.PaintSolid, font.PaintLinearGradient, font.PaintRadialGradient:
		box := c.area()
		pg.Save()
		c.setFill(pt, box)
		pg.FillRect(box[0], box[1], box[2]-box[0], box[3]-box[1])
		pg.Restore()
	case font.PaintSweepGradient:
		c.sweep(pt)
	case font.PaintTransform:
		m := pt.Matrix
		if _, ok := Matrix(m).Invert(); !ok {
			return
		}
		pg.Save()
		pg.Transform(m[0], m[1], m[2], m[3], m[4], m[5])
		c.paint(pt.Paint)
		pg.Restore()
	case font.PaintComposite:
		c.composite(pt)
	}
}

// glyph paints pt.Paint within pt.Outline.
func (c *colorPainter) glyph(pt font.PaintGlyph) {
	pg := c.p
	pg.Save()
	if c.fillable(pt.Paint) {
		// Filling the outline needs no clip; a soft mask is bounded by it.
		c.setFill(pt.Paint, outlineBox(pt.Outline))
		c.path(pt.Outline)
		pg.Fill()
	} else {
		c.path(pt.Outline)
		pg.Clip()
		c.paint(pt.Paint)
	}
	pg.Restore()
}

// fillable reports whether pt paints with a fill the page can set, so that a
// glyph is filled with it rather than clipped to.
func (c *colorPainter) fillable(pt font.Paint) bool {
	switch pt.(type) {
	case font.PaintSolid, font.PaintLinearGradient, font.PaintRadialGradient:
		return true
	}
	return false
}

// path writes an outline as the current path.
func (c *colorPainter) path(o []font.Segment) {
	if !c.charge(len(o)) {
		return
	}
	pg := c.p
	open := false
	for _, s := range o {
		switch s.Op {
		case font.MoveTo:
			if open {
				pg.ClosePath()
			}
			pg.MoveTo(s.Pts[0][0], s.Pts[0][1])
			open = true
		case font.LineTo:
			pg.LineTo(s.Pts[0][0], s.Pts[0][1])
		case font.CubeTo:
			pg.CurveTo(s.Pts[0][0], s.Pts[0][1], s.Pts[1][0], s.Pts[1][1], s.Pts[2][0], s.Pts[2][1])
		}
	}
	if open {
		pg.ClosePath()
	} else {
		// An empty outline clips everything away.
		pg.MoveTo(0, 0)
		pg.ClosePath()
	}
}

func outlineBox(o []font.Segment) [4]float64 {
	b := [4]float64{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
	for _, s := range o {
		n := 1
		if s.Op == font.CubeTo {
			n = 3
		}
		for _, pt := range s.Pts[:n] {
			b[0], b[1] = min(b[0], pt[0]), min(b[1], pt[1])
			b[2], b[3] = max(b[2], pt[0]), max(b[3], pt[1])
		}
	}
	if b[0] > b[2] {
		return [4]float64{}
	}
	return b
}

// area returns the form's box in the current space: what a paint outside
// any glyph clip covers.
func (c *colorPainter) area() [4]float64 {
	pg := c.p
	inv, ok := pg.gs.ctm.Invert()
	if !ok {
		return [4]float64{}
	}
	f := *pg.formBBox
	b := [4]float64{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
	for _, pt := range [4][2]float64{{f[0], f[1]}, {f[2], f[1]}, {f[0], f[3]}, {f[2], f[3]}} {
		x, y := inv.Apply(pt[0], pt[1])
		b[0], b[1] = min(b[0], x), min(b[1], y)
		b[2], b[3] = max(b[2], x), max(b[3], y)
	}
	return b
}

// color returns col as painted: black when painting an inverse mask, the
// text color for the foreground.
func (c *colorPainter) color(col font.Color) (r, g, b, a float64) {
	switch {
	case c.black:
		return 0, 0, 0, col.A
	case col.Foreground:
		return c.fg.r, c.fg.g, c.fg.b, col.A
	}
	return col.R, col.G, col.B, col.A
}

func (c *colorPainter) alpha(col font.Color) float64 {
	_, _, _, a := c.color(col) //nolint:dogsled // only the alpha is wanted
	return a
}

// setFill makes pt the fill paint. box bounds what is about to be filled, in
// the current space, for a gradient whose alpha varies, which is painted
// through a soft mask. The caller saves and restores the state.
func (c *colorPainter) setFill(pt font.Paint, box [4]float64) {
	pg := c.p
	switch pt := pt.(type) {
	case font.PaintSolid:
		r, g, b, a := c.color(pt.Color)
		pg.SetFillColor(r, g, b)
		pg.SetOpacity(a, 1)
	case font.PaintLinearGradient:
		line, x0, y0, x1, y1 := c.linearLine(pt, box)
		c.setGradient(line, box, func(stops []GradientStop) *Shading {
			return pg.doc.NewAxialShading(x0, y0, x1, y1, stops)
		})
	case font.PaintRadialGradient:
		line, g := normalizeRadial(pt)
		c.setGradient(line, box, func(stops []GradientStop) *Shading {
			return pg.doc.NewRadialShading(g.X0, g.Y0, g.R0, g.X1, g.Y1, g.R1, stops)
		})
	}
}

// setGradient sets a shading of the line's colors as the fill, with its alpha
// as a soft mask when the alpha varies along it.
func (c *colorPainter) setGradient(line font.ColorLine, box [4]float64, shading func([]GradientStop) *Shading) {
	pg := c.p
	if len(line.Stops) == 0 {
		pg.SetOpacity(0, 1)
		return
	}
	stops := make([]GradientStop, 0, len(line.Stops))
	alphas := make([]GradientStop, 0, len(line.Stops))
	uniform := true
	a0 := c.alpha(line.Stops[0].Color)
	for _, s := range line.Stops {
		r, g, b, a := c.color(s.Color)
		stops = append(stops, GradientStop{Offset: s.Offset, R: r, G: g, B: b})
		alphas = append(alphas, GradientStop{Offset: s.Offset, R: a, G: a, B: a})
		uniform = uniform && a == a0
	}
	if !uniform {
		pg.SetShadingMask(shading(alphas), Identity, box[0], box[1], box[2]-box[0], box[3]-box[1])
		a0 = 1
	}
	pg.SetFillShading(shading(stops), Identity)
	pg.SetOpacity(a0, 1)
}

// linearLine returns the color line of a linear gradient with its stops
// within 0..1 and the axis they span, its repeats or reflections laid out
// over box.
func (c *colorPainter) linearLine(g font.PaintLinearGradient, box [4]float64) (line font.ColorLine, x0, y0, x1, y1 float64) {
	line = sortedLine(g.Line)
	dx, dy := g.X1-g.X0, g.Y1-g.Y0
	lo, hi := 0.0, 1.0
	if len(line.Stops) > 0 {
		lo, hi = min(lo, line.Stops[0].Offset), max(hi, line.Stops[len(line.Stops)-1].Offset)
	}
	if line.Extend != font.ExtendPad && len(line.Stops) > 1 {
		// Cover the box: the offsets its corners project to along the axis.
		if n := dx*dx + dy*dy; n > 0 {
			for _, pt := range [4][2]float64{{box[0], box[1]}, {box[2], box[1]}, {box[0], box[3]}, {box[2], box[3]}} {
				t := ((pt[0]-g.X0)*dx + (pt[1]-g.Y0)*dy) / n
				lo, hi = min(lo, t), max(hi, t)
			}
		}
		line = periodicLine(line, lo, hi)
	}
	line = rescaleLine(line, lo, hi)
	return line, g.X0 + dx*lo, g.Y0 + dy*lo, g.X0 + dx*hi, g.Y0 + dy*hi
}

// normalizeRadial returns a radial gradient with its stops within 0..1, its
// circles moved to the first and last stop. Repeat and reflect are drawn as
// pad.
func normalizeRadial(g font.PaintRadialGradient) (font.ColorLine, font.PaintRadialGradient) {
	line := sortedLine(g.Line)
	if len(line.Stops) == 0 {
		return line, g
	}
	lo, hi := min(0, line.Stops[0].Offset), max(1, line.Stops[len(line.Stops)-1].Offset)
	at := func(t float64) (x, y, r float64) {
		return g.X0 + (g.X1-g.X0)*t, g.Y0 + (g.Y1-g.Y0)*t, max(g.R0+(g.R1-g.R0)*t, 0)
	}
	out := g
	out.X0, out.Y0, out.R0 = at(lo)
	out.X1, out.Y1, out.R1 = at(hi)
	return rescaleLine(line, lo, hi), out
}

// sortedLine returns the line's stops in offset order.
func sortedLine(l font.ColorLine) font.ColorLine {
	l.Stops = slices.Clone(l.Stops)
	slices.SortStableFunc(l.Stops, func(a, b font.ColorStop) int {
		switch {
		case a.Offset < b.Offset:
			return -1
		case a.Offset > b.Offset:
			return 1
		}
		return 0
	})
	return l
}

// rescaleLine maps offsets lo..hi to 0..1.
func rescaleLine(l font.ColorLine, lo, hi float64) font.ColorLine {
	if hi <= lo || lo == 0 && hi == 1 {
		return l
	}
	out := font.ColorLine{Extend: l.Extend, Stops: make([]font.ColorStop, len(l.Stops))}
	for i, s := range l.Stops {
		out.Stops[i] = font.ColorStop{Offset: (s.Offset - lo) / (hi - lo), Color: s.Color}
	}
	return out
}

// maxPeriods bounds the copies of a repeating color line laid out.
const maxPeriods = 256

// periodicLine lays the repeats or reflections of a sorted color line out
// over offsets lo..hi.
func periodicLine(l font.ColorLine, lo, hi float64) font.ColorLine {
	first, last := l.Stops[0].Offset, l.Stops[len(l.Stops)-1].Offset
	period := last - first
	if period <= 0 {
		return l
	}
	k0, k1 := math.Floor((lo-first)/period), math.Ceil((hi-first)/period)
	if k1-k0 > maxPeriods {
		return l
	}
	out := font.ColorLine{Extend: font.ExtendPad}
	for k := k0; k < k1; k++ {
		base := first + k*period
		reflect := l.Extend == font.ExtendReflect && int(k)%2 != 0
		for i := range l.Stops {
			s := l.Stops[i]
			off := s.Offset - first
			if reflect {
				s = l.Stops[len(l.Stops)-1-i]
				off = last - s.Offset
			}
			out.Stops = append(out.Stops, font.ColorStop{Offset: base + off, Color: s.Color})
		}
	}
	return out
}

// colorAt returns the color of a sorted line at offset t, extended as the
// line says.
func colorAt(l font.ColorLine, t float64) font.Color {
	n := len(l.Stops)
	if n == 0 {
		return font.Color{}
	}
	first := l.Stops[0].Offset
	t = extendOffset(l, t)
	if t <= first {
		return l.Stops[0].Color
	}
	for i := 1; i < n; i++ {
		a, b := l.Stops[i-1], l.Stops[i]
		if t <= b.Offset {
			if b.Offset == a.Offset {
				return b.Color
			}
			f := (t - a.Offset) / (b.Offset - a.Offset)
			mix := func(x, y float64) float64 { return x + (y-x)*f }
			ca, cb := a.Color, b.Color
			return font.Color{
				R: mix(ca.R, cb.R), G: mix(ca.G, cb.G), B: mix(ca.B, cb.B), A: mix(ca.A, cb.A),
				Foreground: ca.Foreground && cb.Foreground,
			}
		}
	}
	return l.Stops[n-1].Color
}

// extendOffset maps an offset beyond a sorted line's stops back onto them
// for the repeat and reflect extend modes; pad leaves it as it is.
func extendOffset(l font.ColorLine, t float64) float64 {
	first, last := l.Stops[0].Offset, l.Stops[len(l.Stops)-1].Offset
	period := last - first
	if period <= 0 || t >= first && t <= last {
		return t
	}
	switch l.Extend {
	case font.ExtendPad:
	case font.ExtendRepeat:
		t = first + math.Mod(math.Mod(t-first, period)+period, period)
	case font.ExtendReflect:
		u := math.Mod(math.Mod(t-first, 2*period)+2*period, 2*period)
		if u > period {
			u = 2*period - u
		}
		t = first + u
	}
	return t
}

// sweepStep is the angle of the wedges a sweep gradient is drawn with, in
// degrees; PDF has no sweep shading.
const sweepStep = 2.0

// sweep paints a sweep gradient over the current clip as wedges of solid
// color around its center.
func (c *colorPainter) sweep(g font.PaintSweepGradient) {
	pg := c.p
	line := sortedLine(g.Line)
	if len(line.Stops) == 0 {
		return
	}
	box := c.area()
	radius := 0.0
	for _, pt := range [4][2]float64{{box[0], box[1]}, {box[2], box[1]}, {box[0], box[3]}, {box[2], box[3]}} {
		radius = max(radius, math.Hypot(pt[0]-g.CX, pt[1]-g.CY))
	}
	radius *= 1.5
	if !c.charge(int(360 / sweepStep)) {
		return
	}
	span := g.End - g.Start
	pg.Save()
	for a := 0.0; a < 360; a += sweepStep {
		mid := a + sweepStep/2
		t := 0.0
		if span != 0 {
			t = (mid - g.Start) / span
		} else if mid >= g.Start {
			t = 1
		}
		r, gr, b, al := c.color(colorAt(line, t))
		pg.SetFillColor(r, gr, b)
		pg.SetOpacity(al, 1)
		// Wedges overlap a little so that no seam shows between them.
		a0, a1 := a*math.Pi/180, math.Min(a+sweepStep*1.25, 360)*math.Pi/180
		pg.MoveTo(g.CX, g.CY)
		pg.LineTo(g.CX+radius*math.Cos(a0), g.CY+radius*math.Sin(a0))
		pg.LineTo(g.CX+radius*math.Cos(a1), g.CY+radius*math.Sin(a1))
		pg.ClosePath()
		pg.Fill()
	}
	pg.Restore()
}

// blendModes are the PDF names of the composite modes that are blend modes.
var blendModes = map[font.CompositeMode]string{
	font.CompositeScreen:     "Screen",
	font.CompositeOverlay:    "Overlay",
	font.CompositeDarken:     "Darken",
	font.CompositeLighten:    "Lighten",
	font.CompositeColorDodge: "ColorDodge",
	font.CompositeColorBurn:  "ColorBurn",
	font.CompositeHardLight:  "HardLight",
	font.CompositeSoftLight:  "SoftLight",
	font.CompositeDifference: "Difference",
	font.CompositeExclusion:  "Exclusion",
	font.CompositeMultiply:   "Multiply",
	font.CompositeHue:        "Hue",
	font.CompositeSaturation: "Saturation",
	font.CompositeColor:      "Color",
	font.CompositeLuminosity: "Luminosity",
}

// composite draws source and backdrop into a group of their own, combined
// as the mode says, as COLR composites them before painting the result
// over what is below. Porter-Duff modes are built from soft masks of the
// paints' alpha; Plus, which PDF lacks, is drawn as source over.
func (c *colorPainter) composite(p font.PaintComposite) {
	pg := c.p
	pg.BeginGroup()
	if !c.porterDuff(p.Mode, p.Source, p.Backdrop) {
		c.paint(p.Backdrop)
		if mode, ok := blendModes[p.Mode]; ok {
			// The source is a group of its own, so it blends with the
			// backdrop as a whole, not layer by layer.
			pg.Save()
			pg.SetBlendMode(mode)
			pg.BeginGroup()
			c.paint(p.Source)
			pg.EndGroup(1)
			pg.Restore()
		} else {
			c.paint(p.Source)
		}
	}
	c.chargeRecording()
	pg.EndGroup(1)
}

// chargeRecording counts the content a group or mask about to end has
// recorded, which ending it copies: nested composites copy it again at
// every level.
func (c *colorPainter) chargeRecording() {
	if n := len(c.p.groups); n > 0 {
		c.charge((c.p.buf.Len() - c.p.groups[n-1].start) / recordedBytesPerWork)
	}
}

// recordedBytesPerWork is the content copied for one unit of work: about a
// path segment's worth.
const recordedBytesPerWork = 32

// pdStep paints one of a composite's paints, the source (0) or backdrop
// (1), through the alpha of the other or, with inverse, its complement.
type pdStep struct {
	paint   int
	masked  bool
	inverse bool
}

// porterDuffSteps draws the Porter-Duff modes other than source over and
// plus from soft masks of the paints' alpha.
var porterDuffSteps = map[font.CompositeMode][]pdStep{
	font.CompositeClear:    {},
	font.CompositeSrc:      {{paint: 0}},
	font.CompositeDest:     {{paint: 1}},
	font.CompositeDestOver: {{paint: 0}, {paint: 1}},
	font.CompositeSrcIn:    {{paint: 0, masked: true}},
	font.CompositeDestIn:   {{paint: 1, masked: true}},
	font.CompositeSrcOut:   {{paint: 0, masked: true, inverse: true}},
	font.CompositeDestOut:  {{paint: 1, masked: true, inverse: true}},
	font.CompositeSrcAtop:  {{paint: 1}, {paint: 0, masked: true}},
	font.CompositeDestAtop: {{paint: 0, masked: true, inverse: true}, {paint: 1, masked: true}},
	font.CompositeXor:      {{paint: 0, masked: true, inverse: true}, {paint: 1, masked: true, inverse: true}},
}

// porterDuff draws src and dst combined by mode and reports whether it is
// one of porterDuffSteps.
func (c *colorPainter) porterDuff(mode font.CompositeMode, src, dst font.Paint) bool {
	steps, ok := porterDuffSteps[mode]
	if !ok {
		return false
	}
	paints := [2]font.Paint{src, dst}
	for _, st := range steps {
		if st.masked {
			c.masked(paints[st.paint], paints[1-st.paint], st.inverse)
		} else {
			c.paint(paints[st.paint])
		}
	}
	return true
}

// masked paints pt where mask is painted, or with inverse where it is not,
// weighted by the mask's alpha.
func (c *colorPainter) masked(pt, mask font.Paint, inverse bool) {
	pg := c.p
	pg.Save()
	pg.BeginMask()
	if inverse {
		// Luminosity of black paint over white: one minus the paint's alpha.
		box := c.area()
		pg.SetFillColor(1, 1, 1)
		pg.FillRect(box[0], box[1], box[2]-box[0], box[3]-box[1])
		black := c.black
		c.black = true
		c.paint(mask)
		c.black = black
	} else {
		c.paint(mask)
	}
	c.chargeRecording()
	pg.EndMask(inverse)
	c.paint(pt)
	pg.Restore()
}
