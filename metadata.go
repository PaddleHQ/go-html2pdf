package html2pdf

import (
	"errors"
	"fmt"
	"strings"

	"github.com/PaddleHQ/go-html2pdf/internal/ascii"
	"github.com/PaddleHQ/go-html2pdf/internal/dom"
	"github.com/PaddleHQ/go-html2pdf/internal/pdf"
)

// ErrPDFA is wrapped by the errors returned when a document set to PDFA
// cannot be written as conforming PDF/A, for example because text would be
// drawn in a font that cannot be embedded or because EnableForms is set.
var ErrPDFA = errors.New("html2pdf: cannot produce PDF/A")

// metaOptions are the document metadata options (see options.go).
type metaOptions struct {
	Author, Subject, Keywords, Creator, Lang string
	XMP                                      bool
	PDFA                                     PDFALevel
}

// docMeta is the metadata a document declares about itself.
type docMeta struct {
	lang, author, description, keywords string
}

// readDocMeta returns the <html lang> attribute and the author, description
// and keywords <meta> elements of doc.
func readDocMeta(doc *dom.Node) docMeta {
	clean := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	var m docMeta
	if h := doc.Find("html"); h != nil {
		m.lang = clean(h.Attr("lang"))
	}
	for _, n := range doc.FindAll("meta") {
		v := clean(n.Attr("content"))
		var dst *string
		switch ascii.ToLower(strings.TrimSpace(n.Attr("name"))) {
		case "author":
			dst = &m.author
		case "description":
			dst = &m.description
		case "keywords":
			dst = &m.keywords
		default:
			continue
		}
		if *dst == "" {
			*dst = v
		}
	}
	return m
}

// checkMetadataOptions rejects option combinations that cannot produce
// PDF/A before any document is loaded.
func (r *run) checkMetadataOptions() error {
	if r.g.meta.PDFA == PDFANone {
		return nil
	}
	for _, o := range r.d.objects {
		if o.opts.EnableForms {
			return fmt.Errorf("%w: EnableForms cannot be combined with PDFA "+
				"(form fields would need unembedded fonts and viewer-generated appearances)", ErrPDFA)
		}
	}
	return nil
}

// setMetadata fills in the PDF metadata from the options, falling back to
// what the documents declare: for each field, the first non-TOC object that
// declares it, as for the title.
func (r *run) setMetadata() {
	g := r.g
	pick := func(opt string, get func(st *objState) string) string {
		if opt != "" {
			return opt
		}
		for _, st := range r.objs {
			if st.o.kind != kindTOC {
				if v := get(st); v != "" {
					return v
				}
			}
		}
		return ""
	}
	r.pdf.Info = pdf.Info{
		Title:    pick(g.Title, func(st *objState) string { return st.title }),
		Author:   pick(g.meta.Author, func(st *objState) string { return st.meta.author }),
		Subject:  pick(g.meta.Subject, func(st *objState) string { return st.meta.description }),
		Keywords: pick(g.meta.Keywords, func(st *objState) string { return st.meta.keywords }),
		Lang:     pick(g.meta.Lang, func(st *objState) string { return st.meta.lang }),
		Creator:  or(g.meta.Creator, "go-html2pdf"),
		Producer: "go-html2pdf",
		Created:  r.now,
	}
	r.pdf.SetXMP(g.meta.XMP)
	_ = r.pdf.SetPDFA(g.meta.PDFA.part()) // cannot fail: PDFA accepts only the parts pdf supports
}

// checkPDFA reports content drawn so far that cannot be written as PDF/A.
func (r *run) checkPDFA() error {
	if err := r.pdf.PDFAProblem(); err != nil {
		return fmt.Errorf("%w: %w; add a font that covers the text with AddFont or @font-face", ErrPDFA, err)
	}
	return nil
}
