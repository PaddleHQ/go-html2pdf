package html2pdf

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"iter"
	"maps"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/PaddleHQ/go-html2pdf/internal/ascii"
	"github.com/PaddleHQ/go-html2pdf/internal/datauri"
)

const (
	defaultMaxResourceSize = 256 << 20
	defaultTimeout         = 30 * time.Second
)

// The errors of loading a document or resource. The conversion's error,
// or the message it logs, wraps them after the name of what failed to load.
var (
	// ErrResourceTooLarge is the error of a document or resource larger
	// than MaxResourceSize.
	ErrResourceTooLarge = errors.New("resource exceeds the maximum size")

	// ErrBlockedAddress is the error of a connection BlockPrivateNetworks
	// refuses.
	ErrBlockedAddress = errors.New("connection to a private network address blocked")

	// ErrLocalFileBlocked is the error of a local file that a document may
	// not read without EnableLocalFileAccess or Allow.
	ErrLocalFileBlocked = errors.New("access to local files is blocked (set EnableLocalFileAccess or Allow)")
)

// The errors of a load are not prefixed: the conversion wraps them in a
// message naming the document or resource that failed.
var (
	errInternalLoad       = errors.New("internal error loading")
	errNeedsHTTPTransport = errors.New("Proxy, BypassProxyFor, SSLCrtPath, SSLKeyPath and BlockPrivateNetworks " +
		"need an *http.Transport")
	errGuardDialHooks    = errors.New("BlockPrivateNetworks cannot be enforced with Dial, DialTLS or DialTLSContext set")
	errInvalidPort       = errors.New("invalid port in")
	errNoAddresses       = errors.New("no addresses for")
	errUnsupportedScheme = errors.New("unsupported URL scheme")
)

// HTTPError is the error of a load that received an HTTP error status (400
// or above). It is wrapped in the conversion's error; test for it with
// errors.As.
type HTTPError struct {
	StatusCode int
	URL        string // the URL that answered, after redirects
}

func (e *HTTPError) Error() string {
	return "HTTP status " + strconv.Itoa(e.StatusCode) + " " + http.StatusText(e.StatusCode)
}

type resource struct {
	data        []byte
	contentType string
	url         string // final URL after redirects
	err         error
}

// loader fetches a page object's document and its sub-resources. fetch and
// prefetch are safe for concurrent use; everything else about a loader is
// used by the conversion goroutine only.
type loader struct {
	ctx    context.Context //nolint:containedctx // a loader serves one conversion and fetches within its context
	g      *globalOptions
	opts   *pageOptions
	local  bool // the main document is a local file or in-memory HTML
	client *http.Client

	mu    sync.Mutex
	cache map[string]*cacheEntry

	fetched *atomic.Int64 // bytes fetched by the conversion, against MaxTotalResourceSize
	// shared is the Cache given with ResourceCache, nil when there is none
	// or this loader cannot use it; part is the partition it reads and
	// writes.
	shared *Cache
	part   cachePartition
	creds  bool // requests carry credentials (see hasCredentials)

	// authHost is the host and port of the first main document fetched, the
	// only one that may receive the basic-auth credentials; authSet says it
	// is known. challenged records that the host has asked for them once, so
	// later requests to it carry them, as a browser's auth cache does.
	authHost   string
	authSet    bool
	challenged atomic.Bool
}

// cacheEntry is one URL's slot in the loader's cache. The goroutine that
// creates it fetches the resource; others wait for done.
type cacheEntry struct {
	done chan struct{}
	res  *resource
}

// netShared is what the loaders of one conversion share: their HTTP
// transports, and the count of bytes they fetched.
type netShared struct {
	transports transports
	fetched    atomic.Int64
}

// newLoader returns the loader of one object. Its HTTP transport and byte
// count come from sh, shared with the other objects of the conversion; a nil
// sh gives the loader its own.
func newLoader(ctx context.Context, g *globalOptions, opts *pageOptions, sh *netShared) (*loader, error) {
	if sh == nil {
		sh = &netShared{}
	}
	l := &loader{ctx: ctx, g: g, opts: opts, cache: map[string]*cacheEntry{}, fetched: &sh.fetched}
	rt, err := sh.transports.get(g, opts)
	if err != nil {
		return nil, err
	}
	l.client = &http.Client{Transport: rt, Timeout: defaultTimeout}
	if opts.Timeout < 0 {
		l.client.Timeout = 0
	} else if opts.Timeout > 0 {
		l.client.Timeout = opts.Timeout
	}
	if g.Cache != nil {
		if part, ok := cachePartitionOf(g, opts); ok {
			l.shared, l.part, l.creds = g.Cache, part, hasCredentials(g, opts)
		}
	}
	return l, nil
}

