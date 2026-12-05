package main

import (
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strconv"
	"strings"
	"time"

	html2pdf "github.com/PaddleHQ/go-html2pdf"
	"github.com/PaddleHQ/go-html2pdf/internal/ascii"
)

// Errors of flag arguments. Each is wrapped with the text that completes the
// message printed to the user, such as `, got "x"`.
var (
	errExpectedInteger   = errors.New("expected an integer")
	errExpectedNumber    = errors.New("expected a number")
	errExpectedOneOf     = errors.New("expected one of")
	errExpectedCipher    = errors.New("expected aes-256 or aes-128")
	errExpectedDuration  = errors.New("expected a duration such as 30s or a number of seconds")
	errUnknownPermission = errors.New("unknown permission")
)

// Argument placeholders of the help text, shared by several flags.
const (
	argPath      = "<path>"
	argUnitReal  = "<unitreal>"
	argText      = "<text>"
	argNameValue = "<name> <value>"
	argPassword  = "<password>"
	argURL       = "<url>"
	argReal      = "<real>"
	argNumber    = "<number>"
	argLevel     = "<level>"
	argBytes     = "<bytes>"
)

// valueNone turns off what --log-level, --pdfa and --permissions set.
const valueNone = "none"

// Help texts shared by several flags.
const (
	helpNotSupported   = "Not supported; prints a pointer to the README"
	helpIgnoredCookies = "Accepted and ignored: html2pdf sends no cookies"
	helpIgnoredForms   = "Accepted and ignored: form controls are drawn natively"
	helpIgnoredJS      = "Accepted and ignored: JavaScript is not run"
)

// logLevels are the values of --log-level.
var logLevels = map[string]slog.Level{
	valueNone: logOff, "error": slog.LevelError, "warn": slog.LevelWarn, "info": slog.LevelInfo,
}

// scope says where on the command line a flag may appear.
type scope uint8

const (
	scopeGlobal scope = iota // before the first object only
	scopePage                // page option: object, or default before the first object
	scopeTOC                 // TOC option: toc object, or default before the first object
	scopeAny                 // an action, accepted anywhere
)

// flagSpec says what a flag does. Exactly one of g, p, t and fn is set.
type flagSpec struct {
	arity int
	scope scope
	g     func(v []string) (html2pdf.GlobalOption, error)
	p     func(v []string) (html2pdf.PageOption, error)
	t     func(v []string) (html2pdf.TOCOption, error)
	// fn handles flags that are not library options: actions, ignored
	// flags and command-only settings. name is the flag as typed.
	fn      func(j *job, name string, v []string) error
	ignored bool
}

// conv is a typed converter from argument strings to an option.
type conv[O any] struct {
	n int
	f func(v []string) (O, error)
}

func boolF[O any](f func(bool) O, val bool) conv[O] {
	return conv[O]{0, func([]string) (O, error) { return f(val), nil }}
}

func strF[O any](f func(string) O) conv[O] {
	return conv[O]{1, func(v []string) (O, error) { return f(v[0]), nil }}
}

func intF[O any](f func(int) O) conv[O] {
	return conv[O]{1, func(v []string) (O, error) {
		n, err := strconv.Atoi(v[0])
		if err != nil {
			return *new(O), fmt.Errorf("%w, got %q", errExpectedInteger, v[0])
		}
		return f(n), nil
	}}
}

func floatF[O any](f func(float64) O) conv[O] {
	return conv[O]{1, func(v []string) (O, error) {
		n, err := strconv.ParseFloat(v[0], 64)
		if err != nil {
			return *new(O), fmt.Errorf("%w, got %q", errExpectedNumber, v[0])
		}
		return f(n), nil
	}}
}

func pairF[O any](f func(name, value string) O) conv[O] {
	return conv[O]{2, func(v []string) (O, error) { return f(v[0], v[1]), nil }}
}

// oneOf is strF restricted to a case-insensitive set of values.
func oneOf[O any](f func(string) O, values ...string) conv[O] {
	return conv[O]{1, func(v []string) (O, error) {
		for _, ok := range values {
			if ascii.ToLower(v[0]) == ascii.ToLower(ok) {
				return f(v[0]), nil
			}
		}
		return *new(O), fmt.Errorf("%w %s, got %q", errExpectedOneOf, strings.Join(values, ", "), v[0])
	}}
}

