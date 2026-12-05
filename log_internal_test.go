package html2pdf

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// textLogger returns a logger that writes the records at level and above to
// w as text, without their time, so that two conversions' logs compare equal.
func textLogger(w io.Writer, level slog.Level) *slog.Logger {
	return slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: level, ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
		if a.Key == slog.TimeKey {
			return slog.Attr{}
		}
		return a
	}}))
}

// recorder is a slog.Handler that keeps the records it handles.
type recorder struct {
	mu      sync.Mutex
	records []slog.Record
}

func (h *recorder) Enabled(context.Context, slog.Level) bool { return true }

func (h *recorder) Handle(_ context.Context, r slog.Record) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.records = append(h.records, r)
	return nil
}

func (h *recorder) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *recorder) WithGroup(string) slog.Handler      { return h }

// attrs returns the value of attribute key in every record with message msg.
func (h *recorder) attrs(msg, key string) []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	var vs []string
	for i := range h.records {
		if r := &h.records[i]; r.Message == msg {
			r.Attrs(func(a slog.Attr) bool {
				if a.Key == key {
					vs = append(vs, a.Value.String())
				}
				return true
			})
		}
	}
	return vs
}

// find returns the attributes of the first record with message msg.
func (h *recorder) find(msg string) (slog.Level, map[string]string, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for i := range h.records {
		if r := &h.records[i]; r.Message == msg {
			attrs := map[string]string{}
			r.Attrs(func(a slog.Attr) bool {
				attrs[a.Key] = a.Value.String()
				return true
			})
			return r.Level, attrs, true
		}
	}
	return 0, nil, false
}

// A resource that fails to load is logged at warning level with its URL and
// error as attributes; progress is logged at info level.
func TestLogger(t *testing.T) {
	dir := t.TempDir()
	page := filepath.Join(dir, "page.html")
	require.NoError(t, os.WriteFile(page, []byte(`<link rel="stylesheet" href="missing.css"><p>x</p>`), 0o600))
	var h recorder
	d := New(Logger(slog.New(&h)), EnableLocalFileAccess(true))
	d.AddPage(page)
	render(t, d)

	level, attrs, ok := h.find("failed to load style sheet")
	require.True(t, ok, "no warning")
	assert.Equal(t, slog.LevelWarn, level)
	assert.Equal(t, fileURL(filepath.Join(dir, "missing.css")), attrs[logURL])
	assert.Contains(t, attrs[logError], "no such file")
	level, _, ok = h.find("Loading pages (1/3)")
	require.True(t, ok, "no progress")
	assert.Equal(t, slog.LevelInfo, level)
}

// Logged URLs leave out the user name and password; the query stays.
func TestLoggedURLsHideCredentials(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/doc" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<link rel="stylesheet" href="missing.css"><p>x</p>`))
	}))
	defer srv.Close()
	u, err := url.Parse(srv.URL + "/doc?token=abc")
	require.NoError(t, err)
	u.User = url.UserPassword("alice", "s3cr3t")
	var h recorder
	d := New(Logger(slog.New(&h)))
	d.AddPage(u.String())
	render(t, d)

	_, attrs, ok := h.find("loading document")
	require.True(t, ok, "no progress")
	assert.Equal(t, srv.URL+"/doc?token=abc", attrs[logURL])
	_, attrs, ok = h.find("failed to load style sheet")
	require.True(t, ok, "no warning")
	assert.Equal(t, srv.URL+"/missing.css", attrs[logURL])
}

// Problems inside SVG images reach the log through svg.Options.Warn.
func TestSVGWarnings(t *testing.T) {
	var h recorder
	d := New(Logger(slog.New(&h)))
	d.AddHTML(`<svg width="10" height="10"><image href="data:image/png;base64,!!!" width="5" height="5"/></svg>`)
	render(t, d)
	level, attrs, ok := h.find("failed to load SVG image")
	require.True(t, ok, "no warning")
	assert.Equal(t, slog.LevelWarn, level)
	assert.Equal(t, "data:image/png;base64,!!!", attrs[logURL])
}

// An HTML footer's style sheets load once, not once per page.
func TestFooterStylesLoadOnce(t *testing.T) {
	dir := t.TempDir()
	footer := filepath.Join(dir, "footer.html")
	require.NoError(t, os.WriteFile(footer, []byte(`<link rel="stylesheet" href="missing.css"><p class="page"></p>`), 0o600))
	var h recorder
	d := New(Logger(slog.New(&h)))
	d.AddHTML(`<p style="page-break-after:always">1</p><p style="page-break-after:always">2</p><p>3</p>`,
		FooterHTML(footer), EnableLocalFileAccess(true))
	r := render(t, d)
	assert.Equal(t, 3, r.objs[0].pages)
	n := 0
	for _, rec := range h.records {
		if rec.Message == "failed to load style sheet" {
			n++
		}
	}
	assert.Equal(t, 1, n, "warnings")
}

// An image that does not decode is logged with the decoder's error alone,
// without internal/pdf's "pdf: image: " prefix.
func TestUndecodableImageWarning(t *testing.T) {
	var h recorder
	d := New(Logger(slog.New(&h)))
	d.AddHTML(`<img src="data:image/png;base64,bm90IGFuIGltYWdl">`)
	render(t, d)

	_, attrs, ok := h.find("failed to load resource")
	require.True(t, ok, "no warning")
	assert.Equal(t, "image: unknown format", attrs[logError])
}

// The screen layout of a table looks images up too: they warn as often as
// they appear, not once per layout.
func TestImageInTableWarnsOnce(t *testing.T) {
	const img = `<img src="data:image/png;base64,bm90IGFuIGltYWdl">`
	for doc, want := range map[string]int{
		"<table><tr><td>" + img + "</td></tr></table>":       1,
		"<table><tr><td>" + img + img + "</td></tr></table>": 2,
	} {
		var h recorder
		d := New(Logger(slog.New(&h)))
		d.AddHTML(doc)
		render(t, d)
		n := 0
		for _, rec := range h.records {
			if rec.Message == "failed to load resource" {
				n++
			}
		}
		assert.Equal(t, want, n, doc)
	}
}

// The screen layout of a table registers inline SVG too, but each element
// is parsed, charged and warned about once.
func TestInlineSVGInTableWarnsOnce(t *testing.T) {
	var h recorder
	d := New(Logger(slog.New(&h)))
	d.AddHTML(`<table><tr><td><svg width="10" height="10"><image href="data:image/png;base64,!!!" width="5" height="5"/></svg></td></tr></table>`)
	render(t, d)
	n := 0
	for _, rec := range h.records {
		if rec.Message == "failed to load SVG image" {
			n++
		}
	}
	assert.Equal(t, 1, n, "warnings")
}
