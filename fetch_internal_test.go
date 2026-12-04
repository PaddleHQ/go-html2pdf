package html2pdf

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTimeout(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer srv.Close()
	defer close(release)

	start := time.Now()
	d := New(Timeout(100 * time.Millisecond))
	d.AddPage(srv.URL)
	_, err := d.Bytes()
	var ne net.Error
	require.ErrorAs(t, err, &ne, "want a timeout")
	require.True(t, ne.Timeout(), "want a timeout")
	assert.LessOrEqual(t, time.Since(start), 10*time.Second, "timeout duration")

	for _, c := range []struct {
		opts []PageOption
		want time.Duration
	}{
		{nil, 30 * time.Second},
		{[]PageOption{Timeout(time.Minute)}, time.Minute},
		{[]PageOption{Timeout(time.Minute), Timeout(0)}, 30 * time.Second},
		{[]PageOption{Timeout(-time.Second)}, 0},
	} {
		var o pageOptions
		for _, f := range c.opts {
			f(&o)
		}
		l, err := newLoader(t.Context(), &globalOptions{}, &o, nil)
		require.NoError(t, err)
		assert.Equal(t, c.want, l.client.Timeout, "client timeout")
	}
}

func TestIsPrivateAddr(t *testing.T) {
	for addr, want := range map[string]bool{
		"127.0.0.1": true, "127.8.9.10": true, "::1": true, "10.1.2.3": true, "172.16.0.1": true,
		"172.31.255.255": true, "192.168.1.1": true, "fd00::1": true, "fc00::1": true, "169.254.169.254": true,
		"fe80::1": true, "0.0.0.0": true, "::": true, "0.1.2.3": true, "100.64.0.1": true, "::ffff:127.0.0.1": true,
		"::ffff:10.0.0.1": true, "ff02::1": true,
		"8.8.8.8": false, "172.32.0.1": false, "93.184.216.34": false, "2606:4700::1": false, "100.128.0.1": false,
		// the rest of the special-purpose registries, multicast and reserved
		"192.0.0.8": true, "192.0.2.1": true, "192.88.99.1": true, "198.18.0.1": true, "198.19.255.255": true,
		"198.51.100.7": true, "203.0.113.9": true, "224.0.0.1": true, "239.255.255.250": true, "240.0.0.1": true,
		"255.255.255.255": true, "100::1": true, "2001::1": true, "2001:db8::1": true, "3fff::1": true,
		"5f00::1": true, "fec0::1": true, "64:ff9b:1::a": true, "fe80::1%eth0": true,
		"198.20.0.1": false, "1.1.1.1": false, "2001:200::1": false,
		// IPv6 addresses that embed an IPv4 one are judged by it
		"64:ff9b::7f00:1": true, "64:ff9b::a9fe:a9fe": true, "64:ff9b::808:808": false,
		"2002:7f00:1::": true, "2002:c0a8:101::1": true, "2002:808:808::1": false,
		"::7f00:1": true, "::a00:1": true, "::808:808": false,
		"::ffff:0:7f00:1": true, "::ffff:0:808:808": false, "::ffff:8.8.8.8": false,
	} {
		assert.Equal(t, want, isPrivateAddr(netip.MustParseAddr(addr)), "isPrivateAddr(%s)", addr)
	}
}

// blockedAddr sets the test seam that decides which addresses
// BlockPrivateNetworks refuses.
func blockedAddr(f func(netip.AddrPort) bool) GlobalOption {
	return func(g *globalOptions) { g.BlockedAddr = f }
}

func loadErr(opts ...Option) func(input string) error {
	return func(input string) error {
		d := New(opts...)
		d.AddPage(input)
		_, err := d.Bytes()
		return err
	}
}

func TestBlockPrivateNetworks(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, "<p>internal secret</p>")
	}))
	defer target.Close()
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/metadata", http.StatusFound)
	}))
	defer front.Close()

	// Direct connections to loopback, by address or by name, are refused.
	load := loadErr(BlockPrivateNetworks(true))
	err := load(target.URL)
	assert.ErrorIs(t, err, ErrBlockedAddress, "loopback IP")
	assert.Equal(t, 1, strings.Count(err.Error(), "html2pdf:"), "prefixed once: %v", err)
	byName := strings.Replace(target.URL, "127.0.0.1", "localhost", 1)
	assert.ErrorIs(t, load(byName), ErrBlockedAddress, "localhost")
	assert.NoError(t, loadErr()(target.URL), "guard off")

	// Pretend the front server is public: its redirect to the loopback
	// target must still be refused.
	frontPort := netip.MustParseAddrPort(front.Listener.Addr().String()).Port()
	publicFront := blockedAddr(func(ap netip.AddrPort) bool { return ap.Port() != frontPort && isPrivateAddr(ap.Addr()) })
	assert.ErrorIs(t, loadErr(BlockPrivateNetworks(true), publicFront)(front.URL), ErrBlockedAddress, "redirect")
	d := New()
	d.AddPage(front.URL)
	assert.Contains(t, texts(render(t, d).objs[0], 0), "internal secret", "guard off: redirect not followed")

	// A sub-resource on a private address is not loaded either.
	d = New(BlockPrivateNetworks(true), LoadMediaErrorHandling(LoadAbort))
	d.AddHTML(`<img src="` + target.URL + `/i.png">`)
	_, err = d.Bytes()
	assert.ErrorIs(t, err, ErrBlockedAddress, "sub-resource")
}

