package svg

import (
	"math"
	"slices"
	"strings"

	"github.com/PaddleHQ/go-html2pdf/internal/ascii"
	"github.com/PaddleHQ/go-html2pdf/internal/css"
	"github.com/PaddleHQ/go-html2pdf/internal/dom"
	"github.com/PaddleHQ/go-html2pdf/internal/pdf"
)

// paint is a fill or stroke resolved for one element. Nothing is painted when
// c has no alpha; for a gradient only the alpha of c is used.
type paint struct {
	c    css.Color
	grad *gradient
}

func (p paint) none() bool { return !(p.c.A > 0) }

// gradient is a gradient instantiated for one element.
type gradient struct {
	radial  bool
	axis    axis    // the vector of a linear gradient
	circles circles // the focal and end circles of a radial gradient
	stops   []pdf.GradientStop
	alpha   []pdf.GradientStop // stop opacities as grey levels; nil when uniform
	m       pdf.Matrix         // gradient space to the element's user space
}

// axis is the vector of a linear gradient, from offset 0 to offset 1.
type axis struct{ x1, y1, x2, y2 float64 }

// circles are the focal circle (offset 0) and the end circle (offset 1) of a
// radial gradient.
type circles struct{ fx, fy, fr, cx, cy, r float64 }

type gradStop struct {
	offset float64
	c      css.Color
}

// gradDef is a gradient element with href inheritance already applied.
type gradDef struct {
	radial bool
	attrs  map[string]string
	stops  []gradStop
}

// maxHrefChain bounds how far gradient href inheritance is followed.
const maxHrefChain = 32

var gradientAttrs = []string{
	"x1", "y1", "x2", "y2", "cx", "cy", "r", "fx", "fy", "fr",
	"gradientunits", "gradienttransform", "spreadmethod",
}

func href(n *dom.Node) string {
	if n.HasAttr("href") {
		return n.Attr("href")
	}
	return n.Attr("xlink:href")
}

// gradientDef returns the definition for a linearGradient or radialGradient
// element, or nil for anything else.
func (c *compiler) gradientDef(n *dom.Node) *gradDef {
	if def, ok := c.grads[n]; ok {
		return def
	}
	def := newGradDef(tagOf(n))
	c.grads[n] = def
	if def == nil {
		return nil
	}
	def.attrs = map[string]string{}
	seen := map[*dom.Node]bool{}
	for cur, i := n, 0; cur != nil && !seen[cur] && i < maxHrefChain; i++ {
		seen[cur] = true
		if t := tagOf(cur); t != tagLinearGradient && t != tagRadialGradient {
			break
		}
		def.inherit(cur.Attrs)
		if def.stops == nil {
			def.stops = c.gradientStops(cur)
		}
		cur = c.byID(fragment(href(cur)))
	}
	return def
}

// newGradDef returns an empty definition for a gradient element name, or
// nil for anything else.
func newGradDef(tag string) *gradDef {
	switch tag {
	case tagLinearGradient:
		return &gradDef{}
	case tagRadialGradient:
		return &gradDef{radial: true}
	}
	return nil
}

// inherit copies the gradient attributes the definition does not have yet.
func (def *gradDef) inherit(attrs map[string]string) {
	for _, a := range gradientAttrs {
		if v, ok := attrs[a]; ok {
			if _, have := def.attrs[a]; !have {
				def.attrs[a] = v
			}
		}
	}
}

// styleOf computes the inherited style of n from the <svg> element root, or
// from the nearest <svg> ancestor when n lies outside it.
func (c *compiler) styleOf(n *dom.Node) *style {
	var chain []*dom.Node
	foundRoot := false
	for e := n; e != nil && !foundRoot; e = e.Parent {
		if e.Type == dom.ElementNode {
			chain = append(chain, e)
		}
		foundRoot = e == c.root
	}
	if !foundRoot {
		for i, e := range chain {
			if tagOf(e) == tagSVG {
				chain = chain[:i+1]
				break
			}
		}
	}
	st := c.initial
	for _, n := range slices.Backward(chain) {
		st = computeStyle(st, c.props(n, st), viewport{})
	}
	return st
}

func (c *compiler) gradientStops(n *dom.Node) []gradStop {
	var stops []gradStop
	last := 0.0
	st := c.styleOf(n)
	for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
		if ch.Type != dom.ElementNode || tagOf(ch) != "stop" {
			continue
		}
		p := c.props(ch, st)
		off, _ := parseFraction(ch.Attr("offset"))
		off = max(off, last)
		last = off
		col := stopColor(p, st)
		if o, ok := parseFraction(p.get("stop-opacity")); ok {
			col.A *= o
		}
		stops = append(stops, gradStop{off, col})
	}
	return stops
}

