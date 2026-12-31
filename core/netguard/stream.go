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
	"sync"
	"time"
)

// StreamPolicy permits public CDNs by default. Private destinations need an
// exact host entry. A wildcard for an API domain never grants LAN access.
type StreamPolicy struct {
	PrivateHosts         []string
	AllowLoopbackForTest bool
}

var (
	nat64       = netip.MustParsePrefix("64:ff9b::/96")
	fakeIPRange = netip.MustParsePrefix("198.18.0.0/15")
)

var specialNetworks = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	fakeIPRange,
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	nat64,
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("100::/64"),
	netip.MustParsePrefix("2001:db8::/32"),
}

var metadataIP = netip.MustParseAddr("100.100.100.200")

var nonPublicFQDNSuffixes = []string{
	".local",
	".localhost",
	".internal",
	".lan",
	".home.arpa",
}

const fakeIPCacheTTL = 3 * time.Second

type localInterface struct {
	Flags net.Flags
	Addrs []netip.Addr
}

type fakeIPNetState struct {
	active     bool
	localAddrs map[netip.Addr]struct{}
}

var (
	fakeIPCacheMu       sync.Mutex
	fakeIPCacheState    fakeIPNetState
	fakeIPCacheExpiry   time.Time
	fakeIPNow           = time.Now
	fakeIPIfaceLister   = listLocalInterfaces
	fakeIPRouteProbe    = probeFakeIPRouteLocalAddr
	fakeIPStateProvider = probeLocalFakeIPNetState

	lookupNetIP = func(ctx context.Context, host string) ([]netip.Addr, error) {
		return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	}
	dialResolvedAddr = func(ctx context.Context, network, addr string) (net.Conn, error) {
		d := net.Dialer{Timeout: 10 * time.Second}
		return d.DialContext(ctx, network, addr)
	}
)

// isPublicFQDN reports whether host is a syntactically public multi-label DNS
// name. It rejects IP literals (including non-standard numeric, hex, octal, or
// shorthand IPv4 forms like 0xc6120001, 3323068417, 0306.022.0.1, 198.18.1, or
// 0xc6.0x12.0x00.0x01), single-label internal hostnames (e.g. router, metadata),
// empty labels, leading/trailing dots, and reserved local/internal suffixes.
func isPublicFQDN(host string) bool {
	if host == "" || !strings.Contains(host, ".") || strings.HasPrefix(host, ".") || strings.HasSuffix(host, ".") {
		return false
	}
	if strings.Contains(host, ":") || net.ParseIP(host) != nil {
		return false
	}
	lower := strings.ToLower(host)
	for _, suffix := range nonPublicFQDNSuffixes {
		if strings.HasSuffix(lower, suffix) {
			return false
		}
	}
	labels := strings.Split(lower, ".")
	for _, lbl := range labels {
		if lbl == "" {
			return false
		}
	}
	tld := labels[len(labels)-1]
	// Valid public TLDs are alphabetic or punycode (xn--...) and never start with
	// a digit, which also blocks dotted-hex forms such as 0xc6.0x12.0x00.0x01.
	if tld[0] >= '0' && tld[0] <= '9' {
		return false
	}
	for i := 0; i < len(tld); i++ {
		if tld[i] >= 'a' && tld[i] <= 'z' {
			return true
		}
	}
	return false
}

func listLocalInterfaces() ([]localInterface, error) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	out := make([]localInterface, 0, len(ifaces))
	for _, iface := range ifaces {
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		parsed := make([]netip.Addr, 0, len(addrs))
		for _, a := range addrs {
			var ip net.IP
			switch v := a.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if addr, ok := netip.AddrFromSlice(ip); ok {
				parsed = append(parsed, addr.Unmap())
			}
		}
		out = append(out, localInterface{Flags: iface.Flags, Addrs: parsed})
	}
	return out, nil
}

// probeFakeIPRouteLocalAddr asks the kernel routing table which local IPv4
// address would be used to reach 198.18.0.2:53 without sending any packets.
func probeFakeIPRouteLocalAddr() (netip.Addr, bool) {
	conn, err := net.Dial("udp4", "198.18.0.2:53")
	if err != nil {
		return netip.Addr{}, false
	}
	defer conn.Close()
	ua, ok := conn.LocalAddr().(*net.UDPAddr)
	if !ok || ua == nil {
		return netip.Addr{}, false
	}
	addr, ok := netip.AddrFromSlice(ua.IP)
	if !ok {
		return netip.Addr{}, false
	}
	return addr.Unmap(), true
}

