package main

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const page = `<!DOCTYPE html><html><head><title>Doc</title></head><body><h1>Hello</h1><p>World</p></body></html>`

type result struct {
	status         int
	stdout, stderr string
}

func runArgs(t *testing.T, stdin string, args ...string) result {
	t.Helper()
	var out, errb bytes.Buffer
	status := run(t.Context(), args, strings.NewReader(stdin), &out, &errb)
	return result{status, out.String(), errb.String()}
}

// workdir makes a temporary directory holding a.html and b.html, and makes
// it the working directory so tests can use short relative names.
func workdir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, n := range []string{"a.html", "b.html"} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, n), []byte(page), 0o644))
	}
	t.Chdir(dir)
	return dir
}

func readPDF(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	require.NoError(t, err)
	require.True(t, bytes.HasPrefix(b, []byte("%PDF-")), "%s is not a PDF: %.40q", path, b)
	require.True(t, bytes.Contains(b, []byte("%%EOF")), "%s is not a PDF: %.40q", path, b)
	return string(b)
}

var mediaBox = regexp.MustCompile(`/MediaBox \[0 0 ([0-9.]+) ([0-9.]+)\]`)

func mediaBoxes(pdf string) [][]string { return mediaBox.FindAllStringSubmatch(pdf, -1) }

func TestFileToFile(t *testing.T) {
	workdir(t)
	r := runArgs(t, "", "-q", "a.html", "out.pdf")
	require.Equal(t, 0, r.status, "stderr %q", r.stderr)
	require.Empty(t, r.stderr)
	pdf := readPDF(t, "out.pdf")
	assert.Contains(t, pdf, "/Title (Doc)", "the document title is missing")
}

func TestAbsolutePaths(t *testing.T) {
	dir := workdir(t)
	out := filepath.Join(dir, "sub out.pdf")
	r := runArgs(t, "", "-q", filepath.Join(dir, "a.html"), out)
	require.Equal(t, 0, r.status, "stderr: %s", r.stderr)
	readPDF(t, out)
}

func TestGlobalOptionsReachTheDocument(t *testing.T) {
	workdir(t)
	for _, tt := range []struct {
		args []string
		w, h string
	}{
		{[]string{"-s", "A5"}, "419.528", "595.276"},
		{[]string{"-s", "A5", "-O", "Landscape"}, "595.276", "419.528"},
		{[]string{"--page-width", "100mm", "--page-height", "50mm"}, "283.465", "141.732"},
	} {
		args := append(append([]string{"-q"}, tt.args...), "a.html", "out.pdf")
		r := runArgs(t, "", args...)
		require.Equal(t, 0, r.status, "%v: stderr %s", tt.args, r.stderr)
		boxes := mediaBoxes(readPDF(t, "out.pdf"))
		if assert.NotEmpty(t, boxes, "%v: media boxes", tt.args) {
			assert.Equal(t, tt.w, boxes[0][1], "%v: media box width", tt.args)
			assert.Equal(t, tt.h, boxes[0][2], "%v: media box height", tt.args)
		}
	}
}

func TestTitleAndMarginsAndOutline(t *testing.T) {
	workdir(t)
	r := runArgs(t, "", "-q", "--title", "Custom Title", "-T", "30mm", "-B", "1in", "-L", "5", "-R", "5", "--no-outline", "a.html", "out.pdf")
	require.Equal(t, 0, r.status, "stderr: %s", r.stderr)
	assert.Contains(t, readPDF(t, "out.pdf"), "/Title (Custom Title)", "title not set")
}

func TestDefaultsAndPerObjectOptions(t *testing.T) {
	workdir(t)
	// --header-left given before the objects applies to both pages;
	// --header-center is given for the second only.
	r := runArgs(t, "", "-q", "--header-left", "LEFTMARK", "a.html", "b.html", "--header-center", "CENTERMARK", "out.pdf")
	require.Equal(t, 0, r.status, "stderr: %s", r.stderr)
	pdf := readPDF(t, "out.pdf")
	assert.Len(t, mediaBoxes(pdf), 2, "pages")
}

