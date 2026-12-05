package html2pdf

import (
	"encoding/base64"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/datauri"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// data: URLs decode as internal/datauri does for SVG images: a malformed
// percent escape is kept as written instead of failing the load.
func TestDataURL(t *testing.T) {
	l, err := newLoader(t.Context(), &globalOptions{}, &pageOptions{}, nil)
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
	l, err := newLoader(t.Context(), &globalOptions{}, &pageOptions{}, nil)
	require.NoError(t, err)
	r := l.fetch(srv.URL+"/moved", true)
	var he *HTTPError
	require.ErrorAs(t, r.err, &he)
	assert.Equal(t, &HTTPError{StatusCode: http.StatusNotFound, URL: srv.URL + "/gone"}, he)
	assert.EqualError(t, r.err, "HTTP status 404 Not Found")
}

// A file in an Allow folder is opened through an os.Root of the folder, so a
// symbolic link inside it cannot reach a file outside it.
func TestAllowFollowsNoLinkOut(t *testing.T) {
	root := t.TempDir()
	allowed := filepath.Join(root, "assets")
	require.NoError(t, os.MkdirAll(filepath.Join(allowed, "img"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "secret.txt"), []byte("secret"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(allowed, "img", "a.txt"), []byte("a"), 0o600))
	if err := os.Symlink(filepath.Join(root, "secret.txt"), filepath.Join(allowed, "out.txt")); err != nil {
		t.Skip("cannot create symbolic links:", err)
	}
	require.NoError(t, os.Symlink(filepath.Join("img", "a.txt"), filepath.Join(allowed, "in.txt")))
	require.NoError(t, os.Symlink(root, filepath.Join(allowed, "up")))

	l, err := newLoader(t.Context(), &globalOptions{}, &pageOptions{Allow: []string{allowed}}, nil)
	require.NoError(t, err)
	l.local = true
	for name, want := range map[string]string{"in.txt": "a", filepath.Join("img", "a.txt"): "a"} {
		r := l.fetch(fileURL(filepath.Join(allowed, name)), false)
		require.NoError(t, r.err, name)
		assert.Equal(t, want, string(r.data), name)
	}
	for _, name := range []string{"out.txt", filepath.Join("up", "secret.txt")} {
		r := l.fetch(fileURL(filepath.Join(allowed, name)), false)
		assert.ErrorIs(t, r.err, ErrLocalFileBlocked, name)
		assert.Empty(t, r.data, name)
	}
	r := l.fetch(fileURL(filepath.Join(allowed, "missing.txt")), false)
	assert.ErrorIs(t, r.err, fs.ErrNotExist)

	// The page itself, and local file access, are not confined.
	l.cache = map[string]*cacheEntry{}
	r = l.fetch(fileURL(filepath.Join(allowed, "out.txt")), true)
	require.NoError(t, r.err)
	assert.Equal(t, "secret", string(r.data))
	l.opts.EnableLocalFileAccess = true
	l.cache = map[string]*cacheEntry{}
	r = l.fetch(fileURL(filepath.Join(allowed, "up", "secret.txt")), false)
	require.NoError(t, r.err)
}

// The objects of a conversion share one transport per set of transport
// options, and close releases the idle connections of those it cloned.
func TestTransportsAreShared(t *testing.T) {
	var conns atomic.Int32
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("x"))
	}))
	srv.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			conns.Add(1)
		}
	}
	srv.Start()
	defer srv.Close()

	var sh netShared
	a, err := newLoader(t.Context(), &globalOptions{}, &pageOptions{Proxy: "none"}, &sh)
	require.NoError(t, err)
	b, err := newLoader(t.Context(), &globalOptions{}, &pageOptions{Proxy: "none", CustomHeaders: []nameValue{{"X", "y"}}}, &sh)
	require.NoError(t, err)
	c, err := newLoader(t.Context(), &globalOptions{}, &pageOptions{}, &sh)
	require.NoError(t, err)
	assert.Same(t, a.client.Transport, b.client.Transport, "same transport options")
	assert.NotSame(t, a.client.Transport, c.client.Transport, "different proxy")

	require.NoError(t, a.fetch(srv.URL+"/a", true).err)
	require.NoError(t, b.fetch(srv.URL+"/b", true).err)
	assert.Equal(t, int32(1), conns.Load(), "connections")

	sh.transports.close()
	a.cache = map[string]*cacheEntry{}
	require.NoError(t, a.fetch(srv.URL+"/a", true).err)
	assert.Equal(t, int32(2), conns.Load(), "connections after close")
}

