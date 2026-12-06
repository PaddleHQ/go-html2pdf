package layout

import (
	"strconv"
	"strings"

	"github.com/PaddleHQ/go-html2pdf/internal/ascii"
	"github.com/PaddleHQ/go-html2pdf/internal/bidi"
	"github.com/PaddleHQ/go-html2pdf/internal/dom"
	"github.com/PaddleHQ/go-html2pdf/internal/pdf"
)

// Logical structure for tagged PDF.
//
// With Config.Tagged, Layout maps the box tree, in document order, to a
// tree of Tags using the standard PDF structure types, and every content
// item (text, images, link areas, form fields) carries in Item.Tag the
// index of the Tag that owns it. Paint order and pagination move items
// around; the Tags keep document order, and the painter opens and closes
// marked-content sequences as the owner of consecutive items changes.
//
// Content inside an element is owned by a group Tag (pdf.StructGroup) among the
// element's kids, so that it keeps its place relative to the element's
// child elements: in <p>a <a href=x>b</a> c</p>, "a" and "c" belong to two
// groups before and after the Link. Groups are not written to the PDF;
// their content goes to the enclosing element.
//
// Items whose Tag is 0 or TagArtifact are artifacts: backgrounds, borders,
// rules, list bullets drawn as shapes, decorative images, content hidden
// with aria-hidden and table header rows repeated on continuation pages.

// TagArtifact is the Item.Tag of content marked as an artifact.
const TagArtifact int32 = -1

// Tag is a structure element. Result.Tags[0] is unused, so that a Tag
// index is never 0.
type Tag struct {
	Type   pdf.StructType // standard structure type such as P, H1, Table, Link, or a group
	Parent int32          // enclosing Tag, 0 for the top level
	// Alt is the alternate description: /Alt of a Figure, the /Contents
	// of a Link's annotations, the /TU of a Form field.
	Alt string
	// Lang is the element's lang attribute when it differs from its
	// parent's language. On a group it is the language of the root
	// element, which the caller compares with the document's.
	Lang             string
	Scope            pdf.TableScope // TH: ScopeNone when not derivable
	RowSpan, ColSpan int
}

// tagFlags carry the context of an element down the box tree.
type tagFlags struct {
	artifact bool   // inside aria-hidden="true" or a decorative image
	flat     bool   // inside role="img": no structure below its Figure
	layout   bool   // inside a role="presentation" table: no table structure
	code     bool   // inside Code
	lang     string // inherited language
}

type tagWalker struct {
	c    *ctx
	tags []Tag
	// group is the open content group of each Tag: the one text goes into
	// until a child element is added.
	group []int32
	// firstRow holds the TR Tags of the first row of their row group.
	firstRow map[int32]bool
}

// buildTags assigns the structure of the box tree; see the top of the file.
func (c *ctx) buildTags(root *Box) {
	w := &tagWalker{c: c, tags: []Tag{{}}, group: []int32{0}, firstRow: map[int32]bool{}}
	w.walk(root, nil, 0, "", tagFlags{})
	c.tags = w.tags
}

func (w *tagWalker) add(t Tag) int32 {
	w.tags = append(w.tags, t)
	w.group = append(w.group, 0)
	id := int32(len(w.tags) - 1)
	if t.Type != pdf.StructGroup {
		w.group[t.Parent] = 0 // content after this element starts a new group
	}
	return id
}

// content returns the group content directly inside Tag parent goes into.
func (w *tagWalker) content(parent int32) int32 {
	if g := w.group[parent]; g != 0 {
		return g
	}
	g := w.add(Tag{Parent: parent})
	w.group[parent] = g
	return g
}

func (w *tagWalker) typeOf(id int32) pdf.StructType { return w.tags[id].Type }

