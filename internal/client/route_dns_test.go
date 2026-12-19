package client

import (
	"context"
	"net"
	"strings"
	"syscall"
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
		{Domain: "sub.example.com", IncludeSubdomains: true, TargetNodeID: "t1", TargetIP: "10.88.0.2", Enabled: true},
		{Domain: "example.com", IncludeSubdomains: true, TargetNodeID: "t2", TargetIP: "10.88.0.3", Enabled: true},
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
	sameLAN := sameLANPeerIDs(st.Peers, []string{"172.168.102.0/24"}, "218.108.24.66")
	d.syncSuffixRouteState("n1", cfg.Networks["n1"], st, sameLAN, nil)
	if len(d.suffixRoutes["n1"]) != 0 {
		t.Fatalf("same-LAN suffix rule should be skipped: %+v", d.suffixRoutes["n1"])
	}
	// A remote target with an overlapping LAN must still be configured.
	st.Peers[0].PublicIPv4 = "39.181.5.161"
	sameLAN = sameLANPeerIDs(st.Peers, []string{"172.168.102.0/24"}, "218.108.24.66")
	d.syncSuffixRouteState("n1", cfg.Networks["n1"], st, sameLAN, nil)
	if len(d.suffixRoutes["n1"]) != 1 {
		t.Fatalf("remote suffix rule missing: %+v", d.suffixRoutes["n1"])
	}
}

func TestSuffixRouteStateSkipsWhenAllResolvedPrefixesSkipped(t *testing.T) {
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
			ResolvedIPv4: []string{"103.142.97.216/32"}, Status: protocol.RouteStatusActive,
		}},
	}
	d.syncSuffixRouteState("n1", cfg.Networks["n1"], st, nil, []string{"103.142.97.216/32"})
	if len(d.suffixRoutes["n1"]) != 0 {
		t.Fatalf("suffix rule with all prefixes skipped should be removed: %+v", d.suffixRoutes["n1"])
	}
}

func TestConfirmedLANPathOverridesStalePublicIP(t *testing.T) {
	cfg := &Config{Networks: map[string]*NetworkCfg{
		"n1": {NodeID: "self", IP: "10.10.2.4", Active: true, Subnet: "10.10.2.0/24"},
	}}
	d := NewDaemonAt(cfg, "")
	pm := NewPathManager(context.Background(), "n1", cfg.Networks["n1"], "")
	key := protocol.RelayNodeKey("target")
	pm.peerKeys = map[uint64]string{key: "target"}
	pm.directPeers = map[uint64]*directPeer{key: {
		kind: "lan", ready: true, confirmed: true, addr: &net.UDPAddr{IP: net.ParseIP("172.168.102.134"), Port: 51823},
	}}
	d.nets["n1"] = &netRuntime{path: pm}

	peers := []protocol.Node{{
		ID: "target", IP: "10.10.2.3", PublicKey: "key", DirectEndpoint: "172.168.102.134:51823",
		PublicIPv4: "39.181.5.161", // stale/mismatched public IP
	}}
	routes := []protocol.Route{{
		TargetNodeID: "target", CIDR: "103.142.97.216/32", Status: protocol.RouteStatusActive,
	}}
	_, _, _ = d.planRelayRoutesLocked("n1", cfg.Networks["n1"], routes, peers, []string{"172.168.102.0/24"}, "218.108.24.66")
	if !d.sameLANPeers["n1"]["target"] {
		t.Fatalf("confirmed LAN path was not classified as same-LAN: %+v", d.sameLANPeers["n1"])
	}
	st := protocol.PeersResp{
		Peers: peers,
		Routes: []protocol.Route{{
			TargetNodeID: "target", Domain: "iccsxc.spdbccc.com.cn", IncludeSubdomains: true,
			Status: protocol.RouteStatusActive,
		}},
	}
	d.syncSuffixRouteState("n1", cfg.Networks["n1"], st, d.sameLANPeers["n1"], nil)
	if len(d.suffixRoutes["n1"]) != 0 {
		t.Fatalf("confirmed same-LAN target must not install suffix DNS: %+v", d.suffixRoutes["n1"])
	}
}