func TestCoverTocAndPages(t *testing.T) {
	workdir(t)
	r := runArgs(t, "", "-q", "cover", "a.html", "toc", "--toc-header-text", "Contents", "page", "b.html", "out.pdf")
	require.Equal(t, 0, r.status, "stderr: %s", r.stderr)
	assert.Len(t, mediaBoxes(readPDF(t, "out.pdf")), 3, "pages (cover, toc, page)")
}

func TestFileNamedToc(t *testing.T) {
	dir := workdir(t)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "toc"), []byte(page), 0o644))
	// As an input: "page toc" and "./toc" are files.
	for _, in := range [][]string{{"page", "toc"}, {"." + string(filepath.Separator) + "toc"}} {
		r := runArgs(t, "", append(append([]string{"-q"}, in...), "out.pdf")...)
		require.Equal(t, 0, r.status, "%v: stderr %s", in, r.stderr)
		assert.Len(t, mediaBoxes(readPDF(t, "out.pdf")), 1, "%v: pages", in)
		require.NoError(t, os.Remove("out.pdf"))
	}
	// As the output, the last argument is a file even if it is a keyword.
	r := runArgs(t, "", "-q", "a.html", "cover")
	require.Equal(t, 0, r.status, "stderr: %s", r.stderr)
	readPDF(t, "cover")
}

func TestStdinToStdout(t *testing.T) {
	workdir(t)
	r := runArgs(t, page, "-q", "-", "-")
	require.Equal(t, 0, r.status, "stderr: %s", r.stderr)
	require.True(t, strings.HasPrefix(r.stdout, "%PDF-"), "stdout is not a PDF: %.40q", r.stdout)
	require.Contains(t, r.stdout, "%%EOF", "stdout is not a PDF: %.40q", r.stdout)
	assert.Empty(t, r.stderr, "stderr")
}

func TestStdinToFileAndCover(t *testing.T) {
	workdir(t)
	r := runArgs(t, page, "-q", "cover", "-", "a.html", "out.pdf")
	require.Equal(t, 0, r.status, "stderr: %s", r.stderr)
	assert.Len(t, mediaBoxes(readPDF(t, "out.pdf")), 2, "pages")
}

func TestFileToStdout(t *testing.T) {
	workdir(t)
	r := runArgs(t, "", "-q", "a.html", "-")
	require.Equal(t, 0, r.status, "stdout %.40q, stderr %s", r.stdout, r.stderr)
	require.True(t, strings.HasPrefix(r.stdout, "%PDF-"), "stdout %.40q, stderr %s", r.stdout, r.stderr)
}

func TestLoggerOnStderr(t *testing.T) {
	workdir(t)
	r := runArgs(t, "", "a.html", "out.pdf")
	require.Equal(t, 0, r.status, "stderr: %s", r.stderr)
	assert.Empty(t, r.stdout, "stdout")
	// With stdout as the output, logging must not corrupt the PDF.
	r = runArgs(t, "", "--log-level", "info", "a.html", "-")
	assert.True(t, strings.HasPrefix(r.stdout, "%PDF-"), "stdout is not a PDF: %.40q", r.stdout)
	r = runArgs(t, "", "--log-level", "none", "a.html", "out.pdf")
	assert.Equal(t, 0, r.status, "--log-level none: stderr %q", r.stderr)
	assert.Empty(t, r.stderr, "--log-level none")
}

func TestIgnoredFlagsWarnOnStderr(t *testing.T) {
	workdir(t)
	r := runArgs(t, "", "--log-level", "warn", "--use-xserver", "--javascript-delay", "500", "--run-script", "x()", "a.html", "--enable-plugins", "out.pdf")
	require.Equal(t, 0, r.status, "stderr: %s", r.stderr)
	for _, f := range []string{"--use-xserver", "--javascript-delay", "--run-script", "--enable-plugins"} {
		assert.Contains(t, r.stderr, "Warning: "+f+" is accepted and ignored", "no warning for %s", f)
	}
	readPDF(t, "out.pdf")

	r = runArgs(t, "", "-q", "--use-xserver", "-n", "a.html", "out.pdf")
	assert.Equal(t, 0, r.status, "--quiet should hide warnings: stderr %q", r.stderr)
	assert.Empty(t, r.stderr, "--quiet should hide warnings")
}

