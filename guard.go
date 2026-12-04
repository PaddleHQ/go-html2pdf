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
	"sync"
	"syscall"
	"time"
)

var (
	thisNetwork = netip.MustParsePrefix("0.0.0.0/8")
	sharedSpace = netip.MustParsePrefix("100.64.0.0/10") // carrier-grade NAT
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

	blocked func(netip.AddrPort) bool // the addresses refused
}

// guardTransport makes tr refuse connections to private network addresses.
// Host names are resolved once, every resolved address is checked and the
// connection is made to a checked address, so neither DNS rebinding nor
// redirects get past it; the default dialer re-checks the socket address.
// Connections to the proxy chosen by tr.Proxy are exempt, since the proxy
// resolves the destination itself; requests sent through a proxy are
// refused only when their host is a private IP literal or localhost.
//
// blocked, when not nil, replaces the check of the addresses refused.
func guardTransport(tr *http.Transport, custom bool, blocked func(netip.AddrPort) bool) error {
	//nolint:staticcheck // SA1019: the deprecated hooks would bypass the guard too
	if tr.DialTLSContext != nil || tr.DialTLS != nil || tr.Dial != nil {
		return errGuardDialHooks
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
	return nil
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
		case "socks5", "socks5h":
			port = "1080"
		default:
			port = "80"
		}
	}
	return net.JoinHostPort(u.Hostname(), port)
}