// gOpt, pOpt and tOpt make the flag of a global, page or TOC option.
func gOpt(c conv[html2pdf.GlobalOption]) flagSpec {
	return flagSpec{arity: c.n, scope: scopeGlobal, g: c.f}
}

func pOpt(c conv[html2pdf.PageOption]) flagSpec {
	return flagSpec{arity: c.n, scope: scopePage, p: c.f}
}

func tOpt(c conv[html2pdf.TOCOption]) flagSpec {
	return flagSpec{arity: c.n, scope: scopeTOC, t: c.f}
}

// ignoredG and ignoredP are accepted with the right number of arguments and
// have no effect but a warning.
func ignoredG(arity int) flagSpec {
	return flagSpec{arity: arity, scope: scopeGlobal, ignored: true, fn: ignore}
}

func ignoredP(arity int) flagSpec {
	return flagSpec{arity: arity, scope: scopePage, ignored: true, fn: ignore}
}

func ignore(j *job, name string, _ []string) error {
	j.warnf("%s is accepted and ignored: it has no effect in html2pdf", name)
	return nil
}

func action(a string) flagSpec {
	return flagSpec{scope: scopeAny, fn: func(j *job, _ string, _ []string) error {
		if j.action == "" {
			j.action = a
		}
		return nil
	}}
}

func allowOption(s string) html2pdf.PageOption { return html2pdf.Allow(s) }

func bypassProxyOption(s string) html2pdf.PageOption { return html2pdf.BypassProxyFor(s) }

// logLevelFlag is --log-level: the least severe message printed on stderr.
func logLevelFlag() flagSpec {
	return flagSpec{arity: 1, scope: scopeGlobal, fn: func(j *job, _ string, v []string) error {
		l, ok := logLevels[ascii.ToLower(v[0])]
		if !ok {
			return fmt.Errorf("%w none, error, warn, info, got %q", errExpectedOneOf, v[0])
		}
		j.logLevel = l
		return nil
	}}
}

// quietFlag is --quiet, the same as --log-level none.
func quietFlag() flagSpec {
	return flagSpec{scope: scopeGlobal, fn: func(j *job, _ string, _ []string) error {
		j.logLevel = logOff
		return nil
	}}
}

// fontFlag is --font: it only collects file names for the command.
func fontFlag() flagSpec {
	return flagSpec{scope: scopeGlobal, arity: 1, fn: func(j *job, _ string, v []string) error {
		j.fonts = append(j.fonts, v[0])
		return nil
	}}
}

// cacheSizeFlag is --cache-size: a setting of the command, not an option.
func cacheSizeFlag() flagSpec {
	return flagSpec{scope: scopeGlobal, arity: 1, fn: func(j *job, _ string, v []string) error {
		n, err := strconv.ParseInt(v[0], 10, 64)
		if err != nil {
			return fmt.Errorf("%w, got %q", errExpectedInteger, v[0])
		}
		j.cacheSize = n
		return nil
	}}
}

func int64F[O any](f func(int64) O) conv[O] {
	return conv[O]{1, func(v []string) (O, error) {
		n, err := strconv.ParseInt(v[0], 10, 64)
		if err != nil {
			return *new(O), fmt.Errorf("%w, got %q", errExpectedInteger, v[0])
		}
		return f(n), nil
	}}
}

// handlingNames are the values of --load-error-handling and
// --load-media-error-handling.
var handlingNames = map[string]html2pdf.ErrorHandling{
	"abort": html2pdf.LoadAbort, "ignore": html2pdf.LoadIgnore, "skip": html2pdf.LoadSkip,
}

func handlingF(f func(html2pdf.ErrorHandling) html2pdf.PageOption) conv[html2pdf.PageOption] {
	return conv[html2pdf.PageOption]{1, func(v []string) (html2pdf.PageOption, error) {
		h, ok := handlingNames[ascii.ToLower(v[0])]
		if !ok {
			return nil, fmt.Errorf("%w abort, ignore, skip, got %q", errExpectedOneOf, v[0])
		}
		return f(h), nil
	}}
}

// permissionNames are the values of --permissions.
var permissionNames = map[string]html2pdf.Permission{
	"print": html2pdf.PermitPrint, "print-high-quality": html2pdf.PermitPrintHighQuality,
	"modify": html2pdf.PermitModify, "copy": html2pdf.PermitCopy, "annotate": html2pdf.PermitAnnotate,
	"fill-forms": html2pdf.PermitFillForms, "accessibility": html2pdf.PermitAccessibility,
	"assemble": html2pdf.PermitAssemble, "all": html2pdf.PermitAll, valueNone: 0,
}

