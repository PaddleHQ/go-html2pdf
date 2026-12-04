// Command html2pdf converts HTML to PDF from the command line. It accepts
// the command line of wkhtmltopdf 0.12.6:
//
//	html2pdf [GLOBAL OPTION]... [OBJECT]... <output file>
//
// Run html2pdf --help for the list of flags.
package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"runtime/debug"
	"strings"
	"syscall"

	html2pdf "github.com/PaddleHQ/go-html2pdf"
)

// Exit statuses, as wkhtmltopdf's.
const (
	exitOK           = 0
	exitError        = 1 // the conversion failed
	exitUsageError   = 1 // the command line is wrong
	exitNotFound     = 2 // a document's server answered 404 Not Found
	exitUnauthorized = 3 // a document's server answered 401 Unauthorized
)

func main() {
	// Ctrl-C or a kill cancels the conversion, so WriteFileContext removes
	// its temporary file instead of leaving it behind.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	status := run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
	stop()
	os.Exit(status)
}

// env is what a command line is run against.
type env struct {
	stdin  io.Reader
	stdout io.Writer
	stderr io.Writer

	// stdinHTML caches the document read from stdin by an input of "-".
	stdinHTML *string

	// caches holds the resource cache of each --cache-size, shared by
	// every conversion of a --read-args-from-stdin run.
	caches map[int64]*html2pdf.Cache
}

// run executes a command line and returns the exit status.
func run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	e := &env{stdin: stdin, stdout: stdout, stderr: stderr}
	j, err := parseArgs(args)
	if err != nil {
		return e.usageFailure(err)
	}
	switch j.action {
	case "":
		return e.convert(ctx, j)
	case "stdin-args":
		return e.runStdinArgs(ctx, args)
	}
	return e.runAction(j.action)
}

// emit writes text to stdout or stderr. A write that fails, to a closed pipe
// say, cannot be reported anywhere else, and the exit status has always been
// decided by the conversion alone, so the error is deliberately discarded.
// The PDF itself is not written through emit: its errors are checked.
func emit(w io.Writer, format string, args ...any) {
	_, _ = fmt.Fprintf(w, format, args...)
}

func (e *env) usageFailure(err error) int {
	emit(e.stderr, "html2pdf: %s\nTry 'html2pdf --help' for more information.\n", errorText(err))
	return exitUsageError
}

// runAction prints help, version and the like.
func (e *env) runAction(a string) int {
	switch a {
	case "help":
		emit(e.stdout, "%s", helpText())
	case "version":
		emit(e.stdout, "%s\n", versionText())
	case "license":
		emit(e.stdout, "%s\n\nReleased under the MIT License; see the LICENSE file of the module.\n", versionText())
	case "dump-toc-xsl":
		emit(e.stderr, "html2pdf: --dump-default-toc-xsl is not supported: the table of contents is"+
			" generated natively, without an XSL style sheet\n")

		return exitError
	default: // readme, manpage, htmldoc
		emit(e.stdout, "html2pdf has no --%s output; see %s and html2pdf --help.\n", a, readmeURL)
	}
	return exitOK
}

// runStdinArgs implements --read-args-from-stdin: every line of stdin is a
// command line, appended to the arguments given on the real command line,
// and converted in turn.
func (e *env) runStdinArgs(ctx context.Context, args []string) int {
	var base []string
	for _, a := range args {
		if a != "--read-args-from-stdin" {
			base = append(base, a)
		}
	}
	status := exitOK
	sc := bufio.NewScanner(e.stdin)
	sc.Buffer(nil, 16<<20)
	// Lines are read before any conversion so that an input of "-" cannot
	// race the scanner; stdin is consumed for arguments only.
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		words, err := splitLine(line)
		if err != nil {
			emit(e.stderr, "html2pdf: %v: %s\n", err, line)
			status = max(status, exitUsageError)
			continue
		}
		jargs := append(append([]string(nil), base...), words...)
		j, err := parseArgs(jargs)
		if err == nil && j.action != "" {
			err = usagef("%s cannot be used in arguments read from stdin", jargs[len(base)])
		}
		if err != nil {
			emit(e.stderr, "html2pdf: %v\n", err)
			status = max(status, exitUsageError)
			continue
		}
		status = max(status, e.convert(ctx, j))
	}
	if err := sc.Err(); err != nil {
		emit(e.stderr, "html2pdf: reading arguments: %v\n", err)
		status = max(status, exitError)
	}
	return status
}

