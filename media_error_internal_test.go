package html2pdf

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/svg"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A failed image aborts with LoadAbort, but its HTTP status is not the
// document's, so it is not reachable as an *HTTPError.
func TestMediaAbortHidesHTTPStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/doc" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<p>x<img src="missing.png"></p>`))
	}))
	defer srv.Close()
	d := New()
	d.AddPage(srv.URL+"/doc", LoadMediaErrorHandling(LoadAbort))
	_, err := d.render(t.Context())
	require.Error(t, err)
	assert.ErrorContains(t, err, "404")
	var he *HTTPError
	assert.NotErrorAs(t, err, &he)
}

// Measuring an undecodable image twice leaves the cached fetch untouched.
func TestImageSizeKeepsCachedResult(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("not a png"))
	}))
	defer srv.Close()
	ld, err := newLoader(t.Context(), &globalOptions{}, &pageOptions{}, nil)
	require.NoError(t, err)
	r := &run{ctx: t.Context(), log: slog.New(slog.DiscardHandler), svgs: map[string]*svg.Image{}}
	size := r.imageSize(ld, &pageOptions{})
	for range 2 {
		_, _, ok := size(srv.URL + "/bad.png")
		assert.False(t, ok)
	}
	assert.NoError(t, ld.fetch(srv.URL+"/bad.png", false).err, "the fetch itself succeeded")
}