func TestUsageErrors(t *testing.T) {
	workdir(t)
	for _, tt := range []struct {
		args []string
		want string
	}{
		{nil, "at least one input"},
		{[]string{"--bogus", "a.html", "out.pdf"}, "unknown option --bogus"},
		{[]string{"a.html", "--zoom"}, "not enough arguments for --zoom"},
		{[]string{"a.html", "out.pdf", "-q"}, "-q ends the command line"},
		{[]string{"-O", "Sideways", "a.html", "out.pdf"}, "invalid argument for -O"},
	} {
		r := runArgs(t, "", tt.args...)
		assert.Equal(t, exitUsageError, r.status, "%v: status", tt.args)
		assert.Contains(t, r.stderr, tt.want, "%v: stderr", tt.args)
		assert.Contains(t, r.stderr, "--help", "%v: stderr", tt.args)
		assert.Empty(t, r.stdout, "%v: stdout", tt.args)
	}
	assert.NoFileExists(t, "out.pdf", "a PDF was written despite the usage errors")
}

func TestConversionErrors(t *testing.T) {
	workdir(t)
	r := runArgs(t, "", "-q", "missing.html", "out.pdf")
	assert.Equal(t, exitError, r.status, "status")
	assert.Contains(t, r.stderr, "missing.html", "stderr does not name the file")
	assert.NotContains(t, r.stderr, "html2pdf: html2pdf:", "stderr repeats the prefix")
	// An invalid value that only the library can check.
	r = runArgs(t, "", "-q", "-s", "Gigantic", "a.html", "out.pdf")
	assert.Equal(t, exitUsageError, r.status, "bad page size: stderr %s", r.stderr)
	assert.Equal(t, "html2pdf: invalid option PageSize: unknown page size \"Gigantic\"\n"+
		"Try 'html2pdf --help' for more information.\n", r.stderr, "bad page size")
	// An unwritable output.
	r = runArgs(t, "", "-q", "a.html", filepath.Join("no", "such", "dir", "out.pdf"))
	assert.Equal(t, exitError, r.status, "bad output")
}

func TestHelpVersionAndDump(t *testing.T) {
	for _, flag := range []string{"--help", "-h", "-H", "--extended-help"} {
		r := runArgs(t, "", flag)
		assert.Equal(t, 0, r.status, "%s: stdout %.80q", flag, r.stdout)
		assert.Contains(t, r.stdout, "--margin-top", "%s", flag)
		assert.Contains(t, r.stdout, "html2pdf Extensions", "%s", flag)
	}
	for _, flag := range []string{"--version", "-V"} {
		r := runArgs(t, "", flag)
		assert.Equal(t, 0, r.status, "%s: stdout %q", flag, r.stdout)
		assert.True(t, strings.HasPrefix(r.stdout, "html2pdf "), "%s: stdout %q", flag, r.stdout)
	}
	r := runArgs(t, "", "--dump-default-toc-xsl")
	assert.Equal(t, 1, r.status, "--dump-default-toc-xsl: stderr %.80q", r.stderr)
	assert.Empty(t, r.stdout, "--dump-default-toc-xsl: stdout")
	assert.Contains(t, r.stderr, "not supported", "--dump-default-toc-xsl")
	for _, flag := range []string{"--license", "--readme", "--manpage", "--htmldoc"} {
		r = runArgs(t, "", flag)
		assert.Equal(t, 0, r.status, "%s: stdout %q", flag, r.stdout)
		assert.NotEmpty(t, r.stdout, "%s: stdout", flag)
	}
}

func TestReadArgsFromStdin(t *testing.T) {
	workdir(t)
	lines := strings.Join([]string{
		`a.html "one.pdf"`,
		``,
		`-s A5 'b.html' 'two three.pdf'`,
		`cover a.html toc b.html three.pdf`,
	}, "\n")
	r := runArgs(t, lines, "-q", "--read-args-from-stdin")
	require.Equal(t, 0, r.status, "stderr: %s", r.stderr)
	readPDF(t, "one.pdf")
	b := mediaBoxes(readPDF(t, "two three.pdf"))
	if assert.Len(t, b, 1, "per-line option lost: %v", b) {
		assert.Equal(t, "419.528", b[0][1], "per-line option lost")
	}
	assert.Len(t, mediaBoxes(readPDF(t, "three.pdf")), 3, "pages")
}

