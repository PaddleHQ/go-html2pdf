package html2pdf

import (
	"fmt"
	"strings"

	"github.com/PaddleHQ/go-html2pdf/internal/layout"
	"github.com/PaddleHQ/go-html2pdf/internal/pdf"
)

// Tagged PDF output (the TaggedPDF option). Layout builds each object's
// logical structure (layout.Result.Tags) and tags its items; here the
// structure becomes PDF structure elements, once per object and copy, so
// that every copy has its own elements in reading order, and the painters
// mark content as it is drawn. Page headers and footers are pagination
// artifacts.

// tagKey identifies the structure elements of one copy of an object.
type tagKey struct {
	st   *objState
	copy int
}

// startTagging turns tagging on for the PDF and warns about missing
// document properties that assistive technology relies on.
func (r *run) startTagging() error {
	if !r.g.tagged {
		return nil
	}
	if err := r.pdf.SetTagged(true); err != nil {
		return fmt.Errorf("html2pdf: %w", err)
	}
	r.tagElems = map[tagKey][]*pdf.StructElem{}
	if strings.TrimSpace(r.pdf.Info.Title) == "" {
		r.log.WarnContext(r.ctx, "tagged PDF: the document has no title; set one with a <title> element or the Title option")
	}
	if strings.TrimSpace(r.pdf.Info.Lang) == "" {
		r.log.WarnContext(r.ctx, "tagged PDF: the document has no language; set it with <html lang> or the Lang option")
	}
	return nil
}

// structElems returns the structure elements of an object's Tags for the
// copy being painted, creating them on first use.
func (r *run) structElems(st *objState) []*pdf.StructElem {
	key := tagKey{st, r.copy}
	if elems, ok := r.tagElems[key]; ok {
		return elems
	}
	tags := st.res.Tags
	elems := make([]*pdf.StructElem, len(tags))
	langs := make([]string, len(tags)) // the language in effect in each Tag
	for i := 1; i < len(tags); i++ {
		t := &tags[i]
		var parent *pdf.StructElem
		inherited := r.pdf.Info.Lang
		if t.Parent > 0 {
			parent, inherited = elems[t.Parent], langs[t.Parent]
		}
		elems[i], langs[i] = r.addStructElem(t, parent, inherited)
	}
	r.tagElems[key] = elems
	return elems
}

// addStructElem adds the structure element of Tag t under parent, where
// the language inherited is in effect, and returns it with the language
// in effect in it.
func (r *run) addStructElem(t *layout.Tag, parent *pdf.StructElem, inherited string) (e *pdf.StructElem, lang string) {
	typ := t.Type
	lang = inherited
	differs := t.Lang != "" && !strings.EqualFold(t.Lang, inherited)
	if t.Lang != "" {
		lang = t.Lang
	}
	if differs && typ == pdf.StructGroup {
		typ = pdf.StructDiv // the root element's language is not the document's
	}
	e = r.pdf.AddStructElem(parent, typ)
	if differs {
		e.SetLang(t.Lang)
	}
	switch typ { //nolint:exhaustive // only these types take attributes
	case pdf.StructFigure:
		e.SetAlt(t.Alt)
	case pdf.StructTH, pdf.StructTD:
		e.SetTableAttrs(t.Scope, t.RowSpan, t.ColSpan)
	}
	return e, lang
}

// structFunc returns the Painter.Struct callback of an object, or nil when
// tagging is off.
func (r *run) structFunc(st *objState) func(int32) *pdf.StructElem {
	if !r.g.tagged {
		return nil
	}
	elems := r.structElems(st)
	return func(tag int32) *pdf.StructElem {
		if tag <= 0 || int(tag) >= len(elems) {
			return nil
		}
		return elems[tag]
	}
}

// annotElem returns the element of type typ (Link or Form) that an item's
// Tag belongs to, with its alternate description, for SetAnnotTag.
func (r *run) annotElem(st *objState, tag int32, typ pdf.StructType) (elem *pdf.StructElem, alt string) {
	if !r.g.tagged {
		return nil, ""
	}
	tags := st.res.Tags
	for tag > 0 && int(tag) < len(tags) {
		if t := &tags[tag]; t.Type == typ {
			return r.structElems(st)[tag], t.Alt
		}
		tag = tags[tag].Parent
	}
	return nil, ""
}

// hfArtifact returns the artifact kind of a page header or footer.
func hfArtifact(hs *hfState) pdf.ArtifactKind {
	if hs.header {
		return pdf.ArtifactHeader
	}
	return pdf.ArtifactFooter
}