// transports holds the HTTP transports of one conversion, one for each set
// of transport options, so that its objects share connections. close
// releases their idle connections when the conversion ends.
type transports struct {
	mu sync.Mutex
	m  map[transportKey]builtTransport
}

// builtTransport is a transport and whether the conversion built it for
// itself, as opposed to one shared with other conversions.
type builtTransport struct {
	rt    http.RoundTripper
	owned bool
}

// transportKey is the options a transport is built from.
type transportKey struct {
	proxy, bypass, crt, key, keyPassword string
}

func keyOf(opts *pageOptions) transportKey {
	return transportKey{
		proxy: opts.Proxy, bypass: strings.Join(opts.BypassProxyFor, "\x00"),
		crt: opts.SSLCrtPath, key: opts.SSLKeyPath, keyPassword: opts.SSLKeyPassword,
	}
}

// get returns the transport for opts, building it on first use.
func (t *transports) get(g *globalOptions, opts *pageOptions) (http.RoundTripper, error) {
	if t == nil {
		b, err := newTransport(g, opts)
		return b.rt, err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	k := keyOf(opts)
	if b, ok := t.m[k]; ok {
		return b.rt, nil
	}
	b, err := newTransport(g, opts)
	if err != nil {
		return nil, err
	}
	if t.m == nil {
		t.m = map[transportKey]builtTransport{}
	}
	t.m[k] = b
	return b.rt, nil
}

// close closes the idle connections of the transports cloned for the
// conversion; shared ones keep theirs for the next conversion.
func (t *transports) close() {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, b := range t.m {
		if !b.owned {
			continue
		}
		switch tr := b.rt.(type) {
		case *http.Transport:
			tr.CloseIdleConnections()
		case *guardedTransport:
			tr.CloseIdleConnections()
		}
	}
}

// newTransport builds the round tripper of a loader. HTTPTransport replaces
// http.DefaultTransport as the starting point. Without proxy or client
// certificate options it is used as is, so that its connections are reused
// across conversions; with BlockPrivateNetworks and no HTTPTransport, all
// conversions share one guarded clone of http.DefaultTransport. Otherwise
// an *http.Transport is cloned and the options are applied to the clone,
// which the conversion owns. Any other RoundTripper is used as is and
// cannot be combined with those options.
func newTransport(g *globalOptions, opts *pageOptions) (builtTransport, error) {
	base := http.DefaultTransport
	if g.Transport != nil {
		base = g.Transport
	}
	tr, ok := base.(*http.Transport)
	if !ok {
		if g.BlockPrivateNetworks || needsHTTPTransport(opts) {
			return builtTransport{}, optionError("HTTPTransport", errNeedsHTTPTransport)
		}
		return builtTransport{rt: base}, nil
	}
	if !needsHTTPTransport(opts) {
		if bt, ok, err := sharedTransport(g, tr); ok {
			return bt, err
		}
	}
	return ownedTransport(g, tr.Clone(), opts)
}

// sharedTransport returns the round tripper that conversions without
// proxy or client certificate options share, and whether they can share
// one: tr itself, or with BlockPrivateNetworks and no HTTPTransport one
// guarded clone of http.DefaultTransport.
func sharedTransport(g *globalOptions, tr *http.Transport) (bt builtTransport, ok bool, err error) {
	switch {
	case !g.BlockPrivateNetworks:
		return builtTransport{rt: tr}, true, nil
	case g.Transport == nil && g.BlockedAddr == nil:
		gt, err := sharedGuardedTransport(tr)
		if err != nil {
			return builtTransport{}, true, optionError("HTTPTransport", err)
		}
		return builtTransport{rt: gt}, true, nil
	}
	return builtTransport{}, false, nil
}

// ownedTransport applies the proxy, client certificate and private network
// options to tr, a clone that the conversion owns.
func ownedTransport(g *globalOptions, tr *http.Transport, opts *pageOptions) (builtTransport, error) {
	if err := setProxy(tr, opts); err != nil {
		return builtTransport{}, err
	}
	if err := setClientCert(tr, opts); err != nil {
		return builtTransport{}, err
	}
	if g.BlockPrivateNetworks {
		gt, err := guardTransport(tr, g.Transport != nil, g.BlockedAddr)
		if err != nil {
			return builtTransport{}, optionError("HTTPTransport", err)
		}
		return builtTransport{rt: gt, owned: true}, nil
	}
	return builtTransport{rt: tr, owned: true}, nil
}

// guarded caches the guarded clone of http.DefaultTransport that
// conversions share.
var guarded struct {
	mu   sync.Mutex
	base *http.Transport
	gt   *guardedTransport
}

// sharedGuardedTransport returns the guarded clone of base, which is
// http.DefaultTransport, building it on first use or when the program has
// replaced http.DefaultTransport since.
func sharedGuardedTransport(base *http.Transport) (*guardedTransport, error) {
	guarded.mu.Lock()
	defer guarded.mu.Unlock()
	if guarded.base != base {
		gt, err := guardTransport(base.Clone(), false, nil)
		if err != nil {
			return nil, err
		}
		guarded.base, guarded.gt = base, gt
	}
	return guarded.gt, nil
}

var (
	errProxyScheme = errors.New("unsupported proxy scheme")
	errProxyHost   = errors.New("proxy has no host")
	errHeaderName  = errors.New("invalid header name")
	errHeaderValue = errors.New("header value contains a line break or NUL")
)

// parseProxy parses a Proxy option: nil for "" and "none".
func parseProxy(s string) (*url.URL, error) {
	if s == "" || strings.EqualFold(s, proxyNone) {
		return nil, nil //nolint:nilnil // no proxy is not an error
	}
	if !strings.Contains(s, "://") {
		s = "http://" + s
	}
	u, err := url.Parse(s)
	switch {
	case err != nil:
		return nil, err //nolint:wrapcheck // the option error names the option; url.Error quotes the value
	case u.Scheme != schemeHTTP && u.Scheme != schemeHTTPS && u.Scheme != schemeSOCKS5 && u.Scheme != schemeSOCKS5H:
		return nil, fmt.Errorf("%w %q", errProxyScheme, u.Scheme)
	case u.Hostname() == "":
		return nil, fmt.Errorf("%w: %q", errProxyHost, s)
	}
	return u, nil
}

// checkHeader checks the name and value of a CustomHeader.
func checkHeader(name, value string) error {
	if name == "" || strings.IndexFunc(name, func(r rune) bool { return !isTokenChar(r) }) >= 0 {
		return fmt.Errorf("%w %q", errHeaderName, name)
	}
	if strings.ContainsAny(value, "\r\n\x00") {
		return fmt.Errorf("%w: %q", errHeaderValue, value)
	}
	return nil
}

// isTokenChar reports whether r may appear in an HTTP token (RFC 9110).
func isTokenChar(r rune) bool {
	return r < utf8.RuneSelf && (ascii.IsLetter(byte(r)) || ascii.IsDigit(byte(r)) || strings.ContainsRune("!#$%&'*+-.^_`|~", r))
}

// needsHTTPTransport reports whether opts set options that only an
// *http.Transport can apply.
func needsHTTPTransport(opts *pageOptions) bool {
	return opts.Proxy != "" || len(opts.BypassProxyFor) > 0 || opts.SSLCrtPath != "" || opts.SSLKeyPath != ""
}

// setProxy applies the Proxy and BypassProxyFor options to tr.
func setProxy(tr *http.Transport, opts *pageOptions) error {
	if strings.EqualFold(opts.Proxy, proxyNone) {
		tr.Proxy = nil
		return nil
	}
	pu, err := parseProxy(opts.Proxy)
	if err != nil {
		return optionError("Proxy", err)
	}
	if pu == nil {
		return nil
	}
	bypass := opts.BypassProxyFor
	tr.Proxy = func(req *http.Request) (*url.URL, error) {
		for _, h := range bypass {
			if strings.EqualFold(h, req.URL.Hostname()) {
				return nil, nil //nolint:nilnil // http.Transport.Proxy: a nil URL and no error mean no proxy
			}
		}
		return pu, nil
	}
	return nil
}

// setClientCert applies the SSLCrtPath, SSLKeyPath and SSLKeyPassword
// options to tr.
func setClientCert(tr *http.Transport, opts *pageOptions) error {
	if opts.SSLCrtPath == "" && opts.SSLKeyPath == "" {
		return nil
	}
	cert, err := loadClientCert(opts.SSLCrtPath, opts.SSLKeyPath, opts.SSLKeyPassword)
	if err != nil {
		return err
	}
	if tr.TLSClientConfig == nil {
		tr.TLSClientConfig = &tls.Config{}
	} else {
		tr.TLSClientConfig = tr.TLSClientConfig.Clone()
	}
	tr.TLSClientConfig.Certificates = []tls.Certificate{cert}
	return nil
}

func loadClientCert(crtPath, keyPath, password string) (tls.Certificate, error) {
	crt, err := os.ReadFile(crtPath) //nolint:gosec // G304: reading the certificate file the caller named is the purpose
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("html2pdf: reading client certificate: %w", err)
	}
	key, err := os.ReadFile(keyPath) //nolint:gosec // G304: reading the key file the caller named is the purpose
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("html2pdf: reading client key: %w", err)
	}
	if password != "" {
		block, _ := pem.Decode(key)
		if block != nil && x509.IsEncryptedPEMBlock(block) { //nolint:staticcheck // SA1019: wkhtmltopdf accepts legacy PEM encryption
			der, err := x509.DecryptPEMBlock(block, []byte(password)) //nolint:staticcheck // SA1019: as wkhtmltopdf does
			if err != nil {
				return tls.Certificate{}, fmt.Errorf("html2pdf: decrypting client key: %w", err)
			}
			key = pem.EncodeToMemory(&pem.Block{Type: block.Type, Bytes: der})
		}
	}
	cert, err := tls.X509KeyPair(crt, key)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("html2pdf: loading client certificate: %w", err)
	}
	return cert, nil
}

