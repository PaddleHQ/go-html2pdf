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
	"iter"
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
	ctx, caught := interruptContext()
	status := run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
	if sig := caught(); sig != nil {
		reraise(sig)
	}
	os.Exit(status)
}

// signalError is the cause of a context canceled by a signal.
type signalError struct{ sig os.Signal }

func (c signalError) Error() string { return "interrupted by " + c.sig.String() }

// interruptContext returns a context that Ctrl-C or SIGTERM cancels, so that
// the conversion stops and WriteFileContext removes its temporary file, and
// a function that reports the signal, or nil. After the first signal the
// signals have their default effect again, so a second one kills the
// process at once.
func interruptContext() (ctx context.Context, caught func() os.Signal) {
	ctx, cancel := context.WithCancelCause(context.Background())
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM)
	go func() { // lives as long as the process, waiting for a signal
		sig := <-sigs
		signal.Stop(sigs)
		cancel(signalError{sig})
	}()
	return ctx, func() os.Signal {
		if c, ok := errors.AsType[signalError](context.Cause(ctx)); ok {
			return c.sig
		}
		return nil
	}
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
	lines, readErr := scanLines(ctx, e.stdin)
	for line := range lines {
		status = max(status, e.runLine(ctx, base, line))
	}
	if err := readErr(); err != nil {
		emit(e.stderr, "html2pdf: reading arguments: %v\n", err)
		status = max(status, exitError)
	}
	return status
}

// runLine converts the command line base followed by the words of line, a
// line of --read-args-from-stdin, and returns its exit status.
func (e *env) runLine(ctx context.Context, base []string, line string) int {
	line = strings.TrimSpace(line)
	if line == "" {
		return exitOK
	}
	words, err := splitLine(line)
	if err != nil {
		emit(e.stderr, "html2pdf: %v: %s\n", err, line)
		return exitUsageError
	}
	jargs := append(append([]string(nil), base...), words...)
	j, err := parseArgs(jargs)
	if err == nil && j.action != "" {
		err = usagef("%s cannot be used in arguments read from stdin", jargs[len(base)])
	}
	if err == nil && readsStdin(j) {
		err = usagef("- cannot be used as an input with --read-args-from-stdin: stdin holds the arguments")
	}
	if err != nil {
		emit(e.stderr, "html2pdf: %v\n", err)
		return exitUsageError
	}
	return e.convert(ctx, j)
}

// readsStdin reports whether a job has an input of "-".
func readsStdin(j *job) bool {
	for _, o := range j.objects {
		if o.input == "-" {
			return true
		}
	}
	return false
}

// scanLines yields the lines of r until it ends or ctx is done, and returns
// a function that reports, once the lines are consumed, why they ended
// early: a read error or ctx's error. The reading goroutine blocks on r and
// cannot be stopped; it ends with r, or with the process.
func scanLines(ctx context.Context, r io.Reader) (lines iter.Seq[string], stopped func() error) {
	ch := make(chan string)
	var readErr error
	done := make(chan struct{})
	go func() {
		defer close(done)
		sc := bufio.NewScanner(r)
		sc.Buffer(nil, 16<<20)
		for sc.Scan() {
			select {
			case ch <- sc.Text():
			case <-ctx.Done():
				return
			}
		}
		readErr = sc.Err()
	}()
	var err error
	lines = func(yield func(string) bool) {
		for {
			select {
			case <-ctx.Done():
				err = ctx.Err()
				return
			case <-done:
				err = readErr
				return
			case line := <-ch:
				if !yield(line) {
					return
				}
			}
		}
	}
	return lines, func() error { return err }
}

// convert builds the document and writes the PDF.
func (e *env) convert(ctx context.Context, j *job) int {
	log := newLogHandler(e.stderr, j.logLevel)
	for _, w := range j.warnings {
		log.print(ctx, slog.LevelWarn, w)
	}
	d, err := e.document(ctx, j, log)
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
func (e *env) document(ctx context.Context, j *job, log *logHandler) (*html2pdf.Document, error) {
	d := html2pdf.New(e.options(j, log)...)
	for _, f := range j.fonts {
		d.AddFont(f)
	}
	for _, o := range j.objects {
		if err := e.addObject(ctx, d, o); err != nil {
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
func (e *env) addObject(ctx context.Context, d *html2pdf.Document, o *object) error {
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
	html, err := e.readStdin(ctx)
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

// readStdin reads the HTML given as input "-", until stdin ends or ctx is
// done. Using it more than once reuses what was read the first time.
func (e *env) readStdin(ctx context.Context) (string, error) {
	if e.stdinHTML == nil {
		b, err := readAll(ctx, e.stdin)
		if err != nil {
			return "", fmt.Errorf("reading stdin: %w", err)
		}
		s := string(b)
		e.stdinHTML = &s
	}
	return *e.stdinHTML, nil
}

// readAll reads r to the end, or until ctx is done. The reading goroutine
// blocks on r and cannot be stopped; it ends with r, or with the process.
func readAll(ctx context.Context, r io.Reader) ([]byte, error) {
	type result struct {
		b   []byte
		err error
	}
	ch := make(chan result, 1)
	go func() {
		b, err := io.ReadAll(r)
		ch <- result{b, err}
	}()
	select {
	case res := <-ch:
		return res.b, res.err
	case <-ctx.Done():
		return nil, ctx.Err() //nolint:wrapcheck // readStdin adds the context
	}
}

const readmeURL = "https://github.com/PaddleHQ/go-html2pdf#as-a-command"

func versionText() string {
	v := "(devel)"
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" {
		v = bi.Main.Version
	}
	return "html2pdf " + v + " (github.com/PaddleHQ/go-html2pdf, compatible with wkhtmltopdf 0.12.6)"
}
