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
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path"
	"path/filepath"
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

// newLoader returns the loader of one object. Its HTTP transport comes from
// tr, shared with the other objects of the conversion; a nil tr builds one
// for this loader alone.
func newLoader(ctx context.Context, g *globalOptions, opts *pageOptions, tr *transports) (*loader, error) {
	l := &loader{ctx: ctx, g: g, opts: opts, cache: map[string]*cacheEntry{}}
	rt, err := tr.get(g, opts)
	if err != nil {
		return nil, err
	}
	l.client = &http.Client{Transport: rt, Timeout: defaultTimeout}
	if opts.Timeout < 0 {
		l.client.Timeout = 0
	} else if opts.Timeout > 0 {
		l.client.Timeout = opts.Timeout
	}
	return l, nil
}

// transports holds the HTTP transports of one conversion, one for each set
// of transport options, so that its objects share connections. close
// releases their idle connections when the conversion ends.
type transports struct {
	mu sync.Mutex
	m  map[transportKey]http.RoundTripper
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
		return newTransport(g, opts)
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	k := keyOf(opts)
	if rt, ok := t.m[k]; ok {
		return rt, nil
	}
	rt, err := newTransport(g, opts)
	if err != nil {
		return nil, err
	}
	if t.m == nil {
		t.m = map[transportKey]http.RoundTripper{}
	}
	t.m[k] = rt
	return rt, nil
}

// close closes the idle connections of the transports cloned for the
// conversion. Every *http.Transport in t is such a clone; any other
// RoundTripper is shared with the rest of the program and left alone.
func (t *transports) close() {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, rt := range t.m {
		if tr, ok := rt.(*http.Transport); ok {
			tr.CloseIdleConnections()
		}
	}
}

// newTransport builds the round tripper of a loader. HTTPTransport replaces
// http.DefaultTransport as the starting point; when it is an *http.Transport
// it is cloned and the proxy, client certificate and private network options
// are applied to the clone. Any other RoundTripper is used as is and cannot
// be combined with those options.
func newTransport(g *globalOptions, opts *pageOptions) (http.RoundTripper, error) {
	base := http.DefaultTransport
	if g.Transport != nil {
		base = g.Transport
	}
	tr, ok := base.(*http.Transport)
	if !ok {
		if g.BlockPrivateNetworks || needsHTTPTransport(opts) {
			return nil, optionError("HTTPTransport", errNeedsHTTPTransport)
		}
		return base, nil
	}
	tr = tr.Clone()
	if err := setProxy(tr, opts); err != nil {
		return nil, err
	}
	if err := setClientCert(tr, opts); err != nil {
		return nil, err
	}
	if g.BlockPrivateNetworks {
		if err := guardTransport(tr, g.Transport != nil); err != nil {
			return nil, optionError("HTTPTransport", err)
		}
	}
	return tr, nil
}

var (
	errProxyScheme = errors.New("unsupported proxy scheme")
	errProxyHost   = errors.New("proxy has no host")
	errHeaderName  = errors.New("invalid header name")
	errHeaderValue = errors.New("header value contains a line break or NUL")
)

