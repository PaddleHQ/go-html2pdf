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
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"

	"github.com/PaddleHQ/go-html2pdf/internal/css"
	"github.com/PaddleHQ/go-html2pdf/internal/dom"
	"github.com/PaddleHQ/go-html2pdf/internal/font"
	"github.com/PaddleHQ/go-html2pdf/internal/layout"
	"github.com/PaddleHQ/go-html2pdf/internal/pdf"
)

// Errors of invalid documents and options. Their text is part of the
// behavior callers see; the variables only let them be wrapped.
var (
	errNoObjects           = errors.New("html2pdf: document has no objects")
	errNothingLoaded       = errors.New("html2pdf: no document could be loaded")
	errNoContentArea       = errors.New("html2pdf: margins leave no room for content")
	errUnknownLogLevel     = errors.New("html2pdf: unknown log level")
	errUnknownErrorHandler = errors.New("html2pdf: unknown error handler")
)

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

const (
	logNone = iota
	logError
	logWarn
	logInfo
)

// objState is the conversion state of one object.
type objState struct {
	o       *object
	ld      *loader
	url     string
	doc     *dom.Node
	cascade *css.Cascade

	scale float64 // points per CSS pixel
	vw    float64 // viewport width in px
	pageH float64 // page height in px

	res     *layout.Result
	pages   int
	buckets [][]layout.Item
	anchors map[string]float64 // name → document y in px
}

type run struct {
	d    *Document
	ctx  context.Context //nolint:containedctx // a run is one conversion, and its context is the conversion's
	g    *globalOptions
	logf func(level int, format string, args ...any)

	pw, ph         float64 // page size, points
	mt, mr, mb, ml float64 // margins, points
	fonts          *font.Collection
	objs           []*objState
	mediaErr       error
}

// render runs the conversion up to, but not including, PDF serialization.
func (d *Document) render(ctx context.Context) (*run, error) {
	if len(d.objects) == 0 {
		return nil, errNoObjects
	}
	r := &run{d: d, ctx: ctx, g: &d.opts}
	level, err := d.logLevel()
	if err != nil {
		return nil, err
	}
	r.logf = d.logger(level)
	if err := r.convert(); err != nil {
		return nil, err
	}
	return r, nil
}

// logLevel returns the most verbose level of the messages logged.
func (d *Document) logLevel() (int, error) {
	level := logInfo
	switch strings.ToLower(d.opts.LogLevel) {
	case "none":
		level = logNone
	case "error":
		level = logError
	case "warn":
		level = logWarn
	case "", "info":
	default:
		return 0, fmt.Errorf("%w %q", errUnknownLogLevel, d.opts.LogLevel)
	}
	if d.opts.Quiet {
		level = logNone
	}
	return level, nil
}

// logger returns the logf function of a run, which writes the messages up
// to level to the Logger.
func (d *Document) logger(level int) func(l int, format string, args ...any) {
	return func(l int, format string, args ...any) {
		if d.opts.log != nil && l <= level {
			prefix := [...]string{"", "Error: ", "Warning: ", ""}[l]
			_, _ = fmt.Fprintf(d.opts.log, prefix+format+"\n", args...) // a failing logger must not fail the conversion
		}
	}
}

func (r *run) convert() error {
	if err := r.setup(); err != nil {
		return err
	}
	// Load every document first: header heights and the TOC depend on them.
	if err := r.loadObjects(); err != nil {
		return err
	}
	if r.pw-r.ml-r.mr <= 1 || r.ph-r.mt-r.mb <= 1 {
		return errNoContentArea
	}
	return r.layoutAll()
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
	r.fonts = font.NewCollection()
	return nil
}

// setMargins sets the page margins from the Margin* options, 10mm where
// they are not set.
func (r *run) setMargins() error {
	g := r.g
	for _, m := range []struct {
		s   string
		dst *float64
	}{{g.MarginTop, &r.mt}, {g.MarginRight, &r.mr}, {g.MarginBottom, &r.mb}, {g.MarginLeft, &r.ml}} {
		*m.dst = 10 * mm
		if m.s == "" {
			continue
		}
		v, err := parseUnitReal(m.s)
		if err != nil {
			return err
		}
		*m.dst = v
	}
	return nil
}

