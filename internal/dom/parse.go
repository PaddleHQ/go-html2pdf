package dom

import (
	"html"
	"maps"
	"slices"
	"strings"

	"github.com/PaddleHQ/go-html2pdf/internal/ascii"
)

const (
	// maxDepth caps element nesting: deeper elements become siblings rather
	// than descendants, which bounds both parser scans and later recursion.
	maxDepth = 512
	// maxFormatting caps the active formatting elements kept since the last
	// marker, which bounds how many are reconstructed at a time.
	maxFormatting = 8
)

// Tag names the parser tests for in more than one place.
const (
	tagTable    = "table"
	tagCaption  = "caption"
	tagOption   = "option"
	tagColgroup = "colgroup"
	tagBody     = "body"
	tagHead     = "head"
	tagHTML     = "html"
)

var (
	voidTags = ascii.Words("area base basefont bgsound br col embed frame hr img input keygen link meta param source track wbr")
	// Raw text: content is kept verbatim up to the matching end tag.
	rawTags = ascii.Words("script style xmp iframe noembed noframes")
	// Escapable raw text: no tags, but entities are decoded.
	rcdataTags = ascii.Words("textarea title")
	headTags   = ascii.Words("title meta link style base script basefont bgsound")
	// Start tags that implicitly close an open <p>.
	closesP = ascii.Words("address article aside blockquote center details dialog dir div dl fieldset figcaption figure " +
		"footer form header hgroup hr listing main menu nav ol p plaintext pre search section summary table ul xmp")
	headings   = ascii.Words("h1 h2 h3 h4 h5 h6")
	formatting = ascii.Words("a b big code em font i nobr s small strike strong tt u")
	// "Special" elements per the HTML standard; they stop generic end-tag
	// matching and implied list item closing.
	special = ascii.Words("address applet area article aside base basefont bgsound blockquote body br button caption center " +
		"col colgroup dd details dir div dl dt embed fieldset figcaption figure footer form frame frameset " +
		"h1 h2 h3 h4 h5 h6 head header hgroup hr html iframe img input keygen li link listing main marquee " +
		"menu meta nav noembed noframes noscript object ol p param plaintext pre script search section select " +
		"source style summary table tbody td template textarea tfoot th thead title tr track ul wbr xmp")
	scopeStop     = ascii.Words("applet caption html table td th marquee object template")
	tableParts    = ascii.Words("caption col colgroup tbody td tfoot th thead tr")
	tableSections = ascii.Words("thead tbody tfoot")
	// Elements that may not directly contain text or arbitrary elements;
	// such content is foster-parented in front of the table.
	tableContainers = ascii.Words("table thead tbody tfoot tr colgroup")
	// Elements that put a marker on the list of active formatting elements,
	// so formatting does not leak into or out of them.
	markerTags = ascii.Words("applet caption marquee object td template th")
	// Start tags in body that do not reconstruct the active formatting
	// elements before they are inserted.
	noReconstruct = ascii.Words("address article aside blockquote center details dialog dir div dl fieldset figcaption " +
		"figure footer form header hgroup hr listing main menu nav ol p plaintext pre search section summary table ul " +
		"h1 h2 h3 h4 h5 h6 li dd dt caption col colgroup tbody td tfoot th thead tr textarea iframe noembed " +
		"noframes noscript script style title base basefont bgsound link meta template frameset frame rb rp rt rtc")
	// HTML start tags that end SVG or MathML content, so that an unclosed
	// <svg> does not swallow the page after it.
	foreignBreakout = ascii.Words("b big blockquote body br center code dd div dl dt em embed h1 h2 h3 h4 h5 h6 head hr i img " +
		"li listing menu meta nobr ol p pre ruby s small span strong strike sub sup table tt u ul var")
)

// Parse parses HTML source into a tree of the shape
// document > html > (head, body). It never fails.
func Parse(src string) *Node {
	src = strings.TrimPrefix(src, "\uFEFF")
	if strings.IndexByte(src, '\r') >= 0 {
		src = strings.ReplaceAll(src, "\r\n", "\n")
		src = strings.ReplaceAll(src, "\r", "\n")
	}
	p := &parser{
		src:  src,
		doc:  &Node{Type: DocumentNode, quirks: true},
		html: NewElement(tagHTML),
		head: NewElement(tagHead),
		body: NewElement(tagBody),

		pending: map[*Node]*strings.Builder{},
		index:   stackIndex{byTag: map[string]*tagIndex{}},
	}
	p.doc.AppendChild(p.html)
	p.html.AppendChild(p.head)
	p.html.AppendChild(p.body)
	p.run()
	p.flushText()
	return p.doc
}