func permissionsF(v []string) (html2pdf.GlobalOption, error) {
	var p html2pdf.Permission
	for name := range strings.SplitSeq(v[0], ",") {
		bit, ok := permissionNames[ascii.ToLower(strings.TrimSpace(name))]
		if !ok {
			return nil, fmt.Errorf("%w %q (expected print, print-high-quality, modify, copy, annotate, fill-forms, "+
				"accessibility, assemble, all or none)", errUnknownPermission, name)
		}
		p |= bit
	}
	return html2pdf.Permissions(p), nil
}

func cipherF(v []string) (html2pdf.GlobalOption, error) {
	switch ascii.ToLower(v[0]) {
	case "aes-256", "aes256":
		return html2pdf.EncryptionCipher(html2pdf.CipherAES256), nil
	case "aes-128", "aes128":
		return html2pdf.EncryptionCipher(html2pdf.CipherAES128), nil
	}
	return nil, fmt.Errorf("%w, got %q", errExpectedCipher, v[0])
}

// pdfaLevels are the values of --pdfa.
var pdfaLevels = map[string]html2pdf.PDFALevel{valueNone: html2pdf.PDFANone, "2b": html2pdf.PDFA2b, "3b": html2pdf.PDFA3b}

func pdfaF(v []string) (html2pdf.GlobalOption, error) {
	l, ok := pdfaLevels[ascii.ToLower(v[0])]
	if !ok {
		return nil, fmt.Errorf("%w 2b, 3b, none, got %q", errExpectedOneOf, v[0])
	}
	return html2pdf.PDFA(l), nil
}

// timeoutF converts the argument of --timeout: a Go duration ("90s", "2m")
// or a bare number of seconds.
func timeoutF(v []string) (html2pdf.PageOption, error) {
	d, err := time.ParseDuration(v[0])
	if err != nil {
		s, ferr := strconv.ParseFloat(v[0], 64)
		// A float outside int64's range converts to a platform-dependent
		// Duration, so NaN, Inf and huge values are refused.
		ns := s * float64(time.Second)
		if ferr != nil || math.IsNaN(ns) || math.Abs(ns) >= math.MaxInt64 {
			return nil, fmt.Errorf("%w, got %q", errExpectedDuration, v[0])
		}
		d = time.Duration(ns)
	}
	return html2pdf.Timeout(requestTimeout(d)), nil
}

// requestTimeout is the Timeout of --timeout d. The flag documents 0 as no
// limit, while the library's Timeout(0) restores the default and a negative
// duration means no limit.
func requestTimeout(d time.Duration) time.Duration {
	if d == 0 {
		return -1
	}
	return d
}

// flag is one row of the table below.
type flag struct {
	long  string // "--margin-top"
	short string // "-T", or ""
	arg   string // argument placeholder for the help text
	help  string
	spec  flagSpec
}

type section struct {
	title string
	flags []flag
}