func TestReadArgsFromStdinCombinesWithCommandLine(t *testing.T) {
	workdir(t)
	// Arguments of the real command line come first on every line.
	r := runArgs(t, "out.pdf\n", "-q", "--read-args-from-stdin", "-s", "A5", "a.html")
	require.Equal(t, 0, r.status, "stderr: %s", r.stderr)
	b := mediaBoxes(readPDF(t, "out.pdf"))
	if assert.Len(t, b, 1, "media boxes %v", b) {
		assert.Equal(t, "419.528", b[0][1], "media box width")
	}
}

func TestReadArgsFromStdinErrors(t *testing.T) {
	workdir(t)
	for _, tt := range []struct{ lines, want string }{
		{"--bogus a.html x.pdf\na.html after.pdf\n", "unknown option --bogus"},
		{"missing.html y.pdf\na.html after.pdf\n", "missing.html"},
		{"--help\na.html after.pdf\n", "--help cannot be used"},
	} {
		r := runArgs(t, tt.lines, "-q", "--read-args-from-stdin")
		assert.Equal(t, exitError, r.status, "%q", tt.lines)
		assert.Contains(t, r.stderr, tt.want, "%q", tt.lines)
		// As in wkhtmltopdf, a failing line ends the run.
		assert.NoFileExists(t, "after.pdf", "%q", tt.lines)
	}
}

func TestExtensionFlags(t *testing.T) {
	workdir(t)
	r := runArgs(t, "", "-q", "--timeout", "5s", "--block-private-networks", "--max-resource-size", "1048576", "a.html", "out.pdf")
	require.Equal(t, 0, r.status, "stderr: %s", r.stderr)
	readPDF(t, "out.pdf")
	// A document larger than --max-resource-size is refused.
	r = runArgs(t, "", "-q", "--max-resource-size", "10", "a.html", "out2.pdf")
	assert.Equal(t, exitError, r.status, "stderr: %s", r.stderr)
}

func TestCacheSizeFlag(t *testing.T) {
	dir := workdir(t)
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, image.NewGray(image.Rect(0, 0, 2, 2))))
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(buf.Bytes())
	}))
	defer srv.Close()
	html := `<img src="` + srv.URL + `/logo.png">`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "c.html"), []byte(html), 0o644))
	lines := "c.html one.pdf\nc.html two.pdf\nc.html three.pdf\n"
	for _, tc := range []struct {
		args []string
		want int32
	}{
		{[]string{"-q", "--read-args-from-stdin"}, 3},
		{[]string{"-q", "--cache-size", "1048576", "--read-args-from-stdin"}, 1},
	} {
		hits.Store(0)
		r := runArgs(t, lines, tc.args...)
		require.Equal(t, 0, r.status, "%v: stderr %s", tc.args, r.stderr)
		assert.Equal(t, tc.want, hits.Load(), "%v: image requests", tc.args)
		pdf := readPDF(t, "three.pdf")
		assert.Contains(t, pdf, "/Subtype /Image", "%v: no image in the output", tc.args)
	}
}

func TestEncryptionAndCompactFlags(t *testing.T) {
	workdir(t)
	r := runArgs(t, "", "-q", "--user-password", "secret", "--owner-password", "boss", "--permissions", "print, copy",
		"--encryption", "aes-128", "a.html", "enc.pdf")
	require.Equal(t, 0, r.status, "stderr: %s", r.stderr)
	pdf := readPDF(t, "enc.pdf")
	for _, want := range []string{"%PDF-1.6", "/Filter /Standard /V 4 /R 4", "/CFM /AESV2", "/P -3884 ", "/Encrypt "} {
		assert.Contains(t, pdf, want, "encrypted output lacks %q", want)
	}
	assert.NotContains(t, pdf, "/Title (Doc)", "the title is not encrypted")

	r = runArgs(t, "", "-q", "--user-password", "secret", "a.html", "enc256.pdf")
	require.Equal(t, 0, r.status, "stderr: %s", r.stderr)
	pdf = readPDF(t, "enc256.pdf")
	assert.Contains(t, pdf, "%PDF-1.7", "--user-password alone should give AES-256 with every permission")
	assert.Contains(t, pdf, "/V 5 /R 6", "--user-password alone should give AES-256 with every permission")
	assert.Contains(t, pdf, "/P -4 ", "--user-password alone should give AES-256 with every permission")

	r = runArgs(t, "", "-q", "--compact-pdf", "a.html", "compact.pdf")
	require.Equal(t, 0, r.status, "stderr: %s", r.stderr)
	pdf = readPDF(t, "compact.pdf")
	assert.True(t, strings.HasPrefix(pdf, "%PDF-1.5"), "--compact-pdf should write a PDF 1.5 cross-reference stream")
	assert.NotContains(t, pdf, "\nxref\n", "--compact-pdf should write a PDF 1.5 cross-reference stream")

	for _, bad := range [][]string{{"--permissions", "print,fly"}, {"--encryption", "rc4"}} {
		r = runArgs(t, "", append(append([]string{"-q"}, bad...), "a.html", "bad.pdf")...)
		assert.Equal(t, exitUsageError, r.status, "%v: status", bad)
	}
}