type parser struct {
	src string
	pos int

	doc, html, head, body *Node
	stack                 []*Node    // open elements below body (or foster-parented)
	index                 stackIndex // positions in stack by tag and class
	inBody                bool       // false until the first body content is seen
	started               bool       // a tag or text was seen: a DOCTYPE no longer counts
	skipLF                bool       // drop a newline directly after <pre>

	// afe is the list of active formatting elements of the HTML standard,
	// with markers at cells, captions and applet/object/marquee/template.
	afe []afeEntry

	// Text appended to an existing text node is buffered per node so that
	// many small chunks stay linear, even when appends alternate between
	// nodes (fostered text and table content).
	pending map[*Node]*strings.Builder
}

// afeEntry is an active formatting element, or a marker; a marker holds the
// element that inserted it.
type afeEntry struct {
	n      *Node
	marker bool
}

// markupAt reports whether the '<' at index i starts a tag, comment or
// declaration (as opposed to being literal text).
func (p *parser) markupAt(i int) bool {
	if i+1 >= len(p.src) {
		return false
	}
	switch c := p.src[i+1]; {
	case ascii.IsLetter(c), c == '!', c == '?':
		return true
	case c == '/':
		return i+2 < len(p.src)
	}
	return false
}

func (p *parser) run() {
	s := p.src
	for p.pos < len(s) {
		if s[p.pos] == '<' && p.markupAt(p.pos) {
			p.markup()
			continue
		}
		j := p.pos + 1
		for j < len(s) {
			k := strings.IndexByte(s[j:], '<')
			if k < 0 {
				j = len(s)
				break
			}
			j += k
			if p.markupAt(j) {
				break
			}
			j++
		}
		text := s[p.pos:j]
		p.pos = j
		p.text(html.UnescapeString(text))
	}
}

// markup consumes one tag, comment or declaration starting at p.pos.
func (p *parser) markup() {
	rest := p.src[p.pos:]
	switch {
	case strings.HasPrefix(rest, "<!--"):
		p.markupComment(rest)
	case strings.HasPrefix(rest, "<![CDATA[") && p.inForeign():
		p.markupCDATA(rest)
	case rest[1] == '!' || rest[1] == '?':
		p.declaration(rest)
	case rest[1] == '/':
		p.markupEndTag(rest)
	default:
		p.pos++
		if name, attrs, selfClosing, ok := p.parseTag(); ok {
			p.startTag(name, attrs, selfClosing)
		}
	}
}

// declaration consumes the doctype, processing instruction or bogus comment
// that starts rest, dropping it. A doctype before any tag or text sets the
// document's mode.
func (p *parser) declaration(rest string) {
	if !p.started && len(rest) >= 9 && strings.EqualFold(rest[2:9], "doctype") {
		end := strings.IndexByte(rest, '>')
		if end < 0 {
			end = len(rest)
		}
		p.doc.quirks = doctypeQuirks(rest[9:end])
		p.started = true
	}
	p.skipPast('>')
}

// markupComment consumes the comment that starts rest, the source from p.pos.
func (p *parser) markupComment(rest string) {
	body := rest[4:]
	switch {
	case strings.HasPrefix(body, ">"):
		p.pos += 5
		body = ""
	case strings.HasPrefix(body, "->"):
		p.pos += 6
		body = ""
	default:
		if e, n := commentEnd(body); e >= 0 {
			p.pos += 4 + e + n
			body = body[:e]
		} else {
			p.pos = len(p.src)
		}
	}
	p.comment(body)
}

// commentEnd returns the index of the first "-->" or "--!>" in body, which
// both end a comment, and the length of that terminator; e is -1 if neither occurs.
func commentEnd(body string) (e, n int) {
	for i := 0; ; {
		k := strings.Index(body[i:], "--")
		if k < 0 {
			return -1, 0
		}
		i += k
		switch {
		case strings.HasPrefix(body[i+2:], ">"):
			return i, 3
		case strings.HasPrefix(body[i+2:], "!>"):
			return i, 4
		}
		i++
	}
}

// markupCDATA consumes the CDATA section that starts rest as text. Outside
// SVG and MathML, HTML reads "<![CDATA[" as a bogus comment instead.
func (p *parser) markupCDATA(rest string) {
	body := rest[9:]
	if e := strings.Index(body, "]]>"); e >= 0 {
		p.pos += 9 + e + 3
		body = body[:e]
	} else {
		p.pos = len(p.src)
	}
	p.text(body)
}

// markupEndTag consumes the end tag that starts rest.
func (p *parser) markupEndTag(rest string) {
	if !ascii.IsLetter(rest[2]) {
		p.skipPast('>') // "</>" or a bogus comment
		return
	}
	p.pos += 2
	if name, _, _, ok := p.parseTag(); ok {
		p.endTag(name)
	}
}

func (p *parser) skipPast(c byte) {
	if e := strings.IndexByte(p.src[p.pos:], c); e >= 0 {
		p.pos += e + 1
	} else {
		p.pos = len(p.src)
	}
}

