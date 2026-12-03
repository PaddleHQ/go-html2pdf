package html2pdf

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"math"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/PaddleHQ/go-html2pdf/internal/ascii"
	"github.com/PaddleHQ/go-html2pdf/internal/css"
	"github.com/PaddleHQ/go-html2pdf/internal/pdf"

	"golang.org/x/text/encoding/htmlindex"
)

// Configuration uses functional options that mirror wkhtmltopdf's command
// line: every option is named after the flag it corresponds to and leaving
// an option out gives wkhtmltopdf's default. Switches that are on by default
// are expressed through their negative flag (NoBackground for
// --no-background, DisableExternalLinks for --disable-external-links, …).
//
// Global options are passed to New. Page options are passed to AddPage,
// AddHTML, AddCover, AddCoverHTML or AddTOC for a single object, or to New
// to become the defaults of every object, like page options placed in the
// global section of wkhtmltopdf's command line. TOC options are passed to
// AddTOC.

// Option configures a Document. It is implemented by GlobalOption and by
// PageOption, which sets a default for every object of the document.
type Option interface{ applyDocument(*Document) }

// TOCObjectOption is an option of AddTOC: a TOCOption, or a PageOption,
// which applies to a table of contents as to a page.
type TOCObjectOption interface{ applyObject(*object) }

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

func (f PageOption) applyObject(o *object) { f(&o.opts) }

// TOCOption configures a table-of-contents object (wkhtmltopdf's "TOC
// Options").
type TOCOption func(*tocOptions)

func (f TOCOption) applyObject(o *object) { f(&o.toc) }

type globalOptions struct {
	NoCollate        bool
	Copies           int
	DPI              int
	Grayscale        bool
	ImageDPI         int
	ImageQuality     int
	LowQuality       bool
	MarginBottom     string
	MarginLeft       string
	MarginRight      string
	MarginTop        string
	Orientation      string
	PageHeight       string
	PageSize         string
	PageWidth        string
	NoPDFCompression bool
	Title            string
	DateFormat       string
	TimeFormat       string
	Location         *time.Location
	Now              time.Time
	CSSPageRules     bool
	meta             metaOptions
	security         securityOptions
	tagged           bool

	DumpOutline  string
	NoOutline    bool
	OutlineDepth int

	// The network policy, global so that no object can loosen it.
	Transport            http.RoundTripper
	BlockPrivateNetworks bool
	MaxResourceSize      int64
	Cache                *Cache

	Logger *slog.Logger

	// BlockedAddr is a test seam: when set it decides which addresses
	// BlockPrivateNetworks refuses, to let a loopback test server through.
	BlockedAddr func(netip.AddrPort) bool

	// SVGWorkLimit is a test seam: when set it replaces maxSVGWork.
	SVGWorkLimit int

	// PrefetchWorkers is a test seam: when set it replaces
	// defaultPrefetchWorkers, and a negative number disables prefetching so
	// that tests can compare with sequential loading.
	PrefetchWorkers int

	// PanicHook is a test seam: when set it runs at the start of every
	// conversion, before each page is painted and after each write of the
	// PDF, to inject panics.
	PanicHook func(stage string)

	// Resource limits; zero means the default.
	MaxPages             int64
	MaxBoxes             int64
	MaxImagePixels       int64
	MaxTotalImagePixels  int64
	MaxTotalResourceSize int64

	Err error // the invalid options given, joined
}

type nameValue struct{ Name, Value string }

type pageOptions struct {
	BaseURL                 string
	Allow                   []string
	NoBackground            bool
	BypassProxyFor          []string
	CustomHeaders           []nameValue
	CustomHeaderPropagation bool
	DefaultHeader           bool
	Encoding                string
	DisableExternalLinks    bool
	EnableForms             bool
	NoImages                bool
	DisableInternalLinks    bool
	KeepRelativeLinks       bool
	LoadErrorHandling       ErrorHandling
	LoadMediaErrorHandling  ErrorHandling
	EnableLocalFileAccess   bool
	MinimumFontSize         int
	HTTPPassword            string
	ExcludeFromOutline      bool
	PageOffset              int
	Post                    []nameValue
	PostFiles               []nameValue
	PrintMediaType          bool
	Proxy                   string
	DisableSmartShrinking   bool
	SSLCrtPath              string
	SSLKeyPassword          string
	SSLKeyPath              string
	EnableTOCBackLinks      bool
	UserStyleSheet          string
	HTTPUsername            string
	ViewportSize            string
	Zoom                    float64
	LayoutMediaQueries      bool // no wkhtmltopdf equivalent

	// Fetch controls without a wkhtmltopdf equivalent.
	Timeout time.Duration // 0: default; < 0: none
	FS      fs.FS
	Preload []preloadedFont

	Header  headerFooter
	Footer  headerFooter
	Replace []nameValue

	Err error // the invalid options given, joined
}

type headerFooter struct {
	Left     string
	Center   string
	Right    string
	FontName string
	FontSize float64
	HTML     string
	Line     bool
	Spacing  float64
}

func (h *headerFooter) active() bool {
	return h.Left != "" || h.Center != "" || h.Right != "" || h.HTML != "" || h.Line
}

func (g *globalOptions) fail(name string, err error) {
	if err != nil {
		g.Err = errors.Join(g.Err, optionError(name, err))
	}
}

func (p *pageOptions) fail(name string, err error) {
	if err != nil {
		p.Err = errors.Join(p.Err, optionError(name, err))
	}
}

// checkNotNegative checks a number whose zero value is the default.
func checkNotNegative(v float64) error {
	if v < 0 || math.IsNaN(v) || math.IsInf(v, 0) {
		return fmt.Errorf("%w: %v", errOutOfRange, v)
	}
	return nil
}

// checkFinite checks a number that may be negative.
func checkFinite(v float64) error {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return fmt.Errorf("%w: %v", errOutOfRange, v)
	}
	return nil
}

