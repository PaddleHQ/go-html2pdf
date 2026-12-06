package html2pdf

import (
	"container/list"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/PaddleHQ/go-html2pdf/internal/ascii"
	"github.com/PaddleHQ/go-html2pdf/internal/font"
)

// Defaults of a Cache.
const (
	// DefaultCacheTTL is how long a response that carries no freshness
	// information of its own (no Cache-Control max-age and no Expires
	// header) stays fresh.
	DefaultCacheTTL = 5 * time.Minute
	// DefaultCacheErrorTTL is how long a failed fetch is remembered.
	DefaultCacheErrorTTL = 10 * time.Second
)

// cacheEntryOverhead approximates the memory a Cache entry takes besides
// its data and strings: the entry, its list element and its map slot.
const cacheEntryOverhead = 256

// CacheKind is a set of the kinds of content a Cache holds.
type CacheKind uint8

// Kinds of content a Cache can hold.
const (
	// CacheImages caches the images of <img> elements, CSS backgrounds and
	// SVG documents.
	CacheImages CacheKind = 1 << iota
	// CacheFonts caches the font files of @font-face rules.
	CacheFonts
	// CacheStyleSheets caches the style sheets of <link rel=stylesheet>
	// elements and @import rules (the user style sheet is never cached).
	CacheStyleSheets
	// CacheDecodedFonts caches @font-face fonts after decoding and parsing,
	// keyed by a hash of their bytes, so that a font seen before is not
	// decoded (WOFF2 Brotli and glyf transform) or parsed again, whether it
	// was fetched or given with PreloadFont.
	CacheDecodedFonts

	// CacheAll is every kind, the default.
	CacheAll = CacheImages | CacheFonts | CacheStyleSheets | CacheDecodedFonts
)

// Cache is an in-memory cache of the sub-resources that conversions fetch
// over HTTP and HTTPS (images, @font-face fonts and style sheets) and of
// decoded fonts, shared by every conversion it is given to with
// ResourceCache. It is safe for concurrent use by any number of
// conversions, and is meant to be created once by a long-running service
// whose documents use the same third-party resources (a logo, icons, web
// fonts) again and again.
//
// What is cached: successful (200 OK) responses to the requests made for
// the kinds of resource the cache holds (see CacheOnly), and, briefly,
// failures (see CacheErrorTTL). The page itself, header and footer HTML,
// the user style sheet, local files and data: URLs are never cached: a
// conversion already loads each URL once, and local files and data: URLs
// are cheap to read and may change.
//
// Who may see an entry: responses are keyed by the requested URL (without
// fragment) within a partition, and a fetch only sees the entries of its own
// partition. The partition is a hash of everything that can change the
// response or who may see it: the CustomHeader (when
// CustomHeaderPropagation sends them to sub-resources), HTTPUsername and
// HTTPPassword, Proxy, BypassProxyFor, client certificate (by path and key
// password) and BlockPrivateNetworks options, and the identity of the
// HTTPTransport, so a response fetched with one user's credentials, or
// without the private network guard, is never handed to a conversion with
// different settings. Nothing is cached for a conversion with an
// HTTPTransport that is not a pointer. MaxResourceSize, LoadErrorHandling,
// LoadMediaErrorHandling and the warnings logged apply to cached responses
// and failures as to fetched ones; MaxTotalResourceSize counts only the bytes
// a conversion reads, so cached responses do not count against it. Decoded fonts are keyed by the hash of
// their bytes alone, and the family and style of each @font-face rule are
// applied per document.
//
// Freshness: a response is not stored when it has Cache-Control no-store,
// Vary: *, or Cache-Control private while credentials (basic
// authentication, propagated custom headers, a client certificate or a
// custom HTTPTransport) are in use. It stays fresh for its Cache-Control
// max-age (less its Age), or else until its Expires date, or else for the
// default time-to-live (DefaultCacheTTL; see CacheTTL). A stale response
// with an ETag or Last-Modified header is revalidated with a conditional
// request and served again on 304 Not Modified; one without is fetched
// again. Cache-Control no-cache stores the response for revalidation only.
//
// Size: the cache holds at most the maximum number of bytes given to
// NewCache, counting each response body, each decoded font and an estimate
// of the bookkeeping around them, and evicts the least recently used
// entries to stay within it. An entry larger than the maximum is not
// stored.
//
// Concurrent conversions that ask for the same resource share one request.
// When that request is canceled by the conversion that made it, or fails
// in a way that is not cached, the others make their own.
type Cache struct {
	maxBytes int64
	ttl      time.Duration
	errTTL   time.Duration
	kinds    CacheKind
	now      func() time.Time // the clock, replaced by tests

	mu          sync.Mutex
	entries     map[sharedKey]*list.Element // of *sharedEntry
	lru         list.List                   // most recently used first
	bytes       int64
	flights     map[sharedKey]*flight
	gen         uint64 // bumped by Clear
	hits        int64
	misses      int64
	fontHits    int64
	fontDecodes int64
}