// parseTag reads a tag name and attributes starting at p.pos (just after
// "<" or "</") through the closing '>'. ok is false if the input ends first,
// in which case the truncated tag is discarded.
func (p *parser) parseTag() (name string, attrs map[string]string, selfClosing, ok bool) {
	s, i := p.src, p.pos
	start := i
	i = tagNameEnd(s, i)
	name = ascii.ToLower(s[start:i])
	attrs = map[string]string{}
	for {
		// A '/' ends the tag self-closed only as a separator: in an unquoted
		// value such as width=5/ it is part of the value.
		sep := i
		i = skipSeparators(s, i)
		if i >= len(s) {
			p.pos = i
			return name, attrs, false, false
		}
		if s[i] == '>' {
			p.pos = i + 1
			return name, attrs, i > sep && s[i-1] == '/', true
		}
		var an, val string
		an, val, i, ok = readAttr(s, i)
		if !ok {
			p.pos = len(s)
			return name, attrs, false, false
		}
		if _, dup := attrs[an]; !dup {
			attrs[an] = val
		}
	}
}

// tagNameEnd returns the index of the end of the tag name starting at s[i].
func tagNameEnd(s string, i int) int {
	for i < len(s) && !ascii.IsSpace(s[i]) && s[i] != '/' && s[i] != '>' {
		i++
	}
	return i
}

// skipSeparators skips the white space and slashes between attributes.
func skipSeparators(s string, i int) int {
	for i < len(s) && (ascii.IsSpace(s[i]) || s[i] == '/') {
		i++
	}
	return i
}

// skipSpace skips white space.
func skipSpace(s string, i int) int {
	for i < len(s) && ascii.IsSpace(s[i]) {
		i++
	}
	return i
}

// attrNameEnd returns the index of the end of the attribute name starting at
// s[i]. The first character is always part of the name, even '='.
func attrNameEnd(s string, i int) int {
	i++
	for i < len(s) && !ascii.IsSpace(s[i]) && s[i] != '/' && s[i] != '>' && s[i] != '=' {
		i++
	}
	return i
}

// readAttr reads the attribute that starts at s[i] and returns its lower-case
// name, its decoded value and the index after it. ok is false if the input
// ends inside a quoted value.
func readAttr(s string, i int) (name, val string, next int, ok bool) {
	ns := i
	i = attrNameEnd(s, i)
	name = ascii.ToLower(s[ns:i])
	i = skipSpace(s, i)
	if i >= len(s) || s[i] != '=' {
		return name, "", i, true
	}
	i = skipSpace(s, i+1)
	val, i, ok = attrValue(s, i)
	if !ok {
		return name, "", i, false
	}
	return name, unescapeAttr(val), i, true
}

// attrValue reads a quoted or unquoted attribute value starting at s[i]. ok
// is false if a quoted value is not terminated.
func attrValue(s string, i int) (val string, next int, ok bool) {
	if i < len(s) && (s[i] == '"' || s[i] == '\'') {
		q := s[i]
		i++
		e := strings.IndexByte(s[i:], q)
		if e < 0 {
			return "", i, false
		}
		return s[i : i+e], i + e + 1, true
	}
	vs := i
	for i < len(s) && !ascii.IsSpace(s[i]) && s[i] != '>' {
		i++
	}
	return s[vs:i], i, true
}

// unescapeAttr decodes character references in an attribute value. Unlike
// text, named references without a terminating semicolon are left alone so
// that URLs such as "?a=1&copy=2" survive.
func unescapeAttr(s string) string {
	if strings.IndexByte(s, '&') < 0 {
		return s
	}
	var b strings.Builder
	for {
		i := strings.IndexByte(s, '&')
		if i < 0 {
			b.WriteString(s)
			return b.String()
		}
		b.WriteString(s[:i])
		s = s[i:]
		j := refEnd(s)
		switch {
		case j < len(s) && s[j] == ';':
			b.WriteString(html.UnescapeString(s[:j+1]))
			s = s[j+1:]
		case len(s) > 1 && s[1] == '#':
			b.WriteString(html.UnescapeString(s[:j]))
			s = s[j:]
		default:
			b.WriteString(s[:j])
			s = s[j:]
		}
	}
}

// refEnd returns the index after the name or number of the character
// reference that starts with the '&' at s[0].
func refEnd(s string) int {
	j := 1
	for j < len(s) && (ascii.IsLetter(s[j]) || ascii.IsDigit(s[j]) || (j == 1 && s[j] == '#')) {
		j++
	}
	return j
}

func (p *parser) top() *Node {
	if len(p.stack) == 0 {
		return p.body
	}
	return p.stack[len(p.stack)-1]
}

func (p *parser) flushText() {
	for n, b := range p.pending {
		n.Data = b.String()
	}
	clear(p.pending)
}

