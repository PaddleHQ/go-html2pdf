package pdf

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Tagged PDF: the logical structure tree (ISO 32000-1 14.7, 14.8). Marked
// content ties page content to elements by MCID; the ParentTree maps back.

// StructElem is an element of the structure tree. An element of type "" is a
// transparent group: it is not written and its kids take its place.
type StructElem struct {
	typ    string
	group  bool // a transparent group (typ is "")
	parent *StructElem
	kids   []structKid
	alt    string
	lang   string
	attrs  string // entries of the /A attribute dictionary, after /O
	owner  string // its attribute owner (/O)
	bbox   *[4]float64
	id     int
	live   bool // has content in its subtree, or must be kept
}

type kidKind uint8

const (
	kidElem   kidKind = iota // a child element
	kidMarked                // marked content of a page
	kidLink                  // a link annotation
	kidField                 // a form field widget
)

// structKid is one entry of an element's /K, of the kind in kind.
type structKid struct {
	kind  kidKind
	elem  *StructElem // kidElem
	page  *Page       // kidMarked, kidLink, kidField
	mcid  int         // kidMarked
	link  int         // kidLink: index into page.links
	field *field      // kidField
}

func elemKid(e *StructElem) structKid { return structKid{kind: kidElem, elem: e} }

func markedKid(p *Page, mcid int) structKid { return structKid{kind: kidMarked, page: p, mcid: mcid} }

func linkKid(p *Page, i int) structKid { return structKid{kind: kidLink, page: p, link: i} }

func fieldKid(p *Page, f *field) structKid { return structKid{kind: kidField, page: p, field: f} }

// written reports whether the kid is part of the written tree: live
// elements, marked content and the annotations still tied to an element
// (links that are not written are detached).
func (k structKid) written() bool {
	switch k.kind {
	case kidElem:
		return k.elem.live
	case kidLink:
		return k.page.links[k.link].elem != nil
	case kidField:
		return k.field.elem != nil
	case kidMarked:
		return true
	}
	return false
}

// tagState holds the structure tree of a Document.
type tagState struct {
	on      bool
	root    *StructElem // the /Document element
	rootID  int         // the StructTreeRoot
	treeID  int         // the ParentTree
	nextKey int
	nums    []string // ParentTree entries: key, value, key, value, …
}

// ErrTaggedAfterPages is returned by SetTagged when it would change the
// setting after a page was added.
var ErrTaggedAfterPages = errors.New("pdf: SetTagged after AddPage")

// SetTagged turns tagged PDF output on: a structure tree with a /Document
// root, marked content and the MarkInfo, ParentTree and per-page entries
// that go with it. It must be called before the first AddPage.
func (d *Document) SetTagged(on bool) error {
	if len(d.pages) > 0 && on != d.tags.on {
		return ErrTaggedAfterPages
	}
	d.tags.on = on
	if on && d.tags.root == nil {
		d.tags.root = &StructElem{typ: "Document", live: true}
	}
	return nil
}

// Tagged reports whether tagged output is on.
func (d *Document) Tagged() bool { return d.tags.on }

// AddStructElem appends a structure element of the given standard type to
// parent's kids; a nil parent means the /Document root. An empty type makes
// a transparent group (see StructElem). It returns nil when tagging is off.
func (d *Document) AddStructElem(parent *StructElem, typ string) *StructElem {
	if !d.tags.on {
		return nil
	}
	if parent == nil {
		parent = d.tags.root
	}
	e := &StructElem{typ: typ, group: typ == "", parent: parent}
	parent.kids = append(parent.kids, elemKid(e))
	return e
}

// Type returns the element's structure type ("" for a group).
func (e *StructElem) Type() string { return e.typ }

// SetAlt sets the alternate description (/Alt) of the element.
func (e *StructElem) SetAlt(s string) { e.alt = s }

// SetLang sets the natural language (/Lang) of the element's content.
func (e *StructElem) SetLang(s string) { e.lang = s }