func TestTaggedPDFFlag(t *testing.T) {
	workdir(t)
	r := runArgs(t, "", "-q", "--tagged-pdf", "a.html", "tagged.pdf")
	require.Equal(t, 0, r.status, "stderr: %s", r.stderr)
	r = runArgs(t, "", "-q", "a.html", "plain.pdf")
	require.Equal(t, 0, r.status, "stderr: %s", r.stderr)
	s := readPDF(t, "tagged.pdf")
	assert.Contains(t, s, "/StructTreeRoot", "--tagged-pdf did not produce a tagged PDF")
	assert.Contains(t, s, "/MarkInfo << /Marked true >>", "--tagged-pdf did not produce a tagged PDF")
	s = readPDF(t, "plain.pdf")
	assert.NotContains(t, s, "/StructTreeRoot", "output is tagged without --tagged-pdf")
}

// TestCanceledLeavesNoFile checks that a conversion stopped by a signal
// while the PDF is being written, which cancels run's context, leaves
// neither the output nor its temporary file.
func TestCanceledLeavesNoFile(t *testing.T) {
	dir := workdir(t)
	big := "<p>" + strings.Repeat("Lorem ipsum dolor sit amet. ", 40) + "</p>"
	require.NoError(t, os.WriteFile("big.html", []byte(strings.Repeat(big, 300)), 0o644))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	sawTmp := make(chan bool, 1)
	stderr := &hookWriter{on: "Printing pages (3/3)", hook: func() {
		go func() {
			// Cancel as soon as the temporary file exists.
			deadline := time.Now().Add(5 * time.Second)
			for time.Now().Before(deadline) {
				if m, _ := filepath.Glob(filepath.Join(dir, ".out.pdf.*.tmp")); len(m) > 0 {
					cancel()
					sawTmp <- true
					return
				}
			}
			sawTmp <- false
		}()
	}}
	status := run(ctx, []string{"--no-pdf-compression", "big.html", "out.pdf"}, strings.NewReader(""), io.Discard, stderr)
	select {
	case saw := <-sawTmp:
		require.True(t, saw, "no temporary file was seen")
	case <-time.After(10 * time.Second):
		t.Fatalf("no %q on stderr: %s", stderr.on, stderr.String())
	}
	assert.Equal(t, exitError, status, "stderr: %s", stderr.String())
	assert.Contains(t, stderr.String(), "conversion stopped: context canceled", "stderr")
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	assert.ElementsMatch(t, []string{"a.html", "b.html", "big.html"}, names, "files left in the directory")
}

// hookWriter collects what is written to it and calls hook, once, when on
// is written.
type hookWriter struct {
	buf  bytes.Buffer
	on   string
	hook func()
	done bool
}

func (w *hookWriter) Write(p []byte) (int, error) {
	if !w.done && bytes.Contains(p, []byte(w.on)) {
		w.done = true
		w.hook()
	}
	return w.buf.Write(p) //nolint:wrapcheck // a bytes.Buffer fails only by panicking
}

func (w *hookWriter) String() string { return w.buf.String() }

