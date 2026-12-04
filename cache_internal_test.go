package html2pdf

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var cacheNow = time.Date(2024, 5, 6, 7, 8, 9, 0, time.UTC)

// imageServer serves PNG images under any path ending in .png and counts
// the requests made for each path. header, when set, adds response headers
// per path; status, when set, overrides the status per path.
type imageServer struct {
	*httptest.Server
	png []byte

	mu     sync.Mutex
	hits   map[string]int
	header func(path string, h http.Header)
	before func(r *http.Request) // called before responding, outside mu
	last   *http.Request
}

func testPNG(t testing.TB, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, color.RGBA{uint8(x * 7), uint8(y * 13), uint8(x ^ y), 0xFF})
		}
	}
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, img))
	return buf.Bytes()
}

func newImageServer(t testing.TB) *imageServer {
	t.Helper()
	s := &imageServer{png: testPNG(t, 8, 6), hits: map[string]int{}}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.hits[r.URL.Path]++
		s.last = r
		header, before := s.header, s.before
		s.mu.Unlock()
		if before != nil {
			before(r)
		}
		if header != nil {
			header(r.URL.Path, w.Header())
		}
		switch {
		case r.URL.Path == "/redirect.png":
			http.Redirect(w, r, "/img.png", http.StatusFound)
		case strings.HasPrefix(r.URL.Path, "/missing"):
			http.NotFound(w, r)
		case strings.HasSuffix(r.URL.Path, ".css"):
			w.Header().Set("Content-Type", "text/css")
			_, _ = fmt.Fprint(w, "p { color: red }")
		case strings.HasSuffix(r.URL.Path, ".png"):
			if etag := w.Header().Get("ETag"); etag != "" && r.Header.Get("If-None-Match") == etag {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(s.png)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *imageServer) count(path string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hits[path]
}

func (s *imageServer) total() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, v := range s.hits {
		n += v
	}
	return n
}

// convertCached converts html with a fixed clock and the given options.
func convertCached(html string, opts ...Option) ([]byte, error) {
	return convertCachedContext(context.Background(), html, opts...)
}

func convertCachedContext(ctx context.Context, html string, opts ...Option) ([]byte, error) {
	d := New(append([]Option{Now(cacheNow)}, opts...)...)
	d.AddHTML(html)
	var buf bytes.Buffer
	err := d.WriteContext(ctx, &buf)
	return buf.Bytes(), err
}

func mustConvert(t *testing.T, html string, opts ...Option) []byte {
	t.Helper()
	out, err := convertCached(html, opts...)
	require.NoError(t, err)
	return out
}

// imagesPage uses images in each of the ways that fetch them: <img>, CSS
// backgrounds and SVG <image>.
func imagesPage(base string) string {
	return `<p><img src="` + base + `/img.png"></p>
<div style="width:20px;height:20px;background-image:url(` + base + `/bg.png)"></div>
<svg width="10" height="10"><image href="` + base + `/svg.png" width="10" height="10"/></svg>`
}

func TestCacheServesRepeatConversions(t *testing.T) {
	s := newImageServer(t)
	page := imagesPage(s.URL)
	uncached := mustConvert(t, page)
	fetched := s.total()
	for _, p := range []string{"/img.png", "/bg.png", "/svg.png"} {
		require.Equal(t, 1, s.count(p), "uncached requests for %s", p)
	}

	cache := NewCache(1 << 20)
	first := mustConvert(t, page, ResourceCache(cache))
	require.Equal(t, 2*fetched, s.total(), "requests after the first cached conversion")
	st := cache.Stats()
	require.Equal(t, fetched, st.Entries, "entries after the first conversion")
	require.Equal(t, int64(fetched), st.Misses, "misses after the first conversion")
	require.Zero(t, st.Hits, "hits after the first conversion")
	require.Positive(t, st.Bytes, "bytes after the first conversion")
	second := mustConvert(t, page, ResourceCache(cache))
	require.Equal(t, 2*fetched, s.total(), "requests after the second cached conversion")
	st = cache.Stats()
	require.Equal(t, int64(fetched), st.Hits, "hits after the second conversion")
	require.True(t, bytes.Equal(uncached, first), "output with the cache differs from output without it")
	require.True(t, bytes.Equal(uncached, second), "output with the cache differs from output without it")
	require.Contains(t, string(second), "/Subtype /Image", "no image in the output")

	cache.Clear()
	st = cache.Stats()
	require.Zero(t, st.Entries, "entries after Clear")
	require.Zero(t, st.Bytes, "bytes after Clear")
	require.Equal(t, int64(fetched), st.Hits, "hits after Clear")
	mustConvert(t, page, ResourceCache(cache))
	require.Equal(t, 3*fetched, s.total(), "requests in all after Clear")
}

func TestCacheKinds(t *testing.T) {
	s := newImageServer(t)
	page := `<link rel="stylesheet" href="` + s.URL + `/style.css"><style>@import "` + s.URL + `/import.css";</style>` +
		`<img src="` + s.URL + `/img.png">` +
		`<img src="data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==">`
	for _, tc := range []struct {
		name   string
		opts   []CacheOption
		sheets int // fetches of each style sheet in two conversions
	}{
		{"all", nil, 1},
		{"images only", []CacheOption{CacheOnly(CacheImages)}, 2},
	} {
		s.mu.Lock()
		clear(s.hits)
		s.mu.Unlock()
		cache := NewCache(1<<20, tc.opts...)
		for range 2 {
			d := New(Now(cacheNow), ResourceCache(cache))
			d.AddPage(s.URL + "/page.png.html")
			_, _ = d.Bytes() // the page is a 404: only checks that it is fetched each time
			mustConvert(t, page, ResourceCache(cache))
		}
		assert.Equal(t, tc.sheets, s.count("/style.css"), "%s: style.css fetches", tc.name)
		assert.Equal(t, tc.sheets, s.count("/import.css"), "%s: import.css fetches", tc.name)
		assert.Equal(t, 2, s.count("/page.png.html"), "%s: page fetches, never cached", tc.name)
		assert.Equal(t, 1, s.count("/img.png"), "%s: image fetches", tc.name)
	}
}

func TestCachePartitions(t *testing.T) {
	s := newImageServer(t)
	page := `<img src="` + s.URL + `/img.png">`
	cache := NewCache(1 << 20)
	transport := http.DefaultTransport.(*http.Transport).Clone()
	defer transport.CloseIdleConnections()
	settings := []struct {
		name  string
		opts  []Option
		share bool // shares the entry of the conversion before it
	}{
		{"none", nil, false},
		{"none again", nil, true},
		{"basic auth", []Option{HTTPUsername("alice"), HTTPPassword("a")}, false},
		{"other password", []Option{HTTPUsername("alice"), HTTPPassword("b")}, false},
		{"header not propagated", []Option{CustomHeader("X-Token", "1")}, true}, // not sent: as "none"
		{"header not propagated, other value", []Option{CustomHeader("X-Token", "2")}, true},
		{"header propagated", []Option{CustomHeader("X-Token", "1"), CustomHeaderPropagation(true)}, false},
		{"header propagated, other value", []Option{CustomHeader("X-Token", "2"), CustomHeaderPropagation(true)}, false},
		{"proxy none", []Option{Proxy("none")}, false},
		{"transport", []Option{HTTPTransport(transport)}, false},
		{"same transport", []Option{HTTPTransport(transport)}, true},
	}
	want := 0
	for _, c := range settings {
		if !c.share {
			want++
		}
		mustConvert(t, page, append(c.opts, ResourceCache(cache))...)
		require.Equal(t, want, s.count("/img.png"), "%s: requests", c.name)
	}
	// Each setting that did not share has an entry of its own.
	assert.Equal(t, want, cache.Stats().Entries, "entries")
}

func TestCacheFuncTransportBypass(t *testing.T) {
	s := newImageServer(t)
	page := `<img src="` + s.URL + `/img.png">`
	cache := NewCache(1 << 20)
	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) { return http.DefaultTransport.RoundTrip(r) })
	for range 2 {
		mustConvert(t, page, ResourceCache(cache), HTTPTransport(rt))
	}
	assert.Equal(t, 2, s.count("/img.png"), "image fetches, not cached")
	st := cache.Stats()
	assert.Zero(t, st.Entries, "entries, want the cache unused")
	assert.Zero(t, st.Hits+st.Misses, "hits and misses, want the cache unused")
}