// addText inserts text into parent before ref (nil appends), merging with an
// adjacent preceding text node.
func (p *parser) addText(parent, ref *Node, s string) {
	prev := parent.LastChild
	if ref != nil {
		prev = ref.PrevSibling
	}
	if prev != nil && prev.Type == TextNode {
		b := p.pending[prev]
		if b == nil {
			b = &strings.Builder{}
			b.WriteString(prev.Data)
			p.pending[prev] = b
		}
		b.WriteString(s)
		return
	}
	parent.InsertBefore(NewText(s), ref)
}

// fosterTarget returns the table in front of which misplaced table content
// must be inserted, or nil when the current node accepts content directly.
func (p *parser) fosterTarget() *Node {
	if len(p.stack) == 0 || !tableContainers.Has(p.top().Tag) {
		return nil
	}
	if ti := p.tableIndex(); ti >= 0 && p.stack[ti].Parent != nil {
		return p.stack[ti]
	}
	return nil
}

func (p *parser) text(s string) {
	if p.skipLF {
		p.skipLF = false
		s = strings.TrimPrefix(s, "\n")
	}
	if s == "" {
		return
	}
	space := ascii.IsAllSpace(s)
	if !p.inBody {
		if space {
			return
		}
		p.inBody = true
		p.started = true
	}
	if space && p.fosterTarget() != nil {
		p.addText(p.top(), nil, s) // white space stays inside table structure
		return
	}
	p.reconstruct()
	if t := p.fosterTarget(); t != nil {
		p.addText(t.Parent, t, s)
		return
	}
	p.addText(p.top(), nil, s)
}

func (p *parser) comment(s string) {
	p.skipLF = false
	c := &Node{Type: CommentNode, Data: s}
	if !p.inBody {
		p.head.AppendChild(c)
		return
	}
	p.top().AppendChild(c)
}

// insert adds an element at the current insertion point, foster-parenting
// it when it is not allowed directly inside table structure.
func (p *parser) insert(n *Node) {
	if !tableParts.Has(n.Tag) && n.Tag != "script" && n.Tag != "style" && n.Tag != "template" &&
		(n.Tag != "input" || !strings.EqualFold(n.Attrs["type"], "hidden")) {
		if t := p.fosterTarget(); t != nil {
			t.Parent.InsertBefore(n, t)
			return
		}
	}
	p.top().AppendChild(n)
}

// open inserts an implied element and pushes it.
func (p *parser) open(tag string) {
	n := NewElement(tag)
	p.top().AppendChild(n)
	p.push(n)
}

func (p *parser) tableIndex() int { return p.lastTag(tagTable) }

// findInScope returns the stack index of the nearest open element with the
// given tag, or -1 if a scope boundary (or one of extraStop) intervenes.
func (p *parser) findInScope(tag string, extraStop ...string) int {
	i := p.lastTag(tag)
	stop := p.lastClass(classScope)
	for _, t := range extraStop {
		stop = max(stop, p.lastTag(t))
	}
	if i < stop {
		return -1
	}
	return i
}

// closeInScope pops through the nearest open element with the given tag.
func (p *parser) closeInScope(tag string, extraStop ...string) bool {
	i := p.findInScope(tag, extraStop...)
	if i < 0 {
		return false
	}
	p.popTo(i)
	return true
}

func (p *parser) closeP() { p.closeInScope("p", "button") }

// closeListItem closes an open li (or dd/dt) when a new one starts.
func (p *parser) closeListItem(a, b string) {
	if i := max(p.lastTag(a), p.lastTag(b)); i >= 0 && i >= p.lastClass(classListStop) {
		p.popTo(i)
	}
}

// inForeign reports whether the insertion point is inside SVG or MathML
// content, where self-closing syntax is honored and HTML's implied-tag
// rules do not apply.
func (p *parser) inForeign() bool { return p.foreignRoot() >= 0 }

// foreignRoot returns the stack index of the svg or math element whose
// content the insertion point is in, or -1.
func (p *parser) foreignRoot() int {
	if i := p.lastClass(classForeign); i > p.lastClass(classIntegration) {
		return i
	}
	return -1
}

// breaksOutOfForeign reports whether an HTML start tag ends the foreign
// content it appears in; font does only with a presentational attribute.
func breaksOutOfForeign(name string, attrs map[string]string) bool {
	if name == "font" {
		_, color := attrs["color"]
		_, face := attrs["face"]
		_, size := attrs["size"]
		return color || face || size
	}
	return foreignBreakout.Has(name)
}

// foreignFor reports whether a start tag is foreign content, first leaving
// the SVG or MathML content it breaks out of.
func (p *parser) foreignFor(name string, attrs map[string]string) bool {
	if !p.inForeign() {
		return false
	}
	if breaksOutOfForeign(name, attrs) {
		p.leaveForeign()
		return false
	}
	return true
}

