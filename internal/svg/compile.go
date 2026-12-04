package svg

import (
	"strings"

	"github.com/PaddleHQ/go-html2pdf/internal/ascii"
	"github.com/PaddleHQ/go-html2pdf/internal/css"
	"github.com/PaddleHQ/go-html2pdf/internal/dom"
	"github.com/PaddleHQ/go-html2pdf/internal/pdf"
)

const (
	// maxDepth caps element nesting, counting <use> expansion.
	maxDepth = 256
)

// Element names and keywords that are compared in more than one place.
const (
	tagSVG            = "svg"
	tagSymbol         = "symbol"
	tagLine           = "line"
	tagPolygon        = "polygon"
	tagLinearGradient = "lineargradient"
	tagRadialGradient = "radialgradient"
	keywordNone       = "none"
)

// clip is a clipping path in the user space of the node that carries it.
type clip struct {
	p path
}

type lineStyle struct {
	width      float64
	cap        pdf.LineCap
	join       pdf.LineJoin
	miterLimit float64
	dash       []float64
	dashOffset float64
}

// node is an element of the render tree: everything about it is resolved,
// so drawing is a plain walk. A group has a nil leaf; any other node
// carries exactly one leaf.
type node struct {
	m       pdf.Matrix // local transform, applied before the parent's
	opacity float64
	clips   []clip
	kids    []*node
	leaf    leaf
}

// leaf is the drawable payload of a node. Each element kind that draws
// something implements it with its own type.
type leaf interface {
	isLeaf()
}

// paintOps is the paint shared by the leaves that fill or stroke.
type paintOps struct {
	fill, stroke paint
	line         *lineStyle
	strokeFirst  bool
}

// shapeLeaf is a filled and stroked outline.
type shapeLeaf struct {
	paintOps
	path    path
	evenOdd bool
}

func (*shapeLeaf) isLeaf() {}

type compiler struct {
	cascade *css.Cascade
	root    *dom.Node
	ids     map[string]*dom.Node
	lookup  func(id string) *dom.Node // ids outside the root; built on first use when the caller gave none
	initial *style
	grads   map[*dom.Node]*gradDef
	paths   map[*dom.Node]path
}

// tagOf returns the element name without an svg: namespace prefix.
func tagOf(n *dom.Node) string {
	return strings.TrimPrefix(n.Tag, "svg:")
}

// props gathers the properties of n; parent supplies the inherited custom
// properties.
func (c *compiler) props(n *dom.Node, parent *style) props {
	p := props{n: n, vars: parent.vars}
	// Compute also parses the style attribute, so it is needed even when
	// there are no style sheets.
	if c.cascade != nil || n.Attr("style") != "" {
		if c.cascade == nil {
			c.cascade = css.NewCascade()
		}
		p.css = c.cascade.Compute(n)
		p.vars, p.ownVars = inheritVars(p.css.Decls, parent.vars)
	}
	return p
}

// NewIDIndex returns a lookup over the ids of the whole document that contains
// n; the first element with an id wins. Build it once per document and pass it
// as Options.IDs.
func NewIDIndex(n *dom.Node) func(id string) *dom.Node {
	top := n
	for top.Parent != nil {
		top = top.Parent
	}
	ids := map[string]*dom.Node{}
	indexIDs(top, ids)
	return func(id string) *dom.Node { return ids[id] }
}

func indexIDs(n *dom.Node, ids map[string]*dom.Node) {
	n.Walk(func(e *dom.Node) bool {
		if e.Type == dom.ElementNode {
			if id := e.Attr("id"); id != "" {
				if _, dup := ids[id]; !dup {
					ids[id] = e
				}
			}
		}
		return true
	})
}

// byID finds an element by id, preferring the SVG itself and then looking
// through the rest of the document, where icon sprites usually live.
func (c *compiler) byID(id string) *dom.Node {
	if id == "" {
		return nil
	}
	if n := c.ids[id]; n != nil {
		return n
	}
	if c.lookup == nil {
		c.lookup = NewIDIndex(c.root)
	}
	return c.lookup(id)
}

func (c *compiler) newNode() *node {
	return &node{m: pdf.Identity, opacity: 1}
}

// coord resolves a geometry attribute; ref is what a percentage refers to.
func coord(n *dom.Node, name string, ref float64, st *style, def float64) float64 {
	if !n.HasAttr(name) {
		return def
	}
	l, ok := parseLength(n.Attr(name))
	if !ok {
		return def
	}
	return l.resolve(ref, st.lengths())
}

// skipped lists elements that never render by themselves.
var skipped = ascii.Words(tagSymbol + " " + tagLinearGradient + " " + tagRadialGradient +
	" defs clippath mask pattern marker filter title desc metadata style script foreignobject stop")

