package html2pdf

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/PaddleHQ/go-html2pdf/internal/ascii"
)

// blockedPrefixes are the address blocks BlockPrivateNetworks refuses: those
// of the IANA IPv4 and IPv6 special-purpose address registries that are not
// globally reachable (conservatively, the whole of 192.0.0.0/24 and
// 2001::/23), multicast, and the reserved 240.0.0.0/4 with the broadcast
// address. IPv6 blocks that embed an IPv4 address are judged by that address
// instead (embeddedIPv4).
var blockedPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),       // "this network"
	netip.MustParsePrefix("10.0.0.0/8"),      // private
	netip.MustParsePrefix("100.64.0.0/10"),   // shared address space (carrier-grade NAT)
	netip.MustParsePrefix("127.0.0.0/8"),     // loopback
	netip.MustParsePrefix("169.254.0.0/16"),  // link-local, cloud metadata services
	netip.MustParsePrefix("172.16.0.0/12"),   // private
	netip.MustParsePrefix("192.0.0.0/24"),    // IETF protocol assignments
	netip.MustParsePrefix("192.0.2.0/24"),    // documentation
	netip.MustParsePrefix("192.88.99.0/24"),  // deprecated 6to4 relay anycast
	netip.MustParsePrefix("192.168.0.0/16"),  // private
	netip.MustParsePrefix("198.18.0.0/15"),   // benchmarking
	netip.MustParsePrefix("198.51.100.0/24"), // documentation
	netip.MustParsePrefix("203.0.113.0/24"),  // documentation
	netip.MustParsePrefix("224.0.0.0/4"),     // multicast
	netip.MustParsePrefix("240.0.0.0/4"),     // reserved, and 255.255.255.255
	netip.MustParsePrefix("64:ff9b:1::/48"),  // local-use IPv4/IPv6 translation
	netip.MustParsePrefix("100::/64"),        // discard-only
	netip.MustParsePrefix("2001::/23"),       // IETF protocol assignments, Teredo included
	netip.MustParsePrefix("2001:db8::/32"),   // documentation
	netip.MustParsePrefix("3fff::/20"),       // documentation
	netip.MustParsePrefix("5f00::/16"),       // segment routing
	netip.MustParsePrefix("fc00::/7"),        // unique local
	netip.MustParsePrefix("fe80::/10"),       // link-local
	netip.MustParsePrefix("fec0::/10"),       // deprecated site-local
	netip.MustParsePrefix("ff00::/8"),        // multicast
}

// The IPv6 blocks that embed an IPv4 address: in their last 32 bits, or in
// the 32 bits after the first 16 for 6to4.
var (
	embedsLast32 = []netip.Prefix{
		netip.MustParsePrefix("::/96"),           // IPv4-compatible, :: and ::1 included
		netip.MustParsePrefix("::ffff:0:0/96"),   // IPv4-mapped
		netip.MustParsePrefix("::ffff:0:0:0/96"), // IPv4-translated
		netip.MustParsePrefix("64:ff9b::/96"),    // NAT64
	}
	sixToFour = netip.MustParsePrefix("2002::/16")
)