func TestCacheBlockPrivateNetworks(t *testing.T) {
	target := newImageServer(t) // a private address
	var frontHits atomic.Int32  // pretends to be public
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		frontHits.Add(1)
		http.Redirect(w, r, target.URL+"/img.png", http.StatusFound)
	}))
	defer front.Close()
	frontPort := netip.MustParseAddrPort(front.Listener.Addr().String()).Port()
	seam := blockedAddr(func(ap netip.AddrPort) bool { return ap.Port() != frontPort && isPrivateAddr(ap.Addr()) })

	cache := NewCache(1 << 20)
	guarded := []Option{ResourceCache(cache), BlockPrivateNetworks(true), seam, LoadMediaErrorHandling(LoadAbort)}
	for _, u := range []string{target.URL + "/img.png", front.URL + "/r.png"} {
		page := `<img src="` + u + `">`
		_, err := convertCached(page, guarded...)
		require.ErrorIs(t, err, ErrBlockedAddress, "%s guarded, before", u)
		// Without the guard the image loads and is cached ...
		mustConvert(t, page, ResourceCache(cache), LoadMediaErrorHandling(LoadAbort))
		mustConvert(t, page, ResourceCache(cache), LoadMediaErrorHandling(LoadAbort))
		// ... but is not handed to a guarded conversion.
		_, err = convertCached(page, guarded...)
		require.ErrorIs(t, err, ErrBlockedAddress, "%s guarded, after", u)
	}
	assert.Equal(t, 2, target.count("/img.png"), "target fetches, once directly and once through the redirect")
	assert.Equal(t, int32(3), frontHits.Load(), "front fetches, the redirect is cached under the requested URL")
}

