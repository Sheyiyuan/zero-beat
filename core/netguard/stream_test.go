package netguard

import (
	"context"
	"net"
	"net/netip"
	"net/url"
	"testing"
	"time"
)

func TestSpecialAddresses(t *testing.T) {
	for _, ip := range []string{"bad", "0.1.2.3", "100.64.0.1", "100.100.100.200", "100.127.255.255", "::ffff:100.100.100.200", "192.0.0.9", "192.0.2.1", "198.19.255.254", "198.51.100.1", "203.0.113.1", "240.0.0.1", "255.255.255.254", "64:ff9b::a00:1", "64:ff9b:1:1::1", "100::abcd", "2001:db8::1"} {
		if (StreamPolicy{}).permits(ip, net.ParseIP(ip)) {
			t.Error(ip)
		}
	}
	for _, ip := range []string{"1.1.1.1", "100.63.255.255", "100.128.0.1", "::ffff:8.8.8.8", "2606:4700:4700::1111"} {
		if !(StreamPolicy{}).permits(ip, net.ParseIP(ip)) {
			t.Error(ip)
		}
	}
}

func TestPrivateStreamDNSAnswers(t *testing.T) {
	p := StreamPolicy{PrivateHosts: []string{"nas.local", "*.example.org"}}
	for _, ip := range []string{"169.254.2.3", "fe80::123", "100.100.100.200", "64:ff9b::a9fe:a9fe", "64:ff9b::6464:64c8", "::ffff:100.100.100.200"} {
		if p.permits("nas.local", net.ParseIP(ip)) {
			t.Errorf("allowed %s for declared host", ip)
		}
	}
	lan := net.ParseIP("192.168.1.2")
	if !p.permits("nas.local", lan) || p.permits("cdn.example.org", lan) || p.permits("unknown.org", lan) {
		t.Fatal("private answers require an exact host")
	}
}

func TestPublicFQDNAndNonStandardIPv4Literals(t *testing.T) {
	for _, host := range []string{
		"upos-sz-mirrorcos.bilivideo.com",
		"cdn.example",
		"audio.xn--fiqs8s",
		"sub.domain.co.uk",
	} {
		if !isPublicFQDN(host) {
			t.Errorf("expected %q to be a valid public FQDN", host)
		}
	}

	for _, host := range []string{
		"",
		".example.com",
		"example.com.",
		"a..example.com",
		"router",
		"metadata",
		"localhost",
		"printer.local",
		"foo.localhost",
		"api.internal",
		"box.lan",
		"nas.home.arpa",
		"198.18.0.157",
		"1.1.1.1",
		"::1",
		"::ffff:198.18.0.1",
		"0xc6120001",        // hex IPv4
		"3323068417",        // decimal integer IPv4
		"0306.022.0.1",      // octal IPv4
		"198.18.1",          // shorthand IPv4
		"0xc6.0x12.0x00.01", // dotted-hex IPv4
		"198.18.0.0x01",     // mixed dotted-hex IPv4
	} {
		if isPublicFQDN(host) {
			t.Errorf("expected %q to be rejected by isPublicFQDN", host)
		}
	}

	p := StreamPolicy{}
	// Valid public literal IPs and public FQDNs must still pass CheckURL.
	for _, raw := range []string{
		"https://1.1.1.1/audio.m4s",
		"https://[2606:4700:4700::1111]/audio.m4s",
		"https://upos-sz-mirrorcos.bilivideo.com/audio.m4s",
		"https://example.com./audio.m4s",
	} {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatalf("parse %s: %v", raw, err)
		}
		if err := p.CheckURL(u); err != nil {
			t.Errorf("CheckURL(%s) unexpectedly failed: %v", raw, err)
		}
	}

	// Non-standard IPv4 literals, single-label internal names, and local domains must fail CheckURL.
	for _, raw := range []string{
		"https://198.18.0.157/audio.m4s",
		"https://[::ffff:198.18.0.1]/audio.m4s",
		"https://0xc6120001/audio.m4s",
		"https://3323068417/audio.m4s",
		"https://0306.022.0.1/audio.m4s",
		"https://198.18.1/audio.m4s",
		"https://0xc6.0x12.0x00.0x01/audio.m4s",
		"https://router/audio.m4s",
		"https://metadata/latest/meta-data/",
		"https://printer.local/audio.m4s",
		"https://foo.localhost/audio.m4s",
		"https://svc.internal/audio.m4s",
		"https://box.lan/audio.m4s",
		"https://nas.home.arpa/audio.m4s",
		"https://example.com../audio.m4s",
	} {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatalf("parse %s: %v", raw, err)
		}
		if err := p.CheckURL(u); err == nil {
			t.Errorf("CheckURL(%s) must reject non-public or non-standard host", raw)
		}
	}

	// PrivateHosts and AllowLoopbackForTest exemptions continue to work.
	priv := StreamPolicy{PrivateHosts: []string{"router", "svc.internal", "nas.home.arpa"}, AllowLoopbackForTest: true}
	for _, raw := range []string{"http://router/a.mp3", "http://svc.internal/a.mp3", "http://nas.home.arpa/a.mp3", "http://localhost:8080/a.mp3"} {
		u, _ := url.Parse(raw)
		if err := priv.CheckURL(u); err != nil {
			t.Errorf("expected allowed %s: %v", raw, err)
		}
	}
}

