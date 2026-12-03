package html2pdf

import (
	"errors"
	"fmt"
	"strings"

	"github.com/PaddleHQ/go-html2pdf/internal/dom"
	"github.com/PaddleHQ/go-html2pdf/internal/pdf"
)

// ErrPDFA is wrapped by the errors returned when a document set to PDFA
// cannot be written as conforming PDF/A, for example because text would be
// drawn in a font that cannot be embedded or because EnableForms is set.
var ErrPDFA = errors.New("html2pdf: cannot produce PDF/A")

var (
	errPDFALevel = errors.New("html2pdf: unsupported PDF/A level")
	errPDFA1     = errors.New(`PDF/A-1 forbids the transparency used for opacity, soft masks and image alpha; use "2b"`)
)

// metaOptions are the document metadata options (see options.go).
type metaOptions struct {
	Author, Subject, Keywords, Creator, Lang string
	XMP                                      bool
	PDFA                                     string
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
		switch strings.ToLower(strings.TrimSpace(n.Attr("name"))) {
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

// pdfaPart parses the PDFA option: "" (off), "2b" or "3b".
func pdfaPart(level string) (int, error) {
	l := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(level)), "pdf/a-")
	switch l {
	case "":
		return 0, nil
	case "2b":
		return 2, nil
	case "3b":
		return 3, nil
	case "1a", "1b":
		return 0, fmt.Errorf("html2pdf: PDF/A-%s is not supported: %w", l, errPDFA1)
	}
	return 0, fmt.Errorf("%w %q (supported: \"2b\", \"3b\")", errPDFALevel, level)
}

// checkMetadataOptions rejects option combinations that cannot produce
// PDF/A before any document is loaded.
func (r *run) checkMetadataOptions() error {
	part, err := pdfaPart(r.g.meta.PDFA)
	if err != nil || part == 0 {
		return err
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
	part, _ := pdfaPart(g.meta.PDFA) // validated by checkMetadataOptions
	_ = r.pdf.SetPDFA(part)          // cannot fail: pdfaPart returns only parts pdf supports
}

// checkPDFA reports content drawn so far that cannot be written as PDF/A.
func (r *run) checkPDFA() error {
	if err := r.pdf.PDFAProblem(); err != nil {
		return fmt.Errorf("%w: %v; add a font that covers the text with AddFont or @font-face", ErrPDFA, err)
	}
	return nil
}