// element compiles one element (and its subtree) into a render node. It
// returns nil when there is nothing to draw.
func (c *compiler) element(n *dom.Node, parent *style, vp viewport, depth int) *node {
	if n.Type != dom.ElementNode || depth > maxDepth {
		return nil
	}
	tag := tagOf(n)
	if skipped.Has(tag) {
		return nil
	}
	p := c.props(n, parent)
	if strings.EqualFold(p.get("display"), keywordNone) {
		return nil
	}
	opacity := elementOpacity(p)
	if opacity == 0 {
		return nil
	}
	st := computeStyle(parent, p, vp)
	out := c.content(n, tag, st, vp, depth)
	if isEmpty(out) {
		return nil
	}
	return c.place(out, p, opacity)
}

// elementOpacity returns the opacity property, 1 when unset or invalid.
func elementOpacity(p props) float64 {
	if v := p.get("opacity"); v != "" {
		if f, ok := parseFraction(v); ok {
			return f
		}
	}
	return 1.0
}

// isEmpty reports whether a compiled node draws nothing.
func isEmpty(out *node) bool {
	return out == nil || (out.leaf == nil && len(out.kids) == 0)
}

// content compiles what an element draws, before its own transform, clip
// and opacity are applied.
func (c *compiler) content(n *dom.Node, tag string, st *style, vp viewport, depth int) *node {
	switch tag {
	case "g", "a":
		return c.group(n, st, vp, depth)
	case "switch":
		return c.switchElement(n, st, vp, depth)
	case tagSVG:
		return c.viewportElement(n, st, vp, depth, nil, nil)
	case "path", "rect", "circle", "ellipse", tagLine, "polyline", tagPolygon:
		return c.shape(n, tag, st, vp)
	}
	return nil
}

// switchElement renders the first direct child of a <switch> that applies.
func (c *compiler) switchElement(n *dom.Node, st *style, vp viewport, depth int) *node {
	out := c.newNode()
	for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
		if ch.Type != dom.ElementNode || tagOf(ch) == "foreignobject" || ch.HasAttr("requiredextensions") {
			continue
		}
		if kid := c.element(ch, st, vp, depth+1); kid != nil {
			out.kids = append(out.kids, kid)
		}
		break
	}
	return out
}

// place applies an element's transform, clip-path and opacity to its
// compiled content. It returns nil when they leave nothing to draw.
func (c *compiler) place(out *node, p props, opacity float64) *node {
	transform, hasTransform, ok := elementTransform(p)
	if !ok {
		return nil // a singular transform disables rendering
	}
	if hasTransform {
		out.m = out.m.Mul(transform)
		if !finite(out.m) {
			return nil
		}
	}
	if opacity != 1 {
		if out.opacity != 1 {
			out = c.wrap(out)
		}
		out.opacity = opacity
	}
	return out
}

// elementTransform parses the transform property. has is false when it is
// absent, invalid or the identity; ok is false when it is singular.
func elementTransform(p props) (m pdf.Matrix, has, ok bool) {
	v := p.get("transform")
	if v == "" {
		return pdf.Identity, false, true
	}
	m, parsed := parseTransform(v)
	if !parsed {
		return pdf.Identity, false, true
	}
	if singular(m) {
		return pdf.Identity, false, false
	}
	return m, m != pdf.Identity, true
}

// wrap returns a new group holding n.
func (c *compiler) wrap(n *node) *node {
	g := c.newNode()
	g.kids = []*node{n}
	return g
}

func (c *compiler) group(n *dom.Node, st *style, vp viewport, depth int) *node {
	g := c.newNode()
	c.children(g, n, st, vp, depth)
	return g
}

// children compiles the child elements of n into g.
func (c *compiler) children(g *node, n *dom.Node, st *style, vp viewport, depth int) {
	for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
		if kid := c.element(ch, st, vp, depth+1); kid != nil {
			g.kids = append(g.kids, kid)
		}
	}
}

// viewportElement compiles a nested <svg>, or a <symbol> instantiated by
// <use>, which establish a new viewport. width and height, when not nil,
// are the overriding size from the use element.
func (c *compiler) viewportElement(n *dom.Node, st *style, vp viewport, depth int, width, height *float64) *node {
	box := viewportBox(n, st, vp, width, height)
	if box.empty() {
		return nil
	}
	inner := c.newNode()
	inner.m = translate(box.x, box.y)
	innerVP := viewport{box.w, box.h}
	if vb, ok := parseViewBox(n.Attr("viewbox")); ok {
		if vb.empty() {
			return nil
		}
		inner.m = viewBoxMatrix(vb, parseAspect(n.Attr("preserveaspectratio")), box)
		innerVP = viewport{vb.w, vb.h}
	}
	if !finite(inner.m) {
		return nil
	}
	c.children(inner, n, st, innerVP, depth)
	if len(inner.kids) == 0 {
		return nil
	}
	if overflowVisible(c.props(n, st)) {
		return inner
	}
	outer := c.newNode()
	outer.clips = []clip{{p: rectPath(box.x, box.y, box.w, box.h, 0, 0)}}
	outer.kids = []*node{inner}
	return outer
}

