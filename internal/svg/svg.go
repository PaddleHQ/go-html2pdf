// Package svg parses SVG documents and draws them as vector graphics onto
// PDF pages.
package svg

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/PaddleHQ/go-html2pdf/internal/ascii"
	"github.com/PaddleHQ/go-html2pdf/internal/css"
	"github.com/PaddleHQ/go-html2pdf/internal/dom"
	"github.com/PaddleHQ/go-html2pdf/internal/font"
	"github.com/PaddleHQ/go-html2pdf/internal/pdf"
)

var (
	// errNoSVG is returned by ParseBytes when the data has no <svg> element.
	errNoSVG = errors.New("svg: no <svg> element")
	// errNotSVG is returned by Parse when the node is not an <svg> element.
	errNotSVG = errors.New("svg: not an <svg> element")
)

// Image is a parsed SVG document, immutable and safe for concurrent Draw
// calls.
type Image struct {
	// Width and Height are the intrinsic size in CSS px: the width and
	// height attributes (px, pt, mm, cm, in, em = 16px or unitless), else
	// the viewBox size, else 300x150.
	Width, Height float64

	root    *node
	viewBox rect
	aspect  aspect
	clip    bool // overflow is hidden: drawing is clipped to the target rectangle
	nodes   int
	work    int // nodes plus path segments plus text bytes; see defaultMaxWork
	reg     imageRegistry
}

// Work returns a measure of the cost of one Draw call: the number of render
// nodes plus path segments plus bytes of text. It is bounded per image, and
// lets a caller budget the images drawn into one document.
func (im *Image) Work() int {
	if im == nil {
		return 0
	}
	return im.work
}

// Options controls parsing.
type Options struct {
	// Fonts resolves the fonts of <text>; nil means font.NewCollection().
	Fonts *font.Collection
	// Cascade is the document's cascade for an inline <svg>. It should
	// already hold the page's style sheets and any <style> elements inside
	// the <svg>. When nil, the <svg> gets a private cascade built from its
	// own <style> elements, which is what ParseBytes does.
	Cascade *css.Cascade
	// Inherited holds the computed values of the <svg>'s parent: inherited
	// properties such as "color", "fill", "font-size" and "visibility", and
	// custom properties by their "--name". "color" is the value of
	// currentColor.
	Inherited map[string]string
	// RootFontSize is the font size in px of the document's root element,
	// which rem refers to, for an inline <svg>. When it is 0 the <svg> is
	// the root.
	RootFontSize float64
	// IDs resolves ids outside the <svg>, such as shared <defs>. Build it once
	// per document with NewIDIndex; when nil the document is indexed per
	// parse.
	IDs func(id string) *dom.Node
	// LoadImage fetches the data of an <image> href that is not a data:
	// URI. It is the only way parsing reaches outside the document, so it
	// decides which references may be fetched, and it is also called for
	// the hrefs inside SVG images it returned: see ImageRef. Each href of a
	// document is loaded once per parse, however many times it is used.
	// When nil only data: URIs are rendered.
	LoadImage func(ref ImageRef) ([]byte, error)
	// Warn receives the problems that leave part of the image undrawn but
	// do not stop parsing: an *ImageError for each <image> href that
	// LoadImage fails on or whose data: URI does not decode. When nil they
	// are dropped.
	Warn func(err error)

	maxWork int // the work budget, when tests lower it from defaultMaxWork
}

// ImageRef is an <image> href handed to Options.LoadImage with where it was
// found. Relative hrefs are not resolved: Base says what to resolve them
// against.
type ImageRef struct {
	// Href is the href attribute as written.
	Href string
	// Base is the href of the image document Href was found in, which
	// LoadImage fetched earlier. It is empty for the document being parsed,
	// whose hrefs the caller can trust to the extent it trusts the document.
	Base string
	// Depth is how many SVG images are nested around the reference: 0 for
	// the document being parsed.
	Depth int
}

// ImageError is an <image> href whose data could not be obtained.
type ImageError struct {
	Ref ImageRef
	Err error
}

func (e *ImageError) Error() string { return fmt.Sprintf("svg image %q: %v", e.Ref.Href, e.Err) }

