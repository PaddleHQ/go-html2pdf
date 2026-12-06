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

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"math"
	"net/url"
	"os"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/PaddleHQ/go-html2pdf/internal/ascii"
	"github.com/PaddleHQ/go-html2pdf/internal/css"
	"github.com/PaddleHQ/go-html2pdf/internal/datauri"
	"github.com/PaddleHQ/go-html2pdf/internal/dom"
	"github.com/PaddleHQ/go-html2pdf/internal/font"
	"github.com/PaddleHQ/go-html2pdf/internal/layout"
	"github.com/PaddleHQ/go-html2pdf/internal/pdf"
	"github.com/PaddleHQ/go-html2pdf/internal/svg"
)

// ErrXSLNotSupported is returned when a TOC object sets XSLStyleSheet:
// the table of contents is generated natively, not through XSLT.
var ErrXSLNotSupported = errors.New("html2pdf: custom TOC XSL style sheets are not supported")

// ErrLimitExceeded is returned, wrapped with the name of the limit, when a
// document needs more resources than a hard limit allows: see MaxPages,
// MaxBoxes, MaxImagePixels, MaxTotalImagePixels and MaxTotalResourceSize.
// Test for it with errors.Is.
var ErrLimitExceeded = errors.New("limit exceeded")

// PanicError is returned when the conversion panics, which is a bug in the
// package. The panic is contained so that a malformed document cannot crash
// the caller's goroutine; the error carries the panic value and the stack
// of the panicking goroutine for reporting. Test for it with errors.As.
type PanicError struct {
	Value any    // the value passed to panic
	Stack []byte // the stack trace at the point of the panic
}

func (e *PanicError) Error() string {
	return fmt.Sprintf("html2pdf: internal error (panic): %v", e.Value)
}

// Unwrap returns the panic value if it is an error (such as a
// runtime.Error), so that errors.Is and errors.As can look into it.
func (e *PanicError) Unwrap() error {
	err, _ := e.Value.(error)
	return err
}

// Errors of invalid documents and options. Their text is part of the
// behavior callers see; the variables only let them be wrapped.
var (
	errNoObjects     = errors.New("html2pdf: document has no objects")
	errNothingLoaded = errors.New("html2pdf: no document could be loaded")
	errNoContentArea = fmt.Errorf("%w: margins leave no room for content", ErrInvalidOption)
	// errHeadersNoRoom is not an invalid option: the document's headers and
	// footers grew the margins.
	errHeadersNoRoom = errors.New("html2pdf: headers and footers leave no room for content")
)

func limitError(what string, limit int64) error {
	return fmt.Errorf("html2pdf: %w: %s (limit %d)", ErrLimitExceeded, what, limit)
}

type objectKind uint8

const (
	kindPage objectKind = iota
	kindCover
	kindTOC
)