// inputURL turns a command-line style input (URL or file name) into a URL.
func inputURL(input string) string {
	if isURL(input) {
		return input
	}
	abs, err := filepath.Abs(input)
	if err != nil {
		abs = input
	}
	return fileURL(abs)
}

func isURL(input string) bool {
	if u, err := url.Parse(input); err == nil && len(u.Scheme) > 1 {
		switch u.Scheme {
		case schemeHTTP, schemeHTTPS, schemeFile, "data":
			return true
		}
	}
	return false
}

// inputURL is like the function of the same name, except that with a
// FileSystem a bare path names a file in it, relative to its root.
func (l *loader) inputURL(input string) string {
	if l.opts.FS == nil || isURL(input) {
		return inputURL(input)
	}
	return (&url.URL{Scheme: schemeFile, Path: path.Clean("/" + filepath.ToSlash(input))}).String()
}

// fsName turns the path of a file URL into a name in a FileSystem. Every
// path is taken relative to the root of the file system and cannot leave it.
func fsName(p string) string {
	name := strings.TrimPrefix(path.Clean("/"+p), "/")
	if name == "" {
		return "."
	}
	return name
}

// read reads a document or resource to the end. It fails if it holds more
// than MaxResourceSize bytes, or than is left of MaxTotalResourceSize for
// the conversion, which every byte read counts against as it arrives, so
// that concurrent prefetches cannot each read the whole remaining budget.
func (l *loader) read(r io.Reader) ([]byte, error) {
	limit, total := l.maxSize(), or(l.g.MaxTotalResourceSize, DefaultMaxTotalResourceSize)
	cr := &countingReader{r: io.LimitReader(r, limit+1), n: l.fetched, max: total}
	data, err := io.ReadAll(cr)
	if cr.over {
		return nil, fmt.Errorf("%w: bytes fetched (limit %d)", ErrLimitExceeded, total)
	}
	if err != nil {
		return nil, err //nolint:wrapcheck // the read error is reported unchanged as the resource's error
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%w of %d bytes", ErrResourceTooLarge, limit)
	}
	return data, nil
}