func (e *ImageError) Unwrap() error { return e.Err }

// ParseBytes parses a standalone SVG file. It uses the HTML parser of
// internal/dom, not an XML parser, so element and attribute names are
// lower-cased (compare with tagLinearGradient, "viewbox"), HTML entities
// are decoded, self-closing tags are honored only inside an element named
// svg, and namespace prefixes such as xlink: are matched literally. A
// pre-pass handles two XML features: the svg: prefix of tag names is
// dropped, and the internal general entities of a DOCTYPE are expanded in
// text and attribute values, not in comments or CDATA. External and
// parameter entities are not, and at most maxEntityGrowth bytes are added
// across the whole parse, nested images included.
func ParseBytes(data []byte, o Options) (*Image, error) {
	return parseBytes(data, o, 0, "", newShared(o))
}

// newShared returns the budget and caches of a new parse.
func newShared(o Options) *shared {
	return &shared{maxWork: cmp.Or(o.maxWork, defaultMaxWork), images: map[imageKey]*imageSrc{}}
}

func parseBytes(data []byte, o Options, imageDepth int, base string, sh *shared) (*Image, error) {
	src := prepare(string(data), sh)
	doc := dom.Parse(src)
	var root *dom.Node
	doc.Walk(func(n *dom.Node) bool {
		if root == nil && n.Type == dom.ElementNode && tagOf(n) == tagSVG {
			root = n
		}
		return root == nil
	})
	if root == nil {
		return nil, errNoSVG
	}
	return parse(root, o, imageDepth, base, sh)
}

const (
	// maxEntities bounds the entity declarations honored in a DOCTYPE.
	maxEntities = 64
	// maxEntityValue bounds the length of an entity value.
	maxEntityValue = 1024
	// maxEntityName bounds the length of an entity name.
	maxEntityName = 64
	// maxEntityGrowth bounds how many bytes entity expansion may add in all
	// the documents of one parse: many references to a long value are a
	// bomb too, and nested SVG images would multiply it.
	maxEntityGrowth = 1 << 20
)

// prepare readies the source of an SVG file for the HTML parser. It removes
// a DOCTYPE with an internal subset, which the parser would stumble over,
// expands the general entities the subset declares in text and attribute
// values (some editors use them for namespace URIs and shared values), and
// drops the svg: prefix of tag names, since the parser only applies XML
// rules such as self-closing tags inside an element named svg.
func prepare(src string, sh *shared) string {
	var ents map[string]string
	if d := doctypeSpan(src); d.start >= 0 && d.hasSubset {
		if d.end < 0 {
			return src[:d.start]
		}
		ents = entityMap(d.subset)
		src = src[:d.start] + src[d.end+1:]
	}
	strip := indexFold(src, "<svg:svg") >= 0
	if len(ents) == 0 && !strip {
		return src
	}
	x := entityExpander{ents: ents, sh: sh, strip: strip}
	x.out.Grow(len(src))
	x.run(src)
	return x.out.String()
}

// doctype is the extent of a DOCTYPE in a source: start is the index of its
// "<!" (-1 when there is none) and end the index of its closing ">", or -1
// when it is not terminated. subset is the internal subset between "[" and
// "]>", when hasSubset.
type doctype struct {
	start, end int
	subset     string
	hasSubset  bool
}

// doctypeSpan locates the first DOCTYPE of src.
func doctypeSpan(src string) doctype {
	start := indexFold(src, "<!doctype")
	if start < 0 {
		return doctype{start: -1, end: -1}
	}
	rest := src[start:]
	gt := strings.IndexByte(rest, '>')
	if gt < 0 {
		return doctype{start: start, end: -1}
	}
	open := strings.IndexByte(rest[:gt], '[')
	if open < 0 {
		return doctype{start: start, end: start + gt}
	}
	closing, gt := subsetEnd(rest, open)
	if closing < 0 {
		return doctype{start: start, end: -1, hasSubset: true}
	}
	return doctype{start: start, end: start + gt, subset: rest[open+1 : closing], hasSubset: true}
}