// SetTableAttrs sets the Table attributes of a table cell: Scope (Row,
// Column or Both; "" for none) and the row and column spans (1 for none).
func (e *StructElem) SetTableAttrs(scope string, rowSpan, colSpan int) {
	var b strings.Builder
	if scope == "Row" || scope == "Column" || scope == "Both" {
		b.WriteString(" /Scope /" + scope)
	}
	if rowSpan > 1 {
		b.WriteString(" /RowSpan " + strconv.Itoa(rowSpan))
	}
	if colSpan > 1 {
		b.WriteString(" /ColSpan " + strconv.Itoa(colSpan))
	}
	if b.Len() > 0 {
		e.owner, e.attrs = "Table", b.String()
	}
}

// real returns the element itself or, for a group, its nearest ancestor
// that is not one.
func (e *StructElem) real() *StructElem {
	for e.group && e.parent != nil {
		e = e.parent
	}
	return e
}

func (e *StructElem) markLive() {
	for ; e != nil && !e.live; e = e.parent {
		e.live = true
	}
}

// BeginTagged starts a marked-content sequence of content belonging to
// element e, with a new MCID on this page. actualText, if not empty, is the
// replacement text of the sequence (/ActualText), used for text drawn in
// an order other than its logical one. Every BeginTagged and BeginArtifact
// needs a matching EndMarked; a sequence may contain whole text objects
// and q/Q pairs but must not straddle them, so it closes an open text
// object. It does nothing when tagging is off.
func (p *Page) BeginTagged(e *StructElem, actualText string) {
	if !p.doc.tags.on || e == nil {
		return
	}
	owner := e.real()
	mcid := len(p.mcids)
	p.mcids = append(p.mcids, owner)
	e.kids = append(e.kids, markedKid(p, mcid))
	e.markLive()
	s := name(owner.typ) + " << /MCID " + strconv.Itoa(mcid)
	if actualText != "" {
		s += " /ActualText " + textString(actualText) // in a content stream, which is encrypted whole
	}
	p.marked++
	p.op(s + " >> BDC")
}

// BeginArtifact starts a marked-content sequence of artifacts: content that
// is not part of the logical structure. subtype "Header" or "Footer" makes
// it a pagination artifact of that kind. It does nothing when tagging is
// off.
func (p *Page) BeginArtifact(subtype string) {
	if !p.doc.tags.on {
		return
	}
	p.marked++
	if subtype == "Header" || subtype == "Footer" {
		p.op("/Artifact << /Type /Pagination /Subtype /" + subtype + " >> BDC")
		return
	}
	p.op("/Artifact BMC")
}

// EndMarked ends the innermost marked-content sequence. Unbalanced calls are
// ignored.
func (p *Page) EndMarked() {
	if p.marked == 0 {
		return
	}
	p.marked--
	p.op("EMC")
}

// TagBBox records a rectangle, subject to the current transformation, as
// the bounding box (/BBox) of a Figure element, unless it has one already.
func (p *Page) TagBBox(e *StructElem, x, y, w, h float64) {
	if e == nil || !p.doc.tags.on {
		return
	}
	e = e.real()
	if e.typ != "Figure" || e.bbox != nil {
		return
	}
	r := p.rect(x, y, w, h)
	e.bbox = &r
}

// SetAnnotTag ties the link annotations and form fields added to the page
// from now on to element e, until it is called with nil. contents is their
// alternate description (/Contents of a link, /TU of a field).
func (p *Page) SetAnnotTag(e *StructElem, contents string) {
	if !p.doc.tags.on {
		e = nil
	}
	p.annotElem, p.annotText = e, contents
}

// tagAnnot ties the annotation just added (link index i, or field f) to the
// element set by SetAnnotTag.
func (p *Page) tagAnnot(i int, f *field) {
	e := p.annotElem
	if e == nil {
		return
	}
	if f != nil {
		e.kids = append(e.kids, fieldKid(p, f))
		f.elem, f.contents = e, p.annotText
		return
	}
	e.kids = append(e.kids, linkKid(p, i))
	p.links[i].elem, p.links[i].contents = e, p.annotText
}

