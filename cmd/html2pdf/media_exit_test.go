package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
)

// Only document loads map to 2 and 3: an image's HTTP error aborts with 1,
// as wkhtmltopdf's network error does.
func TestMediaHTTPErrorExitsOne(t *testing.T) {
	workdir(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/missing.png":
			http.NotFound(w, r)
		case "/private.png":
			w.WriteHeader(http.StatusUnauthorized)
		default:
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<p><img src="` + r.URL.Query().Get("img") + `"></p>`))
		}
	}))
	defer srv.Close()
	for _, img := range []string{"/missing.png", "/private.png"} {
		r := runArgs(t, "", "-q", "--load-media-error-handling", "abort", srv.URL+"/page?img="+img, "out.pdf")
		assert.Equal(t, exitError, r.status, "%s: stderr %s", img, r.stderr)
		assert.NotContains(t, r.stderr, "due to http error", img)
	}
}