// probeLocalFakeIPNetState detects whether the host runs an active local FakeIP
// TUN proxy (either a Clash/Mihomo-style interface inside 198.18.0.0/15, or a
// sing-box-style UP non-loopback point-to-point TUN interface such as
// 172.19.0.1/30 to which 198.18.0.0/15 is routed) and records all local UP IPv4
// interface addresses so dialing the host's own interface IP is always refused.
func probeLocalFakeIPNetState() fakeIPNetState {
	ifaces, err := fakeIPIfaceLister()
	if err != nil {
		return fakeIPNetState{}
	}
	localAddrs := make(map[netip.Addr]struct{})
	p2pAddrs := make(map[netip.Addr]struct{})
	hasFakeIPIface := false

	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 {
			continue
		}
		isLoopback := iface.Flags&net.FlagLoopback != 0
		isP2P := iface.Flags&net.FlagPointToPoint != 0
		for _, addr := range iface.Addrs {
			addr = addr.Unmap()
			if !addr.Is4() {
				continue
			}
			localAddrs[addr] = struct{}{}
			if isLoopback {
				continue
			}
			if fakeIPRange.Contains(addr) {
				hasFakeIPIface = true
			}
			if isP2P {
				p2pAddrs[addr] = struct{}{}
			}
		}
	}

	active := hasFakeIPIface
	if !active && len(p2pAddrs) > 0 {
		if routeSrc, ok := fakeIPRouteProbe(); ok {
			_, active = p2pAddrs[routeSrc.Unmap()]
		}
	}
	return fakeIPNetState{
		active:     active,
		localAddrs: localAddrs,
	}
}

func getFakeIPNetState() fakeIPNetState {
	fakeIPCacheMu.Lock()
	defer fakeIPCacheMu.Unlock()
	now := fakeIPNow()
	if !fakeIPCacheExpiry.IsZero() && now.Before(fakeIPCacheExpiry) {
		return fakeIPCacheState
	}
	st := fakeIPStateProvider()
	fakeIPCacheState = st
	fakeIPCacheExpiry = now.Add(fakeIPCacheTTL)
	return st
}

func resetFakeIPCache() {
	fakeIPCacheMu.Lock()
	fakeIPCacheState = fakeIPNetState{}
	fakeIPCacheExpiry = time.Time{}
	fakeIPCacheMu.Unlock()
}

func (p StreamPolicy) permits(host string, ip net.IP) bool {
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return false
	}
	return p.permitsAddr(host, addr)
}

func (p StreamPolicy) permitsAddr(host string, addr netip.Addr) bool {
	if !addr.IsValid() {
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

func (p StreamPolicy) permitsDialIP(host string, ip net.IP) bool {
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return false
	}
	return p.permitsDialAddr(host, addr)
}

func (p StreamPolicy) permitsDialAddr(host string, addr netip.Addr) bool {
	if p.permitsAddr(host, addr) {
		return true
	}
	// Literal IPs (including non-standard IPv4 forms), single-label names, and
	// local/internal domains are never eligible for FakeIP resolution.
	if net.ParseIP(host) != nil || !isPublicFQDN(host) {
		return false
	}
	// Only pure IPv4 A records inside 198.18.0.0/15 qualify (reject ::ffff:198.18.0.1).
	if !addr.Is4() || !fakeIPRange.Contains(addr) {
		return false
	}
	st := getFakeIPNetState()
	if !st.active {
		return false
	}
	// Never allow dialing a local interface's own IP (e.g. TUN interface 198.18.0.1).
	if _, isSelf := st.localAddrs[addr]; isSelf {
		return false
	}
	return true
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
		return nil
	}
	if !isPublicFQDN(host) {
		if slices.Contains(p.PrivateHosts, host) || (p.AllowLoopbackForTest && host == "localhost") {
			return nil
		}
		return fmt.Errorf("blocked non-public stream host %q", host)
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
	canon := canonicalHost(host)
	if ip := net.ParseIP(canon); ip != nil {
		if !p.permits(canon, ip) {
			return nil, fmt.Errorf("blocked non-public IP for %q", host)
		}
	} else if !isPublicFQDN(canon) && !slices.Contains(p.PrivateHosts, canon) && !(p.AllowLoopbackForTest && canon == "localhost") {
		return nil, fmt.Errorf("blocked non-public host %q", host)
	}
	ips, err := lookupNetIP(ctx, host)
	if err != nil {
		return nil, err
	}
	if len(ips) == 0 {
		return nil, errors.New("no addresses for HTTP host")
	}
	allowed := make([]netip.Addr, 0, len(ips))
	for _, entry := range ips {
		if p.permitsDialAddr(canon, entry) {
			allowed = append(allowed, entry)
		}
	}
	if len(allowed) == 0 {
		return nil, fmt.Errorf("blocked non-public IP for %q", host)
	}
	for _, entry := range allowed {
		var conn net.Conn
		conn, err = dialResolvedAddr(ctx, network, net.JoinHostPort(entry.String(), port))
		if err == nil {
			return conn, nil
		}
	}
	return nil, err
}
