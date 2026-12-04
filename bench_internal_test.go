package html2pdf

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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

// BenchmarkCacheFonts renders a document with six WOFF2 @font-face faces
// served with 5ms of latency, as a font CDN would: without a cache, with a
// cache of the fetched bytes only, with decoded fonts cached too, and with
// the fonts preloaded. The faces are the committed fixture unless
// $HTML2PDF_BENCH_FONTS lists WOFF2 files (separated by the OS path list
// separator) to use instead, such as six real web fonts.
func BenchmarkCacheFonts(b *testing.B) {
	var fonts [][]byte
	for _, p := range filepath.SplitList(os.Getenv("HTML2PDF_BENCH_FONTS")) {
		if p == "" {
			continue
		}
		data, err := os.ReadFile(p)
		require.NoError(b, err)
		fonts = append(fonts, data)
	}
	if len(fonts) == 0 {
		fonts = [][]byte{richWOFF2(b)}
	}
	files := map[string][]byte{}
	srcs := map[string]string{}
	var preload []Option
	s, _ := fontServer(b, 5*time.Millisecond, files)
	for i := range 6 {
		path := fmt.Sprintf("/f%d.woff2", i)
		files[path] = fonts[i%len(fonts)]
		srcs[fmt.Sprintf("Face %d", i)] = s.URL + path
		preload = append(preload, PreloadFont(s.URL+path, files[path]))
	}
	page := fontPage(srcs)
	run := func(b *testing.B, opts ...Option) {
		b.ReportAllocs()
		for b.Loop() {
			d := New(append([]Option{Now(cacheNow)}, opts...)...)
			d.AddHTML(page)
			_, err := d.Bytes()
			require.NoError(b, err)
		}
	}
	b.Run("no-cache", func(b *testing.B) { run(b) })
	b.Run("cache-fetch-only", func(b *testing.B) {
		run(b, ResourceCache(NewCache(64<<20, CacheOnly(CacheFonts|CacheStyleSheets|CacheImages))))
	})
	b.Run("cache-decoded", func(b *testing.B) { run(b, ResourceCache(NewCache(64<<20))) })
	b.Run("preloaded", func(b *testing.B) { run(b, preload...) })
	b.Run("preloaded-cache-decoded", func(b *testing.B) {
		run(b, append(preload, ResourceCache(NewCache(64<<20)))...)
	})
}