// stopColor resolves the stop-color of a <stop>; currentColor takes the
// color inherited through the stop's parent style.
func stopColor(p props, parent *style) css.Color {
	col := css.Color{A: 1}
	v := p.get("stop-color")
	if strings.EqualFold(v, "currentcolor") {
		return computeStyle(parent, p, viewport{}).color
	}
	if cc, ok := css.ParseColor(v); ok {
		col = cc
	}
	return col
}

// instantiate resolves the gradient for an element with the given bounding
// box. ok is false when the gradient cannot paint that element (no stops,
// or bounding-box units with an empty box), in which case nothing is drawn.
func (def *gradDef) instantiate(bbox func() (rect, bool), vp viewport, st *style) (paint, bool) {
	switch len(def.stops) {
	case 0:
		return paint{}, false
	case 1:
		return paint{c: def.stops[0].c}, true
	}
	lastStop := paint{c: def.stops[len(def.stops)-1].c}

	userSpace := strings.EqualFold(def.attrs["gradientunits"], "userSpaceOnUse")
	base := pdf.Identity
	if !userSpace {
		bb, ok := bbox()
		if !ok || bb.empty() {
			return paint{}, false
		}
		base = pdf.Matrix{bb.w, 0, 0, bb.h, bb.x, bb.y}
	}
	gc := gradCoords{attrs: def.attrs, userSpace: userSpace, b: st.lengths()}
	g := &gradient{radial: def.radial}
	if gt, ok := parseTransform(def.attrs["gradienttransform"]); ok {
		if singular(gt) {
			return lastStop, true
		}
		base = gt.Mul(base)
	}
	g.m = base
	if !def.setCoords(g, gc, vp) {
		return lastStop, true
	}
	alpha := g.pdfStops(def.spreadStops(g, bbox, strokeMargin(st)))
	return paint{c: css.Color{A: alpha}, grad: g}, true
}

// setCoords sets the geometry of g, reporting false when it is invalid or
// not finite.
func (def *gradDef) setCoords(g *gradient, gc gradCoords, vp viewport) bool {
	var ok bool
	if def.radial {
		g.circles, ok = gc.radial(vp)
		c := g.circles
		ok = ok && allFinite(c.fx, c.fy, c.fr, c.cx, c.cy, c.r)
	} else {
		g.axis, ok = gc.linear(vp)
		a := g.axis
		ok = ok && allFinite(a.x1, a.y1, a.x2, a.y2)
	}
	return ok && finite(g.m)
}

// gradCoords resolves the geometry attributes of a gradient.
type gradCoords struct {
	attrs     map[string]string
	userSpace bool
	b         lengthBase
}

// coord resolves a gradient coordinate; ref is the viewport dimension a
// percentage refers to in user space mode.
func (gc gradCoords) coord(name, def0 string, ref float64) float64 {
	v, ok := gc.attrs[name]
	l, valid := parseLength(v)
	if !ok || !valid {
		l, _ = parseLength(def0)
	}
	if gc.userSpace {
		return l.resolve(ref, gc.b)
	}
	return l.resolve(1, gc.b)
}

// linear returns x1 y1 x2 y2; ok is false for a zero-length vector.
func (gc gradCoords) linear(vp viewport) (a axis, ok bool) {
	x1 := gc.coord("x1", "0%", vp.w)
	y1 := gc.coord("y1", "0%", vp.h)
	x2 := gc.coord("x2", "100%", vp.w)
	y2 := gc.coord("y2", "0%", vp.h)
	if x1 == x2 && y1 == y2 {
		return a, false
	}
	return axis{x1, y1, x2, y2}, true
}