// object is one input of a document: a page, a cover or a table of contents.
type object struct {
	opts pageOptions
	toc  tocOptions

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

	objects   []*object
	fontFaces []*font.Face // the faces of AddFont's files, read once
	// newFonts replaces font.NewCollection; tests use it to keep system
	// fonts out of the result.
	newFonts func() *font.Collection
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

func (d *Document) add(kind objectKind, input, html string, hasHTML bool, opts []TOCObjectOption) {
	o := &object{kind: kind, input: input, html: html, hasHTML: hasHTML}
	for _, f := range d.defaults {
		f(&o.opts)
	}
	o.opts.Err = nil // the defaults' errors were reported when they were given
	for _, f := range opts {
		f.applyObject(o)
	}
	d.err = errors.Join(d.err, o.opts.Err, o.toc.Err)
	d.objects = append(d.objects, o)
}

// Err reports the invalid options given to New and to the Add methods, each
// wrapping ErrInvalidOption, including combinations that no content can make
// valid (PDFA with encryption or EnableForms, a password the cipher cannot
// encode), and the font files AddFont could not load, or nil. Converting the
// document fails with the same error before doing any work.
func (d *Document) Err() error {
	return errors.Join(d.opts.Err, d.err, d.checkMetadataOptions(), d.checkSecurityOptions())
}

func objectOpts(opts []PageOption) []TOCObjectOption {
	out := make([]TOCObjectOption, len(opts))
	for i, o := range opts {
		out[i] = o
	}
	return out
}

// AddPage appends a page object loaded from a URL or a local file name.
func (d *Document) AddPage(input string, opts ...PageOption) {
	d.add(kindPage, input, "", false, objectOpts(opts))
}

// AddHTML appends a page object rendered from an HTML string. Relative
// references resolve against BaseURL, or else the working directory.
func (d *Document) AddHTML(html string, opts ...PageOption) {
	d.add(kindPage, "", html, true, objectOpts(opts))
}

// AddCover appends a cover object loaded from a URL or a local file name.
// A cover has no header or footer and does not appear in the outline or
// table of contents.
func (d *Document) AddCover(input string, opts ...PageOption) {
	d.add(kindCover, input, "", false, objectOpts(opts))
}

// AddCoverHTML appends a cover object rendered from an HTML string.
func (d *Document) AddCoverHTML(html string, opts ...PageOption) {
	d.add(kindCover, "", html, true, objectOpts(opts))
}

// AddTOC appends a table of contents built from the headings of the
// document's page objects. It accepts TOC options as well as page options.
func (d *Document) AddTOC(opts ...TOCObjectOption) { d.add(kindTOC, "", "", false, opts) }

// AddFont makes a TrueType or OpenType font file (.ttf, .otf, .ttc, .otc,
// .woff, .woff2; TrueType or CFF outlines) available to the document in
// addition to the system fonts, under its own family names. The file is read
// now: one that cannot be opened or holds no usable font is reported by Err,
// and converting the document fails with that error. PreloadFont instead
// answers the document's own @font-face sources with fonts held in memory.
func (d *Document) AddFont(path string) {
	faces, err := font.ScanFile(path)
	if err != nil {
		d.err = errors.Join(d.err, fontError(path, err))
		return
	}
	d.fontFaces = append(d.fontFaces, faces...)
}

// fontError wraps an error from loading the font file path, naming the path
// unless the error already does.
func fontError(path string, err error) error {
	if pe := (*fs.PathError)(nil); errors.As(err, &pe) {
		return fmt.Errorf("html2pdf: loading font: %w", err)
	}
	return fmt.Errorf("html2pdf: loading font %s: %w", path, err)
}

// Write converts the document and writes the PDF to w.
func (d *Document) Write(w io.Writer) error { return d.WriteContext(context.Background(), w) }

// Bytes converts the document and returns the PDF.
func (d *Document) Bytes() ([]byte, error) { return d.BytesContext(context.Background()) }

// BytesContext converts the document within ctx, as WriteContext does, and
// returns the PDF.
func (d *Document) BytesContext(ctx context.Context) ([]byte, error) {
	var buf bytes.Buffer
	if err := d.WriteContext(ctx, &buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// WriteFile converts the document and writes the PDF to a file, creating
// it with mode 0o644 (before umask) if it does not exist. See
// WriteFileContext.
func (d *Document) WriteFile(path string) error {
	return d.WriteFileContext(context.Background(), path)
}

// WriteFileContext converts the document and streams the PDF to a file.
// The PDF is written to a temporary file in the directory of the file (of
// its target, for a symbolic link), synced and renamed over it once
// complete. A device, a named pipe, or a file in a directory where no file
// can be created, is written in place instead, once the conversion has
// succeeded, from a copy of the PDF held in memory. Either way a failed
// conversion leaves the file as it was; only an error while writing in
// place can leave it partly written. Canceling the context stops the
// conversion, as for WriteContext.
func (d *Document) WriteFileContext(ctx context.Context, path string) error {
	fw := &fileWriter{path: path}
	err := d.WriteContext(ctx, fw)
	if err == nil {
		err = fw.commit()
	} else {
		fw.abort()
		if fw.err != nil {
			err = fw.err // the file system error itself, as os.WriteFile returns it
		}
	}
	return err
}

// FromHTML converts a single HTML string within ctx. opts are the options of
// New: global options, and page options for the page.
func FromHTML(ctx context.Context, html string, opts ...Option) ([]byte, error) {
	d := New(opts...)
	d.AddHTML(html)
	return d.BytesContext(ctx)
}

// FromURL converts a single URL or local file within ctx. opts are the
// options of New: global options, and page options for the page.
func FromURL(ctx context.Context, input string, opts ...Option) ([]byte, error) {
	d := New(opts...)
	d.AddPage(input)
	return d.BytesContext(ctx)
}

// The attributes of log messages.
const (
	logURL     = "url.full"
	logError   = "exception.message"
	logChar    = "glyph.character" // a character no font has
	logScript  = "glyph.script"    // its Unicode script
	logInstall = "glyph.install"   // the kind of font to install for it
)

type heading struct {
	level int
	title string
	page  int     // page within the object
	y     float64 // px from the top of that page
	x, w  float64
	h     float64
}

// objState is the conversion state of one object.
type objState struct {
	styles  *layout.StyleCache // shared by the object's layouts; dropped once it is sliced
	o       *object
	ld      *loader
	url     string
	title   string
	meta    docMeta
	doc     *dom.Node
	cascade *css.Cascade
	base    string // base URL the cascade was built with, when built ahead of layout

	scale float64 // points per CSS pixel
	vw    float64 // viewport width in px
	pageH float64 // page height in px

	res      *layout.Result
	pages    int
	buckets  [][]layout.Item
	headings []heading
	sections []hfSection        // running [section] and [subsection] after each heading
	anchors  map[string]float64 // name → document y in px
	svgIDs   func(id string) *dom.Node
	first    int // index of the object's first page in the document

	header, footer *hfState
}

type run struct {
	d   *Document
	ctx context.Context //nolint:containedctx // a run is one conversion, and its context is the conversion's
	g   *globalOptions
	log *slog.Logger
	now time.Time

	net netShared // shared by every loader of the conversion

	pw, ph         float64 // page size, points
	mt, mr, mb, ml float64 // margins, points
	cw, ch         float64 // content area as the printer sees it, points (see snapContent)
	fonts          *font.Collection
	pdf            *pdf.Document
	objs           []*objState
	total          int
	outline        []*outlineItem
	flat           []*outlineItem
	mediaErr       error
	err            error                        // first limit or cancellation error raised inside a callback
	svgWork        int                          // work of the SVG images parsed and painted so far
	svgs           map[string]*svg.Image        // by resource URL or inline key; nil entries are known non-SVG
	missingScripts map[string]bool              // scripts already warned about by missingGlyph
	fontFaces      map[string]bool              // @font-face rules declared, see addFontFace
	objFonts       map[*loader]*font.Collection // the fonts of objects that declare @font-face rules, by loader
	copy           int                          // the copy being painted
	tagElems       map[tagKey][]*pdf.StructElem
}

const missingGlyphMsg = "no installed font has a glyph for a character, so text in its script cannot be drawn"

// missingGlyph warns, once per script, that no installed font has a glyph
// for ch, which is then drawn as .notdef (an empty box) or "?".
func (r *run) missingGlyph(ch rune) {
	if unicode.IsControl(ch) || unicode.Is(unicode.Co, ch) {
		return
	}
	script := font.Script(ch)
	if r.missingScripts[script] {
		return
	}
	if r.missingScripts == nil {
		r.missingScripts = map[string]bool{}
	}
	r.missingScripts[script] = true
	hint := "a font that covers it"
	switch script {
	case "Han", "Hiragana", "Katakana", "Hangul", "Bopomofo":
		hint = "a CJK font such as Noto Sans CJK (Debian/Ubuntu: fonts-noto-cjk)"
	}
	r.log.WarnContext(r.ctx, missingGlyphMsg,
		slog.String(logChar, fmt.Sprintf("%U %q", ch, ch)), slog.String(logScript, script), slog.String(logInstall, hint))
}

// maxSVGWork bounds the total work (svg.Image.Work) of the SVG images
// parsed and painted for one document: each image is bounded on its own,
// and this stops many images, or one painted many thousands of times,
// adding up to gigabytes of drawing operators.
const maxSVGWork = 16 << 20

// chargeSVG adds the work of parsing or painting an SVG image to the
// document's budget and reports whether it is still within it.
func (r *run) chargeSVG(im *svg.Image) bool {
	limit := or(r.g.SVGWorkLimit, maxSVGWork)
	if r.svgWork += im.Work(); r.svgWork > limit {
		r.fail(limitError("SVG work", int64(limit)))
		return false
	}
	return true
}

// fail records the first error raised where it cannot be returned directly.
func (r *run) fail(err error) {
	if r.err == nil {
		r.err = err
	}
}

// stop returns the error that ends the conversion early, if any: a
// recorded limit error or the cancellation of the context.
func (r *run) stop() error {
	if r.err != nil {
		return r.err
	}
	if total := or(r.g.MaxTotalResourceSize, DefaultMaxTotalResourceSize); r.net.fetched.Load() > total {
		r.err = limitError("bytes fetched", total)
		return r.err
	}
	if err := r.ctx.Err(); err != nil {
		r.err = fmt.Errorf("html2pdf: conversion stopped: %w", err)
	}
	return r.err
}

// WriteContext converts the document and writes the PDF to w. Canceling
// the context, or reaching its deadline, stops network loads, layout,
// painting and writing, and WriteContext then returns an error wrapping
// the context's error.
//
// Every conversion entry point (Write, Bytes, WriteFile, WriteFileContext,
// BytesContext, FromHTML, FromURL) runs through WriteContext. A panic during the conversion is returned as a
// *PanicError instead of crashing the caller's goroutine.
func (d *Document) WriteContext(ctx context.Context, w io.Writer) (err error) {
	defer func() {
		// runtime.Goexit is not a panic: recover returns nil and it goes on.
		if v := recover(); v != nil {
			err = &PanicError{Value: v, Stack: debug.Stack()}
		}
	}()
	return d.writeContext(ctx, w)
}

// ctxWriter fails writes once its context is done, which stops PDF
// serialization promptly.
type ctxWriter struct {
	ctx  context.Context //nolint:containedctx // the writer exists to fail writes once this context is done
	w    io.Writer
	hook func(stage string) // globalOptions.PanicHook
}

func (c ctxWriter) Write(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err //nolint:wrapcheck // an io.Writer returns the error that stopped it; writeContext adds the context
	}
	n, err := c.w.Write(p)
	if c.hook != nil {
		c.hook("write")
	}
	return n, err //nolint:wrapcheck // an io.Writer passes on its destination's error; writeContext adds the context
}

func (d *Document) writeContext(ctx context.Context, w io.Writer) error {
	r, err := d.render(ctx)
	if err != nil {
		return err
	}
	defer r.net.transports.close()
	if _, err := r.pdf.WriteTo(ctxWriter{ctx, w, d.opts.PanicHook}); err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("html2pdf: conversion stopped: %w", ctx.Err())
		}
		return fmt.Errorf("html2pdf: writing PDF: %w", err)
	}
	r.log.InfoContext(r.ctx, "Done")
	return nil
}