// sections is the whole flag table, in the order of wkhtmltopdf's help. To
// expose a new library option, add one row to the right section.
var sections = []section{
	{"Global Options", []flag{
		{"--collate", "", "", "Collate when printing multiple copies (default)", gOpt(boolF(html2pdf.NoCollate, false))},
		{"--no-collate", "", "", "Do not collate when printing multiple copies", gOpt(boolF(html2pdf.NoCollate, true))},
		{"--cookie-jar", "", argPath, helpIgnoredCookies, ignoredG(1)},
		{"--copies", "", argNumber, "Number of copies to print into the pdf file (default 1)", gOpt(intF(html2pdf.Copies))},
		{"--dpi", "-d", "<dpi>", "Change the dpi explicitly (default 96)", gOpt(intF(html2pdf.DPI))},
		{"--extended-help", "-H", "", "Display this help", action("help")},
		{"--grayscale", "-g", "", "PDF will be generated in grayscale", gOpt(boolF(html2pdf.Grayscale, true))},
		{"--help", "-h", "", "Display help", action("help")},
		{"--htmldoc", "", "", helpNotSupported, action("htmldoc")},
		{"--image-dpi", "", "<integer>", "Scale embedded images down to this dpi (default 600)", gOpt(intF(html2pdf.ImageDPI))},
		{"--image-quality", "", "<integer>", "JPEG quality of recompressed images (default 94)", gOpt(intF(html2pdf.ImageQuality))},
		{"--license", "", "", "Output license information and exit", action("license")},
		{"--log-level", "", argLevel, "Set log level to: none, error, warn or info (default info)", logLevelFlag()},
		{
			"--lowquality", "-l", "",
			"Generates lower quality pdf. Useful to shrink the result document space",
			gOpt(boolF(html2pdf.LowQuality, true)),
		},
		{"--manpage", "", "", helpNotSupported, action("manpage")},
		{"--margin-bottom", "-B", argUnitReal, "Set the page bottom margin (default 10mm)", gOpt(strF(html2pdf.MarginBottom))},
		{"--margin-left", "-L", argUnitReal, "Set the page left margin (default 10mm)", gOpt(strF(html2pdf.MarginLeft))},
		{"--margin-right", "-R", argUnitReal, "Set the page right margin (default 10mm)", gOpt(strF(html2pdf.MarginRight))},
		{"--margin-top", "-T", argUnitReal, "Set the page top margin (default 10mm)", gOpt(strF(html2pdf.MarginTop))},
		{
			"--orientation", "-O", "<orientation>",
			"Set orientation to Landscape or Portrait (default Portrait)",
			gOpt(oneOf(html2pdf.Orientation, "Landscape", "Portrait")),
		},
		{"--page-height", "", argUnitReal, "Page height", gOpt(strF(html2pdf.PageHeight))},
		{"--page-size", "-s", "<Size>", "Set paper size to: A4, Letter, etc. (default A4)", gOpt(strF(html2pdf.PageSize))},
		{"--page-width", "", argUnitReal, "Page width", gOpt(strF(html2pdf.PageWidth))},
		{
			"--no-pdf-compression", "", "",
			"Do not use lossless compression on pdf objects",
			gOpt(boolF(html2pdf.NoPDFCompression, true)),
		},
		{"--quiet", "-q", "", "Be less verbose; same as --log-level none", quietFlag()},
		{
			"--read-args-from-stdin", "", "",
			"Read command line arguments from stdin, one conversion per line, until one fails",
			action("stdin-args"),
		},
		{"--readme", "", "", helpNotSupported, action("readme")},
		{
			"--title", "", argText,
			"The title of the generated pdf file (default: title of the first document)",
			gOpt(strF(html2pdf.Title)),
		},
		{"--use-xserver", "", "", "Accepted and ignored: html2pdf never uses an X server", ignoredG(0)},
		{"--version", "-V", "", "Output version information and exit", action("version")},
	}},
	{"Outline Options", []flag{
		{"--dump-default-toc-xsl", "", "", "Not supported: the TOC is generated natively, without XSL", action("dump-toc-xsl")},
		{"--dump-outline", "", "<file>", "Dump the outline to a file", gOpt(strF(html2pdf.DumpOutline))},
		{"--outline", "", "", "Put an outline into the pdf (default)", gOpt(boolF(html2pdf.NoOutline, false))},
		{"--no-outline", "", "", "Do not put an outline into the pdf", gOpt(boolF(html2pdf.NoOutline, true))},
		{"--outline-depth", "", argLevel, "Set the depth of the outline (default 4)", gOpt(intF(html2pdf.OutlineDepth))},
	}},
	{"Page Options", []flag{
		{
			"--allow", "", argPath,
			"Allow the file or files from the specified folder to be loaded (repeatable)",
			pOpt(strF(allowOption)),
		},
		{"--background", "", "", "Do print background (default)", pOpt(boolF(html2pdf.NoBackground, false))},
		{"--no-background", "", "", "Do not print background", pOpt(boolF(html2pdf.NoBackground, true))},
		{"--bypass-proxy-for", "", "<value>", "Bypass proxy for host (repeatable)", pOpt(strF(bypassProxyOption))},
		{"--cache-dir", "", argPath, "Accepted and ignored: there is no disk cache (see --cache-size)", ignoredP(1)},
		{"--checkbox-checked-svg", "", argPath, helpIgnoredForms, ignoredP(1)},
		{"--checkbox-svg", "", argPath, helpIgnoredForms, ignoredP(1)},
		{"--cookie", "", argNameValue, helpIgnoredCookies, ignoredP(2)},
		{"--custom-header", "", argNameValue, "Set an additional HTTP header (repeatable)", pOpt(pairF(html2pdf.CustomHeader))},
		{
			"--custom-header-propagation", "", "",
			"Add the --custom-header headers to every resource request",
			pOpt(boolF(html2pdf.CustomHeaderPropagation, true)),
		},
		{
			"--no-custom-header-propagation", "", "",
			"Do not add the --custom-header headers to resource requests (default)",
			pOpt(boolF(html2pdf.CustomHeaderPropagation, false)),
		},
		{"--debug-javascript", "", "", helpIgnoredJS, ignoredP(0)},
		{"--no-debug-javascript", "", "", helpIgnoredJS, ignoredP(0)},
		{
			"--default-header", "", "",
			"Add a default header with the page URL on the left and page number on the right",
			pOpt(boolF(html2pdf.DefaultHeader, true)),
		},
		{"--encoding", "", "<encoding>", "Set the default text encoding, for input", pOpt(strF(html2pdf.Encoding))},
		{
			"--disable-external-links", "", "",
			"Do not make links to remote web pages",
			pOpt(boolF(html2pdf.DisableExternalLinks, true)),
		},
		{
			"--enable-external-links", "", "",
			"Make links to remote web pages (default)",
			pOpt(boolF(html2pdf.DisableExternalLinks, false)),
		},
		{
			"--disable-forms", "", "",
			"Do not turn HTML form fields into pdf form fields (default)",
			pOpt(boolF(html2pdf.EnableForms, false)),
		},
		{"--enable-forms", "", "", "Turn HTML form fields into pdf form fields", pOpt(boolF(html2pdf.EnableForms, true))},
		{"--images", "", "", "Do load or print images (default)", pOpt(boolF(html2pdf.NoImages, false))},
		{"--no-images", "", "", "Do not load or print images", pOpt(boolF(html2pdf.NoImages, true))},
		{"--disable-internal-links", "", "", "Do not make local links", pOpt(boolF(html2pdf.DisableInternalLinks, true))},
		{"--enable-internal-links", "", "", "Make local links (default)", pOpt(boolF(html2pdf.DisableInternalLinks, false))},
		{"--disable-javascript", "-n", "", helpIgnoredJS, ignoredP(0)},
		{"--enable-javascript", "", "", helpIgnoredJS, ignoredP(0)},
		{"--javascript-delay", "", "<msec>", helpIgnoredJS, ignoredP(1)},
		{"--keep-relative-links", "", "", "Keep relative external links as relative", pOpt(boolF(html2pdf.KeepRelativeLinks, true))},
		{
			"--load-error-handling", "", "<handler>",
			"How to handle pages that fail to load: abort, ignore or skip (default abort)",
			pOpt(handlingF(html2pdf.LoadErrorHandling)),
		},
		{
			"--load-media-error-handling", "", "<handler>",
			"How to handle media files that fail to load: abort, ignore or skip (default ignore)",
			pOpt(handlingF(html2pdf.LoadMediaErrorHandling)),
		},
		{
			"--disable-local-file-access", "", "",
			"Do not allow a local file to read other local files (default)",
			pOpt(boolF(html2pdf.EnableLocalFileAccess, false)),
		},
		{
			"--enable-local-file-access", "", "",
			"Allow a local file to read other local files",
			pOpt(boolF(html2pdf.EnableLocalFileAccess, true)),
		},
		{"--minimum-font-size", "", "<int>", "Minimum font size", pOpt(intF(html2pdf.MinimumFontSize))},
		{
			"--exclude-from-outline", "", "",
			"Do not include the page in the table of contents and outline",
			pOpt(boolF(html2pdf.ExcludeFromOutline, true)),
		},
		{
			"--include-in-outline", "", "",
			"Include the page in the table of contents and outline (default)",
			pOpt(boolF(html2pdf.ExcludeFromOutline, false)),
		},
		{"--page-offset", "", "<offset>", "Set the starting page number (default 0)", pOpt(intF(html2pdf.PageOffset))},
		{"--password", "", argPassword, "HTTP authentication password", pOpt(strF(html2pdf.HTTPPassword))},
		{"--disable-plugins", "", "", "Accepted and ignored: there are no plugins", ignoredP(0)},
		{"--enable-plugins", "", "", "Accepted and ignored: there are no plugins", ignoredP(0)},
		{"--post", "", argNameValue, "Add an additional post field (repeatable)", pOpt(pairF(html2pdf.Post))},
		{"--post-file", "", "<name> <path>", "Post an additional file (repeatable)", pOpt(pairF(html2pdf.PostFile))},
		{"--print-media-type", "", "", "Use print media-type instead of screen", pOpt(boolF(html2pdf.PrintMediaType, true))},
		{
			"--no-print-media-type", "", "",
			"Do not use print media-type instead of screen (default)",
			pOpt(boolF(html2pdf.PrintMediaType, false)),
		},
		{"--proxy", "-p", "<proxy>", "Use a proxy", pOpt(strF(html2pdf.Proxy))},
		{"--proxy-hostname-lookup", "", "", "Accepted and ignored: the proxy always resolves host names", ignoredP(0)},
		{"--radiobutton-checked-svg", "", argPath, helpIgnoredForms, ignoredP(1)},
		{"--radiobutton-svg", "", argPath, helpIgnoredForms, ignoredP(1)},
		{
			"--resolve-relative-links", "", "",
			"Resolve relative external links into absolute links (default)",
			pOpt(boolF(html2pdf.KeepRelativeLinks, false)),
		},
		{"--run-script", "", "<js>", "Accepted and ignored: JavaScript is not run (repeatable)", ignoredP(1)},
		{
			"--disable-smart-shrinking", "", "",
			"Disable the intelligent shrinking strategy",
			pOpt(boolF(html2pdf.DisableSmartShrinking, true)),
		},
		{
			"--enable-smart-shrinking", "", "",
			"Enable the intelligent shrinking strategy (default)",
			pOpt(boolF(html2pdf.DisableSmartShrinking, false)),
		},
		{
			"--ssl-crt-path", "", argPath,
			"Path to the ssl client cert public key in OpenSSL PEM format",
			pOpt(strF(html2pdf.SSLCrtPath)),
		},
		{"--ssl-key-password", "", argPassword, "Password to the ssl client cert private key", pOpt(strF(html2pdf.SSLKeyPassword))},
		{
			"--ssl-key-path", "", argPath,
			"Path to the ssl client cert private key in OpenSSL PEM format",
			pOpt(strF(html2pdf.SSLKeyPath)),
		},
		{"--stop-slow-scripts", "", "", helpIgnoredJS, ignoredP(0)},
		{"--no-stop-slow-scripts", "", "", helpIgnoredJS, ignoredP(0)},
		{
			"--disable-toc-back-links", "", "",
			"Do not link from section header to toc (default)",
			pOpt(boolF(html2pdf.EnableTOCBackLinks, false)),
		},
		{"--enable-toc-back-links", "", "", "Link from section header to toc", pOpt(boolF(html2pdf.EnableTOCBackLinks, true))},
		{
			"--user-style-sheet", "", argPath,
			"Specify a user style sheet to load with every page",
			pOpt(strF(html2pdf.UserStyleSheet)),
		},
		{"--username", "", "<username>", "HTTP authentication username", pOpt(strF(html2pdf.HTTPUsername))},
		{"--viewport-size", "", "<WxH>", "Set the viewport size, for pages that depend on it", pOpt(strF(html2pdf.ViewportSize))},
		{"--window-status", "", "<windowStatus>", helpIgnoredJS, ignoredP(1)},
		{"--zoom", "", "<float>", "Use this zoom factor (default 1)", pOpt(floatF(html2pdf.Zoom))},
	}},
	{"Headers And Footer Options", []flag{
		{"--footer-center", "", argText, "Centered footer text", pOpt(strF(html2pdf.FooterCenter))},
		{"--footer-font-name", "", "<name>", "Set footer font name (default Arial)", pOpt(strF(html2pdf.FooterFontName))},
		{"--footer-font-size", "", "<size>", "Set footer font size (default 12)", pOpt(floatF(html2pdf.FooterFontSize))},
		{"--footer-html", "", argURL, "Add a html footer", pOpt(strF(html2pdf.FooterHTML))},
		{"--footer-left", "", argText, "Left aligned footer text", pOpt(strF(html2pdf.FooterLeft))},
		{"--footer-line", "", "", "Display line above the footer", pOpt(boolF(html2pdf.FooterLine, true))},
		{"--no-footer-line", "", "", "Do not display line above the footer (default)", pOpt(boolF(html2pdf.FooterLine, false))},
		{"--footer-right", "", argText, "Right aligned footer text", pOpt(strF(html2pdf.FooterRight))},
		{
			"--footer-spacing", "", argReal,
			"Spacing between footer and content in mm (default 0)",
			pOpt(floatF(html2pdf.FooterSpacing)),
		},
		{"--header-center", "", argText, "Centered header text", pOpt(strF(html2pdf.HeaderCenter))},
		{"--header-font-name", "", "<name>", "Set header font name (default Arial)", pOpt(strF(html2pdf.HeaderFontName))},
		{"--header-font-size", "", "<size>", "Set header font size (default 12)", pOpt(floatF(html2pdf.HeaderFontSize))},
		{"--header-html", "", argURL, "Add a html header", pOpt(strF(html2pdf.HeaderHTML))},
		{"--header-left", "", argText, "Left aligned header text", pOpt(strF(html2pdf.HeaderLeft))},
		{"--header-line", "", "", "Display line below the header", pOpt(boolF(html2pdf.HeaderLine, true))},
		{"--no-header-line", "", "", "Do not display line below the header (default)", pOpt(boolF(html2pdf.HeaderLine, false))},
		{"--header-right", "", argText, "Right aligned header text", pOpt(strF(html2pdf.HeaderRight))},
		{
			"--header-spacing", "", argReal,
			"Spacing between header and content in mm (default 0)",
			pOpt(floatF(html2pdf.HeaderSpacing)),
		},
		{"--replace", "", argNameValue, "Replace [name] with value in header and footer (repeatable)", pOpt(pairF(html2pdf.Replace))},
	}},
	{"TOC Options", []flag{
		{"--disable-dotted-lines", "", "", "Do not use dotted lines in the toc", tOpt(boolF(html2pdf.DisableDottedLines, true))},
		{
			"--toc-header-text", "", argText,
			"The header text of the toc (default Table of Contents)",
			tOpt(strF(html2pdf.TOCHeaderText)),
		},
		{
			"--toc-level-indentation", "", "<width>",
			"For each level of headings in the toc indent by this length (default 1em)",
			tOpt(strF(html2pdf.TOCLevelIndentation)),
		},
		{"--disable-toc-links", "", "", "Do not link from toc to sections", tOpt(boolF(html2pdf.DisableTOCLinks, true))},
		{
			"--toc-text-size-shrink", "", argReal,
			"For each level of headings in the toc the font is scaled by this factor (default 0.8)",
			tOpt(floatF(html2pdf.TOCTextSizeShrink)),
		},
		{
			"--xsl-style-sheet", "", "<file>",
			"Use the supplied xsl style sheet for printing the table of contents",
			tOpt(strF(html2pdf.XSLStyleSheet)),
		},
	}},
	{"html2pdf Extensions (no wkhtmltopdf equivalent)", []flag{
		{
			"--timeout", "", "<duration>",
			"Limit each HTTP request, e.g. 30s or 2m, or a number of seconds; 0 for no limit (default 30s)",
			pOpt(conv[html2pdf.PageOption]{1, timeoutF}),
		},
		{
			"--block-private-networks", "", "",
			"Refuse HTTP connections to loopback, private and link-local addresses",
			gOpt(boolF(html2pdf.BlockPrivateNetworks, true)),
		},
		{
			"--max-resource-size", "", argBytes,
			"Largest document or resource that is read (default 268435456)",
			gOpt(int64F(html2pdf.MaxResourceSize)),
		},
		{
			"--cache-size", "", argBytes,
			"Keep up to this many bytes of fetched images, fonts and style sheets, and of decoded fonts, in " +
				"memory and reuse them in the later conversions of --read-args-from-stdin",
			cacheSizeFlag(),
		},
		{
			"--base-url", "", argURL,
			"Resolve relative references of HTML read from stdin against this URL or directory",
			pOpt(strF(html2pdf.BaseURL)),
		},
		{
			"--tagged-pdf", "", "",
			"Produce a tagged (accessible) PDF with a logical structure tree",
			gOpt(boolF(html2pdf.TaggedPDF, true)),
		},
		{"--font", "", argPath, "Make a font file (.ttf, .ttc, .woff, .woff2) available (repeatable)", fontFlag()},
		{
			"--user-password", "", argPassword,
			"Encrypt the pdf and require this password to open it",
			gOpt(strF(html2pdf.UserPassword)),
		},
		{
			"--owner-password", "", argPassword,
			"Encrypt the pdf; this password opens it without restrictions (default: random)",
			gOpt(strF(html2pdf.OwnerPassword)),
		},
		{
			"--permissions", "", "<list>",
			"Encrypt the pdf and allow only these operations: comma-separated print, print-high-quality, " +
				"modify, copy, annotate, fill-forms, accessibility, assemble, all or none (default all)",
			gOpt(conv[html2pdf.GlobalOption]{1, permissionsF}),
		},
		{
			"--encryption", "", "<cipher>",
			"Encryption cipher: aes-256 or aes-128 (default aes-256)",
			gOpt(conv[html2pdf.GlobalOption]{1, cipherF}),
		},
		{
			"--compact-pdf", "", "",
			"Write a smaller PDF 1.5 file with object and cross-reference streams",
			gOpt(boolF(html2pdf.CompactPDF, true)),
		},
		{"--author", "", argText, "The author of the pdf (default: <meta name=\"author\"> of the first document)", gOpt(strF(html2pdf.Author))},
		{
			"--subject", "", argText,
			"The subject of the pdf (default: <meta name=\"description\"> of the first document)",
			gOpt(strF(html2pdf.Subject)),
		},
		{
			"--keywords", "", argText,
			"The keywords of the pdf, separated by commas (default: <meta name=\"keywords\"> of the first document)",
			gOpt(strF(html2pdf.Keywords)),
		},
		{"--creator", "", argText, "The application that created the pdf (default go-html2pdf)", gOpt(strF(html2pdf.Creator))},
		{
			"--lang", "", "<tag>",
			"The language of the pdf as a BCP 47 tag such as en-GB (default: <html lang> of the first document)",
			gOpt(strF(html2pdf.Lang)),
		},
		{"--xmp-metadata", "", "", "Also write the metadata as an XMP stream", gOpt(boolF(html2pdf.XMPMetadata, true))},
		{
			"--pdfa", "", argLevel,
			"Produce a PDF/A file of conformance level 2b or 3b, or none (default none)",
			gOpt(conv[html2pdf.GlobalOption]{1, pdfaF}),
		},
		{
			"--css-page-rules", "", "",
			"Take the page size and margins not given as flags from the documents' @page rules",
			gOpt(boolF(html2pdf.CSSPageRules, true)),
		},
		{
			"--layout-media-queries", "", "",
			"Evaluate width and height media queries against the page instead of a 0x0 viewport",
			pOpt(boolF(html2pdf.LayoutMediaQueries, true)),
		},
		{
			"--date-format", "", "<layout>",
			"Go time layout of the [date] header and footer variable (default 1/2/06)",
			gOpt(strF(html2pdf.DateFormat)),
		},
		{
			"--time-format", "", "<layout>",
			"Go time layout of the [time] header and footer variable (default 3:04 PM)",
			gOpt(strF(html2pdf.TimeFormat)),
		},
		{"--max-pages", "", argNumber, "Most pages the pdf may have, counting copies (default 10000)", gOpt(int64F(html2pdf.MaxPages))},
		{
			"--max-boxes", "", argNumber,
			"Most layout boxes of each document, header or footer (default 2000000)",
			gOpt(int64F(html2pdf.MaxBoxes)),
		},
		{
			"--max-image-pixels", "", argNumber,
			"Largest raster image decoded, in pixels; larger ones are left out (default 50000000)",
			gOpt(int64F(html2pdf.MaxImagePixels)),
		},
		{
			"--max-total-image-pixels", "", argNumber,
			"Most pixels of all decoded raster images (default 1000000000)",
			gOpt(int64F(html2pdf.MaxTotalImagePixels)),
		},
		{
			"--max-total-resource-size", "", argBytes,
			"Most bytes read for all documents and resources, not counting cache hits (default 1073741824)",
			gOpt(int64F(html2pdf.MaxTotalResourceSize)),
		},
	}},
}

// index maps every long and short spelling to its flag.
var index = func() map[string]*flag {
	m := map[string]*flag{}
	for si := range sections {
		for fi := range sections[si].flags {
			f := &sections[si].flags[fi]
			m[f.long] = f
			if f.short != "" {
				m[f.short] = f
			}
		}
	}
	return m
}()