func TestCacheRedirect(t *testing.T) {
	s := newImageServer(t)
	cache := NewCache(1 << 20)
	page := `<img src="` + s.URL + `/redirect.png">`
	a := mustConvert(t, page, ResourceCache(cache))
	b := mustConvert(t, page, ResourceCache(cache))
	assert.Equal(t, 1, s.count("/redirect.png"), "redirect requests")
	assert.Equal(t, 1, s.count("/img.png"), "image requests")
	assert.True(t, bytes.Equal(a, b), "cached redirect gives a different PDF")
}

func TestCacheFreshness(t *testing.T) {
	s := newImageServer(t)
	cache := NewCache(1 << 20)
	now := cacheNow
	var clockMu sync.Mutex
	cache.now = func() time.Time { clockMu.Lock(); defer clockMu.Unlock(); return now }
	advance := func(d time.Duration) { clockMu.Lock(); now = now.Add(d); clockMu.Unlock() }
	clock := cache.now
	s.header = func(path string, h http.Header) {
		switch path {
		case "/no-store.png":
			h.Set("Cache-Control", "no-store")
		case "/max-age.png":
			h.Set("Cache-Control", "public, max-age=60")
		case "/aged.png":
			h.Set("Cache-Control", "max-age=60")
			h.Set("Age", "29")
		case "/zero.png":
			h.Set("Cache-Control", "max-age=0")
		case "/expires.png":
			h.Set("Date", clock().UTC().Format(http.TimeFormat))
			h.Set("Expires", clock().Add(2*time.Minute).UTC().Format(http.TimeFormat))
		case "/bad-expires.png":
			h.Set("Expires", "0")
		case "/private.png":
			h.Set("Cache-Control", "private, max-age=600")
		case "/vary.png":
			h.Set("Vary", "*")
		case "/etag.png":
			h.Set("Cache-Control", "no-cache")
			h.Set("ETag", `"v1"`)
		}
	}
	fetches := func(path string, opts ...Option) int {
		t.Helper()
		mustConvert(t, `<img src="`+s.URL+path+`">`, append(opts, ResourceCache(cache), LoadMediaErrorHandling(LoadAbort))...)
		return s.count(path)
	}
	check := func(what, path string, want int, opts ...Option) {
		t.Helper()
		assert.Equal(t, want, fetches(path, opts...), "%s: %s fetches", what, path)
	}
	check("no-store", "/no-store.png", 1)
	check("no-store", "/no-store.png", 2)
	check("max-age=0", "/zero.png", 1)
	check("max-age=0", "/zero.png", 2)
	check("invalid Expires", "/bad-expires.png", 1)
	check("invalid Expires", "/bad-expires.png", 2)
	check("Vary: *", "/vary.png", 1)
	check("Vary: *", "/vary.png", 2)
	check("private with credentials", "/private.png", 1, HTTPUsername("a"))
	check("private with credentials", "/private.png", 2, HTTPUsername("a"))
	check("private without credentials", "/private.png", 3)
	check("private without credentials", "/private.png", 3)

	check("max-age", "/max-age.png", 1)
	check("Age", "/aged.png", 1)
	check("Expires", "/expires.png", 1)
	check("default TTL", "/plain.png", 1)
	advance(30 * time.Second)
	check("max-age, fresh", "/max-age.png", 1)
	check("Expires, fresh", "/expires.png", 1)
	check("Age, fresh", "/aged.png", 1)
	advance(time.Second)
	check("Age, stale", "/aged.png", 2)
	advance(30 * time.Second)
	check("max-age, stale", "/max-age.png", 2)
	check("Expires, fresh", "/expires.png", 1)
	advance(time.Minute)
	check("Expires, stale", "/expires.png", 2)
	check("default TTL, fresh", "/plain.png", 1)
	advance(DefaultCacheTTL)
	check("default TTL, stale", "/plain.png", 2)

	// no-cache with an ETag: stored, but revalidated on every use; a 304
	// serves the stored image.
	check("revalidation", "/etag.png", 1)
	before := cache.Stats()
	check("revalidation", "/etag.png", 2)
	s.mu.Lock()
	cond := s.last.Header.Get("If-None-Match")
	s.mu.Unlock()
	assert.Equal(t, `"v1"`, cond, "If-None-Match")
	after := cache.Stats()
	assert.Equal(t, before.Hits+1, after.Hits, "hits after revalidation")
	assert.Equal(t, before.Misses, after.Misses, "misses after revalidation")
	a := mustConvert(t, `<img src="`+s.URL+`/etag.png">`)
	b := mustConvert(t, `<img src="`+s.URL+`/etag.png">`, ResourceCache(cache))
	assert.True(t, bytes.Equal(a, b), "revalidated image gives a different PDF")
}