func TestBlockPrivateNetworksProxy(t *testing.T) {
	var mu sync.Mutex
	var seen []string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.URL.String())
		mu.Unlock()
		_, _ = fmt.Fprint(w, "<p>via proxy</p>")
	}))
	defer proxy.Close()

	// The proxy itself may live on a private address.
	d := New(Proxy(proxy.URL), BlockPrivateNetworks(true))
	d.AddPage("http://example.invalid/page")
	assert.Contains(t, texts(render(t, d).objs[0], 0), "via proxy", "proxied page")
	// Private literals and localhost are refused before reaching it.
	load := loadErr(Proxy(proxy.URL), BlockPrivateNetworks(true))
	for _, u := range []string{
		"http://127.0.0.1:9/", "http://169.254.169.254/latest/meta-data/", "http://[::1]/", "http://localhost/", "http://a.localhost/",
		// IPv4 literals the proxy reads as loopback that netip does not parse
		"http://127.1:9/", "http://2130706433:9/", "http://0x7f000001:9/", "http://0x7f.0.0.1:9/", "http://0177.0.0.1:9/",
		"http://0:9/", "http://127.0.0.1.:9/", "http://[::ffff:7f00:1]:9/", "http://1.2.3.4.5:9/", "http://99999999999:9/",
	} {
		assert.ErrorIs(t, load(u), ErrBlockedAddress, "%s through proxy", u)
	}
	mu.Lock()
	assert.Len(t, seen, 1, "proxy saw, want only the public request")
	mu.Unlock()

	// A request that bypasses the proxy is checked like any other, even to
	// the proxy's own address after a request went through the proxy.
	proxyHost := netip.MustParseAddrPort(proxy.Listener.Addr().String()).Addr().String()
	d = New(BlockPrivateNetworks(true))
	d.AddPage("http://example.invalid/page", Proxy(proxy.URL), BypassProxyFor(proxyHost))
	d.AddPage(proxy.URL+"/direct", Proxy(proxy.URL), BypassProxyFor(proxyHost))
	_, err := d.Bytes()
	require.ErrorIs(t, err, ErrBlockedAddress, "direct request to the proxy's address")
	mu.Lock()
	defer mu.Unlock()
	assert.Len(t, seen, 2, "proxy saw, want only the proxied page")
}

type recordingTransport struct{ urls []string }

func (rt *recordingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	rt.urls = append(rt.urls, req.URL.String())
	return &http.Response{
		StatusCode: 200, Status: "200 OK", Request: req,
		Header: http.Header{"Content-Type": {"text/html"}},
		Body:   http.NoBody,
	}, nil
}

func TestHTTPTransport(t *testing.T) {
	rt := &recordingTransport{}
	d := New(HTTPTransport(rt))
	d.AddPage("http://example.invalid/x")
	render(t, d)
	assert.Equal(t, []string{"http://example.invalid/x"}, rt.urls, "custom transport")
	// Transport-level options cannot be applied to an opaque RoundTripper.
	for _, o := range []Option{BlockPrivateNetworks(true), Proxy("proxy:3128"), SSLCrtPath("c.pem")} {
		assert.Error(t, loadErr(HTTPTransport(rt), o)("http://example.invalid/"), "want error combining a custom RoundTripper with a transport option")
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = fmt.Fprint(w, "ok") }))
	defer srv.Close()
	// An *http.Transport is cloned and guarded, keeping its own dialer.
	var dialed atomic.Int32
	tr := &http.Transport{DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		dialed.Add(1)
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}}
	assert.ErrorIs(t, loadErr(HTTPTransport(tr), BlockPrivateNetworks(true))(srv.URL), ErrBlockedAddress, "guarded custom transport")
	assert.Zero(t, dialed.Load(), "blocked address was dialed")
	assert.NoError(t, loadErr(HTTPTransport(tr))(srv.URL), "custom *http.Transport")
	assert.Equal(t, int32(1), dialed.Load(), "custom *http.Transport dials")
	assert.Nil(t, tr.Proxy, "caller's transport was modified")
	assert.NotNil(t, tr.DialContext, "caller's transport was modified")
	tr.DialTLSContext = tr.DialContext
	err := loadErr(HTTPTransport(tr), BlockPrivateNetworks(true))(srv.URL)
	assert.Error(t, err, "DialTLSContext with guard: want a configuration error")
	assert.NotErrorIs(t, err, ErrBlockedAddress, "DialTLSContext with guard: want a configuration error")
}

