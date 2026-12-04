package svg

import (
	"encoding/base64"
	"net/url"
	"strings"

	"github.com/PaddleHQ/go-html2pdf/internal/ascii"
	"github.com/PaddleHQ/go-html2pdf/internal/css"
	"github.com/PaddleHQ/go-html2pdf/internal/dom"
	"github.com/PaddleHQ/go-html2pdf/internal/font"
	"github.com/PaddleHQ/go-html2pdf/internal/pdf"
)

const (
	// maxDepth caps element nesting, counting <use> expansion.
	maxDepth = 256
	// maxTreeDepth bounds the render tree depth: an element adds at most four
	// levels (viewport clip and content, clip and opacity wrappers), in each of
	// the nested image documents.
	maxTreeDepth = 4 * maxDepth * (maxImageDepth + 1)
	// maxNodes caps the size of the render tree, which bounds the work a
	// document full of nested <use> references can cause.
	maxNodes = 200000
	// maxImageDepth caps SVG images nested through <image>.
	maxImageDepth = 3
)

// Element names and keywords that are compared in more than one place.
const (
	tagSVG            = "svg"
	tagSymbol         = "symbol"
	tagLine           = "line"
	tagCircle         = "circle"
	tagEllipse        = "ellipse"
	tagPath           = "path"
	tagRect           = "rect"
	tagPolyline       = "polyline"
	tagPolygon        = "polygon"
	tagLinearGradient = "lineargradient"
	tagRadialGradient = "radialgradient"
	keywordNone       = "none"
)

// defaultMaxWork caps the work of compiling and drawing: elements visited,
// render nodes, path segments and bytes of text, counting every <use>
// instance. It bounds what a small document can expand to, while a single
// path or text of any length is still kept.
const defaultMaxWork = 2 << 20

// clip is a clipping path in the user space of the node that carries it.
type clip struct {
	p       path
	evenOdd bool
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

// imageLeaf is a raster image painted into box.
type imageLeaf struct {
	src *imageSrc
	box rect
}

func (*imageLeaf) isLeaf() {}

// imageSrc is the loaded data of an <image> href. Every instance of the
// href shares one fetch, decode and parse, and the render tree of an SVG
// image, which is read-only once compiled.
type imageSrc struct {
	data    []byte
	natural rect
	sub     *Image
	ok      bool
}

// imageKey identifies an <image> href within the document that names it, at
// a nesting depth: what it loads depends on how much nesting is left.
type imageKey struct {
	base, href string
	depth      int
}

// shared is what one Parse spends and caches, shared with the SVG images it
// includes so that nesting does not multiply it.
type shared struct {
	nodes   int
	work    int // see defaultMaxWork
	maxWork int
	images  map[imageKey]*imageSrc
}

type compiler struct {
	opts    Options
	fonts   *font.Collection
	cascade *css.Cascade
	root    *dom.Node
	ids     map[string]*dom.Node
	lookup  func(id string) *dom.Node // ids outside the root; built on first use when the caller gave none
	initial *style
	grads   map[*dom.Node]*gradDef
	paths   map[*dom.Node]path
	active  map[*dom.Node]bool      // elements being expanded by use or clip-path
	byNode  map[*dom.Node]*imageSrc // images by element, to skip hashing long hrefs
	styles  map[*dom.Node]*css.Computed
	inner   map[*node]innerBounds // see contentBounds
	*shared
	imageDepth int
	imageBase  string // href of the image document being compiled, "" for the top one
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
		p.css = c.compute(n)
		p.vars, p.ownVars = inheritVars(p.css.Decls, parent.vars)
	}
	return p
}

