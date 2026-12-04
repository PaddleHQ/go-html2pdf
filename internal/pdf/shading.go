package pdf

import (
	"fmt"
	"math"
	"strings"
)

// GradientStop is one color stop of a shading.
type GradientStop struct {
	Offset  float64 // position along the gradient, 0..1
	R, G, B float64 // 0..1
}

// Shading is a gradient registered with a document. Colors beyond the first
// and last stop extend indefinitely.
type Shading struct {
	id   int
	dict string
}

type patternKey struct {
	sh     *Shading
	matrix string
}

type pattern struct {
	resource
	key patternKey
}

// softMask is an ExtGState whose soft mask is the luminosity of a shading.
type softMask struct {
	resource
	sh     *Shading
	matrix string
	bbox   string
}

// NewAxialShading registers a linear gradient from (x0, y0) to (x1, y1) in a
// space mapped onto the page when it is used. Equal shadings are shared.
func (d *Document) NewAxialShading(x0, y0, x1, y1 float64, stops []GradientStop) *Shading {
	return d.shading(2, []float64{x0, y0, x1, y1}, stops)
}

// NewRadialShading registers a radial gradient from the circle of radius fr
// around (fx, fy) at offset 0 to the one of radius r around (cx, cy) at 1.
func (d *Document) NewRadialShading(fx, fy, fr, cx, cy, r float64, stops []GradientStop) *Shading {
	return d.shading(3, []float64{fx, fy, math.Max(fr, 0), cx, cy, math.Max(r, 0)}, stops)
}

func (d *Document) shading(typ int, coords []float64, stops []GradientStop) *Shading {
	dict := fmt.Sprintf("<< /ShadingType %d /ColorSpace /DeviceRGB /Coords [%s] /Function %s /Extend [true true] >>",
		typ, nums6(coords...), d.stopFunction(stops))
	if s := d.shadings.get(dict); s != nil {
		return s
	}
	s := &Shading{dict: dict}
	d.shadings.add(dict, s)
	return s
}

func nums6(vals ...float64) string {
	var b []byte
	for i, v := range vals {
		if i > 0 {
			b = append(b, ' ')
		}
		b = appendNum(b, v, 6)
	}
	return string(b)
}

// minStopGap is the narrowest gradient segment worth a function of its own;
// stops closer than this form a hard edge.
const minStopGap = 1e-5

// stopFunction returns a function dictionary mapping 0..1 to the color
// between the stops: one function per segment, stitched if there are several.
func (d *Document) stopFunction(stops []GradientStop) string {
	segs := d.stopSegments(stops)
	fn := func(s stopSegment) string {
		return fmt.Sprintf("<< /FunctionType 2 /Domain [0 1] /C0 [%s] /C1 [%s] /N 1 >>",
			nums(s.c0.r, s.c0.g, s.c0.b), nums(s.c1.r, s.c1.g, s.c1.b))
	}
	if len(segs) == 1 {
		return fn(segs[0])
	}
	var fns, bounds, encode strings.Builder
	for i, s := range segs {
		if i > 0 {
			fns.WriteByte(' ')
			encode.WriteByte(' ')
			if i > 1 {
				bounds.WriteByte(' ')
			}
			bounds.WriteString(nums6(s.from))
		}
		fns.WriteString(fn(s))
		encode.WriteString("0 1")
	}
	return fmt.Sprintf("<< /FunctionType 3 /Domain [0 1] /Functions [%s] /Bounds [%s] /Encode [%s] >>",
		fns.String(), bounds.String(), encode.String())
}

// stopSegment is the part of a gradient between two stops, from offset
// from with color c0 to offset to with color c1.
type stopSegment struct {
	from, to float64
	c0, c1   rgb
}

// stopSegments splits 0..1 into the segments between the stops, padding the
// ends with the first and last colors. It returns at least one segment.
func (d *Document) stopSegments(stops []GradientStop) []stopSegment {
	var segs []stopSegment
	pos, col := 0.0, rgb{}
	if len(stops) > 0 {
		col = d.stopColor(stops[0])
	}
	for _, s := range stops {
		off := math.Max(Clamp01(s.Offset), pos)
		c := d.stopColor(s)
		if off-pos >= minStopGap {
			segs = append(segs, stopSegment{pos, off, col, c})
			pos = off
		}
		col = c
	}
	if 1-pos >= minStopGap || len(segs) == 0 {
		segs = append(segs, stopSegment{pos, 1, col, col})
	} else {
		segs[len(segs)-1].to = 1
	}
	return segs
}