// maxCountedRead bounds one read of a countingReader, and so how far the
// loads in flight can take the count past its maximum.
const maxCountedRead = 32 << 10

// countingReader adds the bytes it reads to n, shared by the loads of a
// conversion, and stops with over set once n passes max.
type countingReader struct {
	r    io.Reader
	n    *atomic.Int64
	max  int64
	over bool
}

func (c *countingReader) Read(p []byte) (int, error) {
	left := c.max - c.n.Load()
	if left < 0 {
		c.over = true
		return 0, ErrLimitExceeded
	}
	p = p[:min(int64(len(p)), left+1, maxCountedRead)]
	n, err := c.r.Read(p)
	if c.n.Add(int64(n)) > c.max {
		c.over = true
		return n, ErrLimitExceeded
	}
	return n, err //nolint:wrapcheck // io.EOF must reach io.ReadAll unwrapped
}

// closeQuietly closes c and discards the error: it is used for files opened
// read-only and for response bodies, whose data has been read by then.
func closeQuietly(c io.Closer) { _ = c.Close() }

func (l *loader) maxSize() int64 {
	if l.g.MaxResourceSize > 0 {
		return l.g.MaxResourceSize
	}
	return defaultMaxResourceSize
}

func fileURL(name string) string {
	p := filepath.ToSlash(name)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return (&url.URL{Scheme: schemeFile, Path: p}).String()
}

func filePath(u *url.URL) string {
	p := u.Path
	if len(p) > 2 && p[0] == '/' && p[2] == ':' { // /C:/…
		p = p[1:]
	}
	return filepath.FromSlash(p)
}

