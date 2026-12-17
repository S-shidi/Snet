package client

import (
	"context"
	"net"
	"testing"
)

func TestPeerV6AddrRejectsULAAndLinkLocal(t *testing.T) {
	for _, raw := range []string{
		"[fdbc:b1aa:db4c::824]:51820",
		"[fc00::1]:51820",
		"[fe80::1]:51820",
		"[::1]:51820",
	} {
		if got := peerV6Addr(raw); got != nil {
			t.Fatalf("peerV6Addr(%q) = %v, want nil", raw, got)
		}
	}
	if got := peerV6Addr("[2001:db8::1]:51820"); got == nil {
		t.Fatal("global IPv6 peer address was rejected")
	}
}

func TestIsVirtualInterfaceName(t *testing.T) {
	for _, name := range []string{"docker0", "veth123", "br-abc123", "virbr0", "tun0", "wg0"} {
		if !isVirtualInterfaceName(name) {
			t.Fatalf("%q should be treated as virtual", name)
		}
	}
	for _, name := range []string{"eth0", "enp1s0", "wlan0"} {
		if isVirtualInterfaceName(name) {
			t.Fatalf("%q should not be treated as virtual", name)
		}
	}
}

func TestIPv6DirectEnabledRequiresLocalSourceAndSocket(t *testing.T) {
	conn := &net.UDPConn{}
	cases := []struct {
		name     string
		localV6  string
		sourceOK bool
		conn     *net.UDPConn
		want     bool
	}{
		{name: "global address and socket", localV6: "2409:8a28::1", conn: conn, want: true},
		{name: "injected or dial source and socket", sourceOK: true, conn: conn, want: true},
		{name: "address without socket", localV6: "2409:8a28::1", want: false},
		{name: "socket without source", conn: conn, want: false},
		{name: "no address or source", sourceOK: false, conn: conn, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ipv6DirectEnabled(tc.localV6, tc.sourceOK, tc.conn); got != tc.want {
				t.Fatalf("ipv6DirectEnabled(%q, %v, conn=%v) = %v, want %v", tc.localV6, tc.sourceOK, tc.conn != nil, got, tc.want)
			}
		})
	}
}

func TestFilterDirectCandidatesDropsIPv6WithoutSource(t *testing.T) {
	cands := []directCandidate{
		{kind: "lan", addr: mustPathAddr(t, "192.168.1.10:51823")},
		{kind: "ipv6", addr: mustPathAddr(t, "[2409:8a28::2]:51824")},
		{kind: "public", addr: mustPathAddr(t, "203.0.113.9:1509")},
	}
	got := filterDirectCandidates(cands, false)
	if len(got) != 2 {
		t.Fatalf("filtered candidates = %+v, want 2", got)
	}
	for _, c := range got {
		if c.kind == "ipv6" {
			t.Fatalf("ipv6 candidate kept without IPv6 source: %+v", got)
		}
	}
	if got := filterDirectCandidates(cands, true); len(got) != 3 {
		t.Fatalf("filtered candidates with IPv6 = %+v, want all 3", got)
	}
}

func TestNoteDirectMappingDoesNotClaimConeOnRepeat(t *testing.T) {
	pm := NewPathManager(context.Background(), "net-1", &NetworkCfg{NodeID: "node-a", Token: "tok-a", Port: 45000}, "127.0.0.1:9")
	defer pm.Close()
	pm.noteDirectMapping("198.51.100.10:2561")
	pm.mu.RLock()
	first := pm.natType
	pub := pm.selfPublicIP
	pm.mu.RUnlock()
	if first != "unknown" {
		t.Fatalf("first mapping natType = %q, want unknown", first)
	}
	if pub == nil || pub.String() != "198.51.100.10" {
		t.Fatalf("selfPublicIP = %v, want 198.51.100.10", pub)
	}
	pm.noteDirectMapping("198.51.100.10:2561")
	pm.mu.RLock()
	repeat := pm.natType
	pm.mu.RUnlock()
	if repeat == "cone" {
		t.Fatal("repeated identical Relay mapping must not be classified as cone")
	}
	pm.noteDirectMapping("198.51.100.10:2562")
	pm.mu.RLock()
	changed := pm.natType
	pm.mu.RUnlock()
	if changed != "symmetric" {
		t.Fatalf("changed mapping natType = %q, want symmetric", changed)
	}
}