func TestCacheTTLOption(t *testing.T) {
	s := newImageServer(t)
	cache := NewCache(1<<20, CacheTTL(0))
	page := `<img src="` + s.URL + `/plain.png">`
	mustConvert(t, page, ResourceCache(cache))
	mustConvert(t, page, ResourceCache(cache))
	assert.Equal(t, 2, s.count("/plain.png"), "fetches with a TTL of 0")
	long := NewCache(1<<20, CacheTTL(time.Hour))
	long.now = func() time.Time { return cacheNow }
	mustConvert(t, page, ResourceCache(long))
	long.now = func() time.Time { return cacheNow.Add(59 * time.Minute) }
	mustConvert(t, page, ResourceCache(long))
	assert.Equal(t, 3, s.count("/plain.png"), "fetches in all")
}

func TestCacheEviction(t *testing.T) {
	s := newImageServer(t)
	img := func(name string) string { return `<img src="` + s.URL + "/" + name + `.png">` }
	probe := NewCache(1 << 20)
	mustConvert(t, img("a"), ResourceCache(probe))
	size := probe.Stats().Bytes
	require.GreaterOrEqual(t, size, int64(len(s.png)), "bytes accounted to an entry, want at least its body")

	cache := NewCache(2*size + size/2) // room for two
	use := func(name string, wantFetches int) {
		t.Helper()
		mustConvert(t, img(name), ResourceCache(cache))
		assert.Equal(t, wantFetches, s.count("/"+name+".png"), "%s fetches", name)
		st := cache.Stats()
		assert.LessOrEqual(t, st.Bytes, 2*size+size/2, "cache bytes over its limit")
		assert.LessOrEqual(t, st.Entries, 2, "cache entries over its limit")
	}
	use("a", 2) // once by the probe
	use("b", 1)
	use("a", 2) // a is now the most recently used
	use("c", 1) // evicts b
	use("a", 2)
	use("b", 2) // evicts c
	use("a", 2)
	use("c", 2)

	// An image larger than the cache is not stored; a zero size stores
	// nothing.
	small := NewCache(size - 1)
	zero := NewCache(0)
	for range 2 {
		mustConvert(t, img("d"), ResourceCache(small))
		mustConvert(t, img("e"), ResourceCache(zero))
	}
	assert.Equal(t, 2, s.count("/d.png"), "oversized image fetches")
	assert.Equal(t, 2, s.count("/e.png"), "zero-size cache fetches")
	assert.Zero(t, small.Stats().Entries+zero.Stats().Entries, "oversized images were stored")
}