// URL schemes the loader handles.
const (
	schemeHTTP   = "http"
	schemeHTTPS  = "https"
	schemeFile   = "file"
	schemeSOCKS5 = "socks5"
	// schemeSOCKS5H is socks5 with names resolved by the proxy; net/http
	// treats both alike.
	schemeSOCKS5H = "socks5h"
)

// proxyNone is the Proxy value that disables the environment's proxy.
const proxyNone = "none"

func (l *loader) localAllowed(name string) bool {
	if !l.local {
		return false
	}
	if l.opts.EnableLocalFileAccess {
		return true
	}
	if l.opts.FS != nil { // the name and the Allow folders are names in the FS
		return l.fsAllowed(fsName(name))
	}
	for range l.allowedRoots(name) {
		return true
	}
	return false
}

// fsAllowed reports whether Allow lets a page read the file with the given
// name in the FileSystem.
func (l *loader) fsAllowed(name string) bool {
	for _, dir := range l.opts.Allow {
		d := fsName(filepath.ToSlash(dir))
		if d == "." || name == d || strings.HasPrefix(name, d+"/") {
			return true
		}
	}
	return false
}

// allowedRoots yields each Allow folder whose tree names the local file,
// with the file's name relative to it. The check is lexical; openLocal opens
// the file through an os.Root of the folder.
func (l *loader) allowedRoots(name string) iter.Seq2[string, string] {
	return func(yield func(dir, rel string) bool) {
		abs, err := filepath.Abs(name)
		if err != nil {
			return
		}
		for _, dir := range l.opts.Allow {
			d, err := filepath.Abs(dir)
			if err != nil {
				continue
			}
			rel, err := filepath.Rel(d, abs)
			if err != nil || !filepath.IsLocal(rel) {
				continue
			}
			if !yield(d, rel) {
				return
			}
		}
	}
}

// openLocal opens a local file for a fetch. Main documents, and any file of
// a local document when EnableLocalFileAccess is set, open directly. Other
// files must be in an Allow folder and open through an os.Root of it, so
// that a symbolic link or ".." inside the folder cannot lead out of it. With
// a FileSystem every file opens from it.
//
// A file that is not the main document must be a regular file: a named pipe
// or a device could block the conversion past its context, and opening it
// does not block because of O_NONBLOCK.
func (l *loader) openLocal(name string, main bool) (fs.File, error) {
	if !main && !l.localAllowed(name) {
		return nil, ErrLocalFileBlocked
	}
	if l.opts.FS != nil {
		return l.openFS(name, main)
	}
	if main {
		return os.Open(name) //nolint:gosec,wrapcheck // G304: the page itself; the PathError names the file
	}
	if l.opts.EnableLocalFileAccess {
		f, err := os.OpenFile(name, os.O_RDONLY|oNonblock, 0) //nolint:gosec // G304: local file access is enabled
		return regularFile(f, err)
	}
	err := ErrLocalFileBlocked
	for dir, rel := range l.allowedRoots(name) {
		f, rerr := openInRoot(dir, rel)
		if rerr == nil {
			return regularFile(f, nil)
		}
		if errors.Is(rerr, fs.ErrNotExist) {
			err = rerr
		}
	}
	return nil, err
}

// openInRoot opens rel read-only and without blocking inside the folder dir.
func openInRoot(dir, rel string) (*os.File, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err //nolint:wrapcheck // the PathError names the folder
	}
	defer closeQuietly(root)
	return root.OpenFile(rel, os.O_RDONLY|oNonblock, 0) //nolint:wrapcheck // the PathError names the file
}

var errNotRegular = errors.New("not a regular file")

// openFS opens a file from the FileSystem. fs.FS has no non-blocking open,
// so a file that is not the main document is looked at before it is opened.
func (l *loader) openFS(name string, main bool) (fs.File, error) {
	n := fsName(filepath.ToSlash(name))
	if !main {
		fi, err := fs.Stat(l.opts.FS, n)
		if err != nil {
			return nil, err //nolint:wrapcheck // the PathError names the file
		}
		if !fi.Mode().IsRegular() {
			return nil, fmt.Errorf("%w: %s", errNotRegular, name)
		}
	}
	return l.opts.FS.Open(n) //nolint:wrapcheck // the PathError names the file
}

// regularFile returns f when it is a regular file, and closes it otherwise.
func regularFile(f *os.File, err error) (fs.File, error) {
	if err != nil {
		return nil, err //nolint:wrapcheck // the PathError names the file
	}
	fi, err := f.Stat()
	if err == nil && !fi.Mode().IsRegular() {
		err = fmt.Errorf("%w: %s", errNotRegular, f.Name())
	}
	if err != nil {
		closeQuietly(f)
		return nil, err //nolint:wrapcheck // the PathError names the file
	}
	return f, nil
}