// compute cascades n once: selector matching depends on the element only,
// and <use> visits it once per instance.
func (c *compiler) compute(n *dom.Node) *css.Computed {
	if cs, ok := c.styles[n]; ok {
		return cs
	}
	cs := c.cascade.Compute(n)
	c.styles[n] = cs
	return cs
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
	c.nodes++
	c.work++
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
	c.work++ // every element walked costs, even one that draws nothing
	if n.Type != dom.ElementNode || depth > maxDepth || c.nodes >= maxNodes || c.work >= c.maxWork {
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
	return c.place(out, p, opacity, vp, depth)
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
	case "use":
		return c.use(n, st, vp, depth)
	case tagPath, tagRect, tagCircle, tagEllipse, tagLine, tagPolyline, tagPolygon:
		return c.shape(n, tag, st, vp)
	case "text":
		return c.text(n, st, vp)
	case "image", "img": // the HTML parser renames <image> to <img>
		return c.image(n, st, vp)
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
func (c *compiler) place(out *node, p props, opacity float64, vp viewport, depth int) *node {
	clipValue := p.get("clip-path")
	transform, hasTransform, ok := elementTransform(p)
	if !ok {
		return nil // a singular transform disables rendering
	}
	if clipValue != "" && !strings.EqualFold(clipValue, keywordNone) {
		if out, ok = c.clipped(out, clipValue, vp, depth); !ok {
			return nil
		}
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

// clipped applies a clip-path value to out; ok is false when the clip
// leaves nothing visible.
func (c *compiler) clipped(out *node, value string, vp viewport, depth int) (*node, bool) {
	clips, ok := c.clipPaths(value, func() (rect, bool) { return c.contentBounds(out) }, vp, depth)
	if !ok {
		return nil, false
	}
	if len(clips) > 0 {
		// Clips live in the element's user space, which excludes any
		// matrix the node carries for its own content.
		if out.m != pdf.Identity {
			out = c.wrap(out)
		}
		out.clips = append(out.clips, clips...)
	}
	return out, true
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

// isAncestor reports whether a is n or one of its ancestors.
func isAncestor(a, n *dom.Node) bool {
	for ; n != nil; n = n.Parent {
		if n == a {
			return true
		}
	}
	return false
}

func (c *compiler) use(n *dom.Node, st *style, vp viewport, depth int) *node {
	target := c.byID(fragment(href(n)))
	// A reference to an ancestor would recurse for ever.
	if target == nil || c.active[target] || isAncestor(target, n.Parent) {
		return nil
	}
	c.active[target] = true
	defer delete(c.active, target)

	g := c.newNode()
	g.m = translate(coord(n, "x", vp.w, st, 0), coord(n, "y", vp.h, st, 0))
	var kid *node
	switch tagOf(target) {
	case tagSymbol, tagSVG:
		kid = c.useViewport(n, target, st, vp, depth)
	default:
		kid = c.element(target, st, vp, depth+1)
	}
	if kid == nil {
		return nil
	}
	g.kids = []*node{kid}
	return g
}

// useViewport instantiates a <symbol> or <svg> referenced by the use
// element n, whose width and height override the target's.
func (c *compiler) useViewport(n, target *dom.Node, st *style, vp viewport, depth int) *node {
	var width, height *float64
	if n.HasAttr("width") {
		w := coord(n, "width", vp.w, st, vp.w)
		width = &w
	}
	if n.HasAttr("height") {
		h := coord(n, "height", vp.h, st, vp.h)
		height = &h
	}
	tp := c.props(target, st)
	if strings.EqualFold(tp.get("display"), keywordNone) {
		return nil
	}
	return c.viewportElement(target, computeStyle(st, tp, vp), vp, depth+1, width, height)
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
	case tagPath:
		return c.cachedPath(n, func() path { return parsePath(n.Attr("d")) })
	case tagPolyline, tagPolygon:
		return c.cachedPath(n, func() path { return polyPath(n.Attr("points"), tag == tagPolygon) })
	case tagRect:
		return rectGeometry(n, st, vp)
	case tagCircle:
		r := coord(n, "r", vp.diag(), st, 0)
		return ellipsePath(coord(n, "cx", vp.w, st, 0), coord(n, "cy", vp.h, st, 0), r, r)
	case tagEllipse:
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
	c.work += len(geom)
	if !st.visible {
		return nil
	}
	bbox := geom.bbox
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

// innerBounds is the bounding box of a node's geometry in its own user
// space, before its matrix.
type innerBounds struct {
	r  rect
	ok bool
}

// contentBounds returns the bounding box of a node's geometry in the user
// space the node is placed in (strokes are not included). Nested clipped
// elements ask for the bounds of the same subtrees, so each node's inner
// bounds are kept and reused wherever a matrix maps them exactly.
func (c *compiler) contentBounds(n *node) (rect, bool) {
	in := c.innerBoundsOf(n)
	if !in.ok {
		return rect{}, false
	}
	var b bounds
	if axisAligned(n.m) {
		b.addRect(in.r, n.m)
	} else {
		c.addBounds(&b, n, pdf.Identity, 0)
	}
	return b.rect(), b.ok
}

func (c *compiler) innerBoundsOf(n *node) innerBounds {
	if in, ok := c.inner[n]; ok {
		return in
	}
	var b bounds
	c.addContent(&b, n, pdf.Identity, 0)
	in := innerBounds{b.rect(), b.ok}
	c.inner[n] = in
	return in
}

// addBounds extends b by n's geometry placed through m.
func (c *compiler) addBounds(b *bounds, n *node, m pdf.Matrix, depth int) {
	if depth > maxTreeDepth {
		return
	}
	m = n.m.Mul(m)
	if in, ok := c.inner[n]; ok && axisAligned(m) {
		if in.ok {
			b.addRect(in.r, m)
		}
		return
	}
	c.addContent(b, n, m, depth)
}

// addContent extends b by the leaf and kids of n, whose user space m maps
// into b's. The geometry visited is charged to the work budget.
func (c *compiler) addContent(b *bounds, n *node, m pdf.Matrix, depth int) {
	c.work++
	switch l := n.leaf.(type) {
	case *shapeLeaf:
		b.addPath(l.path, m)
		c.work += len(l.path)
	case *textLeaf:
		b.addRect(l.box(), m)
	case *imageLeaf:
		b.addRect(l.box, m)
	}
	for _, k := range n.kids {
		c.addBounds(b, k, m, depth+1)
	}
}

// clipPaths resolves a clip-path value for an element whose bounding box is
// given by bbox. ok is false when the clip leaves nothing visible.
func (c *compiler) clipPaths(value string, bbox func() (rect, bool), vp viewport, depth int) (clips []clip, ok bool) {
	id, _, isRef := urlRef(value)
	if !isRef {
		return nil, true
	}
	cp := c.byID(id)
	if cp == nil || tagOf(cp) != "clippath" || c.active[cp] || depth > maxDepth {
		return nil, true // an invalid reference does not clip
	}
	c.active[cp] = true
	defer delete(c.active, cp)

	st := c.styleOf(cp)
	p := c.props(cp, st)
	base, ok := clipBase(cp, p, bbox)
	if !ok {
		return nil, false
	}
	w := clipWalk{c: c, vp: vp}
	for ch := cp.FirstChild; ch != nil; ch = ch.NextSibling {
		w.shapes(ch, st, base, depth+1)
	}
	if len(w.parts) == 0 {
		return nil, false
	}
	clips = mergeClips(w.parts)
	more, ok := c.nestedClips(p, bbox, vp, depth)
	if !ok {
		return nil, false
	}
	return append(clips, more...), true
}

// clipBase maps the content of the clipPath element cp to the user space
// of the clipped element; ok is false for bounding-box units with an
// empty box.
func clipBase(cp *dom.Node, p props, bbox func() (rect, bool)) (pdf.Matrix, bool) {
	base := pdf.Identity
	if strings.EqualFold(cp.Attr("clippathunits"), "objectBoundingBox") {
		bb, ok := bbox()
		if !ok || bb.empty() {
			return pdf.Identity, false
		}
		base = pdf.Matrix{bb.w, 0, 0, bb.h, bb.x, bb.y}
	}
	if t, ok := parseTransform(p.get("transform")); ok {
		base = t.Mul(base)
	}
	return base, true
}

// clipPart is the outline of one clipPath child. extra holds the clips the
// child itself carries, which intersect with it.
type clipPart struct {
	clip
	extra []clip
}

// clipWalk collects the outlines of the content of a clipPath element.
type clipWalk struct {
	c     *compiler
	vp    viewport
	parts []clipPart
}

// shapes appends the outlines of clipPath content n, mapped through m.
func (w *clipWalk) shapes(n *dom.Node, st *style, m pdf.Matrix, depth int) {
	c := w.c
	c.work++
	if n.Type != dom.ElementNode || depth > maxDepth || c.work >= c.maxWork {
		return
	}
	p := c.props(n, st)
	if strings.EqualFold(p.get("display"), keywordNone) {
		return
	}
	t, _, ok := elementTransform(p)
	if !ok {
		return
	}
	m, st = t.Mul(m), computeStyle(st, p, w.vp)
	switch tagOf(n) {
	case "use":
		w.use(n, st, m, depth)
	case tagPath, tagRect, tagCircle, tagEllipse, tagLine, tagPolyline, tagPolygon:
		w.shape(n, p, st, m, depth)
	}
}

// use appends the outlines of the element a <use> in a clipPath points at.
func (w *clipWalk) use(n *dom.Node, st *style, m pdf.Matrix, depth int) {
	c := w.c
	target := c.byID(fragment(href(n)))
	if target == nil || c.active[target] {
		return
	}
	c.active[target] = true
	defer delete(c.active, target)
	shift := translate(coord(n, "x", w.vp.w, st, 0), coord(n, "y", w.vp.h, st, 0))
	w.shapes(target, st, shift.Mul(m), depth+1)
}

// shape appends the outline of one shape of a clipPath, with the clips of
// its own clip-path property.
func (w *clipWalk) shape(n *dom.Node, p props, st *style, m pdf.Matrix, depth int) {
	c := w.c
	geom := c.geometry(n, tagOf(n), st, w.vp)
	if len(geom) < 2 {
		return
	}
	c.work += len(geom)
	part := clipPart{clip: clip{p: geom.transform(m), evenOdd: st.clipEvenOdd}}
	if v := p.get("clip-path"); v != "" && !strings.EqualFold(v, keywordNone) {
		extra, ok := c.clipPaths(v, geom.bbox, w.vp, depth+1)
		if !ok {
			return
		}
		for _, e := range extra {
			e.p = e.p.transform(m)
			part.extra = append(part.extra, e)
		}
	}
	w.parts = append(w.parts, part)
}

// mergeClips combines the outlines of a clipPath's children into clips. A
// lone child keeps its own clips; several are united into one path.
func mergeClips(parts []clipPart) []clip {
	if len(parts) == 1 {
		return append([]clip{parts[0].clip}, parts[0].extra...)
	}
	// PDF can only intersect clips, so the union of the children is
	// approximated by one path filled non-zero, with every child wound
	// the same way so that overlaps do not cancel out.
	var all path
	for _, part := range parts {
		if part.p.signedArea() < 0 {
			part.p = part.p.reversed()
		}
		all = append(all, part.p...)
	}
	return []clip{{p: all}}
}

// nestedClips resolves the clip-path of a clipPath element itself, which
// intersects with the clip it defines.
func (c *compiler) nestedClips(p props, bbox func() (rect, bool), vp viewport, depth int) ([]clip, bool) {
	v := p.get("clip-path")
	if v == "" {
		return nil, true
	}
	return c.clipPaths(v, bbox, vp, depth+1)
}

// decodeDataURI returns the payload of a data: URI.
func decodeDataURI(uri string) ([]byte, bool) {
	rest, ok := cutPrefixFold(strings.TrimSpace(uri), "data:")
	if !ok {
		return nil, false
	}
	meta, payload, ok := strings.Cut(rest, ",")
	if !ok {
		return nil, false
	}
	if _, isB64 := cutSuffixFold(strings.TrimSpace(meta), ";base64"); isB64 {
		return decodeBase64Payload(payload)
	}
	data, err := url.PathUnescape(payload)
	if err != nil {
		return []byte(payload), true
	}
	return []byte(data), true
}

// decodeBase64Payload decodes the payload of a base64 data: URI, which may
// contain white space and percent escapes, and may lack padding.
func decodeBase64Payload(payload string) ([]byte, bool) {
	payload = strings.Map(dropURISpace, payload)
	if u, err := url.PathUnescape(payload); err == nil {
		payload = u
	}
	payload = strings.TrimRight(payload, "=")
	data, err := base64.RawStdEncoding.DecodeString(payload)
	if err != nil {
		data, err = base64.RawURLEncoding.DecodeString(payload)
	}
	return data, err == nil
}

// dropURISpace is a strings.Map function that removes white space.
func dropURISpace(r rune) rune {
	if r == ' ' || r == '\t' || r == '\n' || r == '\r' {
		return -1
	}
	return r
}

func cutPrefixFold(s, prefix string) (string, bool) {
	if len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix) {
		return s[len(prefix):], true
	}
	return s, false
}

func cutSuffixFold(s, suffix string) (string, bool) {
	if len(s) >= len(suffix) && strings.EqualFold(s[len(s)-len(suffix):], suffix) {
		return s[:len(s)-len(suffix)], true
	}
	return s, false
}

func (c *compiler) image(n *dom.Node, st *style, vp viewport) *node {
	if !st.visible {
		return nil
	}
	src, fresh := c.imageFor(n)
	if !src.ok {
		return nil
	}
	box := imageBox(n, st, vp, src.natural)
	if box.empty() {
		return nil
	}
	a := parseAspect(n.Attr("preserveaspectratio"))
	m := viewBoxMatrix(src.natural, a, box)

	out := c.newNode()
	if a.slice && !a.none {
		out.clips = []clip{{p: rectPath(box.x, box.y, box.w, box.h, 0, 0)}}
	}
	if src.sub != nil {
		c.svgImage(out, src.sub, src.natural, m, fresh)
		return out
	}
	c.work += len(src.data) >> 10 // placing the data in the page costs in proportion to its size
	img := c.newNode()
	img.leaf = &imageLeaf{src: src, box: rect{0, 0, src.natural.w, src.natural.h}}
	img.m = m
	out.kids = []*node{img}
	return out
}

// imageFor returns what the href of the <image> element n refers to. fresh
// is false when an earlier instance of the same href already paid for
// loading it.
func (c *compiler) imageFor(n *dom.Node) (src *imageSrc, fresh bool) {
	if src, ok := c.byNode[n]; ok {
		return src, false
	}
	ref := strings.TrimSpace(href(n))
	key := imageKey{c.imageBase, ref, c.imageDepth}
	src, ok := c.images[key]
	if !ok {
		src = &imageSrc{}
		if src.data = c.imageData(ref); len(src.data) > 0 {
			src.natural, src.sub, src.ok = c.imageSource(src.data, ref)
		}
		c.images[key] = src
	}
	c.byNode[n] = src
	return src, !ok
}

// imageData returns the data an <image> href refers to: the payload of a
// data: URI, or what LoadImage fetches. It is nil when there is none.
func (c *compiler) imageData(ref string) []byte {
	if ref == "" {
		return nil
	}
	if data, ok := decodeDataURI(ref); ok {
		return data
	}
	if _, isData := cutPrefixFold(ref, "data:"); isData || c.opts.LoadImage == nil {
		return nil
	}
	data, err := c.opts.LoadImage(ImageRef{Href: ref, Base: c.imageBase, Depth: c.imageDepth})
	if err != nil {
		return nil
	}
	return data
}

// imageSource works out the natural size of image data, parsing it when it
// is an SVG document (within the nesting limit). ok is false when the data
// cannot be drawn.
func (c *compiler) imageSource(data []byte, ref string) (natural rect, sub *Image, ok bool) {
	if IsSVG(data) {
		if c.imageDepth >= maxImageDepth {
			return rect{}, nil, false
		}
		base := ref
		if _, isData := cutPrefixFold(ref, "data:"); isData {
			base = c.imageBase
		}
		parsed, err := parseBytes(data, c.opts, c.imageDepth+1, base, c.shared)
		if err != nil || parsed.root == nil {
			return rect{}, nil, false
		}
		return rect{w: parsed.Width, h: parsed.Height}, parsed, true
	}
	w, h, err := pdf.ImageSize(data)
	if err != nil || w <= 0 || h <= 0 {
		return rect{}, nil, false
	}
	return rect{w: float64(w), h: float64(h)}, nil, true
}

// imageBox is the rectangle an <image> is drawn into. A missing dimension
// follows from the other one and the image's aspect ratio.
func imageBox(n *dom.Node, st *style, vp viewport, natural rect) rect {
	box := rect{x: coord(n, "x", vp.w, st, 0), y: coord(n, "y", vp.h, st, 0), w: -1, h: -1}
	if l, ok := parseLength(n.Attr("width")); ok {
		box.w = l.resolve(vp.w, st.lengths())
	}
	if l, ok := parseLength(n.Attr("height")); ok {
		box.h = l.resolve(vp.h, st.lengths())
	}
	switch {
	case box.w < 0 && box.h < 0:
		box.w, box.h = natural.w, natural.h
	case box.w < 0:
		box.w = box.h * natural.w / natural.h
	case box.h < 0:
		box.h = box.w * natural.h / natural.w
	}
	return box
}

// svgImage places the render tree of an SVG image, whose natural size is
// mapped through m, into out. The tree is shared by every instance, which
// each draw it, so an instance after the first is charged its cost again.
func (c *compiler) svgImage(out *node, sub *Image, natural rect, m pdf.Matrix, fresh bool) {
	inner := c.newNode()
	inner.m = viewBoxMatrix(sub.viewBox, sub.aspect, natural).Mul(m)
	if sub.clip {
		out.clips = append(out.clips, clip{p: rectPath(0, 0, natural.w, natural.h, 0, 0).transform(m)})
	}
	inner.kids = []*node{sub.root}
	if !fresh {
		c.nodes += sub.nodes
		c.work += sub.work
	}
	out.kids = []*node{inner}
}