// CacheOption configures a Cache.
type CacheOption func(*Cache)

// CacheTTL sets how long a response without freshness information of its
// own stays fresh (default DefaultCacheTTL). Zero or a negative duration
// stores such responses only when they can be revalidated (they have an
// ETag or Last-Modified header), revalidating them on every use.
func CacheTTL(d time.Duration) CacheOption {
	return func(c *Cache) { c.ttl = max(d, 0) }
}

// CacheErrorTTL sets how long a failed fetch is remembered, so that a dead
// URL is not requested by every conversion (default DefaultCacheErrorTTL).
// Error responses (HTTP status 400 or above, unless marked no-store) and
// connection failures are remembered; timeouts, cancellations, responses
// over MaxResourceSize, fetches stopped by MaxTotalResourceSize and blocked
// addresses are not. Zero or a negative duration remembers no failures.
func CacheErrorTTL(d time.Duration) CacheOption {
	return func(c *Cache) { c.errTTL = max(d, 0) }
}

// CacheOnly restricts the cache to the given kinds of content (default
// CacheAll).
func CacheOnly(kinds CacheKind) CacheOption {
	return func(c *Cache) { c.kinds = kinds & CacheAll }
}

// NewCache returns an empty cache that holds at most maxBytes bytes. A
// maximum of zero or less stores nothing.
func NewCache(maxBytes int64, opts ...CacheOption) *Cache {
	c := &Cache{
		maxBytes: maxBytes,
		ttl:      DefaultCacheTTL,
		errTTL:   DefaultCacheErrorTTL,
		kinds:    CacheAll,
		now:      time.Now,
		entries:  map[sharedKey]*list.Element{},
		flights:  map[sharedKey]*flight{},
	}
	for _, o := range opts {
		o(c)
	}
	return c
}

// CacheStats describes the contents and use of a Cache.
type CacheStats struct {
	Entries int   // responses, remembered failures and decoded fonts held
	Bytes   int64 // memory accounted to them, at most the maximum size
	Hits    int64 // fetches served from the cache, including after a 304 revalidation
	Misses  int64 // fetches that read a response from the network
	// FontHits counts fonts found decoded in the cache, FontDecodes fonts
	// decoded and offered to it.
	FontHits, FontDecodes int64
}

// Stats returns the current statistics of the cache.
func (c *Cache) Stats() CacheStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	return CacheStats{
		Entries: len(c.entries), Bytes: c.bytes, Hits: c.hits, Misses: c.misses,
		FontHits: c.fontHits, FontDecodes: c.fontDecodes,
	}
}

// Clear removes every entry. The statistics are kept, and the fetches in
// progress do not store their responses.
func (c *Cache) Clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	clear(c.entries)
	c.lru.Init()
	c.bytes = 0
	c.gen++
}

// cachePartition identifies the fetch settings of a loader: only loaders
// with equal partitions share responses. rt is the caller's HTTPTransport,
// compared by identity; holding it in the keys of entries also keeps its
// address from being reused by another transport while they exist.
type cachePartition struct {
	sum [sha256.Size]byte
	rt  http.RoundTripper
}

// sharedKey identifies an entry: a URL within a partition, or a decoded
// font (font set) by the hash of its bytes.
type sharedKey struct {
	part cachePartition
	url  string
	font [sha256.Size]byte
}

type sharedEntry struct {
	key           sharedKey
	data          []byte // never modified once stored
	contentType   string
	url           string // final URL after redirects
	contentLength int64  // as received, -1 if unknown
	etag          string
	lastModified  string
	lifetime      time.Duration // freshness lifetime as received
	expires       time.Time
	err           error         // a remembered failure
	face          *font.Decoded // a decoded font
	size          int64
}

// flight is a fetch in progress for a key; done is closed when it has
// finished, whether or not it stored anything.
type flight struct{ done chan struct{} }