func TestMaxResourceSize(t *testing.T) {
	body := "<p>" + strings.Repeat("x", 2000) + "</p>"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/chunked" {
			_, _ = w.Write([]byte(body[:1000]))
			w.(http.Flusher).Flush()
			_, _ = w.Write([]byte(body[1000:]))
			return
		}
		_, _ = fmt.Fprint(w, body)
	}))
	defer srv.Close()
	file := filepath.Join(t.TempDir(), "big.html")
	require.NoError(t, os.WriteFile(file, []byte(body), 0o644))

	small := loadErr(MaxResourceSize(1024))
	for _, in := range []string{srv.URL, srv.URL + "/chunked", file} {
		err := small(in)
		assert.ErrorIs(t, err, ErrResourceTooLarge, in)
		assert.Equal(t, 1, strings.Count(err.Error(), "html2pdf:"), "prefixed once: %v", err)
		assert.NoError(t, loadErr(MaxResourceSize(int64(len(body))))(in), "%s at the limit", in)
		assert.NoError(t, loadErr()(in), "%s with the default limit", in)
	}
	l, err := newLoader(t.Context(), &globalOptions{MaxResourceSize: 3}, &pageOptions{}, nil)
	require.NoError(t, err)
	_, err = l.read(strings.NewReader("abcd"))
	assert.ErrorIs(t, err, ErrResourceTooLarge, "read")
}

func pngData(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, image.NewGray(image.Rect(0, 0, 4, 4))))
	return buf.Bytes()
}

func TestFileSystem(t *testing.T) {
	disk := t.TempDir()
	writePNG(t, filepath.Join(disk, "i.png"), 4, 4)
	diskPage := filepath.Join(disk, "p.html")
	require.NoError(t, os.WriteFile(diskPage, []byte("<p>disk</p>"), 0o644))

	fsys := fstest.MapFS{
		"site/index.html": {Data: []byte(`<link rel="stylesheet" href="style.css"><img src="img/i.png"><p>second</p>`)},
		"site/style.css":  {Data: []byte("p { page-break-before: always }")},
		"site/img/i.png":  {Data: pngData(t)},
		"other/x.css":     {Data: []byte("")},
	}
	page := func(opts ...PageOption) *objState {
		t.Helper()
		d := New(FileSystem(fsys))
		d.AddPage("site/index.html", opts...)
		return render(t, d).objs[0]
	}
	// Local file access rules apply inside the file system.
	st := page()
	assert.False(t, hasImage(st), "default: want sub-resources blocked")
	assert.Equal(t, 1, st.pages, "default: want sub-resources blocked")
	for name, opt := range map[string]PageOption{
		"EnableLocalFileAccess": EnableLocalFileAccess(true),
		"Allow":                 Allow("site"),
		"Allow root":            Allow("/"),
	} {
		st = page(opt)
		assert.True(t, hasImage(st), "%s: want image loaded", name)
		assert.Equal(t, 2, st.pages, "%s: want style sheet loaded", name)
	}
	st = page(Allow("other"), Allow("site/img"))
	assert.True(t, hasImage(st), "Allow(site/img): want the image")
	assert.Equal(t, 1, st.pages, "Allow(site/img): want only the image")
	st = page(EnableLocalFileAccess(true), UserStyleSheet("other/../site/style.css"))
	assert.Equal(t, 2, st.pages, "user style sheet from FS")

	// Paths are rooted in the file system and cannot leave it.
	for _, in := range []string{"/site/index.html", "../../site/index.html", "file:///site/index.html"} {
		assert.NoError(t, loadErr(FileSystem(fsys))(in), in)
	}
	assert.Error(t, loadErr(FileSystem(fsys))(diskPage), "page on disk loaded through FileSystem")
	d := New(FileSystem(fsys), EnableLocalFileAccess(true))
	d.AddHTML(`<img src="` + (&url.URL{Scheme: "file", Path: filepath.ToSlash(filepath.Join(disk, "i.png"))}).String() + `">` +
		`<img src="../../../../../../` + filepath.ToSlash(filepath.Join(disk, "i.png")) + `">`)
	assert.False(t, hasImage(render(t, d).objs[0]), "image on disk loaded through FileSystem")

	// In-memory HTML resolves against the root, or a BaseURL inside it.
	for _, base := range []string{"", "site/", "/site/"} {
		src := `<img src="site/img/i.png">`
		if base != "" {
			src = `<img src="img/i.png">`
		}
		d := New(FileSystem(fsys), EnableLocalFileAccess(true))
		d.AddHTML(src, BaseURL(base))
		assert.True(t, hasImage(render(t, d).objs[0]), "BaseURL %q: image not loaded", base)
	}

	// Oversized files in the file system are refused too.
	assert.ErrorIs(t, loadErr(FileSystem(fsys), MaxResourceSize(10))("site/index.html"), ErrResourceTooLarge, "oversized FS file")
}