// prepareStructure readies the structure tree for writing once page ids
// are allocated: it drops elements without content, numbers the elements
// and assigns the ParentTree keys of pages and annotations.
func (d *Document) prepareStructure(w *pdfWriter) {
	if !d.tags.on {
		return
	}
	t := &d.tags
	d.untagUnwrittenLinks()
	markLiveContent(t.root)
	keepTable(t.root, false)
	t.rootID = w.alloc()
	t.treeID = w.alloc()
	numberElems(w, t.root)
	for _, p := range d.pages {
		if len(p.mcids) > 0 {
			p.structKey = t.pageKey(p)
		}
	}
	for _, p := range d.pages {
		for i := range p.links {
			if l := &p.links[i]; l.elem != nil {
				l.structKey = t.annotKey(l.elem)
			}
		}
	}
	for _, f := range d.fields {
		if f.elem != nil {
			f.structKey = t.annotKey(f.elem)
		}
	}
}

// untagUnwrittenLinks detaches from the structure tree the links that will
// not be written: they are not structure content.
func (d *Document) untagUnwrittenLinks() {
	for _, p := range d.pages {
		for i := range p.links {
			if l := &p.links[i]; l.dangling(len(d.pages)) {
				l.elem = nil
			}
		}
	}
}

// markLiveContent marks live the elements of the subtree of e that hold
// annotations, and their ancestors.
func markLiveContent(e *StructElem) {
	for _, k := range e.kids {
		switch k.kind {
		case kidElem:
			markLiveContent(k.elem)
		case kidLink, kidField:
			if k.written() {
				e.markLive()
			}
		case kidMarked:
		}
	}
}

// numberElems allocates object numbers to the live elements of the subtree
// of e, depth first, skipping the untyped grouping elements.
func numberElems(w *pdfWriter, e *StructElem) {
	if !e.group {
		e.id = w.alloc()
	}
	for _, k := range e.kids {
		if k.kind == kidElem && k.elem.live {
			numberElems(w, k.elem)
		}
	}
}

// pageKey adds the ParentTree entry of page p, the array of the elements
// of its marked content, and returns its key.
func (t *tagState) pageKey(p *Page) int {
	key := t.nextKey
	t.nextKey++
	var b strings.Builder
	b.WriteByte('[')
	for i, e := range p.mcids {
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(ref(e.id))
	}
	b.WriteByte(']')
	t.nums = append(t.nums, strconv.Itoa(key), b.String())
	return key
}

// annotKey adds the ParentTree entry of an annotation in element e and
// returns its key.
func (t *tagState) annotKey(e *StructElem) int {
	key := t.nextKey
	t.nextKey++
	t.nums = append(t.nums, strconv.Itoa(key), ref(e.real().id))
	return key
}

// tableParts are the elements kept, even without content, inside a table
// that has content, so that its rows and columns stay intact.
var tableParts = map[string]bool{"THead": true, "TBody": true, "TFoot": true, "TR": true, "TH": true, "TD": true}

func keepTable(e *StructElem, inTable bool) {
	if inTable && tableParts[e.typ] {
		e.live = true
	}
	if !e.live {
		return
	}
	in := e.typ == "Table" || (inTable && (tableParts[e.typ] || e.group))
	for _, k := range e.kids {
		if k.kind == kidElem {
			keepTable(k.elem, in)
		}
	}
}

// pageStructEntries returns the page dictionary entries of a tagged page.
func (p *Page) pageStructEntries() string {
	if !p.doc.tags.on {
		return ""
	}
	s := " /Tabs /S"
	if len(p.mcids) > 0 {
		s += " /StructParents " + strconv.Itoa(p.structKey)
	}
	return s
}

// annotStructEntries returns the entries tying a link annotation to the
// structure tree.
func (l *link) annotStructEntries(o *objBuf) string {
	if l.elem == nil {
		return ""
	}
	s := " /StructParent " + strconv.Itoa(l.structKey)
	if c := metaText(l.contents); c != "" {
		s += " /Contents " + o.text(c)
	}
	return s
}

