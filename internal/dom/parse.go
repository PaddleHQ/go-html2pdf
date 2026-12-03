package dom

import (
	"html"
	"maps"
	"slices"
	"strings"
)

const (
	// maxDepth caps element nesting: deeper elements become siblings rather
	// than descendants, which bounds both parser scans and later recursion.
	maxDepth = 512
	// maxReopen bounds how many mis-nested formatting elements are reopened
	// after an end tag, keeping pathological input linear.
	maxReopen = 8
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

func set(names string) map[string]bool {
	m := map[string]bool{}
	for n := range strings.FieldsSeq(names) {
		m[n] = true
	}
	return m
}

var (
	voidTags = set("area base basefont bgsound br col embed frame hr img input keygen link meta param source track wbr")
	// Raw text: content is kept verbatim up to the matching end tag.
	rawTags = set("script style xmp iframe noembed noframes")
	// Escapable raw text: no tags, but entities are decoded.
	rcdataTags = set("textarea title")
	headTags   = set("title meta link style base script basefont bgsound")
	// Start tags that implicitly close an open <p>.
	closesP = set("address article aside blockquote center details dialog dir div dl fieldset figcaption figure " +
		"footer form header hgroup hr listing main menu nav ol p plaintext pre search section summary table ul xmp")
	headings   = set("h1 h2 h3 h4 h5 h6")
	formatting = set("a b big code em font i nobr s small strike strong tt u")
	// "Special" elements per the HTML standard; they stop generic end-tag
	// matching and implied list item closing.
	special = set("address applet area article aside base basefont bgsound blockquote body br button caption center " +
		"col colgroup dd details dir div dl dt embed fieldset figcaption figure footer form frame frameset " +
		"h1 h2 h3 h4 h5 h6 head header hgroup hr html iframe img input keygen li link listing main marquee " +
		"menu meta nav noembed noframes noscript object ol p param plaintext pre script search section select " +
		"source style summary table tbody td template textarea tfoot th thead title tr track ul wbr xmp")
	scopeStop     = set("applet caption html table td th marquee object template")
	tableParts    = set("caption col colgroup tbody td tfoot th thead tr")
	tableSections = set("thead tbody tfoot")
	// Elements that may not directly contain text or arbitrary elements;
	// such content is foster-parented in front of the table.
	tableContainers = set("table thead tbody tfoot tr colgroup")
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
		doc:  &Node{Type: DocumentNode},
		html: NewElement(tagHTML),
		head: NewElement(tagHead),
		body: NewElement(tagBody),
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
	stack                 []*Node // open elements below body (or foster-parented)
	inBody                bool    // false until the first body content is seen
	skipLF                bool    // drop a newline directly after <pre>

	// Text appended to an existing text node is buffered here so that many
	// small chunks do not cause quadratic string concatenation.
	merging *Node
	buf     strings.Builder
}

func isLetter(c byte) bool { return c|0x20 >= 'a' && c|0x20 <= 'z' }

// markupAt reports whether the '<' at index i starts a tag, comment or
// declaration (as opposed to being literal text).
func (p *parser) markupAt(i int) bool {
	if i+1 >= len(p.src) {
		return false
	}
	switch c := p.src[i+1]; {
	case isLetter(c), c == '!', c == '?':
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
	case strings.HasPrefix(rest, "<![CDATA["):
		p.markupCDATA(rest)
	case rest[1] == '!' || rest[1] == '?':
		// Doctype, processing instruction or bogus comment: dropped.
		p.skipPast('>')
	case rest[1] == '/':
		p.markupEndTag(rest)
	default:
		p.pos++
		if name, attrs, selfClosing, ok := p.parseTag(); ok {
			p.startTag(name, attrs, selfClosing)
		}
	}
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
		if e := strings.Index(body, "-->"); e >= 0 {
			p.pos += 4 + e + 3
			body = body[:e]
		} else {
			p.pos = len(p.src)
		}
	}
	p.comment(body)
}

