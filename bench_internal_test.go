package html2pdf

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// BenchmarkCacheImages converts an invoice-like document (a logo and eight
// icons, plus a large photo in the "photo" case) whose images come from a
// server that takes 5ms per response, with and without a shared Cache.
func BenchmarkCacheImages(b *testing.B) {
	delay := 5 * time.Millisecond
	big, small := testPNG(b, 1200, 800), testPNG(b, 64, 64)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(delay)
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "max-age=3600")
		if r.URL.Path == "/photo.png" {
			_, _ = w.Write(big)
			return
		}
		_, _ = w.Write(small)
	}))
	defer s.Close()
	var page strings.Builder
	page.WriteString(`<style>body{font:11px Helvetica} img.icon{width:12px}</style><p><img src="` + s.URL + `/logo.png" style="width:120px"></p>`)
	for i := range 8 {
		fmt.Fprintf(&page, `<p><img class=icon src="%s/icon%d.png"> line item %d</p>`, s.URL, i, i)
	}
	icons := page.String()
	photo := icons + `<p><img src="` + s.URL + `/photo.png" style="width:300px"></p>`
	run := func(b *testing.B, html string, opts ...Option) {
		b.ReportAllocs()
		for b.Loop() {
			d := New(append([]Option{Now(cacheNow)}, opts...)...)
			d.AddHTML(html)
			_, err := d.Bytes()
			require.NoError(b, err)
		}
	}
	for _, doc := range []struct{ name, html string }{{"icons", icons}, {"photo", photo}} {
		b.Run(doc.name+"/uncached", func(b *testing.B) { run(b, doc.html) })
		b.Run(doc.name+"/cached", func(b *testing.B) { run(b, doc.html, ResourceCache(NewCache(64<<20))) })
	}
}