// radial returns fx fy fr cx cy r; ok is false for a non-positive radius.
func (gc gradCoords) radial(vp viewport) (c circles, ok bool) {
	cx := gc.coord("cx", "50%", vp.w)
	cy := gc.coord("cy", "50%", vp.h)
	r := gc.coord("r", "50%", vp.diag())
	if !(r > 0) {
		return c, false
	}
	fx, fy, fr := cx, cy, 0.0
	if _, ok := gc.attrs["fx"]; ok {
		fx = gc.coord("fx", "50%", vp.w)
	}
	if _, ok := gc.attrs["fy"]; ok {
		fy = gc.coord("fy", "50%", vp.h)
	}
	if _, ok := gc.attrs["fr"]; ok {
		fr = max(0, min(gc.coord("fr", "0%", vp.diag()), r))
	}
	// A focal point outside the end circle is moved just inside it.
	if d := math.Hypot(fx-cx, fy-cy); d > r*0.999 {
		k := r * 0.999 / d
		fx, fy = cx+(fx-cx)*k, cy+(fy-cy)*k
	}
	return circles{fx, fy, fr, cx, cy, r}, true
}

// pdfStops sets the color and, when the stops' opacity varies, the alpha
// stops of g. It returns the opacity to paint with.
func (g *gradient) pdfStops(stops []gradStop) float64 {
	uniform := true
	for _, s := range stops {
		g.stops = append(g.stops, pdf.GradientStop{Offset: s.offset, R: s.c.R, G: s.c.G, B: s.c.B})
		uniform = uniform && s.c.A == stops[0].c.A
	}
	alpha := stops[0].c.A
	if !uniform {
		alpha = 1
		for _, s := range stops {
			g.alpha = append(g.alpha, pdf.GradientStop{Offset: s.offset, R: s.c.A, G: s.c.A, B: s.c.A})
		}
	}
	return alpha
}

// spread is the spreadMethod of a gradient: what is painted beyond its ends.
type spread uint8

const (
	spreadPad spread = iota // the end colors extend
	spreadReflect
	spreadRepeat
)

func parseSpread(v string) spread {
	switch ascii.ToLower(strings.TrimSpace(v)) {
	case "reflect":
		return spreadReflect
	case "repeat":
		return spreadRepeat
	}
	return spreadPad
}

// maxSpreadStops bounds the stops a reflected or repeated gradient expands
// to.
const maxSpreadStops = 4096

// maxPeriod bounds the period index a shape may reach, so that it converts
// to int exactly; beyond it the gradient pads.
const maxPeriod = 1 << 40

// strokeMargin is how far a stroke in style st reaches beyond the outline,
// with room for joins and caps.
func strokeMargin(st *style) float64 {
	if st.stroke.ref == "" && !st.stroke.current && !(st.stroke.c.A > 0) {
		return 0
	}
	return st.strokeWidth
}

// spreadStops returns the stops to paint g with: def's, or for a reflected
// or repeated gradient as many copies as cover the element's bounding box
// grown by margin, which leaves room for a stroke.
func (def *gradDef) spreadStops(g *gradient, bbox func() (rect, bool), margin float64) []gradStop {
	sp := parseSpread(def.attrs["spreadmethod"])
	if sp == spreadPad {
		return def.stops
	}
	area, ok := bbox()
	if !ok {
		return def.stops
	}
	area = rect{area.x - margin, area.y - margin, area.w + 2*margin, area.h + 2*margin}
	return g.spread(def.stops, sp, area)
}

// spread extends g, whose PDF shading can only pad, to cover area (in the
// element's user space) with repeated or reflected copies of stops, and
// returns the stops of the extended gradient.
func (g *gradient) spread(stops []gradStop, sp spread, area rect) []gradStop {
	inv, ok := g.m.Invert()
	if !ok {
		return stops
	}
	x0, y0, x1, y1 := area.x, area.y, area.x+area.w, area.y+area.h
	var corners [4][2]float64
	for i, p := range [4][2]float64{{x0, y0}, {x1, y0}, {x0, y1}, {x1, y1}} {
		corners[i][0], corners[i][1] = inv.Apply(p[0], p[1])
	}
	limit := max(1, maxSpreadStops/len(stops))
	var first, last int
	if g.radial {
		last, ok = g.circles.periods(corners, limit)
	} else {
		first, last, ok = g.axis.periods(corners, limit)
	}
	if !ok || first == 0 && last == 1 {
		return stops
	}
	return tile(stops, sp, first, last)
}

