package html2pdf

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// recordingServer serves a page with numImages remote images and an
// assortment of style sheets, fonts and backgrounds, some of which the
// conversion must not request. Every request waits delay.
type recordingServer struct {
	*httptest.Server
	mu   sync.Mutex
	hits map[string]int
}

const numImages = 24

func newRecordingServer(t *testing.T, delay time.Duration) *recordingServer {
	t.Helper()
	var pngBuf bytes.Buffer
	require.NoError(t, png.Encode(&pngBuf, image.NewRGBA(image.Rect(0, 0, 4, 3))))
	var page strings.Builder
	page.WriteString(`<!DOCTYPE html><html><head><title>t</title>
<link rel=stylesheet href="/main.css">
<link rel=stylesheet href="/print.css" media=print>
<link rel=stylesheet href="/narrow.css" media="only screen and (max-width: 600px)">
<link rel=stylesheet href="/wide.css" media="screen and (min-width: 601px)">
<link rel="alternate stylesheet" href="/alt.css">
<link rel=icon href="/favicon.ico">
<link rel=stylesheet href="/missing.css">
<style>@import "/imported.css"; @import "/wide-import.css" (min-width: 601px); .bg2 { background-image: url(/bg2.png) }</style>
</head><body>
<div class=bg>block background</div>
<div class=bg2>second block background</div>
<span class=inl>inline background</span>
<div style="visibility:hidden; background-image:url(/hidden-bg.png)">hidden</div>
<img src="/none.png" style="display:none">
<div style="display:none"><img src="/none2.png"></div>
<object data="/x.bin"><img src="/fallback.png"></object>
<svg width=10 height=10><image href="/svg-image.png" width=10 height=10 /></svg>
<img src="/broken.png" alt="broken">
<img src="/img0.png#frag">
<img src="/img0.png">
`)
	for i := range numImages {
		fmt.Fprintf(&page, "<p><img src=\"/img%d.png\"> image %d</p>\n", i, i)
	}
	page.WriteString(`</body></html>`)
	var images strings.Builder
	images.WriteString("<!DOCTYPE html><html><body>")
	for i := range numImages {
		fmt.Fprintf(&images, "<img src=\"/img%d.png\">\n", i)
	}
	images.WriteString("</body></html>")

	s := &recordingServer{hits: map[string]int{}}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.hits[r.URL.Path]++
		s.mu.Unlock()
		select {
		case <-time.After(delay):
		case <-r.Context().Done():
			return
		}
		switch p := r.URL.Path; {
		case p == "/":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(page.String()))
		case p == "/images":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(images.String()))
		case p == "/main.css":
			w.Header().Set("Content-Type", "text/css")
			_, _ = w.Write([]byte(`@import "/nested.css";
@font-face { font-family: Junk; src: url(/junk1.ttf), url(/junk2.ttf) }
.bg { background-image: url("/bg.png") } .inl { background-image: url(/inline-bg.png) }`))
		case strings.HasSuffix(p, ".css") && p != "/missing.css":
			w.Header().Set("Content-Type", "text/css")
			_, _ = w.Write([]byte(`p { margin: 2px }`))
		case strings.HasSuffix(p, ".ttf"):
			_, _ = w.Write([]byte("not a font"))
		case p == "/broken.png":
			_, _ = w.Write([]byte("not an image"))
		case strings.HasSuffix(p, ".png"):
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBuf.Bytes())
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *recordingServer) take() map[string]int {
	s.mu.Lock()
	defer s.mu.Unlock()
	h := s.hits
	s.hits = map[string]int{}
	return h
}

type convResult struct {
	pdf, log string
	hits     map[string]int
	elapsed  time.Duration
}

// prefetchWorkers sets the test seam that bounds concurrent prefetches; -1
// loads sequentially.
func prefetchWorkers(n int) GlobalOption {
	return func(g *globalOptions) { g.PrefetchWorkers = n }
}

// sequential is the number of prefetch workers that disables prefetching.
const sequential = -1

