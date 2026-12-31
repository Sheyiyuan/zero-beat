package netguard

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"
)

// StreamPolicy permits public CDNs by default. Private destinations need an
// exact host entry. A wildcard for an API domain never grants LAN access.
type StreamPolicy struct {
	PrivateHosts         []string
	AllowLoopbackForTest bool
}

var nat64 = netip.MustParsePrefix("64:ff9b::/96")

var specialNetworks = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	nat64,
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("100::/64"),
	netip.MustParsePrefix("2001:db8::/32"),
}

var metadataIP = netip.MustParseAddr("100.100.100.200")

func (p StreamPolicy) permits(host string, ip net.IP) bool {
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return false
	}
	addr = addr.Unmap()
	// A standard NAT64 translation must not turn an explicitly allowed
	// IPv6 address into a request to a metadata or link-local endpoint.
	dst := addr
	if nat64.Contains(addr) {
		raw := addr.As16()
		dst = netip.AddrFrom4([4]byte(raw[12:]))
	}
	if dst.IsLinkLocalUnicast() || dst.IsLinkLocalMulticast() || dst == metadataIP {
		return false
	}
	if addr.IsGlobalUnicast() && !addr.IsPrivate() && !slices.ContainsFunc(specialNetworks, func(prefix netip.Prefix) bool { return prefix.Contains(addr) }) {
		return true
	}
	return p.AllowLoopbackForTest && addr.IsLoopback() || slices.Contains(p.PrivateHosts, host)
}

func canonicalHost(host string) string {
	return strings.TrimSuffix(strings.ToLower(host), ".")
}

// CheckURL rejects disallowed literals immediately. DialContext additionally
// checks all DNS answers at connection time, including after redirects.
func (p StreamPolicy) CheckURL(u *url.URL) error {
	host := canonicalHost(u.Hostname())
	if (u.Scheme != "https" && u.Scheme != "http") || host == "" || u.User != nil || u.Opaque != "" || strings.Contains(host, "%") {
		return errors.New("invalid HTTP(S) stream URL")
	}
	if ip := net.ParseIP(host); ip != nil {
		if !p.permits(host, ip) {
			return fmt.Errorf("blocked stream IP for %q", host)
		}
	} else if host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") {
		if !slices.Contains(p.PrivateHosts, host) && !(p.AllowLoopbackForTest && host == "localhost") {
			return fmt.Errorf("blocked local stream host %q", host)
		}
	}
	return nil
}

// Resolve once and dial a validated numeric address. A second DNS lookup in
// the dialer would allow the result to change after the policy check.
func (p StreamPolicy) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	for _, entry := range ips {
		if !p.permits(canonicalHost(host), entry.IP) {
			return nil, fmt.Errorf("blocked non-public IP for %q", host)
		}
	}
	d := net.Dialer{Timeout: 10 * time.Second}
	for _, entry := range ips {
		var conn net.Conn
		conn, err = d.DialContext(ctx, network, net.JoinHostPort(entry.IP.String(), port))
		if err == nil {
			return conn, nil
		}
	}
	if err == nil {
		err = errors.New("no addresses for HTTP host")
	}
	return nil, err
}