// periods returns the range of gradient periods [first, last) the axis
// needs to cover corners, at most limit of them, and extends a to span
// that range.
func (a *axis) periods(corners [4][2]float64, limit int) (first, last int, ok bool) {
	dx, dy := a.x2-a.x1, a.y2-a.y1
	lo, hi := math.Inf(1), math.Inf(-1)
	for _, p := range corners {
		t := ((p[0]-a.x1)*dx + (p[1]-a.y1)*dy) / (dx*dx + dy*dy)
		lo, hi = min(lo, t), max(hi, t)
	}
	if !allFinite(lo, hi) || max(-lo, hi) > maxPeriod {
		return 0, 1, false
	}
	// The window covers the shape's own periods, which need not include
	// period 0; when there are too many, keep the middle ones.
	first, last = int(math.Floor(lo)), max(int(math.Ceil(hi)), int(math.Floor(lo))+1)
	if extra := last - first - limit; extra > 0 {
		first += extra / 2
		last = first + limit
	}
	x1, y1 := a.x1, a.y1
	*a = axis{x1 + float64(first)*dx, y1 + float64(first)*dy, x1 + float64(last)*dx, y1 + float64(last)*dy}
	return first, last, true
}

// periods returns the number of gradient periods the circles need to cover
// corners, at most limit, and grows the end circle to span them. ok is false
// when growing the circles never covers the corners.
func (c *circles) periods(corners [4][2]float64, limit int) (n int, ok bool) {
	// The circle at period n contains the disk of this radius around the
	// focal point.
	d := math.Hypot(c.cx-c.fx, c.cy-c.fy)
	grow := c.r - c.fr - d
	if !(grow > 0) {
		return 1, false
	}
	far := 0.0
	for _, p := range corners {
		far = max(far, math.Hypot(p[0]-c.fx, p[1]-c.fy))
	}
	periods := math.Ceil((far - c.fr) / grow)
	if !(periods > 1) {
		return 1, true
	}
	n = int(min(periods, float64(limit)))
	k := float64(n)
	c.cx, c.cy, c.r = c.fx+k*(c.cx-c.fx), c.fy+k*(c.cy-c.fy), c.fr+k*(c.r-c.fr)
	return n, true
}

// tile repeats stops over the periods [first, last), mirroring every other
// period for reflect, with offsets rescaled to the extended gradient.
func tile(stops []gradStop, sp spread, first, last int) []gradStop {
	// Each period holds its end colors out to 0 and 1, so the next period
	// starts with a hard switch rather than a blend across the boundary.
	if f := stops[0]; f.offset > 0 {
		stops = slices.Concat([]gradStop{{0, f.c}}, stops)
	}
	if l := stops[len(stops)-1]; l.offset < 1 {
		stops = slices.Concat(stops, []gradStop{{1, l.c}})
	}
	n := float64(last - first)
	out := make([]gradStop, 0, (last-first)*len(stops))
	for k := first; k < last; k++ {
		base := float64(k - first)
		if sp == spreadReflect && k%2 != 0 {
			for _, s := range slices.Backward(stops) {
				out = append(out, gradStop{(base + 1 - s.offset) / n, s.c})
			}
			continue
		}
		for _, s := range stops {
			out = append(out, gradStop{(base + s.offset) / n, s.c})
		}
	}
	return out
}

// resolvePaint turns a specified paint into a concrete one for an element.
// opacity is the element's fill-opacity or stroke-opacity.
func (c *compiler) resolvePaint(spec paintSpec, st *style, opacity float64, bbox func() (rect, bool), vp viewport) paint {
	if spec.ref != "" {
		if p, handled := c.refPaint(spec.ref, st, bbox, vp); handled {
			return withOpacity(p, opacity)
		}
	}
	base := spec.c
	if spec.current {
		base = st.color
	}
	return withOpacity(paint{c: base}, opacity)
}

// withOpacity scales the alpha of p, and drops p when nothing is left.
func withOpacity(p paint, opacity float64) paint {
	p.c.A *= opacity
	if p.none() {
		return paint{}
	}
	return p
}

// refPaint resolves a url(#id) paint to the referenced gradient. handled is
// false when there is no such gradient, so the fallback applies.
func (c *compiler) refPaint(id string, st *style, bbox func() (rect, bool), vp viewport) (p paint, handled bool) {
	var def *gradDef
	if n := c.byID(id); n != nil {
		def = c.gradientDef(n)
	}
	if def == nil {
		return paint{}, false
	}
	if p, ok := def.instantiate(bbox, vp, st); ok {
		if p.grad != nil {
			// A tiled gradient is drawn with all its stops, per instance.
			c.work += len(p.grad.stops) + len(p.grad.alpha)
		}
		return p, true
	}
	// A gradient without stops is no reference at all; one that does not
	// apply to this geometry leaves the element unpainted.
	return paint{}, len(def.stops) > 0
}
