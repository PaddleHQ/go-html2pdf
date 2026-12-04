package html2pdf

import (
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
