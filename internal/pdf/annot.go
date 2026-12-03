package pdf

import (
	"fmt"
	"math"
	"strings"

	"github.com/PaddleHQ/go-html2pdf/internal/font"
)

type link struct {
	rect string
	uri  string // external link when non-empty
	page int    // otherwise: 0-based target page and top-left y
	y    float64

	// tagged PDF: the structure element, alternate text, ParentTree key
	// and object number of the annotation
	elem      *StructElem
	contents  string
	structKey int
	id        int
}

// dangling reports whether an internal link names a page the document does
// not have: such a link is not written.
func (l *link) dangling(pages int) bool {
	return l.uri == "" && (l.page < 0 || l.page >= pages)
}

func rectString(r [4]float64) string { return "[" + nums(r[0], r[1], r[2], r[3]) + "]" }

// LinkURI makes a rectangle a link to an external URI. Like drawing, the
// rectangle is subject to the current transformation.
func (p *Page) LinkURI(x, y, w, h float64, uri string) {
	if uri == "" {
		return
	}
	var b strings.Builder
	for i := 0; i < len(uri); i++ {
		if c := uri[i]; c <= 32 || c > 126 {
			fmt.Fprintf(&b, "%%%02X", c)
		} else {
			b.WriteByte(c)
		}
	}
	p.links = append(p.links, link{rect: rectString(p.rect(x, y, w, h)), uri: b.String()})
	p.tagAnnot(len(p.links)-1, nil)
}

// LinkGoTo makes a rectangle a link to position targetY on another page,
// given by 0-based index. The page may be added later; the link is dropped
// when the index is still out of range at WriteTo.
func (p *Page) LinkGoTo(x, y, w, h float64, page int, targetY float64) {
	p.links = append(p.links, link{rect: rectString(p.rect(x, y, w, h)), page: page, y: targetY})
	p.tagAnnot(len(p.links)-1, nil)
}

// OutlineItem is an entry in the document outline (bookmarks).
type OutlineItem struct {
	title    string
	page     int
	y        float64
	children []*OutlineItem
	id       int
}

// AddOutline appends an outline entry under parent (nil for the top level)
// pointing at position y of the page with the given 0-based index. The page
// may be added later; an entry whose page is out of range at WriteTo is kept
// without a destination.
func (d *Document) AddOutline(parent *OutlineItem, title string, page int, y float64) *OutlineItem {
	item := &OutlineItem{title: title, page: page, y: y}
	if parent == nil {
		d.outlines = append(d.outlines, item)
	} else {
		parent.children = append(parent.children, item)
	}
	return item
}

func countOutline(items []*OutlineItem) int {
	n := len(items)
	for _, it := range items {
		n += countOutline(it.children)
	}
	return n
}

func (d *Document) writeOutlines(w *pdfWriter) int {
	root := w.alloc()
	first, last := d.writeOutlineLevel(w, d.outlines, root)
	w.object(root, fmt.Sprintf("<< /Type /Outlines /First %s /Last %s /Count %d >>", ref(first), ref(last), countOutline(d.outlines)))
	return root
}

func (d *Document) writeOutlineLevel(w *pdfWriter, items []*OutlineItem, parent int) (first, last int) {
	for _, it := range items {
		it.id = w.alloc()
	}
	for i, it := range items {
		w.objectWith(it.id, func(o *objBuf) string {
			body := "<< /Title " + o.text(it.title) + " /Parent " + ref(parent)
			if i > 0 {
				body += " /Prev " + ref(items[i-1].id)
			}
			if i < len(items)-1 {
				body += " /Next " + ref(items[i+1].id)
			}
			if len(it.children) > 0 {
				f, l := d.writeOutlineLevel(w, it.children, it.id)
				body += fmt.Sprintf(" /First %s /Last %s /Count %d", ref(f), ref(l), countOutline(it.children))
			}
			if it.page >= 0 && it.page < len(d.pages) {
				body += " /Dest " + d.dest(it.page, it.y)
			}
			return body + " >>"
		})
	}
	return items[0].id, items[len(items)-1].id
}

// field is an AcroForm field merged with its single widget annotation.
type field struct {
	page      *Page
	id        int
	rect      [4]float64
	name      string
	value     string
	fontSize  float64
	multiline bool
	checkbox  bool
	checked   bool

	elem      *StructElem // tagged PDF, as for link
	contents  string
	structKey int
}

func (p *Page) addField(f *field, x, y, w, h float64) {
	f.page = p
	f.rect = p.rect(x, y, w, h)
	f.name = p.doc.uniqueFieldName(f.name)
	p.doc.fields = append(p.doc.fields, f)
	p.tagAnnot(-1, f)
}

// uniqueFieldName returns the first unused field<N> for an empty name, and
// name with a numeric suffix if it is taken: fields sharing a fully qualified
// name are one field to viewers. A partial name must not contain a period
// (ISO 32000-1 §12.7.3.2), so periods become underscores.
func (d *Document) uniqueFieldName(name string) string {
	name = strings.ReplaceAll(name, ".", "_")
	taken := func(s string) bool { return d.fieldNames[s] }
	switch {
	case name == "":
		n := len(d.fields) + 1
		for name = fmt.Sprintf("field%d", n); taken(name); name = fmt.Sprintf("field%d", n) {
			n++
		}
	case taken(name):
		base := name
		for n := 2; taken(name); n++ {
			name = fmt.Sprintf("%s_%d", base, n)
		}
	}
	if d.fieldNames == nil {
		d.fieldNames = map[string]bool{}
	}
	d.fieldNames[name] = true
	return name
}