// loadObjects loads the document of every page and cover object, leaving
// out those skipped.
func (r *run) loadObjects() error {
	for _, o := range r.d.objects {
		ld, err := newLoader(r.ctx, &o.opts, r.logf)
		if err != nil {
			return err
		}
		st := &objState{o: o, ld: ld}
		if ok, err := r.load(st); err != nil {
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

// layoutAll lays out the page and cover objects and numbers their pages.
func (r *run) layoutAll() error {
	r.logf(logInfo, "Loading pages (1/3)")
	for _, st := range r.objs {
		if err := r.layoutObject(st); err != nil {
			return err
		}
	}
	if r.mediaErr != nil {
		return r.mediaErr
	}
	return nil
}

// The values of LoadErrorHandling and LoadMediaErrorHandling.
const (
	handleAbort  = "abort"
	handleIgnore = "ignore"
	handleSkip   = "skip"
)

func errorHandling(s, def string) (string, error) {
	switch v := strings.ToLower(or(s, def)); v {
	case handleAbort, handleIgnore, handleSkip:
		return v, nil
	}
	return "", fmt.Errorf("%w %q (want abort, ignore or skip)", errUnknownErrorHandler, s)
}

// load fetches and parses the document of a page or cover object. It
// returns false when the object is to be skipped.
func (r *run) load(st *objState) (bool, error) {
	o := st.o
	handling, err := errorHandling(o.opts.LoadErrorHandling, handleAbort)
	if err != nil {
		return false, err
	}
	if _, err := errorHandling(o.opts.LoadMediaErrorHandling, handleIgnore); err != nil {
		return false, err
	}
	var src string
	if o.hasHTML {
		st.ld.local = true
		st.setHTMLBase()
		src = o.html
	} else {
		var ok bool
		if src, ok, err = r.fetchDocument(st, handling); !ok {
			return false, err
		}
	}
	st.doc = dom.Parse(src)
	return true, nil
}

// setHTMLBase sets the URL of an object given as an HTML string: BaseURL,
// or else the working directory.
func (st *objState) setHTMLBase() {
	o := st.o
	st.url = o.opts.BaseURL
	if st.url == "" {
		if wd, err := os.Getwd(); err == nil {
			st.url = fileURL(wd) + "/"
		}
		return
	}
	if strings.Contains(st.url, "://") {
		return
	}
	dir := strings.HasSuffix(st.url, "/") || strings.HasSuffix(st.url, string(os.PathSeparator))
	st.url = inputURL(st.url)
	if dir && !strings.HasSuffix(st.url, "/") {
		st.url += "/" // a directory base: relative references resolve inside it
	}
}

// fetchDocument loads the document of a page or cover object given as a
// URL or file name and returns its source. A load error aborts the
// conversion, skips the object (ok is false) or is ignored, as handling
// says.
func (r *run) fetchDocument(st *objState, handling string) (src string, ok bool, err error) {
	o := st.o
	st.url = inputURL(o.input)
	st.ld.local = strings.HasPrefix(st.url, "file:")
	r.logf(logInfo, "Loading %s", o.input)
	res := st.ld.fetch(st.url, true)
	if res.err != nil {
		switch handling {
		case handleAbort:
			return "", false, fmt.Errorf("html2pdf: failed to load %s: %w", o.input, res.err)
		case handleSkip:
			r.logf(logWarn, "skipping %s: %v", o.input, res.err)
			return "", false, nil
		}
		r.logf(logWarn, "failed to load %s: %v", o.input, res.err)
	}
	if res.url != "" && res.url != "data:" {
		st.url = res.url
	}
	src = decodeText(res.data, res.contentType, o.opts.Encoding, true)
	if ct := strings.ToLower(res.contentType); strings.HasPrefix(ct, "text/plain") {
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
//     wkhtmltopdf rounding the content width to whole device pixels.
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
		l = math.Max(w*minShrink, math.Min(overflow*zoom, w*maxShrink))
	}
	return cw / l * zoom, l / zoom
}

func viewport(o *pageOptions, defW, defH float64) (w, h float64) {
	if _, err := fmt.Sscanf(strings.ToLower(o.ViewportSize), "%fx%f", &w, &h); err == nil && w > 0 && h > 0 {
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
		w = vw
		if cw := r.pw - r.ml - r.mr; cw > 0 {
			h = vw * (r.ph - r.mt - r.mb) / cw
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
func (r *run) styles(doc *dom.Node, base *string, ld *loader, o *pageOptions, vw float64) *css.Cascade {
	if b := doc.Find("base"); b != nil && b.Attr("href") != "" {
		*base = resolveURL(*base, b.Attr("href"))
	}
	sb := sheetBuilder{r: r, ld: ld, mo: r.mediaOptions(o, vw), cas: css.NewCascade()}
	sb.cas.SetBaseURL(*base)
	addUserAgentSheets(sb.cas, doc)
	if o.UserStyleSheet != "" {
		sb.addUserSheet(o.UserStyleSheet)
	}
	walkSheets(doc, sb.mo, *base, func(n *dom.Node, href string) {
		if href == "" {
			sb.add(n.Text(), *base, css.OriginAuthor, 0)
		} else if res := ld.fetch(href, false); res.err == nil {
			sb.add(decodeText(res.data, res.contentType, "", false), res.url, css.OriginAuthor, 0)
		} else {
			r.logf(logWarn, "failed to load style sheet %s: %v", href, res.err)
		}
	})
	return sb.cas
}

// addUserAgentSheets adds the user-agent style sheets that apply to doc.
func addUserAgentSheets(cas *css.Cascade, doc *dom.Node) {
	cas.Add(css.DefaultUA(), css.OriginUA)
	if doc.Quirks() {
		cas.Add(css.QuirksUA(), css.OriginUA)
	}
}

// sheetBuilder adds the style sheets of a document, and those they import,
// to its cascade.
type sheetBuilder struct {
	r    *run
	ld   *loader
	mo   css.Options // the media query environment
	cas  *css.Cascade
	seen map[string]bool // imports fetched so far, made by the first
}

// addUserSheet adds the UserStyleSheet named by name.
func (sb *sheetBuilder) addUserSheet(name string) {
	u := inputURL(name)
	if res := sb.ld.fetch(u, true); res.err == nil {
		sb.add(decodeText(res.data, res.contentType, "", false), u, css.OriginUser, 0)
	} else {
		sb.r.logf(logWarn, "failed to load user style sheet %s: %v", name, res.err)
	}
}

// maxImportDepth is how deeply @import rules are followed.
const maxImportDepth = 8

// add parses a style sheet with base URL baseURL, adds the sheets it
// imports and then the sheet itself to the cascade. depth counts the
// @import rules that led to it.
func (sb *sheetBuilder) add(src, baseURL string, origin css.Origin, depth int) {
	so := sb.mo
	so.BaseURL = baseURL
	sheet := css.Parse(src, so)
	if depth < maxImportDepth {
		sb.addImports(sheet.Imports, origin, depth)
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
		if res := sb.ld.fetch(imp, false); res.err == nil {
			sb.add(decodeText(res.data, res.contentType, "", false), res.url, origin, depth+1)
		} else {
			sb.r.logf(logWarn, "failed to load style sheet %s: %v", imp, res.err)
		}
	}
}

// walkSheets calls fn for the <style> and <link rel=stylesheet> elements of
// doc that apply in the media environment mo, in document order, passing
// the URL of linked sheets resolved against base ("" for <style>).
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
				fn(n, resolveURL(base, n.Attr("href")))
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
	for v := range strings.FieldsSeq(strings.ToLower(n.Attr("rel"))) {
		if v == "stylesheet" {
			isSheet = true
		}
		if v == "alternate" {
			return false
		}
	}
	return isSheet
}

// resolver resolves the references of a document laid out with base URL
// base.
func resolver(o *pageOptions, base string) func(string) string {
	return func(ref string) string {
		if o.KeepRelativeLinks && !strings.Contains(ref, ":") {
			return ref
		}
		return resolveURL(base, ref)
	}
}

// imageSize reports the pixel size of an image resource.
func (r *run) imageSize(ld *loader, o *pageOptions) func(string) (int, int, bool) {
	return func(u string) (int, int, bool) {
		res := ld.fetch(u, false)
		if res.err == nil {
			w, h, err := pdf.ImageSize(res.data)
			if err == nil {
				return w, h, true
			}
			res.err = err
		}
		short := u
		if len(short) > 80 {
			short = short[:80] + "…"
		}
		if h, _ := errorHandling(o.LoadMediaErrorHandling, handleIgnore); h == handleAbort && r.mediaErr == nil {
			r.mediaErr = fmt.Errorf("html2pdf: failed to load %s: %w", short, res.err)
		}
		r.logf(logWarn, "failed to load %s: %v", short, res.err)
		return 0, 0, false
	}
}

func (r *run) layoutConfig(st *objState, base string, vw, pageH float64) layout.Config {
	o := &st.o.opts
	_, vh := viewport(o, vw, pageH)
	if vh == 0 {
		vh = (r.ph - r.mt - r.mb) / st.scale
	}
	return layout.Config{
		Width: vw, PageHeight: pageH, ViewportHeight: vh,
		Fonts: r.fonts, Cascade: st.cascade,
		ResolveURL:   resolver(o, base),
		ImageSize:    r.imageSize(st.ld, o),
		MinFontSize:  float64(o.MinimumFontSize),
		NoImages:     o.NoImages,
		NoBackground: o.NoBackground,
	}
}

// layoutObject lays out a loaded object and slices the result into pages.
func (r *run) layoutObject(st *objState) error {
	o := &st.o.opts
	cw, ch := r.pw-r.ml-r.mr, r.ph-r.mt-r.mb
	st.scale, st.vw = pageScale(o, cw, 0)
	st.pageH = ch / st.scale
	base := st.url
	if st.cascade == nil {
		st.cascade = r.styles(st.doc, &base, st.ld, o, st.vw)
	}
	st.res = layout.Layout(st.doc, r.layoutConfig(st, base, st.vw, st.pageH))
	if st.res.Err != nil {
		return st.res.Err
	}
	if over := st.res.Overflow; over > st.vw+1 && !o.DisableSmartShrinking {
		// smart shrinking: widen the viewport to the content and scale down
		st.scale, st.vw = pageScale(o, cw, over)
		st.pageH = ch / st.scale
		st.res = layout.Layout(st.doc, r.layoutConfig(st, base, st.vw, st.pageH))
		if st.res.Err != nil {
			return st.res.Err
		}
	}
	r.slice(st)
	return nil
}

// slice distributes the display list over pages and collects the
// anchors.
func (r *run) slice(st *objState) {
	ph := st.pageH
	pages := math.Ceil((st.res.Height - 0.5) / ph)
	st.pages = 1
	if pages > 1 { // false for NaN
		st.pages = int(pages)
	}
	pager := layout.NewPager(st.pages)
	st.anchors = map[string]float64{}
	for i := range st.res.Items {
		st.place(pager, &st.res.Items[i])
	}
	pager.Close()
	st.buckets = pager.Pages
}

// place puts a display list item on the pages it reaches, or records the
// anchor it is.
func (st *objState) place(pager *layout.Pager, it *layout.Item) {
	if pager.Clip(*it) {
		return
	}
	switch it.Kind {
	case layout.INone:
	case layout.IAnchor:
		if _, dup := st.anchors[it.URL]; !dup {
			st.anchors[it.URL] = it.Y
		}
	case layout.IText:
		pager.Add(st.pageOf(it.Base-0.02), *it)
	default: // drawn on every page it reaches
		p0, p1 := st.pageOf(it.Y), st.pageOf(it.Y+math.Max(it.H, 0.02)-0.02)
		for p := p0; p <= p1; p++ {
			pager.Add(p, *it)
		}
	}
}

// pageOf returns the page of the object that document y position y (in
// px) falls on.
func (st *objState) pageOf(y float64) int {
	p := int(math.Floor((y + 0.01) / st.pageH))
	return min(max(p, 0), st.pages-1)
}