// cachePartitionOf returns the partition of a loader with options g and o,
// or false if its fetches cannot be cached.
func cachePartitionOf(g *globalOptions, o *pageOptions) (cachePartition, bool) {
	var p cachePartition
	if g.Transport != nil {
		// Pointers are comparable and identify the transport; other
		// RoundTripper values (a func type, a struct) may not be either.
		if reflect.TypeOf(g.Transport).Kind() != reflect.Pointer {
			return p, false
		}
		p.rt = g.Transport
	}
	h := sha256.New()
	str := func(s string) {
		var n [8]byte
		binary.LittleEndian.PutUint64(n[:], uint64(len(s)))
		h.Write(n[:])
		h.Write([]byte(s))
	}
	pairs := func(nv []nameValue) {
		str(strconv.Itoa(len(nv)))
		for _, v := range nv {
			str(v.Name)
			str(v.Value)
		}
	}
	str("v1")
	str(o.HTTPUsername)
	str(o.HTTPPassword)
	if o.CustomHeaderPropagation {
		pairs(o.CustomHeaders)
	} else {
		pairs(nil)
	}
	str(o.Proxy)
	str(strings.Join(o.BypassProxyFor, "\x00"))
	str(o.SSLCrtPath)
	str(o.SSLKeyPath)
	str(o.SSLKeyPassword)
	str(strconv.FormatBool(g.BlockPrivateNetworks))
	h.Sum(p.sum[:0])
	return p, true
}

// hasCredentials reports whether the requests of a loader with options g and
// o may identify a user, which keeps Cache-Control private responses out of
// the cache.
func hasCredentials(g *globalOptions, o *pageOptions) bool {
	return o.HTTPUsername != "" || (o.CustomHeaderPropagation && len(o.CustomHeaders) > 0) ||
		o.SSLCrtPath != "" || o.SSLKeyPath != "" || g.Transport != nil
}

// fetchCached fetches u over HTTP through the loader's Cache.
func (l *loader) fetchCached(u *url.URL) *resource {
	c := l.shared
	key := sharedKey{part: l.part, url: u.String()}
	for join := true; ; join = false {
		e, fl, stale, lead, gen := c.begin(key, join)
		if e != nil {
			return l.cachedResource(e)
		}
		if fl == nil {
			return l.fetchToCache(u, key, stale, lead, gen)
		}
		if err := l.await(fl); err != nil {
			return &resource{err: err}
		}
		// The flight has landed: look again, and fetch alone if it stored
		// nothing.
	}
}

// begin looks key up. It returns a fresh entry, or a flight to wait for
// (only when join is set), or else the stale entry to revalidate, if any,
// and the flight this caller now leads (nil when another flight is already
// under way); gen is the generation a stored response must belong to.
func (c *Cache) begin(key sharedKey, join bool) (hit *sharedEntry, wait *flight, stale *sharedEntry, lead *flight, gen uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.entries[key]; ok {
		e := entryOf(el)
		if c.now().Before(e.expires) {
			c.lru.MoveToFront(el)
			c.hits++
			return e, nil, nil, nil, 0
		}
		if e.err != nil || (e.etag == "" && e.lastModified == "") {
			c.remove(el)
		} else {
			stale = e
		}
	}
	if fl := c.flights[key]; fl != nil {
		if join {
			return nil, fl, nil, nil, 0
		}
		return nil, nil, stale, nil, c.gen
	}
	lead = &flight{done: make(chan struct{})}
	c.flights[key] = lead
	return nil, nil, stale, lead, c.gen
}

// await waits for another conversion's fetch, within this loader's own
// context and timeout.
func (l *loader) await(fl *flight) error {
	var timeout <-chan time.Time
	if d := l.client.Timeout; d > 0 {
		t := time.NewTimer(d)
		defer t.Stop()
		timeout = t.C
	}
	select {
	case <-fl.done:
		return nil
	case <-l.ctx.Done():
		return l.ctx.Err() //nolint:wrapcheck // the context's own error, reported unchanged like that of any canceled fetch
	case <-timeout:
		return fmt.Errorf("timed out after %v waiting for a shared request: %w", l.client.Timeout, context.DeadlineExceeded)
	}
}

// fetchToCache fetches u, revalidating stale if it is not nil, and stores
// the response or failure when it may be cached.
func (l *loader) fetchToCache(u *url.URL, key sharedKey, stale *sharedEntry, lead *flight, gen uint64) *resource {
	c := l.shared
	if lead != nil {
		defer c.land(key, lead)
	}
	var cond http.Header
	if stale != nil {
		cond = http.Header{}
		setValidators(cond, stale)
	}
	r, reply := l.fetchHTTP(u, false, cond)
	if stale != nil && reply.received && reply.status == http.StatusNotModified {
		return l.revalidated(key, stale, reply.header, gen)
	}
	c.count(false)
	if r.err != nil {
		l.rememberFailure(key, r, reply, gen)
		return r
	}
	if reply.received && reply.status == http.StatusOK {
		l.storeResponse(key, r, reply, gen)
	}
	return r
}