// TextField adds an AcroForm text field set in Helvetica. A fontSize of 0
// lets the viewer size the text to the field.
func (p *Page) TextField(name, value string, x, y, w, h, fontSize float64, multiline bool) {
	m := p.gs.ctm
	scale := math.Sqrt(math.Abs(m[0]*m[3] - m[1]*m[2]))
	p.addField(&field{name: name, value: value, fontSize: max(0, fontSize*scale), multiline: multiline}, x, y, w, h)
}

// Checkbox adds an AcroForm checkbox with on and off appearance streams.
func (p *Page) Checkbox(name string, checked bool, x, y, w, h float64) {
	p.addField(&field{name: name, checkbox: true, checked: checked}, x, y, w, h)
}

func (f *field) write(w *pdfWriter, d *Document) {
	f.id = w.alloc()
	width, height := f.rect[2]-f.rect[0], f.rect[3]-f.rect[1]
	bbox := "/Type /XObject /Subtype /Form /BBox [0 0 " + nums(width, height) + "]"
	common := func(o *objBuf) string {
		return fmt.Sprintf("<< /Type /Annot /Subtype /Widget /Rect %s /F 4 /P %s /T %s",
			rectString(f.rect), ref(f.page.id), o.text(f.name)) + f.fieldStructEntries(o)
	}

	if f.checkbox {
		f.writeCheckbox(w, common, bbox, width, height)
		return
	}

	// A plain appearance for viewers that ignore NeedAppearances.
	helv := font.Standard("Helvetica")
	ap := f.textAppearance(helv, width, height)
	apID := w.alloc()
	w.stream(apID, bbox+" /Resources << /Font << /Helv "+ref(d.fonts.get(helv).id)+" >> >>", []byte(ap), true)

	w.objectWith(f.id, func(o *objBuf) string {
		body := fmt.Sprintf("%s /FT /Tx /V %s /DV %s /DA %s /AP << /N %s >>",
			common(o), o.text(f.value), o.text(f.value), o.str([]byte("/Helv "+num(f.fontSize)+" Tf 0 g")), ref(apID))
		if f.multiline {
			body += " /Ff 4096"
		}
		return body + " >>"
	})
}

// writeCheckbox writes a checkbox field, object f.id, with its on and off
// appearance streams. common builds the start of its dictionary and bbox is
// that of its appearance streams.
func (f *field) writeCheckbox(w *pdfWriter, common func(*objBuf) string, bbox string, width, height float64) {
	// Both appearances draw the box; the on state adds a check mark.
	box := fmt.Sprintf("q 1 g 0 0 %s re f 0 G 1 w 0.5 0.5 %s re S", nums(width, height), nums(width-1, height-1))
	tick := fmt.Sprintf(" %s w 1 J 1 j %s m %s l %s l S", num(max(1, 0.12*min(width, height))),
		nums(0.2*width, 0.5*height), nums(0.42*width, 0.26*height), nums(0.8*width, 0.76*height))
	onID, offID := w.alloc(), w.alloc()
	w.stream(onID, bbox, []byte(box+tick+" Q"), true)
	w.stream(offID, bbox, []byte(box+" Q"), true)
	state := "/Off"
	if f.checked {
		state = "/Yes"
	}
	w.objectWith(f.id, func(o *objBuf) string {
		return fmt.Sprintf("%s /FT /Btn /V %s /AS %s /MK << /BC [0] /BG [1] >> /AP << /N << /Yes %s /Off %s >> >> >>",
			common(o), state, state, ref(onID), ref(offID))
	})
}

// textAppearance returns the content of the appearance stream of a text
// field of the given size, drawn in helv.
func (f *field) textAppearance(helv *font.Face, width, height float64) string {
	size := f.fontSize
	if size == 0 {
		size = 12
		if !f.multiline {
			size = max(4, min(12, height-4))
		}
	}
	var ap strings.Builder
	fmt.Fprintf(&ap, "/Tx BMC q 1 1 %s re W n BT /Helv %s Tf 0 g ", nums(width-2, height-2), num(size))
	if f.multiline {
		leading := size * 1.15
		fmt.Fprintf(&ap, "%s TL 2 %s Td", num(leading), num(height-2-helv.Ascent()*size/1000))
		lines := strings.Split(strings.ReplaceAll(f.value, "\r\n", "\n"), "\n")
		for i, line := range lines {
			if i > 0 {
				ap.WriteString(" T*")
			}
			ap.WriteString(" " + string(appendWinAnsiText(nil, line)) + " Tj")
		}
	} else {
		fmt.Fprintf(&ap, "2 %s Td %s Tj", num((height-helv.CapHeight()*size/1000)/2), string(appendWinAnsiText(nil, f.value)))
	}
	ap.WriteString(" ET Q EMC")
	return ap.String()
}