// render runs the conversion up to, but not including, PDF serialization.
func (d *Document) render(ctx context.Context) (*run, error) {
	if err := d.Err(); err != nil {
		return nil, err
	}
	if len(d.objects) == 0 {
		return nil, errNoObjects
	}
	if d.opts.PanicHook != nil {
		d.opts.PanicHook("render")
	}
	r := &run{d: d, ctx: ctx, g: &d.opts, log: d.opts.Logger, now: d.startTime(), svgs: map[string]*svg.Image{}}
	if r.log == nil {
		r.log = slog.New(slog.DiscardHandler)
	}
	done := false
	defer func() {
		// On an error or a panic nothing writes the PDF, so release the
		// connections here; writeContext closes them after a success.
		if !done {
			r.net.transports.close()
		}
	}()
	if err := r.convert(); err != nil {
		return nil, err
	}
	done = true
	return r, nil
}

// failure returns the log attributes of a load of u that failed with err.
func failure(u string, err error) []any {
	return []any{urlAttr(u), slog.Any(logError, err)}
}

// urlAttr is the url.full log attribute of s, without the user name and
// password a URL may carry (OpenTelemetry's url.full must not hold them).
func urlAttr(s string) slog.Attr {
	if u, err := url.Parse(s); err == nil && u.User != nil {
		u.User = nil
		s = u.String()
	}
	return slog.String(logURL, s)
}

// startTime returns the time the conversion is taken to happen at: the Now
// option, or else the current time, in the Location option's zone.
func (d *Document) startTime() time.Time {
	now := d.opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	if d.opts.Location != nil {
		now = now.In(d.opts.Location)
	}
	return now
}

func (r *run) convert() error {
	if err := r.setup(); err != nil {
		return err
	}
	// Load every document first: header heights and the TOC depend on them.
	if err := r.loadObjects(); err != nil {
		return err
	}
	if r.g.CSSPageRules {
		r.applyPageRules()
	}
	if err := r.prepareHeaders(); err != nil {
		return err
	}
	if r.noContentArea() {
		return errHeadersNoRoom
	}
	r.snapContent()
	if err := r.layoutAll(); err != nil {
		return err
	}
	r.log.InfoContext(r.ctx, "Printing pages (3/3)")
	return r.paint()
}

// setup checks the global options and sets up what every object shares:
// the page geometry and the fonts.
func (r *run) setup() error {
	g := r.g
	var err error
	if r.pw, r.ph, err = pageGeometry(g); err != nil {
		return err
	}
	if err := r.setMargins(); err != nil {
		return err
	}
	if r.noContentArea() {
		return errNoContentArea
	}
	r.fonts = r.newFonts()
	return nil
}

// newFonts returns a collection of the system fonts and AddFont's faces.
func (r *run) newFonts() *font.Collection {
	c := font.NewCollection()
	if r.d.newFonts != nil {
		c = r.d.newFonts()
	}
	c.AddFaces(r.d.fontFaces)
	return c
}

// noContentArea reports whether the margins leave less than a point of the
// page for content, once paper and margins are rounded to device pixels.
func (r *run) noContentArea() bool { return r.contentWidth() <= 1 || r.contentHeight() <= 1 }

// snapContent places the content area on whole device pixels at the layout
// resolution, as wkhtmltopdf's printer does: the paper and each margin are
// rounded separately, so content starts at the rounded top and left margins
// and the content size is the rounded paper less the rounded margins
// (measured with page breaks and drawing offsets on A4, A5, Letter and
// Legal, symmetric and asymmetric margins, 96 and 300 dpi).
func (r *run) snapContent() {
	k, px := r.devicePixels()
	r.cw, r.ch = r.contentWidth(), r.contentHeight()
	r.ml, r.mt = px(r.ml)/k, px(r.mt)/k
}

// contentWidth returns the content width in points on whole device pixels.
// Headers and footers are measured with it before the margins are final.
func (r *run) contentWidth() float64 {
	k, px := r.devicePixels()
	return (px(r.pw) - px(r.ml) - px(r.mr)) / k
}

// contentHeight returns the content height in points on whole device pixels.
func (r *run) contentHeight() float64 {
	k, px := r.devicePixels()
	return (px(r.ph) - px(r.mt) - px(r.mb)) / k
}

// devicePixels returns device pixels per point at the layout resolution and
// a function rounding a length in points to whole device pixels.
func (r *run) devicePixels() (k float64, px func(float64) float64) {
	k = float64(or(r.g.DPI, 96)) / 72
	return k, func(v float64) float64 { return math.Round(v * k) }
}

// setMargins sets the page margins from the Margin* options, 10mm where
// they are not set.
func (r *run) setMargins() error {
	g := r.g
	for _, m := range []struct {
		name, s string
		dst     *float64
	}{
		{"MarginTop", g.MarginTop, &r.mt},
		{"MarginRight", g.MarginRight, &r.mr},
		{"MarginBottom", g.MarginBottom, &r.mb},
		{"MarginLeft", g.MarginLeft, &r.ml},
	} {
		*m.dst = 10 * mm
		if m.s == "" {
			continue
		}
		v, err := parseUnitReal(m.s)
		if err != nil {
			return optionError(m.name, err)
		}
		*m.dst = v
	}
	return nil
}

// loadObjects loads the document of every page and cover object, leaving
// out those skipped, and sets up the TOC objects.
func (r *run) loadObjects() error {
	for _, o := range r.d.objects {
		if o.kind == kindTOC && o.toc.XSLStyleSheet != "" {
			return ErrXSLNotSupported
		}
		ld, err := newLoader(r.ctx, r.g, &o.opts, &r.net)
		if err != nil {
			return err
		}
		st := &objState{o: o, ld: ld}
		if o.kind == kindTOC {
			ld.local = true
		} else if ok, err := r.load(st); err != nil {
			return err
		} else if !ok {
			continue
		}
		r.objs = append(r.objs, st)
	}
	if len(r.objs) == 0 {
		return errNothingLoaded
	}
	return nil
}

// layoutAll lays out the page and cover objects, then the TOC objects,
// and checks the page count against MaxPages.
func (r *run) layoutAll() error {
	g := r.g
	r.log.InfoContext(r.ctx, "Loading pages (1/3)")
	for _, st := range r.objs {
		if st.o.kind != kindTOC {
			if err := r.layoutObject(st); err != nil {
				return err
			}
		}
	}
	if r.mediaErr != nil {
		return r.mediaErr
	}
	r.log.InfoContext(r.ctx, "Resolving links and table of contents (2/3)")
	if err := r.layoutTOCs(); err != nil {
		return err
	}
	if copies, limit := int64(max(g.Copies, 1)), r.limits().pages; int64(r.total)*copies > limit {
		return limitError(fmt.Sprintf("%d pages times %d copies", r.total, copies), limit)
	}
	if g.DumpOutline != "" {
		//nolint:gosec // G306: the outline is an output file the caller asked for, readable like the PDF (and as wkhtmltopdf writes it)
		if err := os.WriteFile(g.DumpOutline, []byte(r.outlineXML()), 0o644); err != nil {
			return fmt.Errorf("html2pdf: dumping outline: %w", err)
		}
	}
	return nil
}