func (w *tagWalker) walk(b *Box, pb *Box, parent int32, ptype pdf.StructType, fl tagFlags) {
	if w.c.tick() {
		return
	}
	switch {
	case fl.artifact:
		b.tag = TagArtifact
	case fl.flat:
		b.tag = parent
	case b.Kind == KText:
		b.tag = parent
		if !ascii.IsAllSpace(b.Text) { // white space alone is never drawn
			b.tag = w.content(parent)
		}
	case b.Node == nil:
		b.tag = parent // anonymous and generated boxes
	default:
		parent, ptype = w.element(b, pb, parent, ptype, &fl)
	}
	for _, k := range b.Kids {
		w.walk(k, b, parent, ptype, fl)
	}
}

// element gives an element box its Tag (or none) and returns the Tag and
// type its children go under.
func (w *tagWalker) element(b, pb *Box, parent int32, ptype pdf.StructType, fl *tagFlags) (kidsTag int32, kidsType pdf.StructType) {
	if strings.EqualFold(tagAttr(b.Node, "aria-hidden"), "true") {
		fl.artifact = true
		b.tag = TagArtifact
		return parent, ptype
	}
	t := Tag{Parent: parent}
	w.roleType(b, pb, ptype, fl, &t)
	if fl.artifact {
		b.tag = TagArtifact
		return parent, ptype
	}
	if t.Type == pdf.StructCode {
		fl.code = true
	}
	applyLang(b, fl, &t)
	if t.Type == pdf.StructGroup && t.Lang == "" {
		b.tag = parent // no element of its own: its content goes to the parent's
		return parent, ptype
	}
	id := w.add(t)
	b.tag = id
	if t.Type == pdf.StructTR && pb != nil {
		w.markFirstRow(b, pb, id)
	}
	if t.Type == pdf.StructLI {
		// the marker is the Lbl, the content goes into the LBody
		if b.MarkerKind == markerText {
			b.lbl = w.add(Tag{Type: pdf.StructLbl, Parent: id})
		}
		body := w.add(Tag{Type: pdf.StructLBody, Parent: id})
		b.tag = body
		return body, pdf.StructLBody
	}
	return id, t.Type
}

// tagAttr returns the attribute k of n with surrounding space removed.
func tagAttr(n *dom.Node, k string) string { return strings.TrimSpace(n.Attr(k)) }

// roleType sets t.Type from the element's ARIA role, or else from its tag;
// it sets fl.artifact for a decorative image.
func (w *tagWalker) roleType(b, pb *Box, ptype pdf.StructType, fl *tagFlags, t *Tag) {
	n := b.Node
	role := ascii.ToLower(tagAttr(n, "role"))
	presentation := role == "presentation" || role == "none"
	tag := n.Tag
	switch {
	case presentation && (tag == elemImg || tag == elemSVG):
		fl.artifact = true
	case presentation:
		if tag == elemTable {
			fl.layout = true
		}
	case role == "heading":
		t.Type = headingTypes[headingLevel(tagAttr(n, "aria-level"))]
	case role == "img":
		t.Type, t.Alt = pdf.StructFigure, or(tagAttr(n, "aria-label"), tagAttr(n, "title"))
		fl.flat = true
	default:
		t.Type = w.standardType(b, pb, ptype, fl, t)
	}
}

// headingTypes are the structure types of the heading levels.
var headingTypes = [...]pdf.StructType{
	1: pdf.StructH1, 2: pdf.StructH2, 3: pdf.StructH3, 4: pdf.StructH4, 5: pdf.StructH5, 6: pdf.StructH6,
}

// headingLevel parses aria-level, defaulting to 2.
func headingLevel(v string) int {
	lvl, err := strconv.Atoi(v)
	if err != nil || lvl < 1 || lvl > 6 {
		return 2
	}
	return lvl
}

// applyLang records the element's lang attribute in t and fl when it
// changes the language, giving the element a Tag of its own if needed.
func applyLang(b *Box, fl *tagFlags, t *Tag) {
	lang := tagAttr(b.Node, "lang")
	if b.Node.Tag == elemHTML {
		t.Type, t.Lang = pdf.StructGroup, lang // the caller compares it with the document's
		fl.lang = lang
		return
	}
	if lang == "" || strings.EqualFold(lang, fl.lang) {
		return
	}
	t.Lang, fl.lang = lang, lang
	if t.Type == pdf.StructGroup {
		t.Type = pdf.StructDiv
		if b.inlineLevel() {
			t.Type = pdf.StructSpan
		}
	}
}