// leaveForeign closes the open SVG and MathML elements down to the nearest
// HTML element or integration point.
func (p *parser) leaveForeign() {
	for i := p.foreignRoot(); i >= 0; i = p.foreignRoot() {
		p.popTo(i)
	}
}

func mergeAttrs(n *Node, attrs map[string]string) {
	for k, v := range attrs {
		if _, ok := n.Attrs[k]; !ok {
			n.Attrs[k] = v
		}
	}
}

// tagAt returns the tag of the open element at stack index i, or "" beyond
// the stack.
func (p *parser) tagAt(i int) string {
	if i < len(p.stack) {
		return p.stack[i].Tag
	}
	return ""
}

// tableStructure prepares the stack for a table-part start tag, closing open
// rows/cells/sections and creating implied tbody/tr/colgroup elements. It
// returns false when there is no open table, in which case the tag is
// ignored.
func (p *parser) tableStructure(name string) bool {
	ti := p.tableIndex()
	if ti < 0 {
		return false
	}
	switch name {
	case tagCaption, tagColgroup, "thead", "tbody", "tfoot":
		p.popTo(ti + 1)
	case "col":
		if p.tagAt(ti+1) == tagColgroup {
			p.popTo(ti + 2)
		} else {
			p.popTo(ti + 1)
			p.open(tagColgroup)
		}
	case "tr":
		if tableSections.Has(p.tagAt(ti + 1)) {
			p.popTo(ti + 2)
		} else {
			p.popTo(ti + 1)
			p.open("tbody")
		}
	case "td", "th":
		p.tableCell(ti)
	}
	return true
}

// tableCell prepares the stack for a td or th start tag in the table at
// stack index ti.
func (p *parser) tableCell(ti int) {
	switch {
	case tableSections.Has(p.tagAt(ti+1)) && p.tagAt(ti+2) == "tr":
		p.popTo(ti + 3)
	case tableSections.Has(p.tagAt(ti + 1)):
		p.popTo(ti + 2)
		p.open("tr")
	default:
		p.popTo(ti + 1)
		p.open("tbody")
		p.open("tr")
	}
}

func (p *parser) startTag(name string, attrs map[string]string, selfClosing bool) {
	p.skipLF = false
	p.started = true
	name = p.htmlName(name)
	switch name {
	case tagHTML, tagHead, tagBody:
		p.rootStartTag(name, attrs)
		return
	}
	el := &Node{Type: ElementNode, Tag: name, Attrs: attrs}
	if !p.inBody {
		if p.headStartTag(name, el) {
			return
		}
		p.inBody = true
	}

	foreign := p.foreignFor(name, attrs)
	structural := false
	if !foreign {
		var ok bool
		if structural, ok = p.prepareStart(name); !ok {
			return
		}
	}

	p.insert(el)
	// Table structure is always pushed so that row/cell bookkeeping stays
	// consistent; it can exceed maxDepth by at most a few levels.
	if p.opens(el, selfClosing, foreign) && (structural || len(p.stack) < maxDepth) {
		p.push(el)
		p.trackFormatting(el, foreign)
	}
}

// htmlName applies HTML's rename of the image start tag, which SVG content
// is exempt from.
func (p *parser) htmlName(name string) string {
	if name == "image" && !p.inForeign() {
		return "img"
	}
	return name
}

// prepareStart closes what an HTML start tag implies the end of and
// reconstructs the active formatting elements where the tag needs them.
// structural and ok are as for closeImplied.
func (p *parser) prepareStart(name string) (structural, ok bool) {
	if structural, ok = p.closeImplied(name); ok && !noReconstruct.Has(name) {
		p.reconstruct()
	}
	return structural, ok
}

// trackFormatting records an element that was just opened on the list of
// active formatting elements: as an entry, or as the owner of a marker.
func (p *parser) trackFormatting(el *Node, foreign bool) {
	switch {
	case foreign:
	case formatting.Has(el.Tag):
		p.pushFormatting(el)
	case markerTags.Has(el.Tag):
		p.afe = append(p.afe, afeEntry{n: el, marker: true})
	}
}

// rootStartTag merges the attributes of a html, head or body start tag into
// the existing element.
func (p *parser) rootStartTag(name string, attrs map[string]string) {
	switch name {
	case tagHTML:
		mergeAttrs(p.html, attrs)
	case tagHead:
		if !p.inBody {
			mergeAttrs(p.head, attrs)
		}
	case tagBody:
		mergeAttrs(p.body, attrs)
		p.inBody = true
	}
}

// headStartTag handles a start tag seen before any body content. It reports
// whether the tag is fully handled, as opposed to starting the body.
func (p *parser) headStartTag(name string, el *Node) bool {
	switch {
	case headTags.Has(name):
		p.head.AppendChild(el)
		if rawTags.Has(name) || rcdataTags.Has(name) {
			p.rawText(el)
		}
		return true
	case name == "noscript":
		// Scripting is off, so a head <noscript> is transparent: its
		// link/meta/style children land in head directly.
		return true
	}
	return false
}