// load fetches and parses the document of a page or cover object. It
// returns false when the object is to be skipped.
func (r *run) load(st *objState) (bool, error) {
	o := st.o
	var src string
	if o.hasHTML {
		st.ld.local = true
		st.setHTMLBase()
		src = o.html
	} else {
		var ok bool
		var err error
		if src, ok, err = r.fetchDocument(st, or(o.opts.LoadErrorHandling, LoadAbort)); !ok {
			return false, err
		}
	}
	st.doc = dom.Parse(src)
	if t := st.doc.Find("title"); t != nil {
		st.title = strings.Join(slices.Collect(ascii.Fields(t.Text())), " ")
	}
	st.meta = readDocMeta(st.doc)
	return true, nil
}

// setHTMLBase sets the URL of an object given as an HTML string: BaseURL,
// or else the working directory (the root of the FileSystem).
func (st *objState) setHTMLBase() {
	o := st.o
	st.url = o.opts.BaseURL
	if st.url == "" {
		if o.opts.FS != nil {
			st.url = "file:///"
		} else if wd, err := os.Getwd(); err == nil {
			st.url = fileURL(wd) + "/"
		}
		return
	}
	if strings.Contains(st.url, "://") {
		return
	}
	dir := strings.HasSuffix(st.url, "/") || strings.HasSuffix(st.url, string(os.PathSeparator))
	st.url = st.ld.inputURL(st.url)
	if dir && !strings.HasSuffix(st.url, "/") {
		st.url += "/" // a directory base: relative references resolve inside it
	}
}

// fetchDocument loads the document of a page or cover object given as a
// URL or file name and returns its source. A load error aborts the
// conversion, skips the object (ok is false) or is ignored, as handling
// says.
func (r *run) fetchDocument(st *objState, handling ErrorHandling) (src string, ok bool, err error) {
	o := st.o
	st.url = st.ld.inputURL(o.input)
	st.ld.local = strings.HasPrefix(st.url, "file:")
	r.log.InfoContext(r.ctx, "loading document", urlAttr(o.input))
	res := st.ld.fetch(st.url, true)
	if res.err != nil {
		switch handling {
		case LoadAbort:
			return "", false, fmt.Errorf("html2pdf: failed to load %s: %w", o.input, res.err)
		case LoadSkip:
			r.log.WarnContext(r.ctx, "skipping document that failed to load", failure(o.input, res.err)...)
			return "", false, nil
		case LoadIgnore:
			r.log.WarnContext(r.ctx, "failed to load document", failure(o.input, res.err)...)
		}
	}
	if res.url != "" && res.url != "data:" {
		st.url = res.url
	}
	src = decodeText(res.data, res.contentType, o.opts.Encoding, true)
	if ct := ascii.ToLower(res.contentType); strings.HasPrefix(ct, "text/plain") {
		src = "<pre>" + strings.NewReplacer("&", "&amp;", "<", "&lt;").Replace(src) + "</pre>"
	}
	return src, true, nil
}

// Smart shrinking factors of wkhtmltopdf's patched QtWebKit (WebCore's
// printingMinimumShrinkFactor and printingMaximumShrinkFactor).
const (
	minShrink = 1.25
	maxShrink = 2.0
)

// resourceError is the failure of a sub-resource. It unwraps like its
// error, except to an *HTTPError: that status is the resource's, not the
// document's, which callers such as the command map to exit codes.
type resourceError struct{ err error }

func (e resourceError) Error() string { return e.err.Error() }

func (e resourceError) Unwrap() error {
	if _, ok := errors.AsType[*HTTPError](e.err); ok {
		return nil
	}
	return e.err
}

// pageScale returns the size of a CSS pixel in points and the width in
// CSS px of the layout viewport for an object whose content area (the page
// inside its margins) is cw points wide. overflow is the right-most extent
// of the content laid out at the default width, or 0 before layout.
//
// This reproduces how wkhtmltopdf 0.12.6 maps CSS pixels to the page,
// measured from the "cm" matrices and font sizes in its output:
//
//   - The content area is first converted to pixels at 96 per inch:
//     w = cw / 0.75. With smart shrinking (the default) WebKit lays the
//     document out at a viewport 1.25 times wider than that and scales the
//     result down to fit, so one CSS px is 0.75/1.25 = 0.6pt, not 0.75pt.
//     This holds on every page size and margin measured (A3, A4, A5,
//     Letter, Legal, landscape, custom sizes, 0 to 25mm margins): the
//     inner scale was 0.8000 to 0.8008, the spread coming only from
//     whole pixels: the content width is whole device pixels (snapContent)
//     and the viewport is 1.25 times that, rounded down.
//   - Content wider than that viewport widens it, scaling further down, up
//     to 2 times w: a 1000px-wide element on A4 with 10mm margins (w≈717)
//     gave an inner scale of 0.717 (0.538pt/px), 1434px and wider gave 0.5 (0.375pt/px) with
//     the excess clipped.
//   - DisableSmartShrinking lays out at exactly w and does not scale: 1 CSS
//     px is 0.75pt and wide content is clipped.
//   - Zoom multiplies every CSS length (text 20px at zoom 1.5 is drawn at
//     30px) before the rules above, so the viewport in CSS px is divided by
//     the zoom and wide content reaches the 2x limit sooner.
//   - DPI and ViewportSize do not change the result: --dpi only changes the
//     device pixel size (font sizes are rounded to whole device pixels, a
//     difference of under 1% that is not reproduced), and --viewport-size
//     only affects the on-screen layout used before printing.
func pageScale(o *pageOptions, cw, overflow float64) (scale, vw float64) {
	zoom := or(o.Zoom, 1)
	w := cw * 96 / 72
	l := w // layout width in zoomed px
	if !o.DisableSmartShrinking {
		// WebKit lays out at whole pixels: the shrink viewport is rounded down.
		l = max(math.Floor(w*minShrink+1e-9), min(overflow*zoom, w*maxShrink))
	}
	return cw / l * zoom, l / zoom
}

// pageHeight returns the height of a page in CSS px for a content height
// in points: WebKit computes page rects in whole pixels, so content is cut
// into pages at multiples of this rounded height.
func pageHeight(ch, scale float64) float64 {
	return max(math.Round(ch/scale), 1)
}

func viewport(o *pageOptions, defW, defH float64) (w, h float64) {
	if _, err := fmt.Sscanf(ascii.ToLower(o.ViewportSize), "%fx%f", &w, &h); err == nil && w > 0 && h > 0 {
		return w, h
	}
	return defW, defH
}

