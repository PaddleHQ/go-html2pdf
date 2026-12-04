// Package html2pdf renders HTML to PDF in pure Go.
//
// It is modeled on wkhtmltopdf: a document is a sequence of page, cover
// and table-of-contents objects, configured through options that mirror
// wkhtmltopdf's command line flags, and it produces the same kind of
// output — paginated pages with headers, footers, links, an outline and
// an optional table of contents. Unlike wkhtmltopdf it does not embed a
// browser: HTML and CSS are laid out by the package's own engine and no
// JavaScript is executed.
//
//	doc := html2pdf.New(html2pdf.PageSize("Letter"))
//	doc.AddPage("https://example.com/report.html",
//		html2pdf.FooterCenter("[page] / [topage]"))
//	err := doc.WriteFile("report.pdf")
package html2pdf

import "errors"

type objectKind uint8

const (
	kindPage objectKind = iota
	kindCover
)

// object is one input of a document: a page, a cover or a table of contents.
type object struct {
	opts pageOptions

	kind    objectKind
	input   string
	html    string
	hasHTML bool
}

// Document is a PDF conversion job.
type Document struct {
	opts     globalOptions
	defaults []PageOption
	err      error // invalid page options, joined

	objects []*object
}

// New returns an empty document. Without options it has wkhtmltopdf's
// default settings. Page options given here become the defaults of every
// object of the document; options given to an Add method override them.
func New(opts ...Option) *Document {
	d := &Document{}
	for _, o := range opts {
		o.applyDocument(d)
	}
	return d
}

func (d *Document) add(kind objectKind, input, html string, hasHTML bool, opts []PageOption) {
	o := &object{kind: kind, input: input, html: html, hasHTML: hasHTML}
	for _, f := range d.defaults {
		f(&o.opts)
	}
	o.opts.Err = nil // the defaults' errors were reported when they were given
	for _, f := range opts {
		f(&o.opts)
	}
	d.err = errors.Join(d.err, o.opts.Err)
	d.objects = append(d.objects, o)
}

// Err reports the invalid options given to New and to the Add methods, each
// wrapping ErrInvalidOption, or nil. Converting the document fails with the
// same error before doing any work.
func (d *Document) Err() error { return errors.Join(d.opts.Err, d.err) }

// AddPage appends a page object loaded from a URL or a local file name.
func (d *Document) AddPage(input string, opts ...PageOption) {
	d.add(kindPage, input, "", false, opts)
}

// AddHTML appends a page object rendered from an HTML string. Relative
// references resolve against BaseURL, or else the working directory.
func (d *Document) AddHTML(html string, opts ...PageOption) {
	d.add(kindPage, "", html, true, opts)
}

// AddCover appends a cover object loaded from a URL or a local file name.
// A cover has no header or footer and does not appear in the outline or
// table of contents.
func (d *Document) AddCover(input string, opts ...PageOption) {
	d.add(kindCover, input, "", false, opts)
}

// AddCoverHTML appends a cover object rendered from an HTML string.
func (d *Document) AddCoverHTML(html string, opts ...PageOption) {
	d.add(kindCover, "", html, true, opts)
}
