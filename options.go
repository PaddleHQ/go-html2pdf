package html2pdf

// Configuration uses functional options that mirror wkhtmltopdf's command
// line: every option is named after the flag it corresponds to and leaving
// an option out gives wkhtmltopdf's default. Switches that are on by default
// are expressed through their negative flag (NoBackground for
// --no-background, DisableExternalLinks for --disable-external-links, …).
//
// Global options are passed to New. Page options are passed to AddPage,
// AddHTML, AddCover or AddCoverHTML for a single object, or to New
// to become the defaults of every object, like page options placed in the
// global section of wkhtmltopdf's command line.

// Option configures a Document. It is implemented by GlobalOption and by
// PageOption, which sets a default for every object of the document.
type Option interface{ applyDocument(*Document) }

// GlobalOption configures a document-wide setting (wkhtmltopdf's "Global
// Options" and "Outline Options").
type GlobalOption func(*globalOptions)

func (f GlobalOption) applyDocument(d *Document) { f(&d.opts) }

// PageOption configures a page, cover or TOC object (wkhtmltopdf's "Page
// Options" and "Headers And Footer Options"). Given to New it applies to
// every object; given to an Add method it applies to that object only and
// overrides the defaults.
type PageOption func(*pageOptions)

func (f PageOption) applyDocument(d *Document) { d.defaults = append(d.defaults, f) }

type globalOptions struct {
	Orientation string
	PageHeight  string
	PageSize    string
	PageWidth   string
}

type pageOptions struct{}

func or[T comparable](v, def T) T {
	var zero T
	if v == zero {
		return def
	}
	return v
}

// ---------------------------------------------------------------------------
// Global options

// Orientation (--orientation) is Landscape or Portrait (default Portrait).
func Orientation(o string) GlobalOption { return func(g *globalOptions) { g.Orientation = o } }

// PageSize (--page-size) is a paper size such as A4 or Letter (default A4).
func PageSize(size string) GlobalOption { return func(g *globalOptions) { g.PageSize = size } }

// PageWidth (--page-width) is a unitreal length overriding PageSize.
func PageWidth(s string) GlobalOption { return func(g *globalOptions) { g.PageWidth = s } }

// PageHeight (--page-height) is a unitreal length overriding PageSize.
func PageHeight(s string) GlobalOption { return func(g *globalOptions) { g.PageHeight = s } }