// The media query environment, measured against wkhtmltopdf 0.12.6: media
// queries are evaluated once, against the on-screen viewport used before
// printing, never against the print layout width. That viewport is 0x0
// unless --viewport-size gives one, so max-width queries always match and
// min-width ones never do, whatever the page size, orientation, zoom or
// smart shrinking. The device (screen) is 1366x768 with a device pixel
// ratio of dpi/96.
const mediaDeviceWidth, mediaDeviceHeight = 1366, 768

// mediaViewport parses ViewportSize as wkhtmltopdf does for media queries:
// "WxH" with positive integers, or "N" for NxN; anything else (including
// "800x600px", "800.5x600" and "800X600") leaves the 0x0 default.
func mediaViewport(s string) (w, h float64, ok bool) {
	ws, hs, found := strings.Cut(s, "x")
	if !found {
		hs = ws
	}
	wi, err1 := strconv.Atoi(ws)
	hi, err2 := strconv.Atoi(hs)
	if err1 != nil || err2 != nil || wi <= 0 || hi <= 0 {
		return 0, 0, false
	}
	return float64(wi), float64(hi), true
}

// mediaOptions returns the media type and the environment media queries
// are evaluated against for an object laid out vw CSS px wide.
func (r *run) mediaOptions(o *pageOptions, vw float64) css.Options {
	mo := css.Options{
		Media:       "screen",
		DeviceWidth: mediaDeviceWidth, DeviceHeight: mediaDeviceHeight,
		DevicePixelRatio: float64(or(r.g.DPI, 96)) / 96,
	}
	if o.PrintMediaType {
		mo.Media = "print"
	}
	w, h, ok := mediaViewport(o.ViewportSize)
	if !ok && o.LayoutMediaQueries {
		// The page's content box in CSS px, as the page is first laid out.
		// Computed here, not read from r.cw and r.ch: headers and @page
		// rules build their styles before snapContent runs.
		w = vw
		if cw := r.contentWidth(); cw > 0 {
			h = vw * r.contentHeight() / cw
		}
	}
	mo.ViewportWidth, mo.ViewportHeight = w, h
	if o.LayoutMediaQueries {
		mo.DeviceWidth, mo.DeviceHeight = w, h
	}
	return mo
}

// styles builds the cascade for a parsed document: UA sheet, user sheet,
// and the document's own <link> and <style> sheets.
func (r *run) styles(doc *dom.Node, base *string, ld *loader, o *pageOptions, vw float64, sc *layout.StyleCache) *css.Cascade {
	if b := doc.Find("base"); b != nil && b.Attr("href") != "" {
		*base = css.ResolveURL(*base, b.Attr("href"))
	}
	sb := sheetBuilder{r: r, ld: ld, mo: r.mediaOptions(o, vw), cas: css.NewCascade()}
	sb.cas.SetBaseURL(*base)
	addUserAgentSheets(sb.cas, doc)
	if o.UserStyleSheet != "" {
		sb.addUserSheet(o.UserStyleSheet)
	}
	var links []string
	walkSheets(doc, sb.mo, *base, func(_ *dom.Node, href string) {
		if href != "" {
			links = append(links, href)
		}
	})
	ld.prefetch(ofKind(CacheStyleSheets, links))
	walkSheets(doc, sb.mo, *base, func(n *dom.Node, href string) {
		if href == "" {
			sb.add(n.Text(), *base, css.OriginAuthor, 0)
		} else if res := ld.fetchKind(href, CacheStyleSheets); res.err == nil {
			sb.add(decodeText(res.data, res.contentType, "", false), res.url, css.OriginAuthor, 0)
		} else {
			r.log.WarnContext(r.ctx, "failed to load style sheet", failure(href, res.err)...)
		}
	})
	if sb.remoteCSS || isRemote(*base) || remoteImages(doc) {
		r.prefetchImages(doc, *base, ld, o, sb.cas, sc)
	}
	return sb.cas
}

// addUserAgentSheets adds the user-agent style sheets that apply to doc.
func addUserAgentSheets(cas *css.Cascade, doc *dom.Node) {
	cas.SetQuirks(doc.Quirks())
	cas.Add(css.DefaultUA(), css.OriginUA)
	if doc.Quirks() {
		cas.Add(css.QuirksUA(), css.OriginUA)
	}
}

// sheetBuilder adds the style sheets of a document, and those they import,
// to its cascade.
type sheetBuilder struct {
	r         *run
	ld        *loader
	mo        css.Options // the media query environment
	cas       *css.Cascade
	seen      map[string]bool // imports fetched so far, made by the first
	remoteCSS bool            // whether a sheet may refer to http(s) resources
}

// addUserSheet adds the UserStyleSheet named by name.
func (sb *sheetBuilder) addUserSheet(name string) {
	u := sb.ld.inputURL(name)
	if res := sb.ld.fetch(u, true); res.err == nil {
		sb.add(decodeText(res.data, res.contentType, "", false), u, css.OriginUser, 0)
	} else {
		sb.r.log.WarnContext(sb.r.ctx, "failed to load user style sheet", failure(name, res.err)...)
	}
}

// maxImportDepth is how deeply @import rules are followed.
const maxImportDepth = 8

// add parses a style sheet with base URL baseURL, adds the sheets it
// imports and then the sheet itself to the cascade, and declares its
// @font-face rules. depth counts the @import rules that led to it.
func (sb *sheetBuilder) add(src, baseURL string, origin css.Origin, depth int) {
	so := sb.mo
	so.BaseURL = baseURL
	sheet := css.Parse(src, so)
	sb.remoteCSS = sb.remoteCSS || isRemote(baseURL) || mentionsHTTP(src)
	// Everything below fetches each unseen import; load them together
	// first. The @font-face sources are fetched when layout needs them,
	// and those it will need prefetched by prefetchImages.
	var pre []fetchReq
	if depth < maxImportDepth {
		for _, imp := range sheet.Imports {
			if !sb.seen[imp] {
				pre = append(pre, fetchReq{imp, CacheStyleSheets})
			}
		}
	}
	sb.ld.prefetch(pre)
	if depth < maxImportDepth {
		sb.addImports(sheet.Imports, origin, depth)
	}
	for _, ff := range sheet.FontFaces {
		sb.r.addFontFace(ff, sb.ld)
	}
	sb.cas.Add(sheet, origin)
}

// addImports fetches and adds the sheets a sheet imports that have not
// been seen yet.
func (sb *sheetBuilder) addImports(imports []string, origin css.Origin, depth int) {
	for _, imp := range imports {
		if sb.seen[imp] {
			continue
		}
		if sb.seen == nil {
			sb.seen = map[string]bool{}
		}
		sb.seen[imp] = true
		if res := sb.ld.fetchKind(imp, CacheStyleSheets); res.err == nil {
			sb.add(decodeText(res.data, res.contentType, "", false), res.url, origin, depth+1)
		} else {
			sb.r.log.WarnContext(sb.r.ctx, "failed to load style sheet", failure(imp, res.err)...)
		}
	}
}