func TestFakeIPDNSRequiresActiveTunAndBlocksLiterals(t *testing.T) {
	origProvider := fakeIPStateProvider
	origNow := fakeIPNow
	t.Cleanup(func() {
		fakeIPStateProvider = origProvider
		fakeIPNow = origNow
		resetFakeIPCache()
	})

	p := StreamPolicy{}
	fakeIP := netip.MustParseAddr("198.18.0.157")
	selfTunIP := netip.MustParseAddr("198.18.0.1")
	mappedFakeIP := netip.MustParseAddr("::ffff:198.18.0.157")

	// Without a local FakeIP TUN interface, 198.18.0.0/15 DNS answers remain blocked.
	resetFakeIPCache()
	fakeIPStateProvider = func() fakeIPNetState { return fakeIPNetState{active: false} }
	if p.permitsDialAddr("upos-sz-mirrorcos.bilivideo.com", fakeIP) {
		t.Fatal("fakeip should be blocked when no local FakeIP TUN is active")
	}

	// With an active local FakeIP TUN interface, pure IPv4 FakeIP for public FQDN is permitted.
	resetFakeIPCache()
	fakeIPStateProvider = func() fakeIPNetState {
		return fakeIPNetState{
			active:     true,
			localAddrs: map[netip.Addr]struct{}{selfTunIP: {}},
		}
	}
	if !p.permitsDialAddr("upos-sz-mirrorcos.bilivideo.com", fakeIP) {
		t.Fatal("public FQDN pure IPv4 198.18.0.0/15 answer should be allowed when FakeIP TUN is active")
	}
	if !p.permitsDialIP("upos-sz-mirrorcos.bilivideo.com", net.IP{198, 18, 0, 157}) {
		t.Fatal("4-byte net.IP FakeIP should be allowed when FakeIP TUN is active")
	}

	// IPv4-mapped IPv6 (::ffff:198.18.0.157) MUST be rejected by FakeIP exception.
	if p.permitsDialAddr("upos-sz-mirrorcos.bilivideo.com", mappedFakeIP) {
		t.Fatal("::ffff:198.18.0.157 (Is4In6) must be rejected")
	}
	if p.permitsDialIP("upos-sz-mirrorcos.bilivideo.com", net.ParseIP("::ffff:198.18.0.1")) {
		t.Fatal("net.ParseIP(::ffff:198.18.0.1) must be rejected")
	}

	// Dialing the host's own TUN interface IP (198.18.0.1) MUST be rejected.
	if p.permitsDialAddr("upos-sz-mirrorcos.bilivideo.com", selfTunIP) {
		t.Fatal("host's own TUN interface IP 198.18.0.1 must be rejected")
	}

	// Literal IPs, non-standard IPv4 literals, single-label names, local/internal hostnames remain blocked.
	for _, host := range []string{
		"198.18.0.157",
		"0xc6120001",
		"3323068417",
		"0306.022.0.1",
		"198.18.1",
		"0xc6.0x12.0x00.0x01",
		"router",
		"metadata",
		"localhost",
		"printer.local",
		"foo.localhost",
		"svc.internal",
		"box.lan",
		"nas.home.arpa",
	} {
		if p.permitsDialAddr(host, fakeIP) {
			t.Errorf("host %q must not be allowed via FakeIP", host)
		}
	}

	// Private LAN IPs, IPv6 ULA FakeIP, and cloud metadata IPs remain blocked even when FakeIP TUN is active.
	for _, ipStr := range []string{"192.168.1.1", "100.100.100.200", "fc00::1", "127.0.0.1"} {
		if p.permitsDialAddr("upos-sz-mirrorcos.bilivideo.com", netip.MustParseAddr(ipStr)) {
			t.Errorf("IP %s must remain blocked even when FakeIP TUN is active", ipStr)
		}
	}
}