// entityMap returns the internal general entities declared in a DOCTYPE
// internal subset. External entities are left out, as are parameter
// entities and entities whose value holds markup or references: expanding
// those is how entity bombs work.
func entityMap(subset string) map[string]string {
	ents := map[string]string{}
	for range maxEntities {
		i := strings.Index(subset, "<!ENTITY")
		if i < 0 {
			break
		}
		var d entityDecl
		d, subset = readEntity(subset[i+8:])
		if d.stop {
			break
		}
		if _, dup := ents[d.name]; d.ok && !dup && d.safe() {
			ents[d.name] = d.value
		}
	}
	return ents
}

// entityDecl is a general entity read from a DOCTYPE internal subset: ok
// when it is an internal entity with a quoted value, stop when the subset
// cannot be read any further.
type entityDecl struct {
	name, value string
	ok, stop    bool
}

// safe reports whether the entity is small and holds no markup or
// references.
func (d *entityDecl) safe() bool {
	return !strings.ContainsAny(d.value, "&<") && len(d.value) < maxEntityValue && len(d.name) <= maxEntityName
}

// readEntity reads the entity declaration that follows "<!ENTITY" in s and
// returns the rest of s.
func readEntity(s string) (d entityDecl, rest string) {
	f := strings.Fields(s)
	if len(f) < 2 || f[0] == "%" || f[1] == "SYSTEM" || f[1] == "PUBLIC" {
		return entityDecl{}, s
	}
	q := strings.IndexAny(s, `"'`)
	if q < 0 {
		return entityDecl{stop: true}, s
	}
	e := strings.IndexByte(s[q+1:], s[q])
	if e < 0 {
		return entityDecl{stop: true}, s
	}
	return entityDecl{name: f[0], value: s[q+1 : q+1+e], ok: true}, s[q+1+e:]
}

// entityExpander copies markup, substituting entity references in text and
// attribute values only: comments, CDATA sections and processing
// instructions are literal.
type entityExpander struct {
	ents  map[string]string
	sh    *shared
	strip bool // drop the svg: prefix of tag names
	out   strings.Builder
}

func (x *entityExpander) run(src string) {
	for i := 0; i < len(src); {
		switch {
		case strings.HasPrefix(src[i:], "<!--"):
			i = x.copyThrough(src, i, "-->")
		case strings.HasPrefix(src[i:], "<![CDATA["):
			i = x.copyThrough(src, i, "]]>")
		case strings.HasPrefix(src[i:], "<?"):
			i = x.copyThrough(src, i, "?>")
		case strings.HasPrefix(src[i:], "<!"):
			i = x.copyThrough(src, i, ">")
		case src[i] == '<':
			i = x.tag(src, i)
		default:
			end := len(src)
			if j := strings.IndexByte(src[i:], '<'); j >= 0 {
				end = i + j
			}
			x.expand(src[i:end], 0)
			i = end
		}
	}
}

// copyThrough copies src from i to just after the next end, or to the end of
// src, and returns where it stopped.
func (x *entityExpander) copyThrough(src string, i int, end string) int {
	stop := len(src)
	if j := strings.Index(src[i:], end); j >= 0 {
		stop = i + j + len(end)
	}
	x.out.WriteString(src[i:stop])
	return stop
}

// tag copies the tag starting at src[i], expanding its attribute values, and
// returns where it ended.
func (x *entityExpander) tag(src string, i int) int {
	x.out.WriteByte('<')
	j := i + 1
	if j < len(src) && src[j] == '/' {
		x.out.WriteByte('/')
		j++
	}
	if x.strip && len(src) >= j+len("svg:") && strings.EqualFold(src[j:j+len("svg:")], "svg:") {
		j += len("svg:")
	}
	for j < len(src) {
		c := src[j]
		x.out.WriteByte(c)
		j++
		switch c {
		case '>':
			return j
		case '"', '\'':
			k := strings.IndexByte(src[j:], c)
			if k < 0 {
				x.out.WriteString(src[j:])
				return len(src)
			}
			x.expand(src[j:j+k], c)
			x.out.WriteByte(c)
			j += k + 1
		}
	}
	return j
}