// stopColor is the color of a stop, clamped and, in grayscale documents,
// converted to its luminance.
func (d *Document) stopColor(s GradientStop) rgb {
	c := rgb{Clamp01(s.R), Clamp01(s.G), Clamp01(s.B)}
	if d.gray {
		l := math.Round((0.299*c.r+0.587*c.g+0.114*c.b)*1000) / 1000
		c = rgb{l, l, l}
	}
	return c
}

// patternFor returns the shading pattern that places s with matrix m, which
// maps shading space to the current (top-left, y-down) user space.
func (p *Page) patternFor(s *Shading, m [6]float64) *pattern {
	// A pattern's matrix is relative to the page's default space, not to the
	// CTM in force when it is used, so fold in the CTM and the y flip.
	full := Matrix(m).Mul(p.gs.ctm).Mul(Matrix{1, 0, 0, -1, 0, p.height})
	d := p.doc
	key := patternKey{s, nums6(full[:]...)}
	pt := d.patterns.get(key)
	if pt == nil {
		pt = &pattern{key: key}
		d.register(&pt.resource, resPattern)
		d.patterns.add(key, pt)
	}
	p.use(&pt.resource)
	return pt
}

// SetFillShading makes s the fill paint, with m mapping shading space to the
// current coordinate system. A later SetFillColor replaces it.
func (p *Page) SetFillShading(s *Shading, m [6]float64) {
	if s == nil {
		return
	}
	p.gs.fillPattern = true
	p.op("/Pattern cs /" + p.patternFor(s, m).name + " scn")
}

// SetStrokeShading makes s the stroke paint; see SetFillShading.
func (p *Page) SetStrokeShading(s *Shading, m [6]float64) {
	if s == nil {
		return
	}
	p.gs.strokePattern = true
	p.op("/Pattern CS /" + p.patternFor(s, m).name + " SCN")
}

// SetShadingMask makes the luminosity of s the soft mask until the enclosing
// Restore, with m as in SetFillShading. Nothing is painted outside the
// rectangle, and the mask multiplies with SetOpacity.
func (p *Page) SetShadingMask(s *Shading, m [6]float64, x, y, w, h float64) {
	if s == nil {
		return
	}
	if w < 0 {
		x, w = x+w, -w
	}
	if h < 0 {
		y, h = y+h, -h
	}
	d := p.doc
	sm := &softMask{sh: s, matrix: nums6(m[:]...), bbox: nums(x, y, x+w, y+h)}
	d.register(&sm.resource, resExtGState)
	d.softMasks = append(d.softMasks, sm)
	p.use(&sm.resource)
	p.transparency = true
	p.op("/" + sm.name + " gs")
}

func (d *Document) writeShadings(w *pdfWriter) {
	for _, s := range d.shadings.list {
		s.id = w.alloc()
		w.object(s.id, s.dict)
	}
	for _, pt := range d.patterns.list {
		pt.id = w.alloc()
		w.object(pt.id, fmt.Sprintf("<< /Type /Pattern /PatternType 2 /Shading %s /Matrix [%s] >>", ref(pt.key.sh.id), pt.key.matrix))
	}
	for _, sm := range d.softMasks {
		// The mask form lives in the coordinate system that was current when
		// the graphics state was set, so no flip is needed here.
		formID := w.alloc()
		w.stream(formID, fmt.Sprintf("/Type /XObject /Subtype /Form /FormType 1 /BBox [%s]"+
			" /Group << /Type /Group /S /Transparency /CS /DeviceGray >> /Resources << /Shading << /Sh %s >> >>",
			sm.bbox, ref(sm.sh.id)), []byte(sm.matrix+" cm /Sh sh\n"), true)
		sm.id = w.alloc()
		w.object(sm.id, fmt.Sprintf("<< /Type /ExtGState /SMask << /Type /Mask /S /Luminosity /G %s >> >>", ref(formID)))
	}
}