// fetch loads a URL. main marks documents named explicitly by the caller
// (the page itself, header/footer HTML, the user style sheet), which are
// exempt from the local file access restrictions and receive the POST data
// and custom headers.
//
// Results are cached by URL (without fragment), errors included, and
// concurrent calls for the same URL share one load.
func (l *loader) fetch(rawURL string, main bool) *resource {
	return l.load(cacheKey(rawURL), main, false, 0)
}

// fetchKind is fetch (with main=false) for a sub-resource of the given kind,
// which may come from, and is offered to, the shared Cache.
func (l *loader) fetchKind(rawURL string, kind CacheKind) *resource {
	return l.load(cacheKey(rawURL), false, false, kind)
}

// fetchFont is fetchKind for an @font-face source, which is served from
// the PreloadFont data when there is some for it.
func (l *loader) fetchFont(rawURL string) *resource {
	if data := l.preloaded(rawURL); data != nil {
		return &resource{data: data, url: rawURL}
	}
	return l.fetchKind(rawURL, CacheFonts)
}

// preloaded returns the PreloadFont data for a URL, or nil.
func (l *loader) preloaded(rawURL string) []byte {
	if len(l.opts.Preload) == 0 {
		return nil
	}
	u := cacheKey(rawURL)
	for _, p := range slices.Backward(l.opts.Preload) { // the last one given wins
		if cacheKey(p.url) == u {
			return p.data
		}
	}
	return nil
}

// cacheKey is the URL a fetch of rawURL loads and caches under.
func cacheKey(rawURL string) string {
	if i := strings.IndexByte(rawURL, '#'); i >= 0 && !datauri.Is(rawURL) {
		return rawURL[:i]
	}
	return rawURL
}

// load is fetch for a URL without fragment. With contain set, a panic while
// loading becomes the resource's error instead of propagating: prefetch
// workers run on their own goroutines, where nothing could recover it.
// kind is the kind of a cacheable sub-resource (see fetchKind), or 0.
func (l *loader) load(rawURL string, main, contain bool, kind CacheKind) *resource {
	l.mu.Lock()
	if e, ok := l.cache[rawURL]; ok {
		l.mu.Unlock()
		<-e.done
		return e.res
	}
	e := &cacheEntry{done: make(chan struct{})}
	l.cache[rawURL] = e
	l.mu.Unlock()

	defer func() {
		if e.res != nil {
			close(e.done)
			return
		}
		// fetchUncached panicked: settle the entry so that waiters do not
		// block forever, then either contain the panic or let it continue.
		p := recover()
		e.res = &resource{url: rawURL, err: fmt.Errorf("%w %s: %v", errInternalLoad, rawURL, p)}
		close(e.done)
		if !contain && p != nil { // nil: runtime.Goexit, which carries on by itself
			panic(p)
		}
	}()
	r := l.fetchUncached(rawURL, main, kind)
	if r.url == "" {
		r.url = rawURL
	}
	e.res = r
	return r
}

// defaultPrefetchWorkers bounds the concurrent loads of one prefetch call.
const defaultPrefetchWorkers = 6

// prefetchWorkers returns the bound in force: the PrefetchWorkers test seam
// when set, where a negative number disables prefetching.
func (l *loader) prefetchWorkers() int {
	return max(or(l.g.PrefetchWorkers, defaultPrefetchWorkers), 0)
}

// prefetch loads sub-resources concurrently into the cache so that the
// sequential conversion code finds them there. It must only be given URLs
// that the conversion is certain to fetch with main=false, each with the
// kind it will be fetched as (fetchKind or fetchFont; 0 for fetch): it makes
// no request that would not have been made anyway, only makes them sooner.
// Only http and https URLs are loaded; local files and data URLs are cheap
// enough to load when needed. Errors are cached like any fetch result and
// reported by the sequential code, which also does all of the logging.
//
// prefetch returns once every load it started has finished.
func (l *loader) prefetch(reqs []fetchReq) {
	if l.prefetchWorkers() == 0 || l.ctx.Err() != nil {
		return
	}
	var todo []fetchReq
	seen := map[string]bool{}
	l.mu.Lock()
	for _, r := range reqs {
		u := cacheKey(r.url)
		if seen[u] || !l.prefetchable(u, r.kind) {
			continue
		}
		seen[u] = true
		if _, ok := l.cache[u]; !ok {
			todo = append(todo, fetchReq{u, r.kind})
		}
	}
	l.mu.Unlock()
	if len(todo) < 2 { // nothing to overlap
		return
	}
	l.loadAll(todo)
}

