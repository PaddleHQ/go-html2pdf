package html2pdf

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

// A 304 stores the entry again; its size must not grow with each one.
func TestCacheRevalidationKeepsSize(t *testing.T) {
	s := newImageServer(t)
	s.header = func(_ string, h http.Header) {
		h.Set("Cache-Control", "no-cache")
		h.Set("ETag", `"v1"`)
	}
	cache := NewCache(1 << 20)
	page := `<img src="` + s.URL + `/etag.png">`
	mustConvert(t, page, ResourceCache(cache))
	first := cache.Stats()
	for range 5 {
		mustConvert(t, page, ResourceCache(cache))
	}
	last := cache.Stats()
	assert.Equal(t, 6, s.count("/etag.png"), "requests")
	assert.Equal(t, first.Entries, last.Entries, "entries")
	assert.Equal(t, first.Bytes, last.Bytes, "bytes")
}
