package netguard

import (
	"net"
	"testing"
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