// prefetchable reports whether prefetch loads URL u, a sub-resource of the
// given kind: a remote one that is not preloaded.
func (l *loader) prefetchable(u string, kind CacheKind) bool {
	return isRemote(u) && (kind != CacheFonts || l.preloaded(u) == nil)
}

// loadAll loads todo on up to prefetchWorkers() goroutines, stopping early
// when the conversion's context is done, and returns once every load it
// started has finished.
func (l *loader) loadAll(todo []fetchReq) {
	work := make(chan fetchReq)
	var wg sync.WaitGroup
	for range min(l.prefetchWorkers(), len(todo)) {
		wg.Go(func() {
			for r := range work {
				l.load(r.url, false, true, r.kind)
			}
		})
	}
feed:
	for _, u := range todo {
		select {
		case work <- u:
		case <-l.ctx.Done():
			break feed // leave the rest to the sequential code
		}
	}
	close(work)
	wg.Wait()
}

// fetchReq is a URL to prefetch, with the kind of sub-resource it is (see
// fetchKind), or 0.
type fetchReq struct {
	url  string
	kind CacheKind
}

// ofKind returns prefetch requests for URLs of one kind.
func ofKind(kind CacheKind, urls []string) []fetchReq {
	reqs := make([]fetchReq, len(urls))
	for i, u := range urls {
		reqs[i] = fetchReq{u, kind}
	}
	return reqs
}

func isRemote(u string) bool {
	scheme, _, ok := strings.Cut(u, ":")
	return ok && (strings.EqualFold(scheme, schemeHTTP) || strings.EqualFold(scheme, schemeHTTPS))
}

func (l *loader) fetchUncached(rawURL string, main bool, kind CacheKind) *resource {
	if err := l.ctx.Err(); err != nil {
		return &resource{err: err}
	}
	if datauri.Is(rawURL) {
		return decodeDataURL(rawURL)
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return &resource{err: err}
	}
	if main {
		l.notePage(u)
	}
	switch u.Scheme {
	case schemeFile, "":
		return l.fetchFile(u, rawURL, main)
	case schemeHTTP, schemeHTTPS:
		if kind != 0 && l.shared != nil && l.shared.kinds&kind != 0 {
			return l.fetchCached(u)
		}
		r, _ := l.fetchHTTP(u, main, nil)
		return r
	}
	return &resource{err: fmt.Errorf("%w %q", errUnsupportedScheme, u.Scheme)}
}

// fetchFile loads a file URL, or a bare file name (rawURL, when u has no
// scheme), from the FileSystem or the local file system.
func (l *loader) fetchFile(u *url.URL, rawURL string, main bool) *resource {
	name := filePath(u)
	if l.opts.FS != nil {
		name = u.Path
	}
	if u.Scheme == "" {
		name = rawURL
	}
	f, err := l.openLocal(name, main)
	if err != nil {
		return &resource{err: err}
	}
	defer closeQuietly(f)
	data, err := l.read(f)
	return &resource{data: data, err: err, contentType: mime.TypeByExtension(filepath.Ext(name))}
}

// httpReply is what is kept of a response once its body has been read and
// closed. The zero value stands for no response.
type httpReply struct {
	received      bool
	status        int
	header        http.Header
	contentLength int64
}

// fetchHTTP makes the request for u. cond holds the conditional request
// headers of a revalidation, or is nil. The status and header of the
// response are returned along with the resource when one arrived.
func (l *loader) fetchHTTP(u *url.URL, main bool, cond http.Header) (*resource, httpReply) {
	resp, failed := l.do(u, main, cond, l.challenged.Load() && l.isAuthHost(u))
	if failed != nil {
		return failed, httpReply{}
	}
	if l.answersChallenge(u, resp) {
		closeQuietly(resp.Body)
		l.challenged.Store(true)
		if resp, failed = l.do(u, main, cond, true); failed != nil {
			return failed, httpReply{}
		}
	}
	defer closeQuietly(resp.Body)
	if limit := l.maxSize(); resp.ContentLength > limit {
		return &resource{err: fmt.Errorf("%w of %d bytes (Content-Length %d)", ErrResourceTooLarge, limit, resp.ContentLength)}, httpReply{}
	}
	data, err := l.read(resp.Body)
	if err != nil {
		return &resource{err: err}, httpReply{}
	}
	r := &resource{data: data, contentType: resp.Header.Get("Content-Type"), url: resp.Request.URL.String()}
	if resp.StatusCode >= 400 {
		r.err = &HTTPError{StatusCode: resp.StatusCode, URL: r.url}
	}
	return r, httpReply{received: true, status: resp.StatusCode, header: resp.Header, contentLength: resp.ContentLength}
}