// parseProxy parses a Proxy option: nil for "" and "none".
func parseProxy(s string) (*url.URL, error) {
	if s == "" || strings.EqualFold(s, "none") {
		return nil, nil //nolint:nilnil // no proxy is not an error
	}
	if !strings.Contains(s, "://") {
		s = "http://" + s
	}
	u, err := url.Parse(s)
	switch {
	case err != nil:
		return nil, err //nolint:wrapcheck // the option error names the option; url.Error quotes the value
	case u.Scheme != schemeHTTP && u.Scheme != schemeHTTPS && u.Scheme != "socks5" && u.Scheme != "socks5h":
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
	if strings.EqualFold(opts.Proxy, "none") {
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

// ---- private network guard ----

var (
	thisNetwork = netip.MustParsePrefix("0.0.0.0/8")
	sharedSpace = netip.MustParsePrefix("100.64.0.0/10") // carrier-grade NAT

	// blockedAddr decides which addresses BlockPrivateNetworks refuses. It
	// is a variable so that tests can let one loopback port through.
	blockedAddr = func(ap netip.AddrPort) bool { return isPrivateAddr(ap.Addr()) }
)

// isPrivateAddr reports whether a is an address BlockPrivateNetworks refuses.
func isPrivateAddr(a netip.Addr) bool {
	a = a.Unmap()
	return !a.IsValid() || a.IsLoopback() || a.IsPrivate() || a.IsUnspecified() ||
		a.IsLinkLocalUnicast() || a.IsLinkLocalMulticast() || a.IsInterfaceLocalMulticast() ||
		thisNetwork.Contains(a) || sharedSpace.Contains(a)
}

func blockedError(ip netip.Addr, host string) error {
	if host != "" && host != ip.String() {
		return fmt.Errorf("%w: %s (%s)", ErrBlockedAddress, host, ip)
	}
	return fmt.Errorf("%w: %s", ErrBlockedAddress, ip)
}

// dialFunc is the type of http.Transport.DialContext.
type dialFunc func(ctx context.Context, network, addr string) (net.Conn, error)

// netGuard holds the state of a guarded transport: the dialers it connects
// with once an address has been checked, and the proxies in use.
type netGuard struct {
	dial, proxyDial dialFunc
	proxies         sync.Map // host:port of the proxies in use
}

// guardTransport makes tr refuse connections to private network addresses.
// Host names are resolved once, every resolved address is checked and the
// connection is made to a checked address, so neither DNS rebinding nor
// redirects get past it; the default dialer re-checks the socket address.
// Connections to the proxy chosen by tr.Proxy are exempt, since the proxy
// resolves the destination itself; requests sent through a proxy are
// refused only when their host is a private IP literal or localhost.
func guardTransport(tr *http.Transport, custom bool) error {
	//nolint:staticcheck // SA1019: the deprecated hooks would bypass the guard too
	if tr.DialTLSContext != nil || tr.DialTLS != nil || tr.Dial != nil {
		return errGuardDialHooks
	}
	// A caller-supplied DialContext is kept and given checked IP addresses;
	// otherwise a dialer that re-checks the socket address is used, and a
	// plain one for the proxy.
	g := &netGuard{dial: tr.DialContext, proxyDial: tr.DialContext}
	if g.dial == nil || !custom {
		g.proxyDial = (&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}).DialContext
		d := &net.Dialer{
			Timeout:        30 * time.Second,
			KeepAlive:      30 * time.Second,
			ControlContext: checkSocketAddr,
		}
		g.dial = d.DialContext
	}
	if next := tr.Proxy; next != nil {
		tr.Proxy = g.proxy(next)
	}
	tr.DialContext = g.dialContext
	return nil
}

// checkSocketAddr is the net.Dialer control function of a guarded
// transport: it refuses to connect a socket to a private address.
func checkSocketAddr(_ context.Context, _, address string, _ syscall.RawConn) error {
	ap, err := netip.ParseAddrPort(address)
	if err != nil {
		return err //nolint:wrapcheck // a dial error from the net package, logged unchanged as part of the fetch error
	}
	if blockedAddr(ap) {
		return blockedError(ap.Addr(), "")
	}
	return nil
}

// proxy wraps the Proxy function of a guarded transport: it refuses
// requests for localhost or a private IP literal that would go through a
// proxy, and records the proxies it chooses so that dialContext lets
// connections to them through.
func (g *netGuard) proxy(next func(*http.Request) (*url.URL, error)) func(*http.Request) (*url.URL, error) {
	return func(req *http.Request) (*url.URL, error) {
		pu, err := next(req)
		if pu == nil || err != nil {
			return pu, err
		}
		host := req.URL.Hostname()
		if h := strings.ToLower(strings.TrimSuffix(host, ".")); h == "localhost" || strings.HasSuffix(h, ".localhost") {
			return nil, fmt.Errorf("%w: %s", ErrBlockedAddress, host)
		}
		if ip, err := netip.ParseAddr(host); err == nil && isPrivateAddr(ip) {
			return nil, blockedError(ip, "")
		}
		g.proxies.Store(proxyAddr(pu), true)
		return pu, nil
	}
}

// dialContext is the DialContext of a guarded transport.
func (g *netGuard) dialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	if _, ok := g.proxies.Load(addr); ok {
		return g.proxyDial(ctx, network, addr)
	}
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err //nolint:wrapcheck // a dial error from the net package, logged unchanged as part of the fetch error
	}
	port, err := strconv.ParseUint(portStr, 10, 16)
	if err != nil {
		return nil, fmt.Errorf("%w %q", errInvalidPort, addr)
	}
	var ips []netip.Addr
	if ip, err := netip.ParseAddr(host); err == nil {
		ips = []netip.Addr{ip}
	} else if ips, err = lookupHost(ctx, network, host); err != nil {
		return nil, err
	}
	if err := checkAddrs(ips, uint16(port), host); err != nil {
		return nil, err
	}
	err = fmt.Errorf("%w %s", errNoAddresses, host)
	for i, ip := range ips {
		c, dialErr := g.dial(ctx, network, netip.AddrPortFrom(ip.Unmap(), uint16(port)).String())
		if dialErr == nil {
			return c, nil
		}
		if i == 0 {
			err = dialErr
		}
	}
	return nil, err
}