func TestCacheFailures(t *testing.T) {
	s := newImageServer(t)
	s.header = func(path string, h http.Header) {
		if path == "/missing-no-store.png" {
			h.Set("Cache-Control", "no-store")
		}
	}
	cache := NewCache(1 << 20)
	var clockMu sync.Mutex
	now := cacheNow
	cache.now = func() time.Time { clockMu.Lock(); defer clockMu.Unlock(); return now }
	page := `<img src="` + s.URL + `/missing.png">`

	// A failure is remembered: the same error, the same warnings, no
	// request.
	logs := func(opts ...Option) (string, error) {
		var log bytes.Buffer
		_, err := convertCached(page, append(opts, Logger(textLogger(&log, slog.LevelWarn)))...)
		return log.String(), err
	}
	fresh, _ := logs()
	require.Contains(t, fresh, "404", "no warning for the missing image")
	for i := range 2 {
		got, err := logs(ResourceCache(cache))
		assert.NoError(t, err, "conversion %d", i)
		assert.Equal(t, fresh, got, "conversion %d: warnings as without the cache", i)
		_, err = convertCached(page, ResourceCache(cache), LoadMediaErrorHandling(LoadAbort))
		require.Error(t, err, "abort: want a 404")
		require.Contains(t, err.Error(), "404", "abort")
	}
	assert.Equal(t, 2, s.count("/missing.png"), "missing image fetches, once uncached and once cached")
	// ... but not beyond CacheErrorTTL.
	clockMu.Lock()
	now = now.Add(DefaultCacheErrorTTL)
	clockMu.Unlock()
	mustConvert(t, page, ResourceCache(cache))
	assert.Equal(t, 3, s.count("/missing.png"), "missing image fetches after the error TTL")

	// no-store error responses and, with CacheErrorTTL(0), all failures
	// are fetched again.
	noTTL := NewCache(1<<20, CacheErrorTTL(0))
	for range 2 {
		mustConvert(t, `<img src="`+s.URL+`/missing-no-store.png">`, ResourceCache(cache))
		mustConvert(t, `<img src="`+s.URL+`/missing2.png">`, ResourceCache(noTTL))
	}
	assert.Equal(t, 2, s.count("/missing-no-store.png"), "no-store error fetches")
	assert.Equal(t, 2, s.count("/missing2.png"), "CacheErrorTTL(0) fetches")
	assert.Zero(t, noTTL.Stats().Entries, "CacheErrorTTL(0) entries")

	// Connection failures are remembered; timeouts are not.
	dead := httptest.NewServer(http.NotFoundHandler())
	deadURL := dead.URL + "/x.png"
	dead.Close()
	before := cache.Stats()
	for range 2 {
		_, err := convertCached(`<img src="`+deadURL+`">`, ResourceCache(cache), LoadMediaErrorHandling(LoadAbort))
		require.Error(t, err, "dead server")
	}
	st := cache.Stats()
	assert.Equal(t, before.Misses+1, st.Misses, "dead server misses")
	assert.Equal(t, before.Hits+1, st.Hits, "dead server hits")
	s.mu.Lock()
	s.before = func(r *http.Request) {
		if r.URL.Path == "/slow.png" {
			select {
			case <-time.After(2 * time.Second):
			case <-r.Context().Done():
			}
		}
	}
	s.mu.Unlock()
	for range 2 {
		_, _ = convertCached(`<img src="`+s.URL+`/slow.png">`, ResourceCache(cache), Timeout(50*time.Millisecond))
	}
	assert.Equal(t, 2, s.count("/slow.png"), "timed out image fetches")
}