func TestReconcileSuffixRouteStateRemovesDisabledRule(t *testing.T) {
	cfg := &Config{Networks: map[string]*NetworkCfg{
		"n1": {NodeID: "self", IP: "10.10.2.4", Active: true, Subnet: "10.10.2.0/24"},
	}}
	d := NewDaemonAt(cfg, "")
	d.suffixRoutes["n1"] = []suffixRouteTarget{{
		Domain: "iccsxc.spdbccc.com.cn", TargetNodeID: "target", TargetIP: "10.10.2.3", Enabled: true,
	}}
	d.suffixRoutesSig["n1"] = suffixRouteTargetsSignature(d.suffixRoutes["n1"])
	d.cfg.SetRouteAllowed("n1", "domain:iccsxc.spdbccc.com.cn", false)
	if !d.reconcileSuffixRouteStateLocked("n1") {
		t.Fatal("disabled suffix route change was not detected")
	}
	rules := d.suffixRoutes["n1"]
	if len(rules) != 1 || rules[0].Enabled {
		t.Fatalf("disabled suffix route still enabled: %+v", rules)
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

func TestExactDomainRuleMatchesRootOnly(t *testing.T) {
	d := NewDaemonAt(&Config{Networks: map[string]*NetworkCfg{}}, "")
	d.suffixRoutes["n1"] = []suffixRouteTarget{
		{Domain: "example.com", IncludeSubdomains: false, TargetNodeID: "t1", TargetIP: "10.88.0.2", Enabled: true},
	}
	if rule, ok := d.matchSuffixRule("n1", "example.com"); !ok || rule.TargetNodeID != "t1" {
		t.Fatalf("exact root match = %+v ok=%v", rule, ok)
	}
	if _, ok := d.matchSuffixRule("n1", "api.example.com"); ok {
		t.Fatal("exact-only rule must not match a subdomain")
	}
	if _, ok := d.matchSuffixRule("n1", "notexample.com"); ok {
		t.Fatal("exact-only rule must not match lookalike suffix")
	}
}

func TestSyncSuffixRouteStateIncludesExactRules(t *testing.T) {
	cfg := &Config{Networks: map[string]*NetworkCfg{
		"n1": {NodeID: "self", IP: "10.10.2.4", Active: true, Subnet: "10.10.2.0/24"},
	}}
	d := NewDaemonAt(cfg, "")
	st := protocol.PeersResp{
		Peers: []protocol.Node{{ID: "target", IP: "10.10.2.3", PublicIPv4: "39.181.5.161"}},
		Routes: []protocol.Route{{
			TargetNodeID: "target", Domain: "example.com", IncludeSubdomains: false,
			ResolvedIPv4: []string{"103.142.97.216/32"}, Status: protocol.RouteStatusActive,
		}},
		TargetRoutes: []protocol.Route{{
			TargetNodeID: "self", Domain: "exact-self.example.com", IncludeSubdomains: false,
			ResolvedIPv4: []string{"203.0.113.10/32"}, Status: protocol.RouteStatusActive,
		}},
	}
	d.syncSuffixRouteState("n1", cfg.Networks["n1"], st, nil, nil)
	rules := d.suffixRoutes["n1"]
	if len(rules) != 2 {
		t.Fatalf("rules = %+v, want remote exact + self exact", rules)
	}
	byDomain := map[string]suffixRouteTarget{}
	for _, r := range rules {
		byDomain[r.Domain] = r
	}
	if r, ok := byDomain["example.com"]; !ok || r.Self || r.IncludeSubdomains || r.TargetNodeID != "target" {
		t.Fatalf("remote exact rule = %+v", r)
	}
	if r, ok := byDomain["exact-self.example.com"]; !ok || !r.Self || r.IncludeSubdomains {
		t.Fatalf("self exact rule = %+v", r)
	}
}

func TestSuffixDNSHealthErrorWhenSelfListenerUnavailable(t *testing.T) {
	cfg := &Config{Networks: map[string]*NetworkCfg{
		"n1": {NodeID: "self", IP: "10.10.2.4", Active: true, Subnet: "10.10.2.0/24"},
	}}
	d := NewDaemonAt(cfg, "")
	d.nets["n1"] = &netRuntime{tun: &Tunnel{ip: "10.10.2.4"}}
	d.suffixRoutes["n1"] = []suffixRouteTarget{{
		Domain: "example.com", IncludeSubdomains: true, TargetNodeID: "self", TargetIP: "10.10.2.4", Self: true, Enabled: true,
	}}
	if got := d.suffixDNSHealthError("n1", false); got == "" {
		t.Fatal("missing error when self DNS listener is not running")
	}
	d.nets["n1"].dnsErr = "bind: address already in use"
	if got := d.suffixDNSHealthError("n1", false); !strings.Contains(got, "address already in use") {
		t.Fatalf("health error = %q", got)
	}
	d.nets["n1"].dnsSrv = &suffixDNSServer{ip: "10.10.2.4", port: suffixDNSInternalPort}
	if got := d.suffixDNSHealthError("n1", false); got != "" {
		t.Fatalf("healthy listener reported error: %q", got)
	}
}

func TestExactDomainRuleDoesNotMatchSubdomainInDNS(t *testing.T) {
	d := NewDaemonAt(&Config{Networks: map[string]*NetworkCfg{}}, "")
	d.suffixRoutes["n1"] = []suffixRouteTarget{
		{Domain: "example.com", IncludeSubdomains: false, TargetNodeID: "t1", TargetIP: "10.88.0.2", Enabled: true},
	}
	if _, ok := d.matchSuffixRule("n1", "api.example.com"); ok {
		t.Fatal("exact-only rule unexpectedly matched subdomain")
	}
	if _, ok := d.matchSuffixRule("n1", "example.com"); !ok {
		t.Fatal("exact-only rule failed to match root")
	}
}

func TestSuffixDNSHealthRequiresListenerBeforeRulesExist(t *testing.T) {
	cfg := &Config{Networks: map[string]*NetworkCfg{
		"n1": {NodeID: "self", IP: "10.10.2.4", Active: true, Subnet: "10.10.2.0/24"},
	}}
	d := NewDaemonAt(cfg, "")
	d.nets["n1"] = &netRuntime{tun: &Tunnel{ip: "10.10.2.4"}}
	if got := d.suffixDNSHealthError("n1", false); got != "" {
		t.Fatalf("listener should not be required without domain rules: %q", got)
	}
	if got := d.suffixDNSHealthError("n1", true); got == "" {
		t.Fatal("target with domain route must wait for DNS listener")
	}
}

func TestSuffixDNSServerFallsBackWhenPort53Busy(t *testing.T) {
	var ports []int
	srv, err := startSuffixDNSServerWith("n1", "127.0.0.1", nil, func(ip net.IP, port int) (*net.UDPConn, net.Listener, error) {
		ports = append(ports, port)
		if port == suffixDNSPort {
			return nil, nil, syscall.EADDRINUSE
		}
		udp, err := net.ListenUDP("udp4", &net.UDPAddr{IP: ip, Port: 0})
		if err != nil {
			return nil, nil, err
		}
		ln, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			_ = udp.Close()
			return nil, nil, err
		}
		return udp, ln, nil
	})
	if err != nil {
		t.Fatalf("fallback listener: %v", err)
	}
	defer srv.Close()
	if len(ports) != 2 || ports[0] != suffixDNSPort || ports[1] != suffixDNSInternalPort {
		t.Fatalf("listen ports = %v", ports)
	}
	if srv.port != suffixDNSInternalPort {
		t.Fatalf("server port = %d, want %d", srv.port, suffixDNSInternalPort)
	}
}