// convert builds the document and writes the PDF.
func (e *env) convert(ctx context.Context, j *job) int {
	log := newLogHandler(e.stderr, j.logLevel)
	for _, w := range j.warnings {
		log.print(ctx, slog.LevelWarn, w)
	}
	d, err := e.document(j, log)
	if err != nil {
		return e.failure(err)
	}
	if j.output == "-" {
		err = d.WriteContext(ctx, e.stdout)
	} else {
		err = d.WriteFileContext(ctx, j.output)
	}
	status := exitOK
	if err != nil {
		status = e.failure(err)
	}
	return exitStatus(ctx, status, err, log)
}

// exitStatus is wkhtmltopdf's exit status for a conversion that ended with
// err and status: an HTTP error loading a document gives 2 for 404, 3 for
// 401 and 1 for any other status, even when --load-error-handling let the
// conversion go on.
func exitStatus(ctx context.Context, status int, err error, log *logHandler) int {
	code := log.httpStatus()
	var he *html2pdf.HTTPError
	if code == 0 && errors.As(err, &he) {
		code = he.StatusCode
	}
	switch code {
	case 0:
		return status
	case http.StatusNotFound:
		status = exitNotFound
	case http.StatusUnauthorized:
		status = exitUnauthorized
	default:
		status = exitError
	}
	log.print(ctx, slog.LevelError,
		fmt.Sprintf("Exit with code %d due to http error: %d %s", status, code, http.StatusText(code)))
	return status
}

// failure reports a conversion that failed. An option value only the
// library can check, such as a page size, is a mistake in the command line.
func (e *env) failure(err error) int {
	if errors.Is(err, html2pdf.ErrInvalidOption) {
		return e.usageFailure(err)
	}
	emit(e.stderr, "html2pdf: %s\n", errorText(err))
	return exitError
}

// errorText is the message of err without the library's "html2pdf: "
// prefix, which the command prints itself.
func errorText(err error) string { return strings.TrimPrefix(err.Error(), "html2pdf: ") }

// document turns a job into a library document that logs through log.
func (e *env) document(j *job, log *logHandler) (*html2pdf.Document, error) {
	d := html2pdf.New(e.options(j, log)...)
	for _, f := range j.fonts {
		d.AddFont(f)
	}
	for _, o := range j.objects {
		if err := e.addObject(d, o); err != nil {
			return nil, err
		}
	}
	return d, nil
}

// options lists the library options of a job: the logger, the shared
// resource cache, then the global and the default page options.
func (e *env) options(j *job, log *logHandler) []html2pdf.Option {
	opts := make([]html2pdf.Option, 0, len(j.global)+len(j.defaults)+2)
	opts = append(opts, html2pdf.Logger(slog.New(log)))
	if n := j.cacheSize; n > 0 {
		opts = append(opts, html2pdf.ResourceCache(e.cache(n)))
	}
	for _, o := range j.global {
		opts = append(opts, o)
	}
	for _, o := range j.defaults {
		opts = append(opts, o)
	}
	return opts
}

// cache returns the resource cache of the given size, made on first use.
func (e *env) cache(n int64) *html2pdf.Cache {
	if e.caches[n] == nil {
		if e.caches == nil {
			e.caches = map[int64]*html2pdf.Cache{}
		}
		e.caches[n] = html2pdf.NewCache(n)
	}
	return e.caches[n]
}

// addObject adds a page, cover or toc object to the document.
func (e *env) addObject(d *html2pdf.Document, o *object) error {
	if o.kind == kindTOC {
		oo := make([]html2pdf.TOCObjectOption, 0, len(o.page)+len(o.toc))
		for _, p := range o.page {
			oo = append(oo, p)
		}
		for _, t := range o.toc {
			oo = append(oo, t)
		}
		d.AddTOC(oo...)
		return nil
	}
	cover := o.kind == kindCover
	if o.input != "-" {
		if cover {
			d.AddCover(o.input, o.page...)
		} else {
			d.AddPage(o.input, o.page...)
		}
		return nil
	}
	html, err := e.readStdin()
	if err != nil {
		return err
	}
	if cover {
		d.AddCoverHTML(html, o.page...)
	} else {
		d.AddHTML(html, o.page...)
	}
	return nil
}

// readStdin reads the HTML given as input "-". Using it more than once
// reuses what was read the first time.
func (e *env) readStdin() (string, error) {
	if e.stdinHTML == nil {
		b, err := io.ReadAll(e.stdin)
		if err != nil {
			return "", fmt.Errorf("reading stdin: %w", err)
		}
		s := string(b)
		e.stdinHTML = &s
	}
	return *e.stdinHTML, nil
}

const readmeURL = "https://github.com/PaddleHQ/go-html2pdf#as-a-command"

func versionText() string {
	v := "(devel)"
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" {
		v = bi.Main.Version
	}
	return "html2pdf " + v + " (github.com/PaddleHQ/go-html2pdf, compatible with wkhtmltopdf 0.12.6)"
}