// A response served from the cache is not read again, so it does not count
// against MaxTotalResourceSize; a fetch that misses does.
func TestCacheMaxTotalResourceSize(t *testing.T) {
	s := newImageServer(t)
	cache := NewCache(1 << 20)
	page := `<img src="` + s.URL + `/img.png">`
	_, err := convertCached(page, ResourceCache(cache), MaxTotalResourceSize(1), LoadMediaErrorHandling(LoadAbort))
	require.ErrorIs(t, err, ErrLimitExceeded, "a miss counts")
	mustConvert(t, page, ResourceCache(cache))
	mustConvert(t, page, ResourceCache(cache), MaxTotalResourceSize(1), LoadMediaErrorHandling(LoadAbort))
	assert.Equal(t, 2, s.count("/img.png"), "image fetches")
}

func TestCacheMaxResourceSize(t *testing.T) {
	s := newImageServer(t)
	cache := NewCache(1 << 20)
	page := `<img src="` + s.URL + `/img.png">`
	mustConvert(t, page, ResourceCache(cache))
	_, err := convertCached(page, ResourceCache(cache), MaxResourceSize(10), LoadMediaErrorHandling(LoadAbort))
	require.ErrorIs(t, err, ErrResourceTooLarge, "cached image over MaxResourceSize")
	_, want := convertCached(page, MaxResourceSize(10), LoadMediaErrorHandling(LoadAbort))
	if assert.Error(t, want) {
		assert.EqualError(t, err, want.Error(), "error, want the one as without the cache")
	}
	assert.Equal(t, 2, s.count("/img.png"), "image fetches")
	// NoImages loads nothing, cache or not.
	mustConvert(t, page, ResourceCache(cache), NoImages(true))
	assert.Equal(t, int64(1), cache.Stats().Hits, "hits")
}

func TestCacheSingleFlight(t *testing.T) {
	s := newImageServer(t)
	s.before = func(*http.Request) { time.Sleep(50 * time.Millisecond) }
	cache := NewCache(1 << 20)
	page := `<img src="` + s.URL + `/img.png"><div style="height:10px;background:url(` + s.URL + `/bg.png)"></div>`
	want := mustConvert(t, page)
	const n = 8
	outs := make([][]byte, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			out, err := convertCached(page, ResourceCache(cache))
			assert.NoError(t, err)
			outs[i] = out
		})
	}
	wg.Wait()
	assert.Equal(t, 2, s.count("/img.png"), "img fetches, want 1 from the concurrent conversions plus 1 uncached")
	assert.Equal(t, 2, s.count("/bg.png"), "bg fetches, want 1 from the concurrent conversions plus 1 uncached")
	for i, out := range outs {
		assert.True(t, bytes.Equal(out, want), "conversion %d differs", i)
	}
}

func TestCacheCancelledLeader(t *testing.T) {
	s := newImageServer(t)
	var calls atomic.Int32
	started := make(chan struct{})
	s.before = func(r *http.Request) {
		if calls.Add(1) == 1 { // the first request hangs until it is canceled
			close(started)
			<-r.Context().Done()
		}
	}
	cache := NewCache(1 << 20)
	page := `<img src="` + s.URL + `/img.png">`
	ctx, cancel := context.WithCancel(t.Context())
	leader := make(chan error, 1)
	go func() {
		_, err := convertCachedContext(ctx, page, ResourceCache(cache))
		leader <- err
	}()
	<-started
	follower := make(chan []byte, 1)
	go func() {
		out, err := convertCached(page, ResourceCache(cache), LoadMediaErrorHandling(LoadAbort))
		assert.NoError(t, err)
		follower <- out
	}()
	time.Sleep(50 * time.Millisecond) // let the follower wait for the leader
	cancel()
	assert.ErrorIs(t, <-leader, context.Canceled, "leader")
	out := <-follower
	assert.Contains(t, string(out), "/Subtype /Image", "follower has no image")
	assert.Equal(t, 1, cache.Stats().Entries, "entries")
	mustConvert(t, page, ResourceCache(cache))
	assert.Equal(t, 2, s.count("/img.png"), "image fetches, canceled then the follower's")
}

