package html2pdf

import (
	"bytes"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fontServer serves fonts by path after delay, counting requests.
func fontServer(t testing.TB, delay time.Duration, fonts map[string][]byte) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		time.Sleep(delay)
		data, ok := fonts[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "font/woff2")
		_, _ = w.Write(data)
	}))
	t.Cleanup(s.Close)
	return s, &hits
}

func richWOFF2(t testing.TB) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("internal", "font", "testdata", "rich.woff2"))
	require.NoError(t, err)
	return data
}

// fontPage declares one @font-face per family, with the given source, and
// uses each family for a paragraph.
func fontPage(srcs map[string]string) string {
	var b strings.Builder
	b.WriteString("<style>")
	fams := slices.Sorted(maps.Keys(srcs))
	for _, fam := range fams {
		fmt.Fprintf(&b, `@font-face { font-family: %q; src: url(%s) format("woff2") }`, fam, srcs[fam])
	}
	b.WriteString("</style>")
	// The family alone: with a next family, the letters of the name, which
	// the test font lacks, would come from it.
	for _, fam := range fams {
		fmt.Fprintf(&b, `<p style="font-family: '%s'">ABC %s</p>`, fam, fam)
	}
	return b.String()
}

func TestCacheFonts(t *testing.T) {
	woff2 := richWOFF2(t)
	s, hits := fontServer(t, 0, map[string][]byte{"/a.woff2": woff2, "/b.woff2": woff2})
	// The same bytes under two URLs and two family names.
	page := fontPage(map[string]string{"Web A": s.URL + "/a.woff2", "Web B": s.URL + "/b.woff2"})
	want := mustConvert(t, page)
	require.Equal(t, int32(2), hits.Load(), "uncached font requests")

	cache := NewCache(1 << 20)
	for i := range 3 {
		got := mustConvert(t, page, ResourceCache(cache))
		require.True(t, bytes.Equal(got, want), "conversion %d with the cache differs from the uncached one", i)
	}
	assert.Equal(t, int32(4), hits.Load(), "font requests in all, want 2 uncached, then 2 for the cache")
	// Both URLs hold the same bytes: decoded once, then found 5 times.
	st := cache.Stats()
	assert.Equal(t, int64(1), st.FontDecodes, "font decodes")
	assert.Equal(t, int64(5), st.FontHits, "font hits")
	assert.Equal(t, 3, st.Entries, "entries")

	// Each document applies its own family names to the shared faces.
	for _, fam := range []string{"Web A", "Web B"} {
		d := New(ResourceCache(cache))
		d.AddHTML(page)
		it := textItem(t, render(t, d).objs[0], "ABC "+fam)
		if assert.NotNil(t, it.Face, "%s face", fam) {
			assert.Equal(t, fam, it.Face.Family(), "%s drawn with another family", fam)
		}
	}
	d := New(ResourceCache(cache))
	d.AddHTML(fontPage(map[string]string{"Other": s.URL + "/a.woff2"}))
	it := textItem(t, render(t, d).objs[0], "ABC Other")
	if assert.NotNil(t, it.Face, "Other face") {
		assert.Equal(t, "Other", it.Face.Family(), "Other drawn with another family")
	}

	// Fetch-only: the bytes are cached, the fonts decoded every time.
	fetchOnly := NewCache(1<<20, CacheOnly(CacheFonts))
	for range 2 {
		got := mustConvert(t, page, ResourceCache(fetchOnly))
		require.True(t, bytes.Equal(got, want), "fetch-only cache output differs")
	}
	st = fetchOnly.Stats()
	assert.Zero(t, st.FontDecodes, "fetch-only font decodes")
	assert.Equal(t, 2, st.Entries, "fetch-only entries")
	assert.Equal(t, int64(2), st.Hits, "fetch-only hits")

	// Decoded fonts count against the size limit: a cache too small for
	// the decoded font keeps only the font files.
	small := NewCache(int64(len(woff2))*2 + 2*cacheEntryOverhead + 200)
	mustConvert(t, page, ResourceCache(small))
	st = small.Stats()
	assert.Equal(t, 2, st.Entries, "small cache entries")
	assert.LessOrEqual(t, st.Bytes, int64(len(woff2))*2+2*cacheEntryOverhead+200, "small cache bytes")
}

func TestPreloadFont(t *testing.T) {
	woff2 := richWOFF2(t)
	s, hits := fontServer(t, 0, map[string][]byte{"/a.woff2": woff2, "/b.woff2": woff2})
	page := fontPage(map[string]string{"Web A": s.URL + "/a.woff2", "Web B": s.URL + "/b.woff2#frag"})
	want := mustConvert(t, page)
	hits.Store(0)
	preload := []Option{PreloadFont(s.URL+"/a.woff2#x", woff2), PreloadFont(s.URL+"/b.woff2", woff2)}
	got := mustConvert(t, page, preload...)
	assert.True(t, bytes.Equal(got, want), "preloaded fonts give a different PDF")
	cache := NewCache(1 << 20)
	for range 2 {
		got := mustConvert(t, page, slices.Concat(preload, []Option{ResourceCache(cache)})...)
		assert.True(t, bytes.Equal(got, want), "preloaded fonts with a cache give a different PDF")
	}
	assert.Zero(t, hits.Load(), "requests for preloaded fonts")
	st := cache.Stats()
	assert.Equal(t, int64(1), st.FontDecodes, "font decodes")
	assert.Equal(t, int64(3), st.FontHits, "font hits")
	assert.Zero(t, st.Misses, "fetches")
	// A page option: it applies to the object it is given to.
	pd := []PageOption{PreloadFont(s.URL+"/a.woff2", woff2), PreloadFont(s.URL+"/b.woff2", woff2)}
	d := New()
	d.AddHTML(page, pd...)
	d.AddHTML(page)
	_, err := d.Bytes()
	require.NoError(t, err)
	assert.Equal(t, int32(2), hits.Load(), "requests, want 2 for the second object")
}

func TestCacheFontsConcurrent(t *testing.T) {
	woff2 := richWOFF2(t)
	s, hits := fontServer(t, 20*time.Millisecond, map[string][]byte{"/a.woff2": woff2, "/b.woff2": woff2, "/c.woff2": woff2})
	page := fontPage(map[string]string{"A": s.URL + "/a.woff2", "B": s.URL + "/b.woff2", "C": s.URL + "/c.woff2"})
	want := mustConvert(t, page)
	hits.Store(0)
	cache := NewCache(1 << 20)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			got, err := convertCached(page, ResourceCache(cache))
			assert.NoError(t, err, "concurrent conversion")
			assert.True(t, bytes.Equal(got, want), "concurrent conversion output differs")
		})
	}
	wg.Wait()
	assert.Equal(t, int32(3), hits.Load(), "font requests from 8 concurrent conversions")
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
		for range b.N {
			d := New(append([]Option{Now(cacheNow), Quiet(true)}, opts...)...)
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