func TestSingBoxAndClashTunDetectionAndTTLCache(t *testing.T) {
	origLister := fakeIPIfaceLister
	origProbe := fakeIPRouteProbe
	origProvider := fakeIPStateProvider
	origNow := fakeIPNow
	t.Cleanup(func() {
		fakeIPIfaceLister = origLister
		fakeIPRouteProbe = origProbe
		fakeIPStateProvider = origProvider
		fakeIPNow = origNow
		resetFakeIPCache()
	})

	fakeIPStateProvider = probeLocalFakeIPNetState

	// 1) Clash/Mihomo TUN: UP non-loopback interface inside 198.18.0.0/15.
	fakeIPIfaceLister = func() ([]localInterface, error) {
		return []localInterface{
			{Flags: net.FlagUp | net.FlagLoopback, Addrs: []netip.Addr{netip.MustParseAddr("127.0.0.1")}},
			{Flags: net.FlagUp | net.FlagPointToPoint, Addrs: []netip.Addr{netip.MustParseAddr("198.18.0.1")}},
		}, nil
	}
	probeCalls := 0
	fakeIPRouteProbe = func() (netip.Addr, bool) {
		probeCalls++
		return netip.Addr{}, false
	}
	st := probeLocalFakeIPNetState()
	if !st.active {
		t.Fatal("expected Clash/Mihomo 198.18.0.1 TUN to be detected as active")
	}
	if _, ok := st.localAddrs[netip.MustParseAddr("198.18.0.1")]; !ok {
		t.Fatal("expected 198.18.0.1 in localAddrs")
	}
	if probeCalls != 0 {
		t.Fatalf("expected no UDP route probe when 198.18.0.0/15 interface exists, got %d", probeCalls)
	}

	// 2) sing-box TUN split-subnet: tun0 has 172.19.0.1/30 (FlagPointToPoint) and route for 198.18.0.2 selects 172.19.0.1.
	fakeIPIfaceLister = func() ([]localInterface, error) {
		return []localInterface{
			{Flags: net.FlagUp | net.FlagBroadcast, Addrs: []netip.Addr{netip.MustParseAddr("192.168.1.50")}},
			{Flags: net.FlagUp | net.FlagPointToPoint, Addrs: []netip.Addr{netip.MustParseAddr("172.19.0.1")}},
		}, nil
	}
	fakeIPRouteProbe = func() (netip.Addr, bool) {
		return netip.MustParseAddr("172.19.0.1"), true
	}
	st = probeLocalFakeIPNetState()
	if !st.active {
		t.Fatal("expected sing-box TUN (172.19.0.1 p2p + route match) to be detected as active")
	}

	// 3) P2P interface exists, but 198.18.0.2 routes via eth0 (192.168.1.50) -> NOT active.
	fakeIPRouteProbe = func() (netip.Addr, bool) {
		return netip.MustParseAddr("192.168.1.50"), true
	}
	st = probeLocalFakeIPNetState()
	if st.active {
		t.Fatal("expected inactive when 198.18.0.2 routes via non-p2p eth0")
	}

	// 4) Short TTL cache avoids repeated interface scans within 3s and refreshes after TTL.
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	fakeIPNow = func() time.Time { return now }
	listCalls := 0
	fakeIPIfaceLister = func() ([]localInterface, error) {
		listCalls++
		return []localInterface{
			{Flags: net.FlagUp | net.FlagPointToPoint, Addrs: []netip.Addr{netip.MustParseAddr("172.19.0.1")}},
		}, nil
	}
	fakeIPRouteProbe = func() (netip.Addr, bool) {
		return netip.MustParseAddr("172.19.0.1"), true
	}
	resetFakeIPCache()
	if !getFakeIPNetState().active || listCalls != 1 {
		t.Fatalf("first probe failed: listCalls=%d", listCalls)
	}
	now = now.Add(2 * time.Second)
	if !getFakeIPNetState().active || listCalls != 1 {
		t.Fatalf("expected cached result within TTL: listCalls=%d", listCalls)
	}
	now = now.Add(2 * time.Second) // past 3s TTL
	if !getFakeIPNetState().active || listCalls != 2 {
		t.Fatalf("expected cache refresh after TTL: listCalls=%d", listCalls)
	}
}