// do sends the request for u, with the basic-auth credentials when auth is
// set, or returns the failed resource.
func (l *loader) do(u *url.URL, main bool, cond http.Header, auth bool) (*http.Response, *resource) {
	req, failed := l.newRequest(u, main, cond)
	if failed != nil {
		return nil, failed
	}
	if auth {
		req.SetBasicAuth(l.opts.HTTPUsername, l.opts.HTTPPassword)
	}
	resp, err := l.client.Do(req)
	if err != nil {
		return nil, &resource{err: err}
	}
	return resp, nil
}

// notePage records the host of the first main document the loader fetches:
// the page whose server may receive the basic-auth credentials.
func (l *loader) notePage(u *url.URL) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.authSet {
		l.authHost, l.authSet = u.Host, true
	}
}

// isAuthHost reports whether a request to u may carry the basic-auth
// credentials: it goes over HTTP to the page's host and port.
func (l *loader) isAuthHost(u *url.URL) bool {
	if l.opts.HTTPUsername == "" || (u.Scheme != schemeHTTP && u.Scheme != schemeHTTPS) {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.authSet && l.authHost != "" && strings.EqualFold(u.Host, l.authHost)
}

// answersChallenge reports whether the response to an unauthenticated
// request for u is a Basic challenge from the page's host, which the
// credentials answer. A request that was redirected to another host is not
// answered.
func (l *loader) answersChallenge(u *url.URL, resp *http.Response) bool {
	if resp.StatusCode != http.StatusUnauthorized || resp.Request.Header.Get("Authorization") != "" {
		return false
	}
	if !l.isAuthHost(u) || !strings.EqualFold(resp.Request.URL.Host, u.Host) {
		return false
	}
	for _, c := range resp.Header.Values("WWW-Authenticate") {
		if len(c) >= 5 && strings.EqualFold(c[:5], "basic") && (len(c) == 5 || c[5] == ' ') {
			return true
		}
	}
	return false
}

// newRequest builds the request for u, or returns the failed resource when
// it cannot.
func (l *loader) newRequest(u *url.URL, main bool, cond http.Header) (req *http.Request, failed *resource) {
	o := l.opts
	method, ctype := http.MethodGet, ""
	var body io.Reader
	if main && (len(o.Post) > 0 || len(o.PostFiles) > 0) {
		method = http.MethodPost
		if body, ctype, failed = postBody(o); failed != nil {
			return nil, failed
		}
	}
	req, err := http.NewRequestWithContext(l.ctx, method, u.String(), body)
	if err != nil {
		return nil, &resource{err: err}
	}
	l.setHeaders(req, main, ctype, cond)
	return req, nil
}

// setHeaders sets the headers of a request: the content type of its body
// (ctype, or "" for none) and the conditional headers cond, which may be
// nil.
func (l *loader) setHeaders(req *http.Request, main bool, ctype string, cond http.Header) {
	o := l.opts
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; go-html2pdf)")
	if main || o.CustomHeaderPropagation {
		for _, h := range o.CustomHeaders {
			req.Header.Set(h.Name, h.Value)
		}
	}
	maps.Copy(req.Header, cond)
}

// postBody returns the body of a POST request with the Post and PostFile
// fields of o, and its content type, or the failed resource when it cannot
// be built.
func postBody(o *pageOptions) (body io.Reader, ctype string, failed *resource) {
	if len(o.PostFiles) == 0 {
		form := url.Values{}
		for _, p := range o.Post {
			form.Add(p.Name, p.Value)
		}
		return strings.NewReader(form.Encode()), "application/x-www-form-urlencoded", nil
	}
	return multipartBody(o)
}

// multipartBody is postBody for a request that uploads files.
func multipartBody(o *pageOptions) (body io.Reader, ctype string, failed *resource) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for _, p := range o.Post {
		if err := mw.WriteField(p.Name, p.Value); err != nil {
			return nil, "", &resource{err: err}
		}
	}
	for _, p := range o.PostFiles {
		data, err := os.ReadFile(p.Value) //nolint:gosec // G304: reading the file the caller named with PostFile is the purpose
		if err != nil {
			return nil, "", &resource{err: err}
		}
		fw, err := mw.CreateFormFile(p.Name, filepath.Base(p.Value))
		if err != nil {
			return nil, "", &resource{err: err}
		}
		if _, err := fw.Write(data); err != nil {
			return nil, "", &resource{err: err}
		}
	}
	if err := mw.Close(); err != nil {
		return nil, "", &resource{err: err}
	}
	return &buf, mw.FormDataContentType(), nil
}

// decodeDataURL loads a data: URL.
func decodeDataURL(s string) *resource {
	mt, data, err := datauri.Decode(s)
	return &resource{url: "data:", contentType: mt, data: data, err: err}
}