func convertWith(t *testing.T, s *recordingServer, page string, workers int, opts ...PageOption) convResult {
	t.Helper()
	var log bytes.Buffer
	d := New(Logger(textLogger(&log, slog.LevelInfo)), Now(time.Date(2024, 3, 9, 15, 4, 0, 0, time.UTC)), prefetchWorkers(workers))
	d.AddPage(s.URL+page, opts...)
	start := time.Now()
	data, err := d.Bytes()
	el := time.Since(start)
	require.NoError(t, err)
	return convResult{string(data), log.String(), s.take(), el}
}

func TestPrefetchMatchesSequential(t *testing.T) {
	const delay = 20 * time.Millisecond
	s := newRecordingServer(t, delay)
	for _, c := range []struct {
		name string
		opts []PageOption
	}{
		{"default", nil},
		{"NoImages", []PageOption{NoImages(true)}},
		{"NoBackground", []PageOption{NoBackground(true)}},
		{"PrintMediaType", []PageOption{PrintMediaType(true)}},
	} {
		t.Run(c.name, func(t *testing.T) {
			seq := convertWith(t, s, "/", sequential, c.opts...)
			con := convertWith(t, s, "/", defaultPrefetchWorkers, c.opts...)
			t.Logf("%d requests: sequential %v, prefetching %v", len(seq.hits), seq.elapsed.Round(time.Millisecond), con.elapsed.Round(time.Millisecond))

			for p, n := range con.hits {
				assert.Equal(t, 1, n, "%s requests", p)
			}
			assert.Equal(t, seq.hits, con.hits, "requests, want the sequential ones")
			for _, p := range []string{"/print.css", "/wide.css", "/wide-import.css", "/alt.css", "/favicon.ico", "/none.png", "/none2.png", "/fallback.png", "/hidden-bg.png", "/x.bin"} {
				if p != "/print.css" || c.name != "PrintMediaType" {
					assert.Zero(t, con.hits[p], "%s was requested", p)
				}
			}
			assert.Equal(t, seq.log, con.log, "log, want the sequential one")
			assert.Equal(t, seq.pdf, con.pdf, "PDF differs from the sequential conversion")
			// media="only screen and (max-width: 600px)" applies to the
			// default 0px-wide viewport, but not to print.
			wantNarrow := 1
			if c.name == "PrintMediaType" {
				wantNarrow = 0
			}
			assert.Equal(t, wantNarrow, con.hits["/narrow.css"], "/narrow.css requests")
			if c.name == "default" {
				assert.Contains(t, con.log, "missing.css", "expected warning missing from log")
				assert.Contains(t, con.log, "broken.png", "expected warning missing from log")
			}
		})
	}
}

// TestPrefetchWallTime checks that a page of remote images is not loaded
// one image at a time.
func TestPrefetchWallTime(t *testing.T) {
	const delay = 100 * time.Millisecond
	s := newRecordingServer(t, delay)
	convertWith(t, s, "/images", defaultPrefetchWorkers) // warm up fonts and the like
	seq := convertWith(t, s, "/images", sequential)
	con := convertWith(t, s, "/images", defaultPrefetchWorkers)
	t.Logf("%d images at %v each: sequential %v, prefetching %v", numImages, delay,
		seq.elapsed.Round(time.Millisecond), con.elapsed.Round(time.Millisecond))
	want := numImages * delay
	assert.LessOrEqual(t, con.elapsed, want/3, "want well below %v", want)
	assert.Equal(t, seq.hits, con.hits, "requests, want the sequential ones")
	assert.Len(t, con.hits, numImages+1)
	for p, n := range con.hits {
		assert.Equal(t, 1, n, "%s requests", p)
	}
	assert.Equal(t, seq.pdf, con.pdf, "PDF differs from the sequential conversion")
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestFetchDeduplicatesConcurrentLoads(t *testing.T) {
	var calls atomic.Int32
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		<-release
		_, _ = w.Write([]byte("data"))
	}))
	defer srv.Close()
	l, err := newLoader(t.Context(), &globalOptions{}, &pageOptions{}, nil)
	require.NoError(t, err)
	var wg sync.WaitGroup
	results := make([]*resource, 16)
	for i := range results {
		wg.Go(func() {
			results[i] = l.fetch(srv.URL+"/x#frag"+fmt.Sprint(i%3), false)
		})
	}
	time.Sleep(50 * time.Millisecond)
	close(release)
	wg.Wait()
	assert.Equal(t, int32(1), calls.Load(), "requests")
	for _, r := range results {
		require.Same(t, results[0], r, "want the shared result")
		require.NoError(t, r.err)
		require.Equal(t, "data", string(r.data))
	}
}