// rememberFailure stores a failed fetch, when the cache remembers failures
// and this one does not depend on the conversion that saw it.
func (l *loader) rememberFailure(key sharedKey, r *resource, reply httpReply, gen uint64) {
	c := l.shared
	if c.errTTL > 0 && l.ctx.Err() == nil && rememberable(r.err, reply) {
		if _, ok := c.freshness(reply.header, l.creds); ok {
			c.put(&sharedEntry{key: key, err: r.err, url: r.url, expires: c.now().Add(c.errTTL)}, gen)
		}
	}
}

// storeResponse stores a 200 response, when it may be stored and is fresh
// for a while or can be revalidated.
func (l *loader) storeResponse(key sharedKey, r *resource, reply httpReply, gen uint64) {
	c := l.shared
	lifetime, ok := c.freshness(reply.header, l.creds)
	etag, lastModified := reply.header.Get("ETag"), reply.header.Get("Last-Modified")
	if !ok || (lifetime <= 0 && etag == "" && lastModified == "") {
		return
	}
	data := r.data
	if cap(data) > len(data) { // do not hold on to io.ReadAll's spare capacity
		data = append(make([]byte, 0, len(data)), data...)
	}
	c.put(&sharedEntry{
		key: key, data: data, contentType: r.contentType, url: r.url,
		contentLength: reply.contentLength, etag: etag, lastModified: lastModified,
		lifetime: lifetime, expires: c.now().Add(lifetime),
	}, gen)
}

// setValidators sets the conditional request headers that revalidate
// stale.
func setValidators(cond http.Header, stale *sharedEntry) {
	if stale.etag != "" {
		cond.Set("If-None-Match", stale.etag)
	}
	if stale.lastModified != "" {
		cond.Set("If-Modified-Since", stale.lastModified)
	}
}

// revalidated handles a 304 Not Modified response with header h to the
// revalidation of stale: the entry is stored again with the new freshness
// and validators, or dropped when the response may not be stored.
func (l *loader) revalidated(key sharedKey, stale *sharedEntry, h http.Header, gen uint64) *resource {
	c := l.shared
	e := *stale
	if h.Get("Cache-Control") != "" || h.Get("Expires") != "" {
		lifetime, ok := c.freshness(h, l.creds)
		if !ok {
			c.count(true)
			c.drop(key, stale)
			return l.cachedResource(stale)
		}
		e.lifetime = lifetime
	}
	if v := h.Get("ETag"); v != "" {
		e.etag = v
	}
	if v := h.Get("Last-Modified"); v != "" {
		e.lastModified = v
	}
	e.expires = c.now().Add(e.lifetime)
	c.count(true)
	e.size = 0 // put measures the entry afresh
	c.put(&e, gen)
	return l.cachedResource(&e)
}

// rememberable reports whether a failed fetch may be remembered: an error
// response, or a failure to connect that does not depend on the timeout,
// context or limits of the conversion that saw it.
func rememberable(err error, reply httpReply) bool {
	if reply.received {
		return reply.status >= 400
	}
	var ne net.Error
	return !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) &&
		(!errors.As(err, &ne) || !ne.Timeout()) &&
		!errors.Is(err, ErrResourceTooLarge) && !errors.Is(err, ErrLimitExceeded) && !errors.Is(err, ErrBlockedAddress)
}

// cachedResource returns the resource for a cached response or failure,
// applying the loader's MaxResourceSize as fetchHTTP would have.
func (l *loader) cachedResource(e *sharedEntry) *resource {
	if e.err != nil {
		return &resource{err: e.err, url: e.url}
	}
	limit := l.maxSize()
	if e.contentLength > limit {
		return &resource{err: fmt.Errorf("%w of %d bytes (Content-Length %d)", ErrResourceTooLarge, limit, e.contentLength)}
	}
	if int64(len(e.data)) > limit {
		return &resource{err: fmt.Errorf("%w of %d bytes", ErrResourceTooLarge, limit)}
	}
	return &resource{data: e.data, contentType: e.contentType, url: e.url}
}

// decodedFont returns data decoded and parsed, from the cache when it holds
// the same bytes.
func (c *Cache) decodedFont(data []byte) (*font.Decoded, error) {
	key := sharedKey{font: sha256.Sum256(data)}
	c.mu.Lock()
	if el, ok := c.entries[key]; ok {
		c.lru.MoveToFront(el)
		c.fontHits++
		c.mu.Unlock()
		return entryOf(el).face, nil
	}
	gen := c.gen
	c.mu.Unlock()
	d, err := font.Decode(data)
	c.mu.Lock()
	c.fontDecodes++
	c.mu.Unlock()
	if err != nil {
		return nil, err //nolint:wrapcheck // the error goes back to internal/font, which produced it
	}
	// Decoded fonts depend on nothing but their bytes: they never expire.
	c.put(&sharedEntry{key: key, face: d, size: d.Size(), expires: farFuture}, gen)
	return d, nil
}