// closeImplied closes the open elements that a start tag implies the end of.
// structural reports a table-structure tag; ok is false if the tag is to be
// ignored.
func (p *parser) closeImplied(name string) (structural, ok bool) {
	switch name {
	case tagCaption, "col", tagColgroup, "tbody", "td", "tfoot", "th", "thead", "tr":
		return true, p.tableStructure(name)
	case "li", "dd", "dt":
		p.closeListStart(name)
	case "h1", "h2", "h3", "h4", "h5", "h6":
		p.closeHeadingStart()
	case tagOption, "optgroup":
		p.closeOptions(name)
	case "a", "nobr":
		p.closeFormattingStart(name)
	case "button":
		p.closeInScope(name)
	case tagTable:
		p.closeOuterTable()
		p.closeP()
	default:
		if closesP.Has(name) {
			p.closeP()
		}
	}
	return false, true
}

// closeListStart closes what a li, dd or dt start tag implies the end of.
func (p *parser) closeListStart(name string) {
	if name == "li" {
		p.closeListItem("li", "li")
	} else {
		p.closeListItem("dd", "dt")
	}
	p.closeP()
}

// closeHeadingStart closes what a heading start tag implies the end of: an
// open p and a heading directly above.
func (p *parser) closeHeadingStart() {
	p.closeP()
	if len(p.stack) > 0 && headings.Has(p.top().Tag) {
		p.popTo(len(p.stack) - 1)
	}
}

// popIfTop closes the current element if it has the given tag.
func (p *parser) popIfTop(tag string) {
	if p.top().Tag == tag {
		p.popTo(len(p.stack) - 1)
	}
}

// closeOptions closes the open option (and for an optgroup, optgroup) that
// an option or optgroup start tag ends.
func (p *parser) closeOptions(name string) {
	p.popIfTop(tagOption)
	if name == "optgroup" {
		p.popIfTop("optgroup")
	}
}

// closeOuterTable closes the open table when a table start tag appears
// directly inside table structure (not in a cell).
func (p *parser) closeOuterTable() {
	ti := p.tableIndex()
	if ti < 0 {
		return
	}
	if p.lastClass(classCell) > ti {
		return
	}
	p.popTo(ti)
}

// selfClosesForeign reports whether a start tag with the self-closing flag
// is closed at once, which only foreign content honors.
func selfClosesForeign(name string, selfClosing, foreign bool) bool {
	return selfClosing && (foreign || name == "svg" || name == "math")
}

// opens reports whether the inserted element stays open to receive
// children. It consumes the content of raw text elements and arms the
// newline skip after pre.
func (p *parser) opens(el *Node, selfClosing, foreign bool) bool {
	name := el.Tag
	switch {
	case voidTags.Has(name):
		return false
	case selfClosesForeign(name, selfClosing, foreign):
		return false
	case foreign:
	case rawTags.Has(name) || rcdataTags.Has(name):
		p.rawText(el)
		return false
	case name == "pre" || name == "listing":
		p.skipLF = true
	}
	return true
}

func (p *parser) endTag(name string) {
	p.skipLF = false
	p.started = true
	if p.endTagRoot(name) || !p.inBody {
		return
	}
	switch {
	case name == tagTable:
		p.closeTable()
	case tableParts.Has(name):
		p.closeTablePart(name)
	case headings.Has(name):
		p.closeHeading()
	case formatting.Has(name):
		p.adoptionAgency(name)
	case name == "li":
		p.closeInScope(name, "ol", "ul")
	case special.Has(name):
		p.closeInScope(name)
	default:
		p.closeGeneric(name)
	}
}

// endTagRoot handles the end tags that are processed (or ignored) whatever
// the insertion mode, reporting whether name was one of them.
func (p *parser) endTagRoot(name string) bool {
	switch name {
	case tagHTML, tagHead, tagBody:
	case "br":
		p.startTag("br", map[string]string{}, false)
	case "p":
		p.inBody = true
		if !p.closeInScope("p", "button") {
			p.insert(NewElement("p"))
		}
	default:
		return false
	}
	return true
}

// closeTable closes the innermost open table, if any.
func (p *parser) closeTable() {
	if ti := p.tableIndex(); ti >= 0 {
		p.popTo(ti)
	}
}

// closeTablePart closes the open table part with the given tag, if it is
// inside the innermost table.
func (p *parser) closeTablePart(name string) {
	if i := p.lastTag(name); i > p.tableIndex() {
		p.popTo(i)
	}
}

// closeHeading closes the nearest open heading, whatever its level.
func (p *parser) closeHeading() {
	if i := p.lastClass(classHeading); i > p.lastClass(classScope) {
		p.popTo(i)
	}
}