// expand copies s, replacing the references to declared entities within the
// budget. quote is the quote character of the attribute value s is in, or 0
// for text.
func (x *entityExpander) expand(s string, quote byte) {
	for {
		i := strings.IndexByte(s, '&')
		if i < 0 {
			x.out.WriteString(s)
			return
		}
		x.out.WriteString(s[:i])
		s = s[i:]
		if value, n, ok := x.reference(s, quote); ok {
			x.out.WriteString(value)
			s = s[n:]
			continue
		}
		x.out.WriteByte('&')
		s = s[1:]
	}
}

// reference resolves the entity reference at the start of s. It returns the
// replacement, escaped for the quote character of an attribute value, and
// the length of the reference; ok is false when s does not start with a
// reference to a declared entity or the growth budget is spent.
func (x *entityExpander) reference(s string, quote byte) (value string, n int, ok bool) {
	semi := strings.IndexByte(s[:min(len(s), maxEntityName+2)], ';')
	if semi < 0 {
		return "", 0, false
	}
	value, ok = x.ents[s[1:semi]]
	if !ok {
		return "", 0, false
	}
	switch quote {
	case '"':
		value = strings.ReplaceAll(value, `"`, "&quot;")
	case '\'':
		value = strings.ReplaceAll(value, "'", "&#39;")
	}
	growth := len(value) - (semi + 1)
	if growth > 0 {
		if x.sh.entityBytes+growth > maxEntityGrowth {
			return "", 0, false
		}
		x.sh.entityBytes += growth
	}
	return value, semi + 1, true
}

func indexFold(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i] == sub[0] && strings.EqualFold(s[i:i+len(sub)], sub) {
			return i
		}
	}
	return -1
}

// IsSVG reports whether data looks like an SVG document: optional byte
// order mark, white space, XML declaration, comments and DOCTYPE, followed
// by an <svg> start tag.
func IsSVG(data []byte) bool {
	data = bytes.TrimPrefix(data, []byte("\xEF\xBB\xBF"))
	for {
		data = bytes.TrimLeft(data, " \t\r\n\f")
		rest, skipped, ok := skipProlog(data)
		if !ok {
			return false
		}
		if !skipped {
			return hasSVGTag(data)
		}
		data = rest
	}
}

// skipProlog skips a processing instruction, comment or DOCTYPE at the start
// of data. skipped is false when there is none; ok is false when unterminated.
func skipProlog(data []byte) (rest []byte, skipped, ok bool) {
	switch {
	case bytes.HasPrefix(data, []byte("<?")):
		return skipPast(data, "?>")
	case bytes.HasPrefix(data, []byte("<!--")):
		return skipPast(data, "-->")
	case len(data) >= 9 && bytes.EqualFold(data[:9], []byte("<!doctype")):
		return skipDoctype(data)
	}
	return data, false, true
}

// skipPast returns what follows the first occurrence of end in data.
func skipPast(data []byte, end string) (rest []byte, skipped, ok bool) {
	i := bytes.Index(data, []byte(end))
	if i < 0 {
		return nil, true, false
	}
	return data[i+len(end):], true, true
}

// skipDoctype skips a DOCTYPE, including an internal subset.
func skipDoctype(data []byte) (rest []byte, skipped, ok bool) {
	end := doctypeSpan(string(data)).end
	if end < 0 {
		return nil, true, false
	}
	return data[end+1:], true, true
}

// subsetEnd finds the end of a DOCTYPE whose internal subset opens at
// s[open]: the first ] followed by optional white space and >. It returns
// the indexes of that ] and >, or -1 for both.
func subsetEnd(s string, open int) (closing, gt int) {
	for i := open; ; {
		j := strings.IndexByte(s[i:], ']')
		if j < 0 {
			return -1, -1
		}
		closing = i + j
		i = closing + 1
		k := i
		for k < len(s) && ascii.IsSpace(s[k]) {
			k++
		}
		if k < len(s) && s[k] == '>' {
			return closing, k
		}
	}
}