var farFuture = time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC)

// freshness returns the freshness lifetime of a response with header h, or
// false if it must not be stored.
func (c *Cache) freshness(h http.Header, creds bool) (time.Duration, bool) {
	if varyAll(h) {
		return 0, false
	}
	cc := map[string]string{}
	parseCacheControl(h, cc)
	if _, ok := cc["no-store"]; ok {
		return 0, false
	}
	if _, ok := cc["private"]; ok && creds {
		return 0, false
	}
	if _, ok := cc["no-cache"]; ok {
		return 0, true
	}
	if len(cc) == 0 && strings.Contains(ascii.ToLower(h.Get("Pragma")), "no-cache") {
		return 0, true
	}
	return c.lifetime(h, cc), true
}

// varyAll reports whether a response varies on everything (Vary: *).
func varyAll(h http.Header) bool {
	for _, v := range h.Values("Vary") {
		for f := range strings.SplitSeq(v, ",") {
			if strings.TrimSpace(f) == "*" {
				return true
			}
		}
	}
	return false
}

// parseCacheControl adds the Cache-Control directives of a response to
// cc, by lower-case name, with their unquoted values.
func parseCacheControl(h http.Header, cc map[string]string) {
	for _, v := range h.Values("Cache-Control") {
		for d := range strings.SplitSeq(v, ",") {
			name, val, _ := strings.Cut(strings.TrimSpace(d), "=")
			if name != "" {
				cc[ascii.ToLower(name)] = strings.Trim(val, `"`)
			}
		}
	}
}

// lifetime returns the freshness lifetime of a storable response with
// header h and Cache-Control directives cc: from max-age, else Expires,
// else the cache's default TTL, less the response's Age.
func (c *Cache) lifetime(h http.Header, cc map[string]string) time.Duration {
	var age time.Duration
	if n, err := strconv.ParseInt(h.Get("Age"), 10, 64); err == nil && n > 0 {
		age = time.Duration(min(n, 1<<31)) * time.Second
	}
	if v, ok := cc["max-age"]; ok {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return 0
		}
		return time.Duration(min(max(n, 0), 1<<31))*time.Second - age
	}
	if v := h.Get("Expires"); v != "" {
		exp, err := http.ParseTime(v)
		if err != nil {
			return 0 // an invalid date means already expired
		}
		date := c.now()
		if d, err := http.ParseTime(h.Get("Date")); err == nil {
			date = d
		}
		return exp.Sub(date) - age
	}
	return c.ttl
}

func (c *Cache) count(hit bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if hit {
		c.hits++
	} else {
		c.misses++
	}
}

// put stores e, replacing the entry for its key, unless the cache has been
// cleared since generation gen or e is larger than the cache; it then
// evicts the least recently used entries until the cache fits.
func (c *Cache) put(e *sharedEntry, gen uint64) {
	e.size += int64(cap(e.data)+len(e.key.url)+len(e.url)+len(e.contentType)+len(e.etag)+len(e.lastModified)) + cacheEntryOverhead
	if e.err != nil {
		e.size += int64(len(e.err.Error()))
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if gen != c.gen {
		return
	}
	if el, ok := c.entries[e.key]; ok {
		c.remove(el)
	}
	if e.size > c.maxBytes {
		return
	}
	c.entries[e.key] = c.lru.PushFront(e)
	c.bytes += e.size
	for c.bytes > c.maxBytes {
		c.remove(c.lru.Back())
	}
}

// drop removes the entry for key if it is still e.
func (c *Cache) drop(key sharedKey, e *sharedEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.entries[key]; ok && entryOf(el) == e {
		c.remove(el)
	}
}

// entryOf returns the entry an element of the LRU list holds; the list
// holds nothing else.
func entryOf(el *list.Element) *sharedEntry {
	e, _ := el.Value.(*sharedEntry)
	return e
}

func (c *Cache) remove(el *list.Element) {
	c.lru.Remove(el)
	e := entryOf(el)
	delete(c.entries, e.key)
	c.bytes -= e.size
}

// land ends a flight.
func (c *Cache) land(key sharedKey, fl *flight) {
	c.mu.Lock()
	if c.flights[key] == fl {
		delete(c.flights, key)
	}
	c.mu.Unlock()
	close(fl.done)
}