// closeGeneric closes the nearest open element with the given tag, unless a
// special element intervenes.
func (p *parser) closeGeneric(name string) {
	if i := p.lastTag(name); i >= 0 && i >= p.lastClass(classSpecial) {
		p.popTo(i)
	}
}

// popTo pops the open elements from stack index i up, clearing the active
// formatting elements back to the marker of any cell, caption or similar
// element among them.
func (p *parser) popTo(i int) {
	for _, n := range slices.Backward(p.stack[i:]) {
		if markerTags.Has(n.Tag) {
			p.clearToMarker(n)
		}
	}
	p.truncate(i)
}

// lastMarker returns the index of the last marker in the active formatting
// elements, or -1.
func (p *parser) lastMarker() int {
	for i, e := range slices.Backward(p.afe) {
		if e.marker {
			return i
		}
	}
	return -1
}

// clearToMarker removes the last marker and the entries after it, if owner
// inserted that marker.
func (p *parser) clearToMarker(owner *Node) {
	if i := p.lastMarker(); i >= 0 && p.afe[i].n == owner {
		p.afe = p.afe[:i]
	}
}

// afeIndex returns the index of n among the active formatting elements after
// the last marker, or -1.
func (p *parser) afeIndex(n *Node) int {
	for i, e := range slices.Backward(p.afe) {
		if e.marker {
			break
		}
		if e.n == n {
			return i
		}
	}
	return -1
}

// stackIndex returns the index of n in the stack of open elements, or -1.
func (p *parser) stackIndex(n *Node) int {
	t := p.index.byTag[n.Tag]
	if t == nil {
		return -1
	}
	for _, i := range slices.Backward(t.pos) {
		if p.stack[i] == n {
			return i
		}
	}
	return -1
}

func cloneElement(n *Node) *Node {
	c := NewElement(n.Tag)
	maps.Copy(c.Attrs, n.Attrs)
	return c
}

// pushFormatting adds a formatting element that was just opened to the list
// of active formatting elements. As in the HTML standard, at most three
// identical elements are kept (the "Noah's Ark" clause); maxFormatting also
// caps the entries after the last marker.
func (p *parser) pushFormatting(el *Node) {
	start := p.lastMarker() + 1
	same, first := 0, -1
	for i, e := range p.afe[start:] {
		if e.n.Tag == el.Tag && maps.Equal(e.n.Attrs, el.Attrs) {
			if first < 0 {
				first = start + i
			}
			same++
		}
	}
	if same >= 3 {
		p.afe = slices.Delete(p.afe, first, first+1)
	}
	if len(p.afe)-start >= maxFormatting {
		p.afe = slices.Delete(p.afe, start, start+1)
	}
	p.afe = append(p.afe, afeEntry{n: el})
}

// reconstruct reopens the active formatting elements that a closed block
// left behind, so that <p><b>x</p><p>y keeps y bold.
func (p *parser) reconstruct() {
	n := len(p.afe)
	if n == 0 || p.afe[n-1].marker || p.stackIndex(p.afe[n-1].n) >= 0 || p.inForeign() {
		return
	}
	i := n - 1
	for i > 0 && !p.afe[i-1].marker && p.stackIndex(p.afe[i-1].n) < 0 {
		i--
	}
	for ; i < n && len(p.stack) < maxDepth; i++ {
		c := cloneElement(p.afe[i].n)
		p.insert(c)
		p.push(c)
		p.afe[i].n = c
	}
}

// closeFormattingStart closes an open a or nobr when another starts, so
// neither nests: an active a, or a nobr in scope, goes through the adoption
// agency.
func (p *parser) closeFormattingStart(name string) {
	if name == "nobr" {
		if p.findInScope(name) >= 0 {
			p.reconstruct()
			p.adoptionAgency(name)
		}
		return
	}
	fi := p.lastFormatting(name)
	if fi < 0 {
		return
	}
	a := p.afe[fi].n
	p.adoptionAgency(name)
	if ai := p.afeIndex(a); ai >= 0 {
		p.afe = slices.Delete(p.afe, ai, ai+1)
	}
	if si := p.stackIndex(a); si >= 0 {
		p.deleteAt(si)
	}
}

// inScopeAt reports whether the open element at stack index i is in scope.
func (p *parser) inScopeAt(i int) bool { return p.lastClass(classScope) <= i }

// adoptionAgency handles the end tag of a formatting element with the
// adoption agency algorithm of the HTML standard: a block opened inside the
// formatting element stays intact and gets a copy of it, as in
// <b><p>a</b>b</p>. Its loops are bounded, so it stays linear.
func (p *parser) adoptionAgency(tag string) {
	if top := p.top(); top != p.body && top.Tag == tag && p.afeIndex(top) < 0 {
		p.popTo(len(p.stack) - 1)
		return
	}
	for range 8 {
		fi := p.lastFormatting(tag)
		if fi < 0 {
			p.closeGeneric(tag)
			return
		}
		fe := p.afe[fi].n
		si := p.stackIndex(fe)
		if si < 0 {
			p.afe = slices.Delete(p.afe, fi, fi+1)
			return
		}
		if !p.inScopeAt(si) {
			return
		}
		fb := slices.IndexFunc(p.stack[si+1:], func(n *Node) bool { return special.Has(n.Tag) })
		if fb < 0 {
			p.popTo(si)
			p.afe = slices.Delete(p.afe, fi, fi+1)
			return
		}
		p.adopt(fi, si, si+1+fb)
	}
}