// walkSheets calls fn for the <style> and <link rel=stylesheet> elements of
// doc that apply in the media environment mo, in document order, passing
// the URL of linked sheets resolved against base ("" for <style>). The
// prefetch of linked sheets and the sequential pass of styles both use it,
// so they agree on which sheets a media attribute excludes.
func walkSheets(doc *dom.Node, mo css.Options, base string, fn func(n *dom.Node, href string)) {
	doc.Walk(func(n *dom.Node) bool {
		if n.Type != dom.ElementNode {
			return true
		}
		switch n.Tag {
		case "style":
			if css.MatchMediaAttr(n.Attr("media"), mo) {
				fn(n, "")
			}
			return false
		case "link":
			if isStyleSheetLink(n) && n.Attr("href") != "" && css.MatchMediaAttr(n.Attr("media"), mo) {
				fn(n, css.ResolveURL(base, n.Attr("href")))
			}
			return false
		}
		return true
	})
}

// isStyleSheetLink reports whether a <link> element links a style sheet
// that is not an alternate one.
func isStyleSheetLink(n *dom.Node) bool {
	isSheet := false
	for v := range ascii.Fields(ascii.ToLower(n.Attr("rel"))) {
		if v == "stylesheet" {
			isSheet = true
		}
		if v == "alternate" {
			return false
		}
	}
	return isSheet
}

// mentionsHTTP reports whether s may hold an http or https URL.
func mentionsHTTP(s string) bool {
	for i := 0; ; {
		j := strings.IndexAny(s[i:], "hH")
		if j < 0 {
			return false
		}
		i += j
		if len(s)-i >= 4 && strings.EqualFold(s[i:i+4], "http") {
			return true
		}
		i++
	}
}

// remoteImages reports whether an element of doc may refer to an http or
// https image through its src or style attribute. Without such references,
// a document with a local base URL and local style sheets has no remote
// images to prefetch.
func remoteImages(doc *dom.Node) bool {
	found := false
	doc.Walk(func(n *dom.Node) bool {
		if found || n.Type != dom.ElementNode {
			return !found
		}
		found = mentionsHTTP(n.Attr("src")) || mentionsHTTP(n.Attr("style"))
		return !found
	})
	return found
}

// prefetchImages loads the images that laying out doc will ask imageSize
// for, and the @font-face fonts it will load, concurrently, before the
// layout asks for them one at a time.
func (r *run) prefetchImages(doc *dom.Node, base string, ld *loader, o *pageOptions, cas *css.Cascade, sc *layout.StyleCache) {
	if ld.prefetchWorkers() == 0 {
		return // spare the walk
	}
	images, fonts := layout.Resources(doc, layout.Config{
		Cascade:      cas,
		Fonts:        r.fontsFor(ld),
		ResolveURL:   resolver(o, base),
		NoImages:     o.NoImages,
		NoBackground: o.NoBackground,
		MinFontSize:  float64(o.MinimumFontSize),
		Styles:       sc,
	})
	ld.prefetch(append(ofKind(CacheImages, images), ofKind(CacheFonts, fonts)...))
}

// resolver resolves the references of a document laid out with base URL
// base.
func resolver(o *pageOptions, base string) func(string) string {
	return func(ref string) string {
		if o.KeepRelativeLinks && !strings.Contains(ref, ":") {
			return ref
		}
		return css.ResolveURL(base, ref)
	}
}

// imageSize reports the pixel size of an image resource.
func (r *run) imageSize(ld *loader, o *pageOptions) func(string) (int, int, bool) {
	return func(u string) (int, int, bool) {
		if im := r.svgImage(ld, u); im != nil {
			return int(math.Ceil(im.Width)), int(math.Ceil(im.Height)), true
		}
		res := ld.fetchKind(u, CacheImages)
		err := res.err // res is shared through the cache: never set its error
		if err == nil {
			w, h, sizeErr := pdf.ImageSize(res.data)
			if sizeErr == nil {
				return w, h, true
			}
			err = innerError{sizeErr, "pdf: image: "}
		}
		short := u
		if len(short) > 80 { // long data: URLs
			short = strings.ToValidUTF8(short[:80], "") + "…"
		}
		if or(o.LoadMediaErrorHandling, LoadIgnore) == LoadAbort && r.mediaErr == nil {
			r.mediaErr = fmt.Errorf("html2pdf: failed to load %s: %w", short, resourceError{err})
		}
		r.log.WarnContext(r.ctx, "failed to load resource", failure(short, err)...)
		return 0, 0, false
	}
}

func (r *run) layoutConfig(st *objState, base string, vw, pageH float64) layout.Config {
	o := &st.o.opts
	_, vh := viewport(o, vw, pageH)
	if vh == 0 {
		vh = r.ch / st.scale
	}
	return layout.Config{
		Width: vw, PageHeight: pageH, ViewportHeight: vh,
		Fonts: r.fontsFor(st.ld), Cascade: st.cascade,
		ResolveURL: resolver(o, base),
		ImageSize:  r.imageSize(st.ld, o),
		InlineSVG: func(n *dom.Node, inherited map[string]string, rootFontSize float64) (string, float64, float64, bool) {
			if st.svgIDs == nil {
				st.svgIDs = svg.NewIDIndex(n)
			}
			so := r.svgOptions(st.ld, base)
			so.Cascade, so.Inherited, so.IDs, so.RootFontSize = st.cascade, inherited, st.svgIDs, rootFontSize
			im, err := svg.Parse(n, so)
			if err != nil {
				r.log.WarnContext(r.ctx, "invalid inline SVG", slog.Any(logError, err))
				return "", 0, 0, false
			}
			key := fmt.Sprintf("inline-svg:%p", n)
			r.svgs[key] = im
			if !r.chargeSVG(im) {
				return "", 0, 0, false
			}
			return key, im.Width, im.Height, true
		},
		MissingGlyph: r.missingGlyph,
		MinFontSize:  float64(o.MinimumFontSize),
		Styles:       st.styleCache(),
		NoImages:     o.NoImages,
		NoBackground: o.NoBackground,
		Forms:        o.EnableForms,
		Tagged:       r.g.tagged,
		MaxPages:     r.limits().pages,
		Check: func(boxes int) error {
			if err := r.stop(); err != nil {
				return err
			}
			if limit := r.limits().boxes; int64(boxes) > limit {
				return limitError("layout boxes", limit)
			}
			return nil
		},
	}
}

// layoutObject lays out a loaded object and slices the result into pages.
func (r *run) layoutObject(st *objState) error {
	o := &st.o.opts
	cw, ch := r.cw, r.ch
	st.scale, st.vw = pageScale(o, cw, 0)
	st.pageH = pageHeight(ch, st.scale)
	base := st.url
	if st.cascade == nil {
		st.cascade = r.styles(st.doc, &base, st.ld, o, st.vw, st.styleCache())
	} else if st.base != "" {
		base = st.base
	}
	st.res = layout.Layout(st.doc, r.layoutConfig(st, base, st.vw, st.pageH))
	if st.res.Err != nil {
		return st.res.Err
	}
	if over := st.res.Overflow; over > st.vw+1 && !o.DisableSmartShrinking {
		// smart shrinking: widen the viewport to the content and scale down
		st.scale, st.vw = pageScale(o, cw, over)
		st.pageH = pageHeight(ch, st.scale)
		cfg := r.layoutConfig(st, base, st.vw, st.pageH)
		cfg.Prior = st.res.Prior
		st.res = layout.Layout(st.doc, cfg)
		if st.res.Err != nil {
			return st.res.Err
		}
	}
	st.res.Prior = nil // only a smart-shrink relayout uses it
	st.styles = nil    // the layouts are done: keep one object's styles at a time
	return r.slice(st)
}