// markupCDATA consumes the CDATA section that starts rest as text.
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
	if !isLetter(rest[2]) {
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
	name = strings.ToLower(s[start:i])
	attrs = map[string]string{}
	for {
		i = skipSeparators(s, i)
		if i >= len(s) {
			p.pos = i
			return name, attrs, false, false
		}
		if s[i] == '>' {
			p.pos = i + 1
			return name, attrs, s[i-1] == '/', true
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
	for i < len(s) && !isSpace(s[i]) && s[i] != '/' && s[i] != '>' {
		i++
	}
	return i
}

// skipSeparators skips the white space and slashes between attributes.
func skipSeparators(s string, i int) int {
	for i < len(s) && (isSpace(s[i]) || s[i] == '/') {
		i++
	}
	return i
}

// skipSpace skips white space.
func skipSpace(s string, i int) int {
	for i < len(s) && isSpace(s[i]) {
		i++
	}
	return i
}

// attrNameEnd returns the index of the end of the attribute name starting at
// s[i]. The first character is always part of the name, even '='.
func attrNameEnd(s string, i int) int {
	i++
	for i < len(s) && !isSpace(s[i]) && s[i] != '/' && s[i] != '>' && s[i] != '=' {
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
	name = strings.ToLower(s[ns:i])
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
	for i < len(s) && !isSpace(s[i]) && s[i] != '>' {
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
	for j < len(s) && (isLetter(s[j]) || s[j] >= '0' && s[j] <= '9' || (j == 1 && s[j] == '#')) {
		j++
	}
	return j
}

func isAllSpace(s string) bool {
	for i := 0; i < len(s); i++ {
		if !isSpace(s[i]) {
			return false
		}
	}
	return true
}

func (p *parser) top() *Node {
	if len(p.stack) == 0 {
		return p.body
	}
	return p.stack[len(p.stack)-1]
}

func (p *parser) flushText() {
	if p.merging != nil {
		p.merging.Data = p.buf.String()
		p.merging = nil
		p.buf.Reset()
	}
}

// addText inserts text into parent before ref (nil appends), merging with an
// adjacent preceding text node.
func (p *parser) addText(parent, ref *Node, s string) {
	prev := parent.LastChild
	if ref != nil {
		prev = ref.PrevSibling
	}
	if prev != nil && prev.Type == TextNode {
		if p.merging != prev {
			p.flushText()
			p.merging = prev
			p.buf.WriteString(prev.Data)
		}
		p.buf.WriteString(s)
		return
	}
	parent.InsertBefore(NewText(s), ref)
}

// fosterTarget returns the table in front of which misplaced table content
// must be inserted, or nil when the current node accepts content directly.
func (p *parser) fosterTarget() *Node {
	if len(p.stack) == 0 || !tableContainers[p.top().Tag] {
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
	space := isAllSpace(s)
	if !p.inBody {
		if space {
			return
		}
		p.inBody = true
	}
	if !space {
		if t := p.fosterTarget(); t != nil {
			p.addText(t.Parent, t, s)
			return
		}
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
	if !tableParts[n.Tag] && n.Tag != "script" && n.Tag != "style" && n.Tag != "template" &&
		(n.Tag != "input" || !strings.EqualFold(n.Attrs["type"], "hidden")) {
		if t := p.fosterTarget(); t != nil {
			t.Parent.InsertBefore(n, t)
			return
		}
	}
	p.top().AppendChild(n)
}

func (p *parser) push(n *Node) { p.stack = append(p.stack, n) }

// open inserts an implied element and pushes it.
func (p *parser) open(tag string) {
	n := NewElement(tag)
	p.top().AppendChild(n)
	p.push(n)
}

func (p *parser) tableIndex() int {
	for i, v := range slices.Backward(p.stack) {
		if v.Tag == tagTable {
			return i
		}
	}
	return -1
}

// findInScope returns the stack index of the nearest open element with the
// given tag, or -1 if a scope boundary (or one of extraStop) intervenes.
func (p *parser) findInScope(tag string, extraStop ...string) int {
	for i, v := range slices.Backward(p.stack) {
		t := v.Tag
		if t == tag {
			return i
		}
		if scopeStop[t] {
			return -1
		}
		if slices.Contains(extraStop, t) {
			return -1
		}
	}
	return -1
}

// closeInScope pops through the nearest open element with the given tag.
func (p *parser) closeInScope(tag string, extraStop ...string) bool {
	i := p.findInScope(tag, extraStop...)
	if i < 0 {
		return false
	}
	p.stack = p.stack[:i]
	return true
}

func (p *parser) closeP() { p.closeInScope("p", "button") }

// closeListItem closes an open li (or dd/dt) when a new one starts.
func (p *parser) closeListItem(a, b string) {
	for i, v := range slices.Backward(p.stack) {
		t := v.Tag
		if t == a || t == b {
			p.stack = p.stack[:i]
			return
		}
		if special[t] && t != "address" && t != "div" && t != "p" {
			return
		}
	}
}

// inForeign reports whether the insertion point is inside SVG or MathML
// content, where self-closing syntax is honored and HTML's implied-tag
// rules do not apply.
func (p *parser) inForeign() bool {
	for _, v := range slices.Backward(p.stack) {
		switch v.Tag {
		case "svg", "math":
			return true
		case "foreignobject", "annotation-xml":
			return false
		}
	}
	return false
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
		p.stack = p.stack[:ti+1]
	case "col":
		if p.tagAt(ti+1) == tagColgroup {
			p.stack = p.stack[:ti+2]
		} else {
			p.stack = p.stack[:ti+1]
			p.open(tagColgroup)
		}
	case "tr":
		if tableSections[p.tagAt(ti+1)] {
			p.stack = p.stack[:ti+2]
		} else {
			p.stack = p.stack[:ti+1]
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
	case tableSections[p.tagAt(ti+1)] && p.tagAt(ti+2) == "tr":
		p.stack = p.stack[:ti+3]
	case tableSections[p.tagAt(ti+1)]:
		p.stack = p.stack[:ti+2]
		p.open("tr")
	default:
		p.stack = p.stack[:ti+1]
		p.open("tbody")
		p.open("tr")
	}
}

func (p *parser) startTag(name string, attrs map[string]string, selfClosing bool) {
	p.skipLF = false
	if name == "image" {
		name = "img"
	}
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

	foreign := p.inForeign()
	structural := false
	if !foreign {
		var ok bool
		if structural, ok = p.closeImplied(name); !ok {
			return
		}
	}

	p.insert(el)
	// Table structure is always pushed so that row/cell bookkeeping stays
	// consistent; it can exceed maxDepth by at most a few levels.
	if p.opens(el, selfClosing, foreign) && (structural || len(p.stack) < maxDepth) {
		p.push(el)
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
	case headTags[name]:
		p.head.AppendChild(el)
		if rawTags[name] || rcdataTags[name] {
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
	case "a", "button", "nobr":
		p.closeInScope(name)
	case tagTable:
		p.closeOuterTable()
		p.closeP()
	default:
		if closesP[name] {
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
	if len(p.stack) > 0 && headings[p.top().Tag] {
		p.stack = p.stack[:len(p.stack)-1]
	}
}

// popIfTop closes the current element if it has the given tag.
func (p *parser) popIfTop(tag string) {
	if p.top().Tag == tag {
		p.stack = p.stack[:len(p.stack)-1]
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
	for _, n := range p.stack[ti+1:] {
		if n.Tag == "td" || n.Tag == "th" || n.Tag == tagCaption {
			return
		}
	}
	p.stack = p.stack[:ti]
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
	case voidTags[name]:
		return false
	case selfClosesForeign(name, selfClosing, foreign):
		return false
	case foreign:
	case rawTags[name] || rcdataTags[name]:
		p.rawText(el)
		return false
	case name == "pre" || name == "listing":
		p.skipLF = true
	}
	return true
}

func (p *parser) endTag(name string) {
	p.skipLF = false
	if p.endTagRoot(name) || !p.inBody {
		return
	}
	switch {
	case name == tagTable:
		p.closeTable()
	case tableParts[name]:
		p.closeTablePart(name)
	case headings[name]:
		p.closeHeading()
	case formatting[name]:
		p.closeFormatting(name)
	case name == "li":
		p.closeInScope(name, "ol", "ul")
	case special[name]:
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
		p.stack = p.stack[:ti]
	}
}

// closeTablePart closes the open table part with the given tag, if it is
// inside the innermost table.
func (p *parser) closeTablePart(name string) {
	for i := len(p.stack) - 1; i >= 0 && p.stack[i].Tag != tagTable; i-- {
		if p.stack[i].Tag == name {
			p.stack = p.stack[:i]
			return
		}
	}
}

// closeHeading closes the nearest open heading, whatever its level.
func (p *parser) closeHeading() {
	for i := len(p.stack) - 1; i >= 0 && !scopeStop[p.stack[i].Tag]; i-- {
		if headings[p.stack[i].Tag] {
			p.stack = p.stack[:i]
			return
		}
	}
}

// closeGeneric closes the nearest open element with the given tag, unless a
// special element intervenes.
func (p *parser) closeGeneric(name string) {
	for i, v := range slices.Backward(p.stack) {
		if v.Tag == name {
			p.stack = p.stack[:i]
			return
		}
		if special[v.Tag] {
			return
		}
	}
}

// closeFormatting closes a formatting element. When only other formatting
// elements were open inside it (<b><i>x</b>y</i>), those are reopened so the
// remaining content keeps its styling.
func (p *parser) closeFormatting(name string) {
	i := p.findInScope(name)
	if i < 0 {
		return
	}
	var reopen []*Node
	if above := p.stack[i+1:]; len(above) <= maxReopen {
		reopen = append(reopen, above...)
		for _, n := range above {
			if !formatting[n.Tag] {
				reopen = nil
				break
			}
		}
	}
	p.stack = p.stack[:i]
	for _, n := range reopen {
		c := NewElement(n.Tag)
		maps.Copy(c.Attrs, n.Attrs)
		p.insert(c)
		p.push(c)
	}
}

// rawText consumes everything up to the element's end tag as a single text
// child.
func (p *parser) rawText(el *Node) {
	end, next := p.rawTextEnd(el.Tag)
	content := p.src[p.pos:end]
	p.pos = next
	if rcdataTags[el.Tag] {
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
			(j == len(s) || isSpace(s[j]) || s[j] == '/' || s[j] == '>') {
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