// TestPrefetchContainsPanics checks that a panic on a prefetch goroutine
// (here from a caller-supplied transport) is reported as a load error.
func TestPrefetchContainsPanics(t *testing.T) {
	s := newRecordingServer(t, 0)
	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if strings.HasPrefix(r.URL.Path, "/img") {
			panic("transport exploded")
		}
		return http.DefaultTransport.RoundTrip(r)
	})
	var log bytes.Buffer
	d := New(Logger(textLogger(&log, slog.LevelWarn)), HTTPTransport(rt))
	d.AddPage(s.URL + "/")
	_, err := d.Bytes()
	require.NoError(t, err)
	assert.Contains(t, log.String(), "transport exploded", "panic not reported as a load error")
}

func TestPrefetchCancel(t *testing.T) {
	s := newRecordingServer(t, 10*time.Second)
	ctx, cancel := context.WithCancel(t.Context())
	l, err := newLoader(ctx, &globalOptions{}, &pageOptions{}, nil)
	require.NoError(t, err)
	urls := make([]string, 0, 20)
	for i := range 20 {
		urls = append(urls, fmt.Sprintf("%s/img%d.png", s.URL, i))
	}
	time.AfterFunc(100*time.Millisecond, cancel)
	start := time.Now()
	l.prefetch(ofKind(0, urls))
	require.LessOrEqual(t, time.Since(start), 5*time.Second, "prefetch duration after cancellation")
	assert.LessOrEqual(t, len(s.take()), defaultPrefetchWorkers, "requests started")
	r := l.fetch(urls[len(urls)-1], false)
	assert.ErrorIs(t, r.err, context.Canceled)
}

// Concurrent prefetches share MaxTotalResourceSize: together they read at
// most one bounded read each past it, not the whole budget each.
func TestPrefetchSharesMaxTotalResourceSize(t *testing.T) {
	const size, total = 256 << 10, 300 << 10
	body := bytes.Repeat([]byte("x"), size)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(body)
	}))
	defer srv.Close()
	l, err := newLoader(t.Context(), &globalOptions{MaxTotalResourceSize: total}, &pageOptions{}, nil)
	require.NoError(t, err)
	urls := make([]string, defaultPrefetchWorkers)
	for i := range urls {
		urls[i] = fmt.Sprintf("%s/r%d", srv.URL, i)
	}
	l.prefetch(ofKind(0, urls))
	assert.LessOrEqual(t, l.fetched.Load(), int64(total+defaultPrefetchWorkers*maxCountedRead), "bytes read")
	failed := 0
	for _, u := range urls {
		if r := l.fetch(u, false); r.err != nil {
			require.ErrorIs(t, r.err, ErrLimitExceeded)
			failed++
		}
	}
	assert.GreaterOrEqual(t, failed, defaultPrefetchWorkers-1, "loads over the limit")
}

// The @font-face fonts of an object are prefetched with its images: the
// prefetch sees the object's own rules.
func TestPrefetchSeesObjectFontFaces(t *testing.T) {
	// The font counts only if it is requested while the image request is still open.
	imgIn, imgDone, fontIn := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var imgOnce, fontOnce sync.Once
	var together atomic.Bool
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/img.png":
			imgOnce.Do(func() {
				close(imgIn)
				select {
				case <-fontIn:
				case <-time.After(2 * time.Second):
				}
				close(imgDone)
			})
			http.NotFound(w, r)
		case "/web.ttf":
			fontOnce.Do(func() {
				select {
				case <-imgIn:
					select {
					case <-imgDone:
					default:
						together.Store(true)
					}
				case <-time.After(2 * time.Second):
				}
				close(fontIn)
			})
			http.NotFound(w, r)
		default:
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, `<style>@font-face { font-family: Web; src: url(/web.ttf) }</style>
<p style="font-family: Web">x</p><img src="/img.png">`)
		}
	}))
	defer s.Close()
	d := New(prefetchWorkers(4))
	d.AddPage(s.URL + "/")
	_, err := d.Bytes()
	require.NoError(t, err)
	assert.True(t, together.Load(), "the font was not fetched alongside the image")
}