// slice distributes the display list over pages and collects headings and
// anchors.
func (r *run) slice(st *objState) error {
	pages := layout.PageCount(st.res.Height, st.pageH)
	if limit := r.limits().pages; pages > float64(limit) { // also catches +Inf
		return limitError(fmt.Sprintf("document of %s pages", strconv.FormatFloat(pages, 'g', 15, 64)), limit)
	}
	st.pages = int(pages)
	pager := layout.NewPager(st.pages, st.pageH)
	st.anchors = map[string]float64{}
	st.headings = nil
	for i := range st.res.Items {
		it := &st.res.Items[i]
		switch it.Kind {
		case layout.IAnchor:
			if _, dup := st.anchors[it.Anchor]; !dup {
				st.anchors[it.Anchor] = it.Y
			}
		case layout.IHeading:
			p := pager.PageOf(it.Y)
			st.headings = append(st.headings, heading{
				level: it.Heading, title: it.Text, page: p,
				y: it.Y - float64(p)*st.pageH, x: it.X, w: it.W, h: it.H,
			})
		default:
			pager.Place(*it)
		}
	}
	pager.Close()
	st.buckets = pager.Pages
	st.sections = sections(st.headings)
	return nil
}

// svgOptions returns the options for parsing SVG whose own references
// resolve against base.
func (r *run) svgOptions(ld *loader, base string) svg.Options {
	return svg.Options{
		Fonts: r.fontsFor(ld),
		LoadImage: func(ref svg.ImageRef) ([]byte, error) {
			from := ref.Base
			if from == "" {
				from = base
			}
			res := ld.fetchKind(css.ResolveURL(from, ref.Href), CacheImages)
			return res.data, res.err
		},
		Warn: func(err error) {
			if ie, ok := errors.AsType[*svg.ImageError](err); ok {
				r.log.WarnContext(r.ctx, "failed to load SVG image", failure(ie.Ref.Href, ie.Err)...)
				return
			}
			r.log.WarnContext(r.ctx, "problem in SVG", slog.Any(logError, err))
		},
	}
}

// svgImage returns the parsed SVG behind a URL, or nil if the resource is
// not an SVG document.
func (r *run) svgImage(ld *loader, u string) *svg.Image {
	if im, ok := r.svgs[u]; ok {
		return im
	}
	var im *svg.Image
	if res := ld.fetchKind(u, CacheImages); res.err == nil && svg.IsSVG(res.data) {
		parsed, err := svg.ParseBytes(res.data, r.svgOptions(ld, res.url))
		if err != nil {
			r.log.WarnContext(r.ctx, "failed to parse SVG image", failure(u, err)...)
		} else {
			im = parsed
			r.chargeSVG(parsed)
		}
	}
	if !datauri.Is(u) || len(u) < 4096 {
		r.svgs[u] = im
	}
	return im
}

// vector returns the painter callback that draws SVG images.
func (r *run) vector(ld *loader, pg *pdf.Page) func(string) func(x, y, w, h float64) {
	return func(u string) func(x, y, w, h float64) {
		im := r.svgs[u]
		if im == nil && !strings.HasPrefix(u, "inline-svg:") {
			im = r.svgImage(ld, u)
		}
		if im == nil {
			return nil
		}
		return func(x, y, w, h float64) {
			if !r.chargeSVG(im) {
				return
			}
			im.Draw(r.pdf, pg, x, y, w, h)
		}
	}
}

// pdfImage returns the PDF image for a resource drawn at w×h points.
func (r *run) pdfImage(ld *loader, u string, wPt, hPt float64) *pdf.Image {
	res := ld.fetchKind(u, CacheImages)
	if res.err != nil {
		return nil
	}
	dpi, quality := float64(or(r.g.ImageDPI, 600)), or(r.g.ImageQuality, 94)
	if r.g.LowQuality {
		dpi, quality = min(dpi, 150), min(quality, 60)
	}
	opts := pdf.ImageOptions{
		Gray: r.g.Grayscale, JPEGQuality: quality,
		MaxWidth: int(math.Ceil(wPt / 72 * dpi)), MaxHeight: int(math.Ceil(hPt / 72 * dpi)),
	}
	img, err := r.pdf.AddImage(res.data, opts)
	if err != nil {
		if errors.Is(err, pdf.ErrImageBudget) {
			r.fail(limitError("decoded image pixels", r.limits().totalPixels))
		}
		return nil
	}
	return img
}

// paint writes every page of every object to the PDF.
func (r *run) paint() error {
	g := r.g
	r.pdf = pdf.New()
	r.pdf.SetImageLimits(r.limits().imagePixels, r.limits().totalPixels)
	r.pdf.SetCompression(!g.NoPDFCompression)
	r.pdf.SetGrayscale(g.Grayscale)
	r.setMetadata()
	if err := r.setSecurity(); err != nil {
		return err
	}
	if err := r.startTagging(); err != nil {
		return err
	}

	if err := r.paintPages(max(g.Copies, 1)); err != nil {
		return err
	}
	if err := r.stop(); err != nil {
		return err
	}
	if !g.NoOutline {
		r.addOutline(nil, r.outline)
	}
	return r.checkPDFA()
}

// pageIndex maps a document page to its (first) index in the PDF.
func (r *run) pageIndex(p int) int {
	if r.g.NoCollate {
		return p * max(r.g.Copies, 1)
	}
	return p
}

// pageJob is a page of an object to paint.
type pageJob struct {
	st    *objState
	local int
}

// paintPages paints every page of every object, copies times, in the
// order collation asks for.
func (r *run) paintPages(copies int) error {
	var jobs []pageJob
	for _, st := range r.objs {
		for p := range st.pages {
			jobs = append(jobs, pageJob{st, p})
		}
	}
	if r.g.NoCollate {
		for _, j := range jobs {
			for c := range copies {
				if err := r.drawJob(j, c); err != nil {
					return err
				}
			}
		}
		return nil
	}
	for c := range copies {
		for _, j := range jobs {
			if err := r.drawJob(j, c); err != nil {
				return err
			}
		}
	}
	return nil
}

// drawJob adds a PDF page and paints copy c of a page on it.
func (r *run) drawJob(j pageJob, c int) error {
	if err := r.stop(); err != nil {
		return err
	}
	if r.g.PanicHook != nil {
		r.g.PanicHook("paint")
	}
	pg := r.pdf.AddPage(r.pw, r.ph)
	r.copy = c
	r.paintPage(pg, j.st, j.local, c == 0)
	return nil
}

// addOutline adds outline items, and their children, under parent.
func (r *run) addOutline(parent *pdf.OutlineItem, items []*outlineItem) {
	for _, it := range items {
		node := r.pdf.AddOutline(parent, it.title, r.pageIndex(it.page), it.y)
		r.addOutline(node, it.kids)
	}
}

// dest resolves an internal link target to a document page and a y
// position in points.
func (r *run) dest(st *objState, name string) (page int, y float64, ok bool) {
	if dy, found := st.anchors[name]; found {
		p := min(int(math.Floor((dy+0.01)/st.pageH)), st.pages-1)
		return st.first + p, r.mt + (dy-float64(p)*st.pageH)*st.scale, true
	}
	if strings.HasPrefix(name, "__toc_") {
		var i int
		if _, err := fmt.Sscanf(name, "__toc_%d", &i); err == nil && i >= 0 && i < len(r.flat) {
			return r.flat[i].page, r.flat[i].y, true
		}
	}
	return 0, 0, false
}