func TestDialContextDualStackFilteringAndHostBlocking(t *testing.T) {
	origLookup := lookupNetIP
	origDial := dialResolvedAddr
	origProvider := fakeIPStateProvider
	t.Cleanup(func() {
		lookupNetIP = origLookup
		dialResolvedAddr = origDial
		fakeIPStateProvider = origProvider
		resetFakeIPCache()
	})

	resetFakeIPCache()
	fakeIPStateProvider = func() fakeIPNetState {
		return fakeIPNetState{
			active:     true,
			localAddrs: map[netip.Addr]struct{}{netip.MustParseAddr("198.18.0.1"): {}},
		}
	}

	p := StreamPolicy{}

	// 1) Dual-stack FakeIP: [fc00::1, ::ffff:198.18.0.1, 198.18.0.1 (self), 198.18.0.157]
	// Only 198.18.0.157 is permitted and dialed; disallowed entries are skipped without vetoing.
	lookupNetIP = func(_ context.Context, _ string) ([]netip.Addr, error) {
		return []netip.Addr{
			netip.MustParseAddr("fc00::1"),
			netip.MustParseAddr("::ffff:198.18.0.157"),
			netip.MustParseAddr("198.18.0.1"),
			netip.MustParseAddr("198.18.0.157"),
		}, nil
	}
	var dialed []string
	dialResolvedAddr = func(_ context.Context, _, addr string) (net.Conn, error) {
		dialed = append(dialed, addr)
		c1, c2 := net.Pipe()
		_ = c2.Close()
		return c1, nil
	}
	conn, err := p.DialContext(context.Background(), "tcp", "upos-sz-mirrorcos.bilivideo.com:443")
	if err != nil {
		t.Fatalf("dual-stack FakeIP dial unexpectedly failed: %v", err)
	}
	_ = conn.Close()
	if len(dialed) != 1 || dialed[0] != "198.18.0.157:443" {
		t.Fatalf("dialed = %v, want [198.18.0.157:443]", dialed)
	}

	// 2) All answers disallowed -> returns blocked error and dials nothing.
	dialed = nil
	lookupNetIP = func(_ context.Context, _ string) ([]netip.Addr, error) {
		return []netip.Addr{
			netip.MustParseAddr("fc00::1"),
			netip.MustParseAddr("::ffff:198.18.0.157"),
			netip.MustParseAddr("198.18.0.1"),
		}, nil
	}
	if _, err := p.DialContext(context.Background(), "tcp", "upos-sz-mirrorcos.bilivideo.com:443"); err == nil {
		t.Fatal("expected error when all resolved IPs are blocked")
	}
	if len(dialed) != 0 {
		t.Fatalf("must not dial any blocked address, dialed=%v", dialed)
	}

	// 3) Direct DialContext rejects non-standard IPv4 literals & single-label hosts before DNS.
	lookupCalled := false
	lookupNetIP = func(_ context.Context, _ string) ([]netip.Addr, error) {
		lookupCalled = true
		return []netip.Addr{netip.MustParseAddr("198.18.0.157")}, nil
	}
	for _, host := range []string{"0xc6120001:443", "3323068417:443", "0306.022.0.1:443", "198.18.1:443", "router:80", "metadata:80"} {
		if _, err := p.DialContext(context.Background(), "tcp", host); err == nil {
			t.Errorf("DialContext(%q) must fail", host)
		}
	}
	if lookupCalled {
		t.Fatal("DialContext must reject disallowed hosts before calling DNS resolver")
	}
}
