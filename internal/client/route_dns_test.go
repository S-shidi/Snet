package client

import (
	"testing"

	"golang.org/x/net/dns/dnsmessage"

	"github.com/S-shidi/snet/shared/protocol"
)

func TestDNSAnswerPrefixesParsesAAndAAAA(t *testing.T) {
	name := dnsmessage.MustNewName("ipv4.example.com.")
	id := uint16(7)
	qs := []dnsmessage.Question{{Name: name, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET}}
	var a [4]byte
	a[0], a[1], a[2], a[3] = 108, 61, 178, 84
	resp := buildDNSResponse(id, qs, dnsmessage.RCodeSuccess, []dnsmessage.Resource{{
		Header: dnsmessage.ResourceHeader{Name: name, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET, TTL: 30},
		Body:   &dnsmessage.AResource{A: a},
	}})
	v4, v6, ttl := dnsAnswerPrefixes(resp)
	if len(v4) != 1 || v4[0] != "108.61.178.84/32" || len(v6) != 0 || ttl != 30 {
		t.Fatalf("parsed = %v %v ttl=%d", v4, v6, ttl)
	}
	if _, err := parseDNSQuery(resp); err == nil {
		t.Fatal("response must not parse as a query")
	}
}

func TestMergeLearnedPeerRoutes(t *testing.T) {
	peers := []protocol.Node{{ID: "target", AllowedIPs: []string{"103.142.97.216/32"}}, {ID: "other"}}
	out := mergeLearnedPeerRoutes(peers, map[string][]string{"target": {"108.61.178.84/32"}})
	if len(out[0].AllowedIPs) != 2 || out[0].AllowedIPs[1] != "108.61.178.84/32" {
		t.Fatalf("target allowed = %+v", out[0].AllowedIPs)
	}
	if len(peers[0].AllowedIPs) != 1 {
		t.Fatalf("input mutated: %+v", peers[0].AllowedIPs)
	}
	if len(out[1].AllowedIPs) != 0 {
		t.Fatalf("unrelated peer changed: %+v", out[1].AllowedIPs)
	}
}

func TestSuffixRouteStateMatchesLongestRule(t *testing.T) {
	d := NewDaemonAt(&Config{Networks: map[string]*NetworkCfg{}}, "")
	d.suffixRoutes["n1"] = []suffixRouteTarget{
		{Domain: "sub.example.com", TargetNodeID: "t1", TargetIP: "10.88.0.2", Enabled: true},
		{Domain: "example.com", TargetNodeID: "t2", TargetIP: "10.88.0.3", Enabled: true},
	}
	rule, ok := d.matchSuffixRule("n1", "api.sub.example.com")
	if !ok || rule.TargetNodeID != "t1" {
		t.Fatalf("matched rule = %+v ok=%v, want t1", rule, ok)
	}
	rule, ok = d.matchSuffixRule("n1", "api.example.com")
	if !ok || rule.TargetNodeID != "t2" {
		t.Fatalf("matched rule = %+v ok=%v, want t2", rule, ok)
	}
	if _, ok := d.matchSuffixRule("n1", "notexample.com"); ok {
		t.Fatal("lookalike suffix must not match")
	}
}

func TestSuffixRouteStateSkipsSameLANTarget(t *testing.T) {
	cfg := &Config{Networks: map[string]*NetworkCfg{
		"n1": {NodeID: "self", IP: "10.10.2.4", Active: true, Subnet: "10.10.2.0/24"},
	}}
	d := NewDaemonAt(cfg, "")
	st := protocol.PeersResp{
		Peers: []protocol.Node{{
			ID: "target", IP: "10.10.2.3", DirectEndpoint: "172.168.102.134:51823", PublicIPv4: "218.108.24.66",
		}},
		Routes: []protocol.Route{{
			TargetNodeID: "target", Domain: "iccsxc.spdbccc.com.cn", IncludeSubdomains: true,
			Status: protocol.RouteStatusActive,
		}},
	}
	d.syncSuffixRouteState("n1", cfg.Networks["n1"], st, []string{"172.168.102.0/24"}, "218.108.24.66")
	if len(d.suffixRoutes["n1"]) != 0 {
		t.Fatalf("same-LAN suffix rule should be skipped: %+v", d.suffixRoutes["n1"])
	}
	// A remote target with an overlapping LAN must still be configured.
	st.Peers[0].PublicIPv4 = "39.181.5.161"
	d.syncSuffixRouteState("n1", cfg.Networks["n1"], st, []string{"172.168.102.0/24"}, "218.108.24.66")
	if len(d.suffixRoutes["n1"]) != 1 {
		t.Fatalf("remote suffix rule missing: %+v", d.suffixRoutes["n1"])
	}
}

func TestWindowsVirtualAdaptersExcluded(t *testing.T) {
	for _, name := range []string{"snet-az3n95ah", "wintun0", "utun4", "tun0"} {
		if !isVirtualIface(name) {
			t.Fatalf("%s should be treated as virtual", name)
		}
	}
	if isVirtualIface("Ethernet") || isVirtualIface("Wi-Fi") {
		t.Fatal("physical Windows adapter wrongly treated as virtual")
	}
}