// fieldStructEntries returns the entries tying a widget to the structure
// tree.
func (f *field) fieldStructEntries(o *objBuf) string {
	if f.elem == nil {
		return ""
	}
	s := " /StructParent " + strconv.Itoa(f.structKey)
	if c := metaText(f.contents); c != "" {
		s += " /TU " + o.text(c)
	}
	return s
}

// writeStructure writes the structure tree and returns the catalog entries
// for it, each preceded by a space.
func (d *Document) writeStructure(w *pdfWriter) string {
	if !d.tags.on {
		return ""
	}
	t := &d.tags
	root := &StructElem{id: t.rootID}
	writeElem(w, t.root, root)
	w.object(t.treeID, "<< /Nums ["+strings.Join(t.nums, " ")+"] >>")
	w.object(t.rootID, fmt.Sprintf("<< /Type /StructTreeRoot /K %s /ParentTree %s /ParentTreeNextKey %d >>",
		ref(t.root.id), ref(t.treeID), t.nextKey))
	return " /StructTreeRoot " + ref(t.rootID) + " /MarkInfo << /Marked true >>"
}

// writeElem writes structure element e, whose parent is parent, and then
// its descendants, depth first.
func writeElem(w *pdfWriter, e, parent *StructElem) {
	kids := writtenKids(nil, e)
	var b strings.Builder
	fmt.Fprintf(&b, "<< /S %s /P %s", name(e.typ), ref(parent.id))
	pg := firstMarkedPage(kids) // the element's /Pg
	if pg != nil {
		b.WriteString(" /Pg " + ref(pg.id))
	}
	b.WriteString(" /K [")
	for i, k := range kids {
		if i > 0 {
			b.WriteByte(' ')
		}
		writeKid(&b, k, pg)
	}
	b.WriteByte(']')
	w.objectWith(e.id, func(o *objBuf) string { return b.String() + e.optionalEntries(o) + " >>" })
	for _, k := range kids {
		if k.kind == kidElem {
			writeElem(w, k.elem, e)
		}
	}
}

// firstMarkedPage returns the page of the first marked content in kids, or
// nil if there is none.
func firstMarkedPage(kids []structKid) *Page {
	for _, k := range kids {
		if k.kind == kidMarked {
			return k.page
		}
	}
	return nil
}

// optionalEntries returns the attribute, /Alt and /Lang entries of e, each
// preceded by a space.
func (e *StructElem) optionalEntries(o *objBuf) string {
	var s string
	if e.attrs != "" || e.bbox != nil {
		if e.bbox != nil {
			e.owner, e.attrs = "Layout", " /BBox "+rectString(*e.bbox)
		}
		s += " /A << /O /" + e.owner + e.attrs + " >>"
	}
	if a := metaText(e.alt); a != "" {
		s += " /Alt " + o.text(a)
	}
	if l := metaText(e.lang); l != "" {
		s += " /Lang " + o.text(l)
	}
	return s
}

// writtenKids appends to kids the children of e that are written: live
// elements, with the children of groups in their place, marked content and
// the annotations that are written.
func writtenKids(kids []structKid, e *StructElem) []structKid {
	for _, k := range e.kids {
		switch {
		case !k.written():
		case k.kind == kidElem && k.elem.group:
			kids = writtenKids(kids, k.elem)
		default:
			kids = append(kids, k)
		}
	}
	return kids
}

// writeKid writes the /K array entry of kid k of an element whose /Pg is
// pg.
func writeKid(b *strings.Builder, k structKid, pg *Page) {
	switch k.kind {
	case kidElem:
		b.WriteString(ref(k.elem.id))
	case kidField:
		fmt.Fprintf(b, "<< /Type /OBJR /Obj %s /Pg %s >>", ref(k.field.id), ref(k.page.id))
	case kidLink:
		fmt.Fprintf(b, "<< /Type /OBJR /Obj %s /Pg %s >>", ref(k.page.links[k.link].id), ref(k.page.id))
	case kidMarked:
		if k.page == pg {
			b.WriteString(strconv.Itoa(k.mcid))
			return
		}
		fmt.Fprintf(b, "<< /Type /MCR /Pg %s /MCID %d >>", ref(k.page.id), k.mcid)
	}
}