func TestCacheFollowerTimeout(t *testing.T) {
	s := newImageServer(t)
	release := make(chan struct{})
	var calls atomic.Int32
	started := make(chan struct{})
	s.before = func(r *http.Request) {
		if calls.Add(1) == 1 {
			close(started)
			select {
			case <-release:
			case <-r.Context().Done():
			}
		}
	}
	cache := NewCache(1 << 20)
	page := `<img src="` + s.URL + `/img.png">`
	leader := make(chan struct{})
	go func() {
		defer close(leader)
		_, _ = convertCached(page, ResourceCache(cache), Timeout(5*time.Second))
	}()
	defer func() { close(release); <-leader }() // no conversion outlives the test
	<-started
	start := time.Now()
	_, err := convertCached(page, ResourceCache(cache), Timeout(100*time.Millisecond), LoadMediaErrorHandling(LoadAbort))
	assert.ErrorIs(t, err, context.DeadlineExceeded, "want a deadline error")
	assert.LessOrEqual(t, time.Since(start), 3*time.Second, "follower wait, beyond its own timeout")
}

func TestCacheFreshnessRules(t *testing.T) {
	c := NewCache(1)
	c.now = func() time.Time { return cacheNow }
	date := cacheNow.Add(-time.Hour).UTC().Format(http.TimeFormat)
	for _, tc := range []struct {
		header  map[string]string
		creds   bool
		want    time.Duration
		storeOK bool
	}{
		{nil, false, DefaultCacheTTL, true},
		{map[string]string{"Cache-Control": "max-age=120"}, false, 2 * time.Minute, true},
		{map[string]string{"Cache-Control": `max-age="120", must-revalidate`}, false, 2 * time.Minute, true},
		{map[string]string{"Cache-Control": "max-age=120", "Age": "20"}, false, 100 * time.Second, true},
		{map[string]string{"Cache-Control": "max-age=bad"}, false, 0, true},
		{map[string]string{"Cache-Control": "max-age=99999999999999"}, false, (1 << 31) * time.Second, true},
		{map[string]string{"Cache-Control": "No-Store"}, false, 0, false},
		{map[string]string{"Cache-Control": "private"}, false, DefaultCacheTTL, true},
		{map[string]string{"Cache-Control": "private"}, true, 0, false},
		{map[string]string{"Cache-Control": "no-cache, max-age=60"}, false, 0, true},
		{map[string]string{"Pragma": "no-cache"}, false, 0, true},
		{map[string]string{"Vary": "Accept-Encoding, *"}, false, 0, false},
		{map[string]string{"Vary": "Accept-Encoding"}, false, DefaultCacheTTL, true},
		{map[string]string{"Date": date, "Expires": cacheNow.UTC().Format(http.TimeFormat)}, false, time.Hour, true},
		{map[string]string{"Expires": cacheNow.Add(time.Minute).UTC().Format(http.TimeFormat)}, false, time.Minute, true},
		{map[string]string{"Expires": "-1"}, false, 0, true},
	} {
		h := http.Header{}
		for k, v := range tc.header {
			h.Set(k, v)
		}
		got, ok := c.freshness(h, tc.creds)
		assert.Equal(t, tc.want, got, "%v creds=%v: freshness", tc.header, tc.creds)
		assert.Equal(t, tc.storeOK, ok, "%v creds=%v: storable", tc.header, tc.creds)
	}
}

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
		for range b.N {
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