// Without options that need a clone, conversions share a transport, so a
// service keeps its connections from one conversion to the next.
func TestTransportsSharedAcrossConversions(t *testing.T) {
	for _, g := range []*globalOptions{{}, {BlockPrivateNetworks: true}} {
		var one, two netShared
		a, err := newLoader(t.Context(), g, &pageOptions{}, &one)
		require.NoError(t, err)
		one.transports.close()
		b, err := newLoader(t.Context(), g, &pageOptions{}, &two)
		require.NoError(t, err)
		assert.Same(t, a.client.Transport, b.client.Transport, "BlockPrivateNetworks %v", g.BlockPrivateNetworks)
	}
	plain, err := newLoader(t.Context(), &globalOptions{}, &pageOptions{}, nil)
	require.NoError(t, err)
	assert.Same(t, http.DefaultTransport, plain.client.Transport, "http.DefaultTransport as is")
	guarded, err := newLoader(t.Context(), &globalOptions{BlockPrivateNetworks: true}, &pageOptions{}, nil)
	require.NoError(t, err)
	assert.IsType(t, &guardedTransport{}, guarded.client.Transport, "still guarded")
}

// HTTPUsername and HTTPPassword send HTTP basic authentication.
func TestHTTPBasicAuth(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, p, ok := r.BasicAuth()
		if !ok || u != "me" || p != "secret" {
			w.Header().Set("WWW-Authenticate", `Basic realm="x"`)
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	defer srv.Close()
	d := New()
	d.AddPage(srv.URL, HTTPUsername("me"), HTTPPassword("secret"))
	l, err := newLoader(t.Context(), &globalOptions{}, &d.objects[0].opts, nil)
	require.NoError(t, err)
	assert.NoError(t, l.fetch(srv.URL, true).err)
}

// The basic-auth credentials go only to the page's host, and only after it
// asks for them.
func TestHTTPBasicAuthOnlyOnChallenge(t *testing.T) {
	var mu sync.Mutex
	var third []string
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		third = append(third, r.Header.Get("Authorization"))
		mu.Unlock()
		w.Header().Set("WWW-Authenticate", `Basic realm="x"`)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer other.Close()
	var first []string
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		first = append(first, r.Header.Get("Authorization"))
		mu.Unlock()
		if _, _, ok := r.BasicAuth(); !ok {
			w.Header().Set("WWW-Authenticate", `Basic realm="x"`)
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	defer page.Close()
	d := New()
	d.AddPage(page.URL, HTTPUsername("me"), HTTPPassword("secret"))
	l, err := newLoader(t.Context(), &globalOptions{}, &d.objects[0].opts, nil)
	require.NoError(t, err)
	require.NoError(t, l.fetch(page.URL, true).err)
	require.NoError(t, l.fetch(page.URL+"/img.png", false).err)
	var he *HTTPError
	require.ErrorAs(t, l.fetch(other.URL+"/steal.png", false).err, &he)
	assert.Equal(t, http.StatusUnauthorized, he.StatusCode)
	auth := "Basic " + base64.StdEncoding.EncodeToString([]byte("me:secret"))
	assert.Equal(t, []string{"", auth, auth}, first, "the page asks once, then gets the credentials")
	assert.Equal(t, []string{""}, third, "another host never gets them, even when it asks")
}