// lastFormatting returns the index of the last active formatting element
// with the given tag after the last marker, or -1.
func (p *parser) lastFormatting(tag string) int {
	for i, e := range slices.Backward(p.afe) {
		if e.marker {
			break
		}
		if e.n.Tag == tag {
			return i
		}
	}
	return -1
}

// adopt runs one outer step of the adoption agency for the formatting
// element at afe index fi and stack index si, whose furthest block is at
// stack index fb.
func (p *parser) adopt(fi, si, fb int) {
	fe, furthest := p.afe[fi].n, p.stack[fb]
	common := p.body
	if si > 0 {
		common = p.stack[si-1]
	}
	last, bookmark := p.adoptBetween(fe, fb, fi)
	p.insertAdopted(common, last, si)

	clone := cloneElement(fe)
	for c := furthest.FirstChild; c != nil; c = furthest.FirstChild {
		clone.AppendChild(c)
	}
	furthest.AppendChild(clone)

	fi = p.afeIndex(fe)
	if fi < bookmark {
		bookmark--
	}
	p.afe = slices.Delete(p.afe, fi, fi+1)
	p.afe = slices.Insert(p.afe, bookmark, afeEntry{n: clone})
	p.deleteAt(si)
	p.insertAt(p.stackIndex(furthest)+1, clone)
}

// adoptBetween runs the inner loop of the adoption agency over the open
// elements between formatting element fe and the furthest block at stack
// index fb: formatting elements among them are cloned around the furthest
// block, the rest are closed. It returns the outermost of the resulting
// chain and the bookmark, starting from fe's afe index fi.
func (p *parser) adoptBetween(fe *Node, fb, fi int) (last *Node, bookmark int) {
	furthest := p.stack[fb]
	last, bookmark = furthest, fi
	for j, ni := 1, fb-1; p.stack[ni] != fe; j, ni = j+1, ni-1 {
		node := p.stack[ni]
		ai := p.afeIndex(node)
		if j > 3 && ai >= 0 {
			p.afe = slices.Delete(p.afe, ai, ai+1)
			if ai < bookmark {
				bookmark--
			}
			ai = -1
		}
		if ai < 0 {
			p.deleteAt(ni)
			continue
		}
		clone := cloneElement(node)
		p.afe[ai].n = clone
		p.replaceAt(ni, clone)
		if last == furthest {
			bookmark = ai + 1
		}
		clone.AppendChild(last)
		last = clone
	}
	return last, bookmark
}

// insertAdopted appends n to common, foster-parenting it in front of the
// table when common is table structure. The table is searched for only
// before stack index si, among the open elements that n is not inside.
func (p *parser) insertAdopted(common, n *Node, si int) {
	if tableContainers.Has(common.Tag) && common.Tag != tagColgroup {
		for _, t := range slices.Backward(p.stack[:si]) {
			if t.Tag == tagTable {
				if t.Parent != nil {
					t.Parent.InsertBefore(n, t)
					return
				}
				break
			}
		}
	}
	common.AppendChild(n)
}

// rawText consumes everything up to the element's end tag as a single text
// child.
func (p *parser) rawText(el *Node) {
	end, next := p.rawTextEnd(el.Tag)
	content := p.src[p.pos:end]
	p.pos = next
	if rcdataTags.Has(el.Tag) {
		content = html.UnescapeString(content)
		if el.Tag == "textarea" {
			content = strings.TrimPrefix(content, "\n")
		}
	}
	if content != "" {
		el.AppendChild(NewText(content))
	}
}

// rawTextEnd finds the end tag of the raw text element tag at or after p.pos
// and returns the index where its content ends and the index after the tag.
func (p *parser) rawTextEnd(tag string) (end, next int) {
	s := p.src
	end, next = len(s), len(s)
	for i := p.pos; ; {
		k := strings.Index(s[i:], "</")
		if k < 0 {
			break
		}
		i += k
		j := i + 2 + len(tag)
		if j <= len(s) && strings.EqualFold(s[i+2:j], tag) &&
			(j == len(s) || ascii.IsSpace(s[j]) || s[j] == '/' || s[j] == '>') {
			end = i
			if e := strings.IndexByte(s[j:], '>'); e >= 0 {
				next = j + e + 1
			}
			break
		}
		i += 2
	}
	return end, next
}
