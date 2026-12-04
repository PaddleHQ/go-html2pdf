package html2pdf

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/datauri"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// data: URLs decode as internal/datauri does for SVG images: a malformed
// percent escape is kept as written instead of failing the load.
func TestDataURL(t *testing.T) {
	l, err := newLoader(t.Context(), &pageOptions{}, nil)
	require.NoError(t, err)
	for _, c := range []struct{ url, ctype, data string }{
		{"data:text/plain,a%20b", "text/plain", "a b"},
		{"DATA:text/plain,100%", "text/plain", "100%"},
		{"data:image/png;base64,aGk", "image/png", "hi"},
		{"data:,x#frag", "", "x#frag"},
	} {
		r := l.fetch(c.url, false)
		require.NoError(t, r.err, c.url)
		assert.Equal(t, c.ctype, r.contentType, c.url)
		assert.Equal(t, c.data, string(r.data), c.url)
	}
	assert.ErrorIs(t, l.fetch("data:text/plain", false).err, datauri.ErrNoComma)
}

// An HTTP error status is an *HTTPError carrying the code and the URL that
// answered.
func TestHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/moved" {
			http.Redirect(w, r, "/gone", http.StatusFound)
			return
		}
		http.Error(w, "no", http.StatusNotFound)
	}))
	defer srv.Close()
	l, err := newLoader(t.Context(), &pageOptions{}, nil)
	require.NoError(t, err)
	r := l.fetch(srv.URL+"/moved", true)
	var he *HTTPError
	require.ErrorAs(t, r.err, &he)
	assert.Equal(t, &HTTPError{StatusCode: http.StatusNotFound, URL: srv.URL + "/gone"}, he)
	assert.EqualError(t, r.err, "HTTP status 404 Not Found")
}