// hasSVGTag reports whether data starts with an <svg> or <svg:svg> start
// tag.
func hasSVGTag(data []byte) bool {
	for _, tag := range []string{"<svg:svg", "<svg"} {
		if len(data) > len(tag) && bytes.EqualFold(data[:len(tag)], []byte(tag)) {
			c := data[len(tag)]
			return ascii.IsSpace(c) || c == '>' || c == '/'
		}
	}
	return false
}

// Parse builds an Image from an <svg> element of an HTML or SVG DOM, where
// element and attribute names are lower-cased. use, gradient and clip-path
// references may point anywhere in the element's document. Style sheets come
// from Options.Cascade, or from <style> elements inside the <svg> when it is
// nil.
func Parse(root *dom.Node, o Options) (*Image, error) {
	return parse(root, o, 0, "", newShared(o))
}

func parse(root *dom.Node, o Options, imageDepth int, base string, sh *shared) (*Image, error) {
	if root == nil || root.Type != dom.ElementNode || tagOf(root) != tagSVG {
		return nil, errNotSVG
	}
	c := newCompiler(root, o, imageDepth, base, sh)
	n0, w0 := sh.nodes, sh.work

	im := &Image{aspect: parseAspect(root.Attr("preserveaspectratio")), clip: true}
	vb, hasVB := parseViewBox(root.Attr("viewbox"))
	w, h := intrinsicSize(root, vb, hasVB)
	im.Width, im.Height = w, h
	if hasVB && vb.empty() {
		return im, nil // a zero-sized viewBox disables rendering
	}
	if !hasVB {
		vb = rect{0, 0, w, h}
	}
	im.viewBox = vb

	p := c.props(root, c.initial)
	if strings.EqualFold(p.get("display"), keywordNone) {
		return im, nil
	}
	im.clip = !overflowVisible(p)
	vp := viewport{vb.w, vb.h}
	c.initial.outer = viewport{w, h}
	st := computeStyle(c.initial, p, vp)
	g := c.group(root, st, vp, 0)
	if len(g.kids) == 0 {
		return im, nil
	}
	if f, ok := parseFraction(p.get("opacity")); ok {
		g.opacity = f
	}
	im.root, im.nodes, im.work = g, c.nodes-n0, c.work-w0
	return im, nil
}

// initialFontSize is the font size of the root element's parent: medium.
const initialFontSize = 16

// privateCascade builds a cascade from the <style> elements inside root. It
// is nil when there are none.
func privateCascade(root *dom.Node) *css.Cascade {
	var cas *css.Cascade
	for _, s := range root.FindAll("style") {
		if t := ascii.ToLower(strings.TrimSpace(s.Attr("type"))); t != "" && t != "text/css" {
			continue
		}
		if cas == nil {
			cas = css.NewCascade()
		}
		cas.Add(css.Parse(s.Text(), css.Options{Media: "print"}), css.OriginAuthor)
	}
	return cas
}

// newCompiler prepares the compilation of the <svg> element root: ids, style
// sheets and the initial style.
func newCompiler(root *dom.Node, o Options, imageDepth int, base string, sh *shared) *compiler {
	c := &compiler{
		opts:    o,
		fonts:   o.Fonts,
		cascade: o.Cascade,
		root:    root,
		ids:     map[string]*dom.Node{},
		lookup:  o.IDs,
		grads:   map[*dom.Node]*gradDef{},
		paths:   map[*dom.Node]path{},
		active:  map[*dom.Node]bool{},
		styles:  map[*dom.Node]*css.Computed{},
		inner:   map[*node]innerBounds{},
		byNode:  map[*dom.Node]*imageSrc{},
		shared:  sh,

		imageDepth: imageDepth,
		imageBase:  base,
	}
	indexIDs(root, c.ids)
	if c.fonts == nil {
		c.fonts = font.NewCollection()
	}
	if c.cascade == nil {
		c.cascade = privateCascade(root)
	}
	initial := &style{
		color:       css.Color{A: 1},
		fill:        paintSpec{c: css.Color{A: 1}},
		fillOpacity: 1, strokeOpacity: 1,
		strokeWidth: 1, miterLimit: 4,
		visible:    true,
		fontFamily: []string{"sans-serif"},
		weight:     400,
		fontSize:   initialFontSize, rootFontSize: initialFontSize,
	}
	p := props{n: dom.NewElement(tagSVG), css: &css.Computed{Decls: o.Inherited}}
	p.vars, p.ownVars = inheritVars(o.Inherited, nil)
	c.initial = computeStyle(initial, p, viewport{})
	if o.RootFontSize > 0 {
		c.initial.rootFontSize = o.RootFontSize
	} else {
		c.initial.rootNext = true
	}
	return c
}