// TestLibraryOnlyOptions checks that the flags of options wkhtmltopdf does
// not have reach the PDF.
func TestLibraryOnlyOptions(t *testing.T) {
	workdir(t)
	r := runArgs(t, "", "-q", "--author", "A. Author", "--subject", "Subj", "--keywords", "k1, k2", "--creator", "Maker",
		"--lang", "en-GB", "--xmp-metadata", "--css-page-rules", "--date-format", "2006", "--time-format", "15h",
		"--max-pages", "5", "--max-total-resource-size", "1000000", "a.html", "--layout-media-queries", "out.pdf")
	require.Equal(t, 0, r.status, "stderr: %s", r.stderr)
	pdf := readPDF(t, "out.pdf")
	for _, want := range []string{"/Author (A. Author)", "/Subject (Subj)", "/Keywords (k1, k2)", "/Creator (Maker)", "/Lang (en-GB)", "/Metadata"} {
		assert.Contains(t, pdf, want, "PDF lacks %s", want)
	}

	r = runArgs(t, "", "-q", "--max-pages", "1", "--copies", "2", "a.html", "out.pdf")
	assert.Equal(t, exitError, r.status, "--max-pages 1 with two copies: stderr %s", r.stderr)
	assert.Contains(t, r.stderr, "limit", "stderr")
}

// Exit statuses follow wkhtmltopdf: 1 for a usage error, 2 when a document's
// server answers 404 and 3 when it answers 401, even when the load error is
// ignored, and 1 for any other HTTP error.
func TestExitStatuses(t *testing.T) {
	workdir(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/missing":
			http.NotFound(w, r)
		case "/private":
			w.WriteHeader(http.StatusUnauthorized)
		case "/broken":
			w.WriteHeader(http.StatusInternalServerError)
		default:
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(page))
		}
	}))
	defer srv.Close()
	for _, tt := range []struct {
		args []string
		want int
	}{
		{[]string{"--bogus", "a.html", "out.pdf"}, 1},
		{[]string{srv.URL + "/missing", "out.pdf"}, 2},
		{[]string{srv.URL + "/private", "out.pdf"}, 3},
		{[]string{srv.URL + "/broken", "out.pdf"}, 1},
		{[]string{"--load-error-handling", "ignore", srv.URL + "/missing", "out.pdf"}, 2},
		{[]string{"-q", "--load-error-handling", "skip", srv.URL + "/missing", "a.html", "out.pdf"}, 2},
		{[]string{srv.URL + "/ok", "out.pdf"}, 0},
	} {
		r := runArgs(t, "", tt.args...)
		assert.Equal(t, tt.want, r.status, "%v: stderr %s", tt.args, r.stderr)
	}
	r := runArgs(t, "", srv.URL+"/missing", "out.pdf")
	assert.Contains(t, r.stderr, "Exit with code 2 due to http error: 404 Not Found")
}

// An input of "-" in --read-args-from-stdin is a usage error: stdin holds
// the arguments.
func TestReadArgsFromStdinRejectsDash(t *testing.T) {
	workdir(t)
	r := runArgs(t, "a.html a.pdf\n- dash.pdf\nb.html b.pdf\n", "-q", "--read-args-from-stdin")
	assert.Equal(t, exitUsageError, r.status)
	assert.Contains(t, r.stderr, "- cannot be used as an input with --read-args-from-stdin")
	readPDF(t, "a.pdf")
	assert.NoFileExists(t, "dash.pdf")
	assert.NoFileExists(t, "b.pdf")
}

// Canceling the context, as a signal does, stops a wait on stdin.
func TestCancelStopsStdinReads(t *testing.T) {
	workdir(t)
	for _, args := range [][]string{{"-q", "-", "out.pdf"}, {"-q", "--read-args-from-stdin"}} {
		pr, pw := io.Pipe()
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan int, 1)
		go func() {
			var out, errb bytes.Buffer
			done <- run(ctx, args, pr, &out, &errb)
		}()
		time.Sleep(50 * time.Millisecond)
		cancel()
		select {
		case status := <-done:
			assert.Equal(t, exitError, status, "%v", args)
		case <-time.After(5 * time.Second):
			t.Errorf("%v: still waiting on stdin after the cancel", args)
		}
		require.NoError(t, pw.Close())
	}
}
