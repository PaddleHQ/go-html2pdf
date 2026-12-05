package html2pdf

import "errors"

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

func (f PageOption) applyDocument(d *Document) {
	// A default is checked once here rather than for every object it reaches.
	var p pageOptions
	f(&p)
	d.err = errors.Join(d.err, p.Err)
	d.defaults = append(d.defaults, f)
}

type globalOptions struct {
	Orientation string
	PageHeight  string
	PageSize    string
	PageWidth   string

	Err error // the invalid options given, joined
}

type pageOptions struct {
	Err error // the invalid options given, joined
}

func (g *globalOptions) fail(name string, err error) {
	if err != nil {
		g.Err = errors.Join(g.Err, optionError(name, err))
	}
}

func or[T comparable](v, def T) T {
	var zero T
	if v == zero {
		return def
	}
	return v
}

// ---------------------------------------------------------------------------
// Global options

// Orientation (--orientation) is Landscape or Portrait in any case (default
// Portrait).
func Orientation(o string) GlobalOption {
	_, err := isLandscape(o)
	return func(g *globalOptions) { g.Orientation = o; g.fail("Orientation", err) }
}

// PageSize (--page-size) is a paper size such as A4 or Letter, in any case
// (default A4).
func PageSize(size string) GlobalOption {
	_, err := pageSize(size)
	return func(g *globalOptions) { g.PageSize = size; g.fail("PageSize", err) }
}

// PageWidth (--page-width) is a unitreal length overriding PageSize; as in
// wkhtmltopdf, it applies only together with PageHeight.
func PageWidth(s string) GlobalOption {
	_, err := parseUnitReal(s)
	return func(g *globalOptions) { g.PageWidth = s; g.fail("PageWidth", err) }
}

// PageHeight (--page-height) is a unitreal length overriding PageSize; as in
// wkhtmltopdf, it applies only together with PageWidth.
func PageHeight(s string) GlobalOption {
	_, err := parseUnitReal(s)
	return func(g *globalOptions) { g.PageHeight = s; g.fail("PageHeight", err) }
}