// Hosts whose last label is a number are IPv4 addresses, as the WHATWG URL
// parser and the system resolver read them.
func TestParseIPv4Host(t *testing.T) {
	for host, want := range map[string]string{
		"127.1": "127.0.0.1", "2130706433": "127.0.0.1", "0x7f000001": "127.0.0.1", "0x7F.1": "127.0.0.1",
		"0177.0.0.1": "127.0.0.1", "0": "0.0.0.0", "10.0x10.1": "10.16.0.1", "1.2.3.0x": "1.2.3.0",
		"8.8.8.8": "8.8.8.8", "256.1": "invalid IP", "1.2.3.256": "invalid IP", "1.2.3.4.5": "invalid IP",
		"09": "invalid IP", "a.1": "invalid IP", "4294967296": "invalid IP",
	} {
		ip, numeric := parseIPv4Host(host)
		assert.True(t, numeric, host)
		assert.Equal(t, want, ip.String(), host)
	}
	for _, host := range []string{"example.com", "1.example", "0xg", "x1", "1x"} {
		_, numeric := parseIPv4Host(host)
		assert.False(t, numeric, host)
	}
}

// The guard asks the transport's Proxy function once per request, so one
// that rotates between proxies still has the dial of the proxy it chose
// exempted.
func TestBlockPrivateNetworksProxyCalledOnce(t *testing.T) {
	var proxies [2]*httptest.Server
	for i := range proxies {
		proxies[i] = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = fmt.Fprint(w, "<p>via proxy</p>")
		}))
		t.Cleanup(proxies[i].Close)
	}
	var calls atomic.Int32
	tr := &http.Transport{Proxy: func(*http.Request) (*url.URL, error) {
		return url.Parse(proxies[calls.Add(1)%2].URL)
	}}
	for range 4 {
		d := New(HTTPTransport(tr), BlockPrivateNetworks(true))
		d.AddPage("http://example.invalid/")
		_, err := d.Bytes()
		require.NoError(t, err)
	}
	assert.Equal(t, int32(4), calls.Load(), "Proxy calls")
}

// The bytes fetched for a whole conversion, across its objects and their
// resources, are bounded by MaxTotalResourceSize.
func TestMaxTotalResourceSize(t *testing.T) {
	css := "/*" + strings.Repeat("x", 996) + "*/" // 1000 bytes
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, ".css") {
			_, _ = fmt.Fprint(w, css)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = fmt.Fprint(w, `<link rel="stylesheet" href="a.css"><link rel="stylesheet" href="b.css"><p>x</p>`)
	}))
	defer srv.Close()
	page := len(`<link rel="stylesheet" href="a.css"><link rel="stylesheet" href="b.css"><p>x</p>`)
	one := int64(page + 2*len(css))

	convert := func(limit int64, pages int) error {
		d := New(MaxTotalResourceSize(limit))
		for i := range pages {
			d.AddPage(fmt.Sprintf("%s/p%d.html", srv.URL, i))
		}
		_, err := d.Bytes()
		return err
	}
	require.NoError(t, convert(one, 1), "at the limit")
	err := convert(one-1, 1)
	require.ErrorIs(t, err, ErrLimitExceeded, "one byte over, in a style sheet")
	assert.Equal(t, 1, strings.Count(err.Error(), "html2pdf:"), "prefixed once: %v", err)
	require.NoError(t, convert(2*one, 2), "two pages at the limit")
	assert.ErrorIs(t, convert(2*one-1, 2), ErrLimitExceeded, "two pages, one byte over")
	assert.ErrorIs(t, convert(int64(page)-1, 1), ErrLimitExceeded, "the page itself over")
	assert.NoError(t, convert(0, 3), "default limit")
}