// checkAddrs returns the error for the first of the addresses host
// resolved to that BlockPrivateNetworks refuses, if any.
func checkAddrs(ips []netip.Addr, port uint16, host string) error {
	for _, ip := range ips {
		if blockedAddr(netip.AddrPortFrom(ip, port)) {
			return blockedError(ip, host)
		}
	}
	return nil
}

// lookupHost returns the IP addresses of the host name host for the given
// network.
func lookupHost(ctx context.Context, network, host string) ([]netip.Addr, error) {
	ipNet := "ip"
	switch network {
	case "tcp4":
		ipNet = "ip4"
	case "tcp6":
		ipNet = "ip6"
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, ipNet, host)
	if err != nil {
		return nil, err //nolint:wrapcheck // a dial error from the net package, logged unchanged as part of the fetch error
	}
	return ips, nil
}

// proxyAddr is the host:port net/http dials for a proxy URL.
func proxyAddr(u *url.URL) string {
	port := u.Port()
	if port == "" {
		switch u.Scheme {
		case schemeHTTPS:
			port = "443"
		case "socks5", "socks5h":
			port = "1080"
		default:
			port = "80"
		}
	}
	return net.JoinHostPort(u.Hostname(), port)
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

// readLimited reads r to the end, failing if it holds more than max bytes.
func readLimited(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err //nolint:wrapcheck // the read error is reported unchanged as the resource's error
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%w of %d bytes", ErrResourceTooLarge, limit)
	}
	return data, nil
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
	schemeHTTP  = "http"
	schemeHTTPS = "https"
	schemeFile  = "file"
)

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
	return l.load(cacheKey(rawURL), main)
}

// cacheKey is the URL a fetch of rawURL loads and caches under.
func cacheKey(rawURL string) string {
	if i := strings.IndexByte(rawURL, '#'); i >= 0 && !datauri.Is(rawURL) {
		return rawURL[:i]
	}
	return rawURL
}

// load is fetch for a URL without fragment.
func (l *loader) load(rawURL string, main bool) *resource {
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
		// block forever, then let the panic continue.
		p := recover()
		e.res = &resource{url: rawURL, err: fmt.Errorf("%w %s: %v", errInternalLoad, rawURL, p)}
		close(e.done)
		if p != nil { // nil: runtime.Goexit, which carries on by itself
			panic(p)
		}
	}()
	r := l.fetchUncached(rawURL, main)
	if r.url == "" {
		r.url = rawURL
	}
	e.res = r
	return r
}

func (l *loader) fetchUncached(rawURL string, main bool) *resource {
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
		return l.fetchHTTP(u, main)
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
	data, err := readLimited(f, l.maxSize())
	return &resource{data: data, err: err, contentType: mime.TypeByExtension(filepath.Ext(name))}
}

// fetchHTTP makes the request for u.
func (l *loader) fetchHTTP(u *url.URL, main bool) *resource {
	resp, failed := l.do(u, main, l.challenged.Load() && l.isAuthHost(u))
	if failed != nil {
		return failed
	}
	if l.answersChallenge(u, resp) {
		closeQuietly(resp.Body)
		l.challenged.Store(true)
		if resp, failed = l.do(u, main, true); failed != nil {
			return failed
		}
	}
	defer closeQuietly(resp.Body)
	if limit := l.maxSize(); resp.ContentLength > limit {
		return &resource{err: fmt.Errorf("%w of %d bytes (Content-Length %d)", ErrResourceTooLarge, limit, resp.ContentLength)}
	}
	data, err := readLimited(resp.Body, l.maxSize())
	if err != nil {
		return &resource{err: err}
	}
	r := &resource{data: data, contentType: resp.Header.Get("Content-Type"), url: resp.Request.URL.String()}
	if resp.StatusCode >= 400 {
		r.err = &HTTPError{StatusCode: resp.StatusCode, URL: r.url}
	}
	return r
}

// do sends the request for u, with the basic-auth credentials when auth is
// set, or returns the failed resource.
func (l *loader) do(u *url.URL, main, auth bool) (*http.Response, *resource) {
	req, failed := l.newRequest(u, main)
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
func (l *loader) newRequest(u *url.URL, main bool) (req *http.Request, failed *resource) {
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
	l.setHeaders(req, main, ctype)
	return req, nil
}

// setHeaders sets the headers of a request: the content type of its body
// (ctype, or "" for none).
func (l *loader) setHeaders(req *http.Request, main bool, ctype string) {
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