// intrinsicSize works out the size of the image in CSS px from its width
// and height attributes and viewBox.
func intrinsicSize(root *dom.Node, vb rect, hasVB bool) (w, h float64) {
	w, hasW := attrSize(root, "width")
	h, hasH := attrSize(root, "height")
	w, h = completeSize(w, h, hasW, hasH, hasVB && !vb.empty(), vb)
	// A size derived from an extreme aspect ratio can overflow.
	return positiveOr(w, 300), positiveOr(h, 150)
}

// attrSize resolves the width or height attribute of the root element; ok
// is false unless it is a finite positive length other than a percentage.
func attrSize(root *dom.Node, name string) (float64, bool) {
	l, ok := parseLength(root.Attr(name))
	if !ok || l.u == unitPercent {
		return 0, false
	}
	v := l.resolve(0, lengthBase{em: initialFontSize, rem: initialFontSize})
	return v, v > 0 && !math.IsInf(v, 0)
}

// completeSize fills in the dimensions not given, from the viewBox aspect
// ratio when there is one (ratio) and from the 300x150 default otherwise.
func completeSize(w, h float64, hasW, hasH, ratio bool, vb rect) (width, height float64) {
	switch {
	case hasW && hasH:
	case hasW && ratio:
		h = w * vb.h / vb.w
	case hasH && ratio:
		w = h * vb.w / vb.h
	case ratio:
		w, h = vb.w, vb.h
	default:
		w, h = givenOr(w, hasW, 300), givenOr(h, hasH, 150)
	}
	return w, h
}

// givenOr returns v when it was given, else def.
func givenOr(v float64, given bool, def float64) float64 {
	if !given {
		return def
	}
	return v
}

// positiveOr returns v when it is positive and finite, else def.
func positiveOr(v, def float64) float64 {
	if !(v > 0) || math.IsInf(v, 0) {
		return def
	}
	return v
}

// Draw renders the image into the rectangle (x, y, w, h) of the page, in
// the page's current coordinate system. The viewBox is fitted into the
// rectangle as preserveAspectRatio directs (an image without a viewBox is
// treated as having one of its intrinsic size), and drawing is clipped to
// the rectangle unless the root element has overflow="visible". The
// graphics state is left as it was found.
func (im *Image) Draw(doc *pdf.Document, pg *pdf.Page, x, y, w, h float64) {
	if im == nil || im.root == nil || doc == nil || pg == nil || !drawable(x, y, w, h) {
		return
	}
	box := rect{x, y, w, h}
	d := &drawer{doc: doc, pg: pg, reg: &im.reg}
	d.save()
	defer d.restore()
	if im.clip {
		pg.ClipRect(x, y, w, h)
	}
	d.node(im.root, viewBoxMatrix(im.viewBox, im.aspect, box), 1, 0)
}

// drawable reports whether (x, y, w, h) is a finite rectangle with a
// positive size.
func drawable(x, y, w, h float64) bool {
	return w > 0 && h > 0 && !math.IsInf(w, 0) && !math.IsInf(h, 0) &&
		!math.IsNaN(x) && !math.IsNaN(y) && !math.IsInf(x, 0) && !math.IsInf(y, 0)
}

// overflowVisible reports whether an element that establishes a viewport
// lets its content show outside it.
func overflowVisible(p props) bool {
	v := p.get("overflow")
	if v == "" {
		v = p.get("overflow-x") // the CSS parser expands the shorthand
	}
	return strings.EqualFold(v, "visible") || strings.EqualFold(v, "auto")
}