// isPrivateAddr reports whether a is an address BlockPrivateNetworks refuses.
func isPrivateAddr(a netip.Addr) bool {
	a = a.WithZone("") // a Prefix contains no zoned address
	if v4, ok := embeddedIPv4(a); ok {
		a = v4
	}
	if !a.IsValid() {
		return true
	}
	for _, p := range blockedPrefixes {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// embeddedIPv4 returns the IPv4 address that an IPv6 address of a block
// embedding one carries, which is where a connection to it ends up.
func embeddedIPv4(a netip.Addr) (netip.Addr, bool) {
	if !a.Is6() {
		return a, false
	}
	b := a.As16()
	for _, p := range embedsLast32 {
		if p.Contains(a) {
			return netip.AddrFrom4([4]byte(b[12:])), true
		}
	}
	if sixToFour.Contains(a) {
		return netip.AddrFrom4([4]byte(b[2:6])), true
	}
	return a, false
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
// with once an address has been checked.
type netGuard struct {
	dial, proxyDial dialFunc
	blocked         func(netip.AddrPort) bool // the addresses refused
}

// guardedTransport is an *http.Transport guarded by BlockPrivateNetworks.
type guardedTransport struct {
	*http.Transport
}

// proxyDialKey is the context key of the host:port of the proxy a request
// goes through.
type proxyDialKey struct{}

// proxyChoiceKey is the context key of the proxy (a *proxyChoice) chosen for
// a request, so that the transport's Proxy function runs once per request.
type proxyChoiceKey struct{}

type proxyChoice struct{ u *url.URL }

// RoundTrip chooses the proxy of a request once and marks the request's
// context with it and with the proxy's address. net/http asks tr.Proxy again
// and dials with the request's context values: the guard's Proxy wrapper
// returns the recorded choice, so a Proxy function that answers differently
// each time cannot send the dial elsewhere, and dialContext exempts the dial
// of that proxy, made for that request, and no other connection to the same
// address.
func (t *guardedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if t.Proxy != nil {
		pu, err := t.Proxy(req)
		if err != nil {
			return nil, err //nolint:wrapcheck // the guard's own refusal, or the proxy option's error
		}
		ctx := context.WithValue(req.Context(), proxyChoiceKey{}, &proxyChoice{pu})
		if pu != nil {
			ctx = context.WithValue(ctx, proxyDialKey{}, proxyAddr(pu))
		}
		req = req.WithContext(ctx)
	}
	return t.Transport.RoundTrip(req) //nolint:wrapcheck // the transport's errors, as an unguarded transport returns them
}

// guardTransport makes tr refuse connections to private network addresses.
// Host names are resolved once, every resolved address is checked and the
// connection is made to a checked address, so neither DNS rebinding nor
// redirects get past it; the default dialer re-checks the socket address.
// The connection to the proxy tr.Proxy chooses for a request is exempt,
// since the proxy resolves the destination itself; requests sent through a
// proxy are refused only when their host is a private IP literal or
// localhost.
//
// blocked, when not nil, replaces the check of the addresses refused.
func guardTransport(tr *http.Transport, custom bool, blocked func(netip.AddrPort) bool) (*guardedTransport, error) {
	//nolint:staticcheck // SA1019: the deprecated hooks would bypass the guard too
	if tr.DialTLSContext != nil || tr.DialTLS != nil || tr.Dial != nil {
		return nil, errGuardDialHooks
	}
	// A caller-supplied DialContext is kept and given checked IP addresses;
	// otherwise a dialer that re-checks the socket address is used, and a
	// plain one for the proxy.
	g := &netGuard{dial: tr.DialContext, proxyDial: tr.DialContext, blocked: blocked}
	if g.blocked == nil {
		g.blocked = func(ap netip.AddrPort) bool { return isPrivateAddr(ap.Addr()) }
	}
	if g.dial == nil || !custom {
		g.proxyDial = (&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}).DialContext
		d := &net.Dialer{
			Timeout:        30 * time.Second,
			KeepAlive:      30 * time.Second,
			ControlContext: g.checkSocketAddr,
		}
		g.dial = d.DialContext
	}
	if next := tr.Proxy; next != nil {
		tr.Proxy = g.proxy(next)
	}
	tr.DialContext = g.dialContext
	return &guardedTransport{tr}, nil
}

// checkSocketAddr is the net.Dialer control function of a guarded
// transport: it refuses to connect a socket to a private address.
func (g *netGuard) checkSocketAddr(_ context.Context, _, address string, _ syscall.RawConn) error {
	ap, err := netip.ParseAddrPort(address)
	if err != nil {
		return err //nolint:wrapcheck // a dial error from the net package, logged unchanged as part of the fetch error
	}
	if g.blocked(ap) {
		return blockedError(ap.Addr(), "")
	}
	return nil
}

// proxy wraps the Proxy function of a guarded transport: it refuses
// requests for localhost or a private IP literal that would go through a
// proxy.
func (g *netGuard) proxy(next func(*http.Request) (*url.URL, error)) func(*http.Request) (*url.URL, error) {
	return func(req *http.Request) (*url.URL, error) {
		if c, ok := req.Context().Value(proxyChoiceKey{}).(*proxyChoice); ok {
			return c.u, nil
		}
		pu, err := next(req)
		if pu == nil || err != nil {
			return pu, err
		}
		host := req.URL.Hostname()
		h := ascii.ToLower(strings.TrimSuffix(host, "."))
		if h == "localhost" || strings.HasSuffix(h, ".localhost") {
			return nil, fmt.Errorf("%w: %s", ErrBlockedAddress, host)
		}
		ip, err := netip.ParseAddr(h)
		if err != nil {
			var numeric bool
			if ip, numeric = parseIPv4Host(h); !numeric {
				return pu, nil
			}
		}
		if !ip.IsValid() {
			return nil, fmt.Errorf("%w: %s", ErrBlockedAddress, host)
		}
		if isPrivateAddr(ip) {
			return nil, blockedError(ip, host)
		}
		return pu, nil
	}
}

// parseIPv4Host parses host as the WHATWG URL parser does when its last
// label is a number: one to four parts, each decimal, octal (a leading 0) or
// hexadecimal (0x), the last filling the remaining bytes. The proxy resolves
// such hosts (127.1, 2130706433, 0x7f000001) as IPv4 addresses. numeric is
// false for a domain name; a numeric host that does not parse gives an
// invalid address, which the guard refuses.
func parseIPv4Host(host string) (ip netip.Addr, numeric bool) {
	parts := strings.Split(host, ".")
	if !isNumberLabel(parts[len(parts)-1]) {
		return netip.Addr{}, false
	}
	if len(parts) > 4 {
		return netip.Addr{}, true
	}
	var v uint64
	for i, p := range parts {
		n, ok := parseIPv4Part(p)
		limit := uint64(255)
		if i == len(parts)-1 {
			limit = 1<<(8*(5-len(parts))) - 1
		}
		if !ok || n > limit {
			return netip.Addr{}, true
		}
		if i < len(parts)-1 {
			v |= n << (8 * (3 - i))
		} else {
			v |= n
		}
	}
	return netip.AddrFrom4([4]byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)}), true
}