// checkEncoding checks an Encoding label; "" is the default.
func checkEncoding(label string) error {
	if label == "" {
		return nil
	}
	if _, err := htmlindex.Get(strings.TrimSpace(label)); err != nil {
		return fmt.Errorf("%w %q", errUnknownEncoding, label)
	}
	return nil
}

type tocOptions struct {
	DisableDottedLines bool
	HeaderText         string
	LevelIndentation   string
	DisableLinks       bool
	TextSizeShrink     float64
	XSLStyleSheet      string

	Err error // the invalid options given, joined
}

func (t *tocOptions) fail(name string, err error) {
	if err != nil {
		t.Err = errors.Join(t.Err, optionError(name, err))
	}
}

// checkCSSWidth checks a CSS length or percentage that is written into a
// style sheet, so it cannot carry other CSS.
func checkCSSWidth(s string) error {
	if s == "" {
		return nil
	}
	v, unit, ok := css.SplitDimension(s)
	if !ok || math.IsNaN(v) || math.IsInf(v, 0) || unit != "%" && !isUnitName(unit) {
		return fmt.Errorf("%w %q", errInvalidLength, s)
	}
	return nil
}

// isUnitName reports whether s is empty or ASCII letters only.
func isUnitName(s string) bool {
	for i := range len(s) {
		if !ascii.IsLetter(s[i]) {
			return false
		}
	}
	return true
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

// Logger sends the conversion's messages to l; without it they are
// discarded. Progress is logged at slog.LevelInfo and documents or
// resources that fail to load, when the conversion carries on without them,
// at slog.LevelWarn. Messages are constant: the URL or file concerned is in
// the "url.full" attribute and the error in "exception.message". Errors
// that stop the conversion are returned, not logged.
func Logger(l *slog.Logger) GlobalOption {
	return func(g *globalOptions) { g.Logger = l }
}

// NoCollate (--no-collate) does not collate when printing multiple copies.
func NoCollate(v bool) GlobalOption { return func(g *globalOptions) { g.NoCollate = v } }

// Copies (--copies) sets the number of copies (default 1). Zero restores the
// default.
func Copies(n int) GlobalOption {
	err := checkNotNegative(float64(n))
	return func(g *globalOptions) { g.Copies = n; g.fail("Copies", err) }
}

// DPI (--dpi) sets the layout resolution (default 96). As in wkhtmltopdf it
// does not change the size of the output: CSS pixels are mapped to the page
// as described for DisableSmartShrinking. Zero restores the default.
func DPI(dpi int) GlobalOption {
	err := checkNotNegative(float64(dpi))
	return func(g *globalOptions) { g.DPI = dpi; g.fail("DPI", err) }
}

// checkMargin checks a unitreal margin; "" is the default.
func checkMargin(s string) error {
	if s == "" {
		return nil
	}
	v, err := parseUnitReal(s)
	if err != nil {
		return err
	}
	return checkNotNegative(v) // a negative margin puts content off the page, and @page refuses it too
}

// Grayscale (--grayscale) generates a grayscale PDF.
func Grayscale(v bool) GlobalOption { return func(g *globalOptions) { g.Grayscale = v } }

// ImageDPI (--image-dpi) scales embedded images down to this resolution
// (default 600). Zero restores the default.
func ImageDPI(dpi int) GlobalOption {
	err := checkNotNegative(float64(dpi))
	return func(g *globalOptions) { g.ImageDPI = dpi; g.fail("ImageDPI", err) }
}

// ImageQuality (--image-quality) sets the JPEG quality, 1 to 100, of
// recompressed images (default 94). Zero restores the default.
func ImageQuality(q int) GlobalOption {
	err := checkNotNegative(float64(q))
	if q > 100 {
		err = fmt.Errorf("%w: %d (at most 100)", errOutOfRange, q)
	}
	return func(g *globalOptions) { g.ImageQuality = q; g.fail("ImageQuality", err) }
}

// LowQuality (--lowquality) generates a smaller, lower quality PDF.
func LowQuality(v bool) GlobalOption { return func(g *globalOptions) { g.LowQuality = v } }

// MarginTop (--margin-top) is a unitreal length such as "10mm" (default 10mm).
// A negative margin is an invalid option, for every side.
func MarginTop(s string) GlobalOption {
	err := checkMargin(s)
	return func(g *globalOptions) { g.MarginTop = s; g.fail("MarginTop", err) }
}

// MarginRight (--margin-right) is a unitreal length (default 10mm).
func MarginRight(s string) GlobalOption {
	err := checkMargin(s)
	return func(g *globalOptions) { g.MarginRight = s; g.fail("MarginRight", err) }
}

// MarginBottom (--margin-bottom) is a unitreal length (default 10mm).
func MarginBottom(s string) GlobalOption {
	err := checkMargin(s)
	return func(g *globalOptions) { g.MarginBottom = s; g.fail("MarginBottom", err) }
}

// MarginLeft (--margin-left) is a unitreal length (default 10mm).
func MarginLeft(s string) GlobalOption {
	err := checkMargin(s)
	return func(g *globalOptions) { g.MarginLeft = s; g.fail("MarginLeft", err) }
}

// Margins sets all four margins at once, in CSS order.
func Margins(top, right, bottom, left string) GlobalOption {
	errs := [4]error{checkMargin(top), checkMargin(right), checkMargin(bottom), checkMargin(left)}
	return func(g *globalOptions) {
		g.MarginTop, g.MarginRight, g.MarginBottom, g.MarginLeft = top, right, bottom, left
		for i, name := range [...]string{"MarginTop", "MarginRight", "MarginBottom", "MarginLeft"} {
			g.fail(name, errs[i])
		}
	}
}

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

// CSSPageRules takes the page size and margins from the @page rules of the
// document's style sheets ("@page { size: A5 landscape; margin: 1cm }"),
// for the settings not given through PageSize, PageWidth, PageHeight,
// Orientation and the Margin options, which always win. The rules of the
// first page or cover object that declares a size or margin apply to the
// whole document, and only rules for every page: @page :first, :left and
// :right are ignored. @page rules inside @media print apply only with
// PrintMediaType. HTML headers and footers still grow the top and bottom
// margins to fit when no explicit margin option is given.
//
// It has no wkhtmltopdf equivalent and is off by default: wkhtmltopdf
// ignores @page rules, so honoring them would change the output of
// documents that declare one.
func CSSPageRules(v bool) GlobalOption { return func(g *globalOptions) { g.CSSPageRules = v } }

// NoPDFCompression (--no-pdf-compression) does not compress PDF objects.
func NoPDFCompression(v bool) GlobalOption { return func(g *globalOptions) { g.NoPDFCompression = v } }

// Title (--title) sets the document title (default: the title of the first
// document).
func Title(t string) GlobalOption { return func(g *globalOptions) { g.Title = t } }

// DateFormat sets the Go time layout (for example "02/01/2006") of the
// [date] header and footer variable. The default, "1/2/06", is used when
// layout is empty. It is a global option because [date], [time], [isodate]
// and the PDF creation date all come from one clock reading per conversion.
func DateFormat(layout string) GlobalOption {
	return func(g *globalOptions) { g.DateFormat = layout }
}

// TimeFormat sets the Go time layout (for example "15:04") of the [time]
// header and footer variable. The default, "3:04 PM", is used when layout is
// empty.
func TimeFormat(layout string) GlobalOption {
	return func(g *globalOptions) { g.TimeFormat = layout }
}

// Location renders the [date], [time] and [isodate] variables, and the PDF
// creation date, in the time zone loc. A nil loc (the default) keeps the
// zone of the clock, which is the process's local zone unless Now says
// otherwise.
func Location(loc *time.Location) GlobalOption {
	return func(g *globalOptions) { g.Location = loc }
}

// Now fixes the clock of the conversion to t instead of the current time.
// Together with the rest of the input being unchanged it makes the output
// byte-for-byte reproducible. The zero time restores the real clock.
func Now(t time.Time) GlobalOption { return func(g *globalOptions) { g.Now = t } }

// Author sets the document author (default: the content of the first
// document's <meta name="author">). Like Title, Subject, Keywords and
// Creator it is written to the PDF Info dictionary and, when enabled, to
// the XMP metadata.
func Author(s string) GlobalOption { return func(g *globalOptions) { g.meta.Author = s } }

// Subject sets the document subject (default: the content of the first
// document's <meta name="description">).
func Subject(s string) GlobalOption { return func(g *globalOptions) { g.meta.Subject = s } }

// Keywords sets the document keywords, conventionally separated by commas
// (default: the content of the first document's <meta name="keywords">).
func Keywords(s string) GlobalOption { return func(g *globalOptions) { g.meta.Keywords = s } }

// Creator sets the name of the application that created the document
// (default "go-html2pdf"). The producer is always go-html2pdf.
func Creator(s string) GlobalOption { return func(g *globalOptions) { g.meta.Creator = s } }

// Lang sets the natural language of the document as a BCP 47 tag such as
// "en-GB" (default: the lang attribute of the first document's <html>
// element). It is written to the PDF catalog, where screen readers and
// text extraction use it.
func Lang(tag string) GlobalOption { return func(g *globalOptions) { g.meta.Lang = tag } }

// XMPMetadata also writes the document metadata as an XMP metadata stream,
// as read by asset management and archiving tools, in addition to the Info
// dictionary. It adds about 1 KB and is always on with PDFA.
func XMPMetadata(v bool) GlobalOption { return func(g *globalOptions) { g.meta.XMP = v } }

// PDFA produces a document that claims conformance with PDF/A at the given
// level, PDFA2b or PDFA3b; PDFANone turns it off. PDF/A-1 is not supported
// because it forbids transparency.
// The PDF is written as version 1.7 with XMP metadata and an embedded sRGB
// output intent. All text must be drawn with embeddable (TrueType or
// OpenType) fonts: conversion fails with an error wrapping ErrPDFA when text
// would use a standard PDF font, which happens when no installed or added
// font matches, or a character no available font has. EnableForms cannot be
// combined with PDFA. Conformance has not been verified on every input; see
// the README.
func PDFA(level PDFALevel) GlobalOption {
	var err error
	if level > PDFA3b {
		err = fmt.Errorf("%w %d", errUnknownPDFALevel, level)
	}
	return func(g *globalOptions) { g.meta.PDFA = level; g.fail("PDFA", err) }
}

// PDFALevel is a PDF/A conformance level.
type PDFALevel uint8

// PDF/A conformance levels.
const (
	PDFANone PDFALevel = iota // plain PDF, the default
	PDFA2b                    // PDF/A-2b, ISO 19005-2, basic conformance
	PDFA3b                    // PDF/A-3b, ISO 19005-3, basic conformance
)

func (l PDFALevel) String() string {
	switch l {
	case PDFANone:
		return "none"
	case PDFA2b:
		return "PDF/A-2b"
	case PDFA3b:
		return "PDF/A-3b"
	}
	return "PDFALevel(" + strconv.Itoa(int(l)) + ")"
}

// part returns the part of ISO 19005 the level belongs to, 0 for none.
func (l PDFALevel) part() int {
	switch l {
	case PDFA2b:
		return 2
	case PDFA3b:
		return 3
	case PDFANone:
	}
	return 0
}

// The following options protect the PDF with passwords and permissions
// (the PDF Standard security handler) and write a smaller file. They have
// no wkhtmltopdf equivalent; see "Password protection" and "Compact output"
// in the README.

// UserPassword encrypts the PDF and sets the password needed to open it.
// The document opens with the operations given by Permissions allowed (all
// of them by default). An empty password, or encrypting with only
// OwnerPassword or Permissions, lets anyone open the document but still
// applies the permissions. With AES-256 (the default) passwords are UTF-8,
// truncated to 127 bytes, without SASLprep normalization; ASCII passwords
// are the most portable, as some viewers (Apple's PDFKit, Preview) do not
// accept others. Encrypted output uses fresh random keys every time, so it
// is never byte-for-byte reproducible, even with Now. Encryption cannot be
// combined with PDFA.
func UserPassword(pw string) GlobalOption {
	return func(g *globalOptions) { g.security.encrypt, g.security.user = true, pw }
}

// OwnerPassword encrypts the PDF and sets the password that opens it
// without the restrictions of Permissions. Without it the owner password
// is random, so no password lifts the restrictions in viewers that honor
// them. Permissions are advisory: a reader that can decrypt the document
// (anyone with the user password) can ignore them, and other tools remove
// them.
func OwnerPassword(pw string) GlobalOption {
	return func(g *globalOptions) { g.security.encrypt, g.security.owner = true, pw }
}

// Permission is a set of operations allowed on an encrypted PDF opened with
// the user password.
type Permission uint32

// Permissions of an encrypted PDF (the PDF /P bits).
const (
	PermitPrint            = Permission(pdf.PermPrint)            // print (at low resolution without PermitPrintHighQuality)
	PermitPrintHighQuality = Permission(pdf.PermPrintHighQuality) // print at full quality
	PermitModify           = Permission(pdf.PermModify)           // change the contents
	PermitCopy             = Permission(pdf.PermCopy)             // copy or extract text and graphics
	PermitAnnotate         = Permission(pdf.PermAnnotate)         // add or change annotations and fill in forms
	PermitFillForms        = Permission(pdf.PermFillForms)        // fill in form fields
	PermitAccessibility    = Permission(pdf.PermAccessibility)    // extract text for accessibility
	PermitAssemble         = Permission(pdf.PermAssemble)         // insert, rotate and delete pages
	PermitAll              = Permission(pdf.PermAll)
)

// Permissions encrypts the PDF and sets the operations allowed when it is
// opened with the user password, for example PermitPrint|PermitCopy (the
// default is PermitAll). The flags are advisory: they rely on the viewer
// honoring them.
func Permissions(p Permission) GlobalOption {
	return func(g *globalOptions) { g.security.encrypt, g.security.perms, g.security.permsSet = true, p, true }
}

// Cipher selects the encryption algorithm.
type Cipher uint8

const (
	// CipherAES256 is AES with 256-bit keys (PDF 2.0 / Adobe extension
	// level 8, security handler revision 6), written as PDF 1.7. It is the
	// default and is supported by Acrobat 9 and later and current viewers.
	CipherAES256 Cipher = iota
	// CipherAES128 is AES with 128-bit keys (PDF 1.6, revision 4), for
	// older viewers. Its passwords are limited to 32 characters of
	// PDFDocEncoding (Latin-1, roughly).
	CipherAES128
)

func (c Cipher) String() string {
	switch c {
	case CipherAES256:
		return "AES-256"
	case CipherAES128:
		return "AES-128"
	}
	return "Cipher(" + strconv.Itoa(int(c)) + ")"
}

// EncryptionCipher selects the cipher used when the PDF is encrypted (by
// UserPassword, OwnerPassword or Permissions). RC4 is not supported; an
// unknown cipher is an invalid option.
func EncryptionCipher(c Cipher) GlobalOption {
	var err error
	if c > CipherAES128 {
		err = fmt.Errorf("%w %d", errUnknownCipher, c)
	}
	return func(g *globalOptions) { g.security.cipher = c; g.fail("EncryptionCipher", err) }
}

// CompactPDF writes a smaller PDF 1.5 file: objects other than streams are
// packed into compressed object streams and the cross-reference table is
// replaced by a compressed cross-reference stream. It is off by default
// because wkhtmltopdf writes PDF 1.4 with a classic cross-reference table,
// which very old readers need. It has no effect with NoPDFCompression and
// can be combined with PDFA and encryption.
func CompactPDF(v bool) GlobalOption { return func(g *globalOptions) { g.security.compact = v } }

// DumpOutline (--dump-outline) writes the outline XML to a file.
func DumpOutline(path string) GlobalOption { return func(g *globalOptions) { g.DumpOutline = path } }

// NoOutline (--no-outline) does not put an outline into the PDF.
func NoOutline(v bool) GlobalOption { return func(g *globalOptions) { g.NoOutline = v } }

// OutlineDepth (--outline-depth) sets the depth of the outline (default 4).
// Zero restores the default.
func OutlineDepth(n int) GlobalOption {
	err := checkNotNegative(float64(n))
	return func(g *globalOptions) { g.OutlineDepth = n; g.fail("OutlineDepth", err) }
}

// The following global options set the network policy of a conversion,
// for services that convert untrusted HTML. They have no wkhtmltopdf
// equivalent, and are global so that no object can loosen them; see
// "Converting untrusted HTML" in the README.

// HTTPTransport sends HTTP requests through rt instead of
// http.DefaultTransport. Timeout, CustomHeader, HTTPUsername and
// HTTPPassword still apply, as they are handled above the transport. When rt
// is an *http.Transport it is cloned and Proxy, BypassProxyFor, the SSL
// client certificate options and BlockPrivateNetworks are applied to the
// clone; any other RoundTripper is used unchanged and conversion fails if
// one of those options is also set.
func HTTPTransport(rt http.RoundTripper) GlobalOption {
	return func(g *globalOptions) { g.Transport = rt }
}

// BlockPrivateNetworks refuses HTTP connections to addresses that are not
// globally reachable: loopback, private (RFC 1918, RFC 6598 and IPv6 unique
// local), link-local (including 169.254.169.254), unspecified, the rest of
// the IANA special-purpose ranges, multicast and reserved addresses, and IPv6
// addresses that embed such an IPv4 address (NAT64, 6to4, IPv4-mapped). This
// protects services that convert untrusted HTML against server-side request
// forgery. The check is made on the resolved address of every connection,
// including those made for redirects. When a proxy is in use the proxy resolves and connects to
// the destination, so only requests whose host is localhost or a blocked IP
// literal are refused; the proxy must enforce the policy for host names.
func BlockPrivateNetworks(v bool) GlobalOption {
	return func(g *globalOptions) { g.BlockPrivateNetworks = v }
}

// MaxResourceSize sets the largest document or resource, in bytes, that is
// read from the network or from a file (default 256 MiB). Loading a larger
// one fails with an error wrapping ErrResourceTooLarge. Zero restores the
// default.
func MaxResourceSize(n int64) GlobalOption {
	err := checkNotNegative(float64(n))
	return func(g *globalOptions) { g.MaxResourceSize = n; g.fail("MaxResourceSize", err) }
}

// ResourceCache keeps the images, @font-face fonts and style sheets
// fetched over HTTP and HTTPS, and the decoded fonts, in c and serves later
// uses of them, by this and other conversions given the same c, from
// memory. Create c once with NewCache and share it between the documents of
// a long-running service; nil (the default) caches nothing beyond the
// single conversion. A response is only shared between fetches made with
// the same credentials and fetch settings, and only while it is fresh; see
// Cache for the rules. It is global, like the rest of the network policy,
// so that every object of a document reads through the same cache. A
// response served from c is not read again and does not count against
// MaxTotalResourceSize; MaxResourceSize still applies to it.
func ResourceCache(c *Cache) GlobalOption { return func(g *globalOptions) { g.Cache = c } }

// TaggedPDF produces a tagged PDF: the document's logical structure
// (headings, paragraphs, lists, tables, figures with their alt text, links,
// languages) is written as a structure tree that screen readers and other
// assistive technology read, and the content that is not part of it
// (backgrounds, borders, page headers and footers, decorative images) is
// marked as artifacts. Off by default; it makes the file larger (see the
// README). Conformance with PDF/UA has not been checked with a validator,
// and no tool can judge whether alt text is meaningful.
func TaggedPDF(v bool) GlobalOption { return func(g *globalOptions) { g.tagged = v } }

// ---------------------------------------------------------------------------
// Page options

// BaseURL resolves relative references of in-memory HTML (AddHTML,
// AddCoverHTML). A bare path is taken as a local directory or file.
func BaseURL(u string) PageOption { return func(p *pageOptions) { p.BaseURL = u } }

// Allow (--allow) adds folders from which local files may be loaded.
func Allow(paths ...string) PageOption {
	return func(p *pageOptions) { p.Allow = append(p.Allow, paths...) }
}

// NoBackground (--no-background) does not print backgrounds.
func NoBackground(v bool) PageOption { return func(p *pageOptions) { p.NoBackground = v } }

// BypassProxyFor (--bypass-proxy-for) adds hosts that bypass the proxy.
func BypassProxyFor(hosts ...string) PageOption {
	return func(p *pageOptions) { p.BypassProxyFor = append(p.BypassProxyFor, hosts...) }
}

// CustomHeader (--custom-header) adds an HTTP header sent with the page
// request. The name must be an HTTP token and the value must not contain a
// line break or NUL.
func CustomHeader(name, value string) PageOption {
	err := checkHeader(name, value)
	return func(p *pageOptions) {
		p.CustomHeaders = append(p.CustomHeaders, nameValue{name, value})
		p.fail("CustomHeader", err)
	}
}

// CustomHeaderPropagation (--custom-header-propagation) sends custom
// headers with every resource request.
func CustomHeaderPropagation(v bool) PageOption {
	return func(p *pageOptions) { p.CustomHeaderPropagation = v }
}

// DefaultHeader (--default-header) adds a header with the page URL on the
// left and [page]/[toPage] on the right, with a header line.
func DefaultHeader(v bool) PageOption { return func(p *pageOptions) { p.DefaultHeader = v } }

// Encoding (--encoding) sets the default text encoding of the input.
// The label is a WHATWG encoding label such as utf-8, latin1 or shift_jis.
func Encoding(enc string) PageOption {
	err := checkEncoding(enc)
	return func(p *pageOptions) { p.Encoding = enc; p.fail("Encoding", err) }
}

// DisableExternalLinks (--disable-external-links) does not make links to
// remote pages.
func DisableExternalLinks(v bool) PageOption {
	return func(p *pageOptions) { p.DisableExternalLinks = v }
}

// DisableInternalLinks (--disable-internal-links) does not make local links.
func DisableInternalLinks(v bool) PageOption {
	return func(p *pageOptions) { p.DisableInternalLinks = v }
}

// EnableForms (--enable-forms) turns HTML form fields into PDF form fields.
func EnableForms(v bool) PageOption { return func(p *pageOptions) { p.EnableForms = v } }

// NoImages (--no-images) does not load or print images.
func NoImages(v bool) PageOption { return func(p *pageOptions) { p.NoImages = v } }

// KeepRelativeLinks (--keep-relative-links) keeps relative external links
// relative.
func KeepRelativeLinks(v bool) PageOption { return func(p *pageOptions) { p.KeepRelativeLinks = v } }

// ErrorHandling is what a conversion does when a document or resource fails
// to load: wkhtmltopdf's abort, ignore and skip. The zero value is the
// default of the option it is given to.
type ErrorHandling uint8

// The ErrorHandling values.
const (
	// LoadAbort stops the conversion with the load's error.
	LoadAbort ErrorHandling = iota + 1
	// LoadIgnore logs a warning and carries on, with an empty document or
	// without the resource.
	LoadIgnore
	// LoadSkip logs a warning and leaves the object out of the PDF; for a
	// resource it is the same as LoadIgnore.
	LoadSkip
)

var errorHandlingNames = [...]string{"", "abort", "ignore", "skip"}

// String returns the wkhtmltopdf name of h: abort, ignore or skip ("" for
// the zero value).
func (h ErrorHandling) String() string {
	if int(h) < len(errorHandlingNames) {
		return errorHandlingNames[h]
	}
	return "ErrorHandling(" + strconv.Itoa(int(h)) + ")"
}

func checkErrorHandling(h ErrorHandling) error {
	if h > LoadSkip {
		return fmt.Errorf("%w %d", errUnknownErrorHandler, h)
	}
	return nil
}

// LoadErrorHandling (--load-error-handling) says what to do when a page or
// cover fails to load (default LoadAbort).
func LoadErrorHandling(h ErrorHandling) PageOption {
	err := checkErrorHandling(h)
	return func(p *pageOptions) { p.LoadErrorHandling = h; p.fail("LoadErrorHandling", err) }
}

// LoadMediaErrorHandling (--load-media-error-handling) says what to do when
// an image fails to load (default LoadIgnore).
func LoadMediaErrorHandling(h ErrorHandling) PageOption {
	err := checkErrorHandling(h)
	return func(p *pageOptions) { p.LoadMediaErrorHandling = h; p.fail("LoadMediaErrorHandling", err) }
}

// EnableLocalFileAccess (--enable-local-file-access) allows local documents
// to read other local files.
func EnableLocalFileAccess(v bool) PageOption {
	return func(p *pageOptions) { p.EnableLocalFileAccess = v }
}

// MinimumFontSize (--minimum-font-size) sets the smallest font size used.
func MinimumFontSize(n int) PageOption {
	err := checkNotNegative(float64(n))
	return func(p *pageOptions) { p.MinimumFontSize = n; p.fail("MinimumFontSize", err) }
}

// ExcludeFromOutline (--exclude-from-outline) leaves the object out of the
// outline and table of contents.
func ExcludeFromOutline(v bool) PageOption { return func(p *pageOptions) { p.ExcludeFromOutline = v } }

// PageOffset (--page-offset) sets the starting page number offset (default 0).
func PageOffset(n int) PageOption { return func(p *pageOptions) { p.PageOffset = n } }

// HTTPUsername (--username) sets the username of HTTP basic authentication.
// The credentials are never sent unasked: they answer a 401 Basic challenge
// from the host and port of the object's own page (the first document it
// loads), and then go with every later request to that host. Other hosts
// the document references never receive them.
func HTTPUsername(u string) PageOption { return func(p *pageOptions) { p.HTTPUsername = u } }

// HTTPPassword (--password) sets the password of HTTP basic authentication.
// UserPassword and OwnerPassword are the passwords of an encrypted PDF.
func HTTPPassword(pw string) PageOption { return func(p *pageOptions) { p.HTTPPassword = pw } }

// Post (--post) adds a POST form field to the page request.
func Post(name, value string) PageOption {
	return func(p *pageOptions) { p.Post = append(p.Post, nameValue{name, value}) }
}

// PostFile (--post-file) adds a file upload to the page request.
func PostFile(name, path string) PageOption {
	return func(p *pageOptions) { p.PostFiles = append(p.PostFiles, nameValue{name, path}) }
}

// PrintMediaType (--print-media-type) uses the print media type instead of
// screen.
func PrintMediaType(v bool) PageOption { return func(p *pageOptions) { p.PrintMediaType = v } }

// Proxy (--proxy) sets the proxy to use, as [http|https|socks5|socks5h]://
// [user:password@]host[:port], with http:// when the scheme is left out;
// "none" disables the environment's proxy.
func Proxy(proxy string) PageOption {
	_, err := parseProxy(proxy)
	return func(p *pageOptions) { p.Proxy = proxy; p.fail("Proxy", err) }
}

// DisableSmartShrinking (--disable-smart-shrinking) turns off smart
// shrinking. With it on (the default), as in wkhtmltopdf, a page is laid
// out at a viewport 1.25 times the width of its content area (at 96 CSS px
// per inch) and scaled down to fit, so one CSS px is 0.6pt; content wider
// than that widens the viewport, up to 2 times, and is scaled further. With
// it off, one CSS px is 0.75pt and over-wide content is clipped.
func DisableSmartShrinking(v bool) PageOption {
	return func(p *pageOptions) { p.DisableSmartShrinking = v }
}

// SSLCrtPath (--ssl-crt-path) sets the client certificate (PEM).
func SSLCrtPath(path string) PageOption { return func(p *pageOptions) { p.SSLCrtPath = path } }

// SSLKeyPath (--ssl-key-path) sets the client private key (PEM).
func SSLKeyPath(path string) PageOption { return func(p *pageOptions) { p.SSLKeyPath = path } }

// SSLKeyPassword (--ssl-key-password) sets the password of the client key.
func SSLKeyPassword(pw string) PageOption { return func(p *pageOptions) { p.SSLKeyPassword = pw } }

// EnableTOCBackLinks (--enable-toc-back-links) links section headings back
// to the table of contents.
func EnableTOCBackLinks(v bool) PageOption { return func(p *pageOptions) { p.EnableTOCBackLinks = v } }

// UserStyleSheet (--user-style-sheet) applies a style sheet to every page.
func UserStyleSheet(path string) PageOption { return func(p *pageOptions) { p.UserStyleSheet = path } }

// ViewportSize (--viewport-size) sets the WxH viewport used for vw/vh units
// and media queries. As in wkhtmltopdf, media queries are evaluated against
// it once, before printing; without it (or with a value that is not "WxH"
// or "N" in whole pixels) they see a 0x0 viewport, so @media (max-width:
// 600px) rules apply and (min-width: …) rules do not, whatever the page
// size. LayoutMediaQueries evaluates them against the page instead.
func ViewportSize(size string) PageOption { return func(p *pageOptions) { p.ViewportSize = size } }

// Zoom (--zoom) sets the zoom factor (default 1), which scales every CSS
// length before smart shrinking. Zero restores the default.
func Zoom(f float64) PageOption {
	err := checkNotNegative(f)
	return func(p *pageOptions) { p.Zoom = f; p.fail("Zoom", err) }
}

// Replace (--replace) replaces [name] with value in headers and footers.
func Replace(name, value string) PageOption {
	return func(p *pageOptions) { p.Replace = append(p.Replace, nameValue{name, value}) }
}

// HeaderLeft (--header-left) sets the left header text.
func HeaderLeft(s string) PageOption { return func(p *pageOptions) { p.Header.Left = s } }

// HeaderCenter (--header-center) sets the centered header text.
func HeaderCenter(s string) PageOption { return func(p *pageOptions) { p.Header.Center = s } }

// HeaderRight (--header-right) sets the right header text.
func HeaderRight(s string) PageOption { return func(p *pageOptions) { p.Header.Right = s } }

// HeaderFontName (--header-font-name) sets the header font (default Arial).
func HeaderFontName(name string) PageOption { return func(p *pageOptions) { p.Header.FontName = name } }

// HeaderFontSize (--header-font-size) sets the header font size in points
// (default 12). Zero restores the default.
func HeaderFontSize(pt float64) PageOption {
	err := checkNotNegative(pt)
	return func(p *pageOptions) { p.Header.FontSize = pt; p.fail("HeaderFontSize", err) }
}

// HeaderHTML (--header-html) uses an HTML document (URL or file) as header.
func HeaderHTML(url string) PageOption { return func(p *pageOptions) { p.Header.HTML = url } }

// HeaderLine (--header-line) draws a line between the header and the content.
func HeaderLine(v bool) PageOption { return func(p *pageOptions) { p.Header.Line = v } }

// HeaderSpacing (--header-spacing) sets the space between header and content
// in mm (default 0).
func HeaderSpacing(mm float64) PageOption {
	err := checkFinite(mm)
	return func(p *pageOptions) { p.Header.Spacing = mm; p.fail("HeaderSpacing", err) }
}

// FooterLeft (--footer-left) sets the left footer text.
func FooterLeft(s string) PageOption { return func(p *pageOptions) { p.Footer.Left = s } }

// FooterCenter (--footer-center) sets the centered footer text.
func FooterCenter(s string) PageOption { return func(p *pageOptions) { p.Footer.Center = s } }

// FooterRight (--footer-right) sets the right footer text.
func FooterRight(s string) PageOption { return func(p *pageOptions) { p.Footer.Right = s } }

// FooterFontName (--footer-font-name) sets the footer font (default Arial).
func FooterFontName(name string) PageOption { return func(p *pageOptions) { p.Footer.FontName = name } }

// FooterFontSize (--footer-font-size) sets the footer font size in points
// (default 12). Zero restores the default.
func FooterFontSize(pt float64) PageOption {
	err := checkNotNegative(pt)
	return func(p *pageOptions) { p.Footer.FontSize = pt; p.fail("FooterFontSize", err) }
}

// FooterHTML (--footer-html) uses an HTML document (URL or file) as footer.
func FooterHTML(url string) PageOption { return func(p *pageOptions) { p.Footer.HTML = url } }

// FooterLine (--footer-line) draws a line between the footer and the content.
func FooterLine(v bool) PageOption { return func(p *pageOptions) { p.Footer.Line = v } }

// FooterSpacing (--footer-spacing) sets the space between footer and content
// in mm (default 0).
func FooterSpacing(mm float64) PageOption {
	err := checkFinite(mm)
	return func(p *pageOptions) { p.Footer.Spacing = mm; p.fail("FooterSpacing", err) }
}

// LayoutMediaQueries evaluates width, height, aspect-ratio and orientation
// media queries, and their device- forms, against the page's content box
// in CSS px (as first laid out, after Zoom) rather than wkhtmltopdf's 0x0
// viewport, as a browser printing the page would. ViewportSize still takes
// precedence when given. It has no wkhtmltopdf equivalent: use it for
// documents written for browsers, whose responsive (max-width: …) rules
// should not apply to a full-width page.
func LayoutMediaQueries(v bool) PageOption { return func(p *pageOptions) { p.LayoutMediaQueries = v } }

// The following page options control how a page's documents and resources
// are fetched. They have no wkhtmltopdf equivalent.

// Timeout limits the time taken by each HTTP request, from connecting to
// reading the whole response body (default 30s). Zero restores the default,
// as with the Max options; a negative duration disables the limit, leaving
// only the context passed to WriteContext. Local files are not affected.
func Timeout(d time.Duration) PageOption { return func(p *pageOptions) { p.Timeout = d } }

// FileSystem reads local documents and resources from fsys instead of the
// operating system's file system. Bare paths given to AddPage, AddCover,
// HeaderHTML, FooterHTML, UserStyleSheet and BaseURL, and the paths of file:
// URLs, name files relative to the root of fsys; no other file on disk can
// be reached by a document. The local file access rules still apply:
// EnableLocalFileAccess lets local documents read any file in fsys and Allow
// takes folders of fsys, checked by name. PostFile, the SSL options,
// DumpOutline and AddFont keep using the operating system's file system.
//
// fsys decides what its names lead to: an os.DirFS follows symbolic links
// out of its directory, while the FS of an os.Root stays inside it. Pass
// (*os.Root).FS to confine documents to a directory on disk.
func FileSystem(fsys fs.FS) PageOption { return func(p *pageOptions) { p.FS = fsys } }

// PreloadFont satisfies the @font-face source url (an absolute URL, matched
// without its fragment) with data, a TrueType, OpenType, WOFF or WOFF2 font,
// instead of fetching it, so that a deployment can ship the web fonts its
// documents use. The font is used with the family and style the @font-face
// rule gives it, exactly as if it had been fetched; with a ResourceCache
// that holds decoded fonts it is decoded once for all conversions. Unlike
// AddFont, which makes a font available under its own family name to any
// font-family, PreloadFont only answers a document's own @font-face rules.
// It can be given more than once; data must not be modified afterwards.
// A url that is not absolute, or data that does not start like a font file,
// is an invalid option; the font is decoded only when a document uses it.
func PreloadFont(url string, data []byte) PageOption {
	err := checkPreload(url, data)
	return func(p *pageOptions) {
		p.Preload = append(p.Preload, preloadedFont{url, data})
		p.fail("PreloadFont", err)
	}
}

type preloadedFont struct {
	url  string
	data []byte
}

// ---------------------------------------------------------------------------
// TOC options

// DisableDottedLines (--disable-dotted-lines) draws no dotted lines in the
// table of contents.
func DisableDottedLines(v bool) TOCOption { return func(t *tocOptions) { t.DisableDottedLines = v } }

// TOCHeaderText (--toc-header-text) sets the heading of the table of
// contents (default "Table of Contents").
func TOCHeaderText(s string) TOCOption { return func(t *tocOptions) { t.HeaderText = s } }

// TOCLevelIndentation (--toc-level-indentation) sets the indentation per
// level (default 1em).
func TOCLevelIndentation(width string) TOCOption {
	err := checkCSSWidth(width)
	return func(t *tocOptions) { t.LevelIndentation = width; t.fail("TOCLevelIndentation", err) }
}

// DisableTOCLinks (--disable-toc-links) makes no links from the table of
// contents to sections.
func DisableTOCLinks(v bool) TOCOption { return func(t *tocOptions) { t.DisableLinks = v } }

// TOCTextSizeShrink (--toc-text-size-shrink) sets the font scale per level
// (default 0.8). Zero restores the default.
func TOCTextSizeShrink(f float64) TOCOption {
	err := checkNotNegative(f)
	return func(t *tocOptions) { t.TextSizeShrink = f; t.fail("TOCTextSizeShrink", err) }
}

// XSLStyleSheet (--xsl-style-sheet) is not supported: conversion fails with
// ErrXSLNotSupported if it is set.
func XSLStyleSheet(path string) TOCOption { return func(t *tocOptions) { t.XSLStyleSheet = path } }

// ---------------------------------------------------------------------------
// Resource limits
//
// Documents built from untrusted input can ask for unbounded work. These
// limits stop a conversion with an error wrapping ErrLimitExceeded instead.
// The defaults are far above what real documents need; zero restores the
// default and a negative limit is an invalid option. A context deadline
// (WriteContext) bounds the total time as well.

// Default resource limits.
const (
	DefaultMaxPages             = 10_000
	DefaultMaxBoxes             = 2_000_000
	DefaultMaxImagePixels       = pdf.DefaultMaxImagePixels
	DefaultMaxTotalImagePixels  = 1_000_000_000
	DefaultMaxTotalResourceSize = 1 << 30
)

// limitOptions are the limits in force in a conversion.
type limitOptions struct {
	pages, boxes, imagePixels, totalPixels int64
}

// limits returns the limits in force in a run.
func (r *run) limits() limitOptions {
	g := r.g
	return limitOptions{
		pages:       or(g.MaxPages, DefaultMaxPages),
		boxes:       or(g.MaxBoxes, DefaultMaxBoxes),
		imagePixels: or(g.MaxImagePixels, DefaultMaxImagePixels),
		totalPixels: or(g.MaxTotalImagePixels, DefaultMaxTotalImagePixels),
	}
}

// MaxPages limits the number of pages of the PDF, counting every copy
// (default DefaultMaxPages, 10,000).
func MaxPages(n int64) GlobalOption {
	err := checkNotNegative(float64(n))
	return func(g *globalOptions) { g.MaxPages = n; g.fail("MaxPages", err) }
}

// MaxBoxes limits the layout work of each document (page, cover, TOC,
// header or footer): the number of layout boxes, roughly its elements plus
// runs of text (default DefaultMaxBoxes, 2,000,000).
func MaxBoxes(n int64) GlobalOption {
	err := checkNotNegative(float64(n))
	return func(g *globalOptions) { g.MaxBoxes = n; g.fail("MaxBoxes", err) }
}

// MaxImagePixels limits the size of one raster image, in pixels (width
// times height, default DefaultMaxImagePixels, 50 million). Larger images
// are not decoded and are left out like images that fail to load.
func MaxImagePixels(n int64) GlobalOption {
	err := checkNotNegative(float64(n))
	return func(g *globalOptions) { g.MaxImagePixels = n; g.fail("MaxImagePixels", err) }
}

// MaxTotalImagePixels limits the pixels of all raster images decoded for
// the PDF (default DefaultMaxTotalImagePixels, 1 billion). JPEG images
// embedded without decoding do not count.
func MaxTotalImagePixels(n int64) GlobalOption {
	err := checkNotNegative(float64(n))
	return func(g *globalOptions) { g.MaxTotalImagePixels = n; g.fail("MaxTotalImagePixels", err) }
}

// MaxTotalResourceSize limits the bytes read for all the documents and
// resources of the conversion, from the network and from files (default
// DefaultMaxTotalResourceSize, 1 GiB), on top of MaxResourceSize for each.
// Responses served from a ResourceCache, including after a 304 revalidation,
// read nothing and do not count.
func MaxTotalResourceSize(n int64) GlobalOption {
	err := checkNotNegative(float64(n))
	return func(g *globalOptions) { g.MaxTotalResourceSize = n; g.fail("MaxTotalResourceSize", err) }
}