// markFirstRow records whether the row b, with Tag id, is the first row of
// its row group pb.
func (w *tagWalker) markFirstRow(b, pb *Box, id int32) {
	for _, k := range pb.Kids {
		if k.Node != nil && k.Node.Tag == "tr" {
			w.firstRow[id] = k == b
			break
		}
	}
}

func or(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// standardType returns the structure type of an element by its tag, or
// pdf.StructGroup for an element without one, and fills in its attributes.
func (w *tagWalker) standardType(b, pb *Box, ptype pdf.StructType, fl *tagFlags, t *Tag) pdf.StructType {
	n := b.Node
	if typ, ok := tagTypes[n.Tag]; ok {
		return typ
	}
	switch n.Tag {
	case "li":
		if ptype == pdf.StructL {
			return pdf.StructLI
		}
		return pdf.StructDiv
	case elemTable:
		fl.layout = false // a nested table has its own structure
		return pdf.StructTable
	case "thead", "tbody", "tfoot", "tr", "th", "td":
		return w.tablePartType(b, pb, fl, t)
	case elemA:
		return linkType(n, t)
	case elemImg, elemSVG:
		return imageType(b, fl, t)
	case "figure":
		t.Alt = tagAttr(n, "aria-label")
		return pdf.StructFigure
	}
	return contentType(b, fl, t)
}

// tagTypes holds the structure types of the elements whose type depends
// on nothing but their tag; pdf.StructGroup for an element without one.
var tagTypes = map[string]pdf.StructType{
	elemHTML: pdf.StructGroup, elemBody: pdf.StructGroup, elemBr: pdf.StructGroup, elemWbr: pdf.StructGroup,
	"h1": pdf.StructH1, "h2": pdf.StructH2, "h3": pdf.StructH3, "h4": pdf.StructH4, "h5": pdf.StructH5, "h6": pdf.StructH6,
	"p":  pdf.StructP,
	"ul": pdf.StructL, "ol": pdf.StructL, "menu": pdf.StructL, "dir": pdf.StructL,
	"caption": pdf.StructCaption, "figcaption": pdf.StructCaption,
	"blockquote": pdf.StructBlockQuote,
	"q":          pdf.StructQuote,
	"section":    pdf.StructSect,
	"article":    pdf.StructArt,
}

// contentType is standardType for code, form controls and other elements.
func contentType(b *Box, fl *tagFlags, t *Tag) pdf.StructType {
	n := b.Node
	switch n.Tag {
	case "pre", "code", "kbd", "samp":
		if fl.code {
			return pdf.StructGroup
		}
		return pdf.StructCode
	case elemInput, elemSelect, elemTextarea, elemButton:
		if b.Field != nil {
			t.Alt = or(or(tagAttr(n, "aria-label"), tagAttr(n, "title")), tagAttr(n, "name"))
			return pdf.StructForm
		}
		return pdf.StructGroup
	}
	if b.Kind == KBlock && !b.inlineLevel() {
		return pdf.StructDiv // nav, aside, header, footer, main, div and other blocks
	}
	return pdf.StructGroup
}

// tablePartType is standardType for a row group, row or cell.
func (w *tagWalker) tablePartType(b, pb *Box, fl *tagFlags, t *Tag) pdf.StructType {
	tag := b.Node.Tag
	if fl.layout {
		if tag == "th" || tag == "td" {
			return pdf.StructDiv
		}
		return pdf.StructGroup
	}
	if typ, ok := rowTypes[tag]; ok {
		return typ
	}
	return w.cellType(b, pb, t)
}

// tagSpans returns the RowSpan and ColSpan of a cell's Tag: zero for a
// cell spanning one row and column.
func tagSpans(rs, cs int) (rowSpan, colSpan int) {
	if rs == 1 && cs == 1 {
		return 0, 0
	}
	return rs, cs
}

// fixCellSpans gives the cells' Tags the spans the table grid settled on,
// as a rowspan past the last row is cut short there.
func (c *ctx) fixCellSpans() {
	for _, b := range c.cellTags {
		if b.spans != [2]int{} && b.tag > 0 && int(b.tag) < len(c.tags) {
			c.tags[b.tag].RowSpan, c.tags[b.tag].ColSpan = tagSpans(b.spans[0], b.spans[1])
		}
	}
}

// rowTypes holds the structure types of row groups and rows.
var rowTypes = map[string]pdf.StructType{"thead": pdf.StructTHead, "tbody": pdf.StructTBody, "tfoot": pdf.StructTFoot, "tr": pdf.StructTR}

// cellType is standardType for a table cell outside a layout table.
func (w *tagWalker) cellType(b, pb *Box, t *Tag) pdf.StructType {
	tag := b.Node.Tag
	t.RowSpan, t.ColSpan = tagSpans(span(b, "rowspan", maxRowspan), span(b, "colspan", maxColspan))
	w.c.cellTags = append(w.c.cellTags, b)
	if tag == "td" {
		return pdf.StructTD
	}
	switch ascii.ToLower(tagAttr(b.Node, "scope")) {
	case "col", "colgroup":
		t.Scope = pdf.ScopeColumn
	case "row", "rowgroup":
		t.Scope = pdf.ScopeRow
	default:
		t.Scope = w.thScope(b, pb, t.Parent)
	}
	return pdf.StructTH
}

// linkType is standardType for an <a> element.
func linkType(n *dom.Node, t *Tag) pdf.StructType {
	if !n.HasAttr("href") {
		return pdf.StructGroup
	}
	t.Alt = or(tagAttr(n, "aria-label"), tagAttr(n, "title"))
	if t.Alt == "" {
		t.Alt = linkText(n.Text())
	}
	if img := n.Find(elemImg); t.Alt == "" && img != nil {
		t.Alt = linkText(img.Attr("alt"))
	}
	if t.Alt == "" {
		t.Alt = linkText(tagAttr(n, "href")) // a screen reader would read the URL
	}
	return pdf.StructLink
}

// imageType is standardType for an <img> or <svg> element.
func imageType(b *Box, fl *tagFlags, t *Tag) pdf.StructType {
	if b.Kind != KImage {
		return pdf.StructGroup // a broken image shows its alt text, or nothing
	}
	n := b.Node
	if n.Tag == elemImg && n.HasAttr("alt") && tagAttr(n, "alt") == "" {
		fl.artifact = true // decorative
		return pdf.StructGroup
	}
	t.Alt = or(or(tagAttr(n, "alt"), tagAttr(n, "aria-label")), tagAttr(n, "title"))
	if t.Alt == "" && n.Tag == elemSVG {
		if title := n.Find("title"); title != nil {
			t.Alt = linkText(title.Text())
		}
	}
	return pdf.StructFigure
}

// thScope derives the scope of a header cell without a scope attribute:
// Column in a THead or in a first row made of header cells only, Row when
// it starts a row.
func (w *tagWalker) thScope(b, row *Box, tr int32) pdf.TableScope {
	if w.typeOf(tr) != pdf.StructTR || row == nil {
		return pdf.ScopeNone
	}
	if w.typeOf(w.tags[tr].Parent) == pdf.StructTHead {
		return pdf.ScopeColumn
	}
	allTH, firstTH := rowHeaders(b, row)
	switch {
	case allTH && w.firstRow[tr]:
		return pdf.ScopeColumn
	case firstTH:
		return pdf.ScopeRow
	}
	return pdf.ScopeNone
}

// rowHeaders reports whether all the cells of row are header cells, and
// whether b is its first cell.
func rowHeaders(b, row *Box) (allTH, firstTH bool) {
	allTH, first := true, true
	for _, k := range row.Kids {
		if k.Node == nil || k.Kind == KText {
			continue
		}
		if first {
			firstTH, first = k == b, false
		}
		if k.Node.Tag != "th" {
			allTH = false
		}
	}
	return allTH, firstTH
}

// linkText is the text of an element as an alternate description:
// white space collapsed, at most 200 bytes.
func linkText(s string) string {
	if len(s) > 4096 {
		s = s[:4096]
	}
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 200 {
		cut := 200
		for cut > 0 && s[cut]&0xC0 == 0x80 {
			cut--
		}
		s = s[:cut] + "…"
	}
	return s
}

// markArtifacts marks the items emitted since from as artifacts (a repeated
// table header).
func (c *ctx) markArtifacts(from int) {
	if !c.cfg.Tagged {
		return
	}
	for i := from; i < len(c.items); i++ {
		c.items[i].Tag = TagArtifact
	}
}

// ---- painting ----

// markState is the marked-content sequence the painter has open.
type markState struct {
	open   bool
	elem   *pdf.StructElem // nil for an artifact
	actual bool            // the sequence carries /ActualText
}

// mark opens the marked-content sequence an item belongs in, closing the
// current one when it differs. Clips close it: a sequence must not
// straddle q/Q.
func (p *Painter) mark(it *Item) {
	if it.Kind == IClipPush || it.Kind == IClipPop {
		p.endMark()
		return
	}
	e, drawn := p.markElem(it)
	if !drawn {
		return
	}
	actual := actualText(it, e)
	if p.mk.open && p.mk.elem == e && !p.mk.actual && actual == "" {
		return
	}
	p.endMark()
	p.beginMark(it, e, actual)
}

// actualText returns the /ActualText of a tagged item: the logical order
// of right-to-left text, which is stored in visual order.
func actualText(it *Item, e *pdf.StructElem) string {
	if e != nil && it.Kind == IText && it.RTL {
		return logicalText(it.Text)
	}
	return ""
}

// markElem returns the structure element an item is drawn under (nil for
// an artifact), and false if the item draws nothing.
func (p *Painter) markElem(it *Item) (*pdf.StructElem, bool) {
	switch it.Kind {
	case IText:
		if it.Color.A <= 0 || it.Text == "" {
			return nil, false
		}
		return p.Struct(it.Tag), true
	case IImage:
		if it.W <= 0 || it.H <= 0 {
			return nil, false
		}
		return p.Struct(it.Tag), true
	default:
		return nil, artifactDrawn(it)
	}
}

// artifactDrawn reports whether an item other than text or an image draws
// anything.
func artifactDrawn(it *Item) bool {
	switch it.Kind {
	case IRect:
		if it.Color.A <= 0 && it.Deco == nil {
			return false
		}
		return true
	case IEllipse, ICheck:
		return true
	default:
		return false // not drawn
	}
}

// beginMark opens the marked-content sequence for e, or an artifact when
// e is nil.
func (p *Painter) beginMark(it *Item, e *pdf.StructElem, actual string) {
	if e == nil {
		p.Page.BeginArtifact(pdf.ArtifactPlain)
	} else {
		p.Page.BeginTagged(e, actual)
		if it.Kind == IImage {
			p.Page.TagBBox(e, it.X, it.Y, it.W, it.H)
		}
	}
	p.mk = markState{open: true, elem: e, actual: actual != ""}
}

func (p *Painter) endMark() {
	if p.mk.open {
		p.Page.EndMarked()
		p.mk = markState{}
	}
}

// logicalText undoes the reversal and mirroring of right-to-left text
// stored in visual order (see visualText).
func logicalText(s string) string {
	rs := []rune(s)
	for i, j := 0, len(rs)-1; i < j; i, j = i+1, j-1 {
		rs[i], rs[j] = rs[j], rs[i]
	}
	for i, r := range rs {
		rs[i] = bidi.Mirror(r)
	}
	return string(rs)
}