// isNumberLabel reports whether a host label is a number to the WHATWG URL
// parser: all digits, or 0x followed by hexadecimal digits.
func isNumberLabel(s string) bool {
	if s == "" {
		return false
	}
	if t, ok := cutHexPrefix(s); ok {
		return strings.IndexFunc(t, func(r rune) bool { return r >= 0x80 || !ascii.IsHex(byte(r)) }) < 0
	}
	return strings.IndexFunc(s, func(r rune) bool { return r >= 0x80 || !ascii.IsDigit(byte(r)) }) < 0
}

func cutHexPrefix(s string) (string, bool) {
	if len(s) >= 2 && s[0] == '0' && (s[1] == 'x' || s[1] == 'X') {
		return s[2:], true
	}
	return s, false
}

// parseIPv4Part parses one part of a numeric host, as large as 32 bits.
func parseIPv4Part(s string) (uint64, bool) {
	base := 10
	if t, ok := cutHexPrefix(s); ok {
		if t == "" {
			return 0, true
		}
		s, base = t, 16
	} else if len(s) > 1 && s[0] == '0' {
		s, base = s[1:], 8
	}
	n, err := strconv.ParseUint(s, base, 32)
	return n, err == nil
}

// dialContext is the DialContext of a guarded transport.
func (g *netGuard) dialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	if proxy, _ := ctx.Value(proxyDialKey{}).(string); proxy == addr {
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
	if err := g.checkAddrs(ips, uint16(port), host); err != nil {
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
func (g *netGuard) checkAddrs(ips []netip.Addr, port uint16, host string) error {
	for _, ip := range ips {
		if g.blocked(netip.AddrPortFrom(ip, port)) {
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
		case schemeSOCKS5, schemeSOCKS5H:
			port = "1080"
		default:
			port = "80"
		}
	}
	return net.JoinHostPort(u.Hostname(), port)
}