// viewportBox is the viewport rectangle of a nested <svg> or <symbol>.
func viewportBox(n *dom.Node, st *style, vp viewport, width, height *float64) rect {
	box := rect{
		x: coord(n, "x", vp.w, st, 0),
		y: coord(n, "y", vp.h, st, 0),
		w: coord(n, "width", vp.w, st, vp.w),
		h: coord(n, "height", vp.h, st, vp.h),
	}
	if tagOf(n) == tagSymbol {
		box = rect{0, 0, vp.w, vp.h}
	}
	if width != nil {
		box.w = *width
	}
	if height != nil {
		box.h = *height
	}
	return box
}

// cachedPath returns the parsed path data of n, parsing it on first use.
func (c *compiler) cachedPath(n *dom.Node, parse func() path) path {
	p, ok := c.paths[n]
	if !ok {
		p = parse()
		c.paths[n] = p
	}
	return p
}

func (c *compiler) geometry(n *dom.Node, tag string, st *style, vp viewport) path {
	switch tag {
	case "path":
		return c.cachedPath(n, func() path { return parsePath(n.Attr("d")) })
	case "polyline", tagPolygon:
		return c.cachedPath(n, func() path { return polyPath(n.Attr("points"), tag == tagPolygon) })
	case "rect":
		return rectGeometry(n, st, vp)
	case "circle":
		r := coord(n, "r", vp.diag(), st, 0)
		return ellipsePath(coord(n, "cx", vp.w, st, 0), coord(n, "cy", vp.h, st, 0), r, r)
	case "ellipse":
		return ellipsePath(coord(n, "cx", vp.w, st, 0), coord(n, "cy", vp.h, st, 0),
			coord(n, "rx", vp.w, st, 0), coord(n, "ry", vp.h, st, 0))
	case tagLine:
		var p path
		p.MoveTo(coord(n, "x1", vp.w, st, 0), coord(n, "y1", vp.h, st, 0))
		p.LineTo(coord(n, "x2", vp.w, st, 0), coord(n, "y2", vp.h, st, 0))
		return p
	}
	return nil
}

// rectGeometry builds a <rect>; a missing or invalid corner radius takes
// the value of the other one.
func rectGeometry(n *dom.Node, st *style, vp viewport) path {
	radX, hasRX := rectRadius(n, "rx", vp.w, st.lengths())
	radY, hasRY := rectRadius(n, "ry", vp.h, st.lengths())
	switch {
	case hasRX && !hasRY:
		radY = radX
	case hasRY && !hasRX:
		radX = radY
	}
	return rectPath(coord(n, "x", vp.w, st, 0), coord(n, "y", vp.h, st, 0),
		coord(n, "width", vp.w, st, 0), coord(n, "height", vp.h, st, 0), radX, radY)
}

// rectRadius resolves a non-negative rx or ry attribute.
func rectRadius(n *dom.Node, name string, ref float64, b lengthBase) (float64, bool) {
	l, ok := parseLength(n.Attr(name))
	if !ok || !(l.v >= 0) {
		return 0, false
	}
	return l.resolve(ref, b), true
}

func (c *compiler) shape(n *dom.Node, tag string, st *style, vp viewport) *node {
	geom := c.geometry(n, tag, st, vp)
	if len(geom) < 2 {
		return nil
	}
	if !st.visible {
		return nil
	}
	bbox := func() (rect, bool) {
		var b bounds
		b.addPath(geom, pdf.Identity)
		return b.rect(), b.ok
	}
	var fill, stroke paint
	if tag != tagLine {
		fill = c.resolvePaint(st.fill, st, st.fillOpacity, bbox, vp)
	}
	if st.strokeWidth > 0 {
		stroke = c.resolvePaint(st.stroke, st, st.strokeOpacity, bbox, vp)
	}
	if fill.none() && stroke.none() {
		return nil
	}
	out := c.newNode()
	sh := &shapeLeaf{paintOps: paintOps{fill: fill, stroke: stroke, strokeFirst: st.strokeFirst}, path: geom, evenOdd: st.evenOdd}
	if !stroke.none() {
		sh.line = st.line()
	}
	out.leaf = sh
	return out
}

func (s *style) line() *lineStyle {
	return &lineStyle{
		width: s.strokeWidth, cap: s.lineCap, join: s.lineJoin,
		miterLimit: s.miterLimit, dash: s.dash, dashOffset: s.dashOffset,
	}
}