// canvasHeight returns how far down page local of an object, in points from
// the top of the content area, the canvas background is painted.
//
// wkhtmltopdf paints the canvas background (the root's or, failing that,
// the body's, CSS 2.1 §14.2) across the full width of the content area,
// never into the page margins, and down to the bottom of the document: the
// pages before the last are filled, the last only as far as the content
// reaches. In quirks mode (no or a legacy doctype) the root is at least one
// page tall, so a short document still fills its page.
func (r *run) canvasHeight(st *objState, local int) float64 {
	docH := st.res.Height
	if st.doc.Quirks() {
		docH = max(docH, st.pageH)
	}
	h := min(docH-float64(local)*st.pageH, st.pageH)
	return max(h, 0) * st.scale
}

func (r *run) paintPage(pg *pdf.Page, st *objState, local int, first bool) {
	o := &st.o.opts
	cw, ch := r.cw, r.ch
	yOff := float64(local) * st.pageH
	items := st.buckets[local]

	pg.Save()
	pg.ClipRect(r.ml, r.mt, cw, ch)
	if bg := st.res.Background; bg.A > 0 && !o.NoBackground {
		pg.BeginArtifact(pdf.ArtifactPlain) // with TaggedPDF
		pg.SetFillColor(bg.R, bg.G, bg.B)
		pg.FillRect(r.ml, r.mt, cw, r.canvasHeight(st, local))
		pg.EndMarked()
	}
	pg.Translate(r.ml, r.mt-yOff*st.scale)
	pg.Scale(st.scale, st.scale)
	painter := &layout.Painter{Page: pg, Vector: r.vector(st.ld, pg), Image: func(u string, w, h float64) *pdf.Image {
		return r.pdfImage(st.ld, u, w*st.scale, h*st.scale)
	}, Stop: func() bool { return r.stop() != nil }, Struct: r.structFunc(st)}
	painter.Draw(items)
	pg.Restore()

	a := annotPainter{r: r, pg: pg, st: st, local: local, yOff: yOff}
	a.paint(items, first)
	pg.SetAnnotTag(nil, "")
	// back links from headings to their table of contents entry
	if o.EnableTOCBackLinks && st.o.kind == kindPage {
		r.paintBackLinks(pg, st, local)
	}
	if st.o.kind != kindCover {
		vars := r.vars(st, local)
		if st.header != nil {
			r.paintHF(pg, st, st.header, vars)
		}
		if st.footer != nil {
			r.paintHF(pg, st, st.footer, vars)
		}
	}
}

// paintBackLinks links the headings on page local of an object back to
// their table of contents entries.
func (r *run) paintBackLinks(pg *pdf.Page, st *objState, local int) {
	for _, oi := range r.flat {
		if oi.obj != st || oi.localPage != local || oi.backPage < 0 {
			continue
		}
		pg.LinkGoTo(r.ml+oi.hx*st.scale, oi.y, oi.hw*st.scale, max(oi.hh*st.scale, 1), r.pageIndex(oi.backPage), oi.backY)
	}
}

// annotPainter adds the link and form field annotations of a page of an
// object.
type annotPainter struct {
	r     *run
	pg    *pdf.Page
	st    *objState
	local int
	yOff  float64 // the top of the page in document px
}

// paint adds the annotations of the page's items; form fields only on
// the first copy of a page.
func (a *annotPainter) paint(items []layout.Item, first bool) {
	r := a.r
	cw, ch := r.cw, r.ch
	// The content area and the overflow clips enclosing an item, in points.
	clips := [][4]float64{{r.ml, r.mt, r.ml + cw, r.mt + ch}}
	for i := range items {
		it := &items[i]
		clip := clips[len(clips)-1]
		switch it.Kind {
		case layout.IClipPush:
			x, y, w, h, _ := a.rect(it, clip)
			clips = append(clips, [4]float64{x, y, max(x+w, x), max(y+h, y)})
		case layout.IClipPop:
			if len(clips) > 1 {
				clips = clips[:len(clips)-1]
			}
		case layout.ILink:
			a.link(it, clip)
		case layout.IField:
			if first {
				a.field(it, clip, i)
			}
		default: // painted by the Painter
		}
	}
}

// rect converts an item's box to page points, clipped to c, the content
// area and the overflow clips enclosing the item.
func (a *annotPainter) rect(it *layout.Item, c [4]float64) (x, y, w, h float64, ok bool) {
	r, st := a.r, a.st
	x0 := max(r.ml+it.X*st.scale, c[0])
	y0 := max(r.mt+(it.Y-a.yOff)*st.scale, c[1])
	x1 := min(r.ml+(it.X+it.W)*st.scale, c[2])
	y1 := min(r.mt+(it.Y+it.H-a.yOff)*st.scale, c[3])
	return x0, y0, x1 - x0, y1 - y0, x1 > x0 && y1 > y0
}

// link adds the annotation of a link, clipped to clip: to a destination
// in the document, or to a URI.
func (a *annotPainter) link(it *layout.Item, clip [4]float64) {
	x, y, w, h, ok := a.rect(it, clip)
	if !ok {
		return
	}
	r, st, pg, o := a.r, a.st, a.pg, &a.st.o.opts
	pg.SetAnnotTag(r.annotElem(st, it.Tag, pdf.StructLink))
	href := it.URL
	if isSelfLink(href, st.url) {
		href = href[len(st.url):]
	}
	if strings.HasPrefix(href, "#") {
		if o.DisableInternalLinks {
			return
		}
		if p, dy, found := r.dest(st, href[1:]); found {
			pg.LinkGoTo(x, y, w, h, r.pageIndex(p), dy)
		}
	} else if !o.DisableExternalLinks {
		pg.LinkURI(x, y, w, h, href)
	}
}

// isSelfLink reports whether href is a link to a fragment of the document
// at doc, which is not empty: whether it starts with doc + "#".
func isSelfLink(href, doc string) bool {
	return doc != "" && len(href) > len(doc) && href[len(doc)] == '#' && strings.HasPrefix(href, doc)
}

// field adds the widget annotation, clipped to clip, of the form field at
// index i of the page's items.
func (a *annotPainter) field(it *layout.Item, clip [4]float64, i int) {
	x, y, w, h, ok := a.rect(it, clip)
	if !ok {
		return
	}
	r, st, pg := a.r, a.st, a.pg
	pg.SetAnnotTag(r.annotElem(st, it.Tag, pdf.StructForm))
	name := it.Name
	if name == "" {
		name = fmt.Sprintf("field%d_%d", st.first+a.local, i)
	}
	if it.Field == layout.FieldCheckbox {
		pg.Checkbox(name, it.On, x, y, w, h)
	} else {
		pg.TextField(name, it.Text, x, y, w, h, it.Size*st.scale, it.Field == layout.FieldMultiline)
	}
}

// styleCache returns the style cache that the object's layouts share.
func (st *objState) styleCache() *layout.StyleCache {
	if st.styles == nil {
		st.styles = layout.NewStyleCache()
	}
	return st.styles
}
