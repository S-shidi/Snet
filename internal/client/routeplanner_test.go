package client

import (
	"testing"

	"github.com/S-shidi/snet/shared/protocol"
)

func TestRoutePlannerInjectsDelegatedCIDRIntoTargetPeer(t *testing.T) {
	peers := []protocol.Node{
		{ID: "node-a", IP: "10.88.1.2", AllowedIPs: []string{"192.168.5.0/24"}},
		{ID: "node-b", IP: "10.88.1.3"},
	}
	routes := []protocol.Route{
		{TargetNodeID: "node-b", CIDR: "192.168.9.0/24", Status: protocol.RouteStatusActive},
	}
	out := NewRoutePlanner("node-self", true).Apply(peers, routes)

	if len(out[0].AllowedIPs) != 1 || out[0].AllowedIPs[0] != "192.168.5.0/24" {
		t.Fatalf("unrelated peer changed: %+v", out[0].AllowedIPs)
	}
	if len(out[1].AllowedIPs) != 1 || out[1].AllowedIPs[0] != "192.168.9.0/24" {
		t.Fatalf("target peer = %+v, want the delegated CIDR", out[1].AllowedIPs)
	}
	// The input must not be mutated.
	if len(peers[1].AllowedIPs) != 0 {
		t.Fatalf("input was mutated: %+v", peers[1].AllowedIPs)
	}
}

func TestRoutePlannerSkipsRoutesOverlappingLocalLAN(t *testing.T) {
	orig := physicalSubnetsFn
	physicalSubnetsFn = func() []string { return []string{"192.168.1.0/24"} }
	t.Cleanup(func() { physicalSubnetsFn = orig })

	peers := []protocol.Node{{ID: "node-b", IP: "10.88.1.3"}}
	routes := []protocol.Route{
		{TargetNodeID: "node-b", CIDR: "192.168.0.0/16", Status: protocol.RouteStatusActive},
		{TargetNodeID: "node-b", CIDR: "192.168.1.0/24", Status: protocol.RouteStatusActive},
		{TargetNodeID: "node-b", CIDR: "192.168.50.0/24", Status: protocol.RouteStatusActive},
	}
	p := NewRoutePlanner("node-self", true)
	out := p.Apply(peers, routes)
	if len(out[0].AllowedIPs) != 1 || out[0].AllowedIPs[0] != "192.168.50.0/24" {
		t.Fatalf("allowed subnets = %+v, want only the non-conflicting route", out[0].AllowedIPs)
	}
	skipped := p.Skipped()
	if len(skipped) != 2 || skipped[0] != "192.168.0.0/16" || skipped[1] != "192.168.1.0/24" {
		t.Fatalf("skipped = %+v, want both overlapping routes", skipped)
	}
}

func TestRoutePlannerIgnoresRoutesWhenRelayDisabled(t *testing.T) {
	peers := []protocol.Node{{ID: "node-b", IP: "10.88.1.3"}}
	routes := []protocol.Route{
		{TargetNodeID: "node-b", CIDR: "192.168.9.0/24", Status: protocol.RouteStatusActive},
	}
	out := NewRoutePlanner("node-self", false).Apply(peers, routes)
	if len(out[0].AllowedIPs) != 0 {
		t.Fatalf("use_relay=false must ignore the delegated routes: %+v", out[0].AllowedIPs)
	}
}

func TestRoutePlannerIgnoresPendingRoutes(t *testing.T) {
	peers := []protocol.Node{{ID: "node-b", IP: "10.88.1.3"}}
	routes := []protocol.Route{
		{TargetNodeID: "node-b", CIDR: "192.168.9.0/24", Status: protocol.RouteStatusPending},
	}
	out := NewRoutePlanner("node-self", true).Apply(peers, routes)
	if len(out[0].AllowedIPs) != 0 {
		t.Fatalf("pending routes must not be injected: %+v", out[0].AllowedIPs)
	}
}

func TestRoutePlannerSkipsSelfTargetedRoutes(t *testing.T) {
	// The gateway must not route its own delegated traffic back into the
	// tunnel: it has to forward it towards the LAN.
	peers := []protocol.Node{{ID: "node-self", IP: "10.88.1.2"}}
	routes := []protocol.Route{
		{TargetNodeID: "node-self", CIDR: "192.168.9.0/24", Status: protocol.RouteStatusActive},
	}
	out := NewRoutePlanner("node-self", true).Apply(peers, routes)
	if len(out[0].AllowedIPs) != 0 {
		t.Fatalf("self-targeted route must be skipped: %+v", out[0].AllowedIPs)
	}
}

func TestRoutePlannerMergesWithOwnSubnetsWithoutDuplicates(t *testing.T) {
	peers := []protocol.Node{
		{ID: "node-b", IP: "10.88.1.3", AllowedIPs: []string{"192.168.9.0/24", "192.168.7.0/24"}},
	}
	routes := []protocol.Route{
		{TargetNodeID: "node-b", CIDR: "192.168.9.0/24", Status: protocol.RouteStatusActive},
		{TargetNodeID: "node-b", CIDR: "192.168.8.0/24", Status: protocol.RouteStatusActive},
	}
	out := NewRoutePlanner("node-self", true).Apply(peers, routes)
	got := out[0].AllowedIPs
	if len(got) != 3 {
		t.Fatalf("allowed subnets = %+v, want 3 entries", got)
	}
	seen := map[string]bool{}
	for _, s := range got {
		if seen[s] {
			t.Fatalf("duplicate subnet %q in %+v", s, got)
		}
		seen[s] = true
	}
	for _, want := range []string{"192.168.9.0/24", "192.168.7.0/24", "192.168.8.0/24"} {
		if !seen[want] {
			t.Fatalf("missing %q in %+v", want, got)
		}
	}
}

func TestRoutePlannerReturnsInputWhenNothingApplies(t *testing.T) {
	peers := []protocol.Node{{ID: "node-b", IP: "10.88.1.3"}}
	out := NewRoutePlanner("node-self", true).Apply(peers, nil)
	if len(out) != 1 || out[0].ID != "node-b" {
		t.Fatalf("unexpected result: %+v", out)
	}
}

func TestConfigRelaySwitchDefaults(t *testing.T) {
	// A fresh config has the gateway role off and the relay routes on.
	c := &Config{}
	if c.RelayAllowed() {
		t.Fatal("allow_relay must default to false")
	}
	if !c.RelayUsed() {
		t.Fatal("use_relay must default to true")
	}
	off := false
	c.UseRelay = &off
	if c.RelayUsed() {
		t.Fatal("use_relay=false must disable the relay routes")
	}
	c.AllowRelay = true
	if !c.RelayAllowed() {
		t.Fatal("allow_relay=true must enable the gateway role")
	}
}

func TestRelayGatewaySubnetsOnlyFromActiveNetworks(t *testing.T) {
	nets := map[string]*NetworkCfg{
		"a": {Subnet: "10.88.1.0/24", Active: true},
		"b": {Subnet: "10.88.2.0/24", Active: false},
		"c": {Subnet: "10.88.1.0/24", Active: true},
		"d": {Subnet: "", Active: true},
	}
	got := relayGatewaySubnets(nets)
	if len(got) != 1 || got[0] != "10.88.1.0/24" {
		t.Fatalf("subnets = %+v, want [10.88.1.0/24]", got)
	}
}

func TestRoutePlannerServedBySelf(t *testing.T) {
	routes := []protocol.Route{
		{TargetNodeID: "node-self", CIDR: "192.168.50.0/24", Status: protocol.RouteStatusActive},
		{TargetNodeID: "node-other", CIDR: "192.168.60.0/24", Status: protocol.RouteStatusActive},
		{TargetNodeID: "node-self", CIDR: "192.168.70.0/24", Status: protocol.RouteStatusPending},
	}
	got := NewRoutePlanner("node-self", true).ServedBySelf(routes)
	if len(got) != 1 || got[0] != "192.168.50.0/24" {
		t.Fatalf("served = %+v, want [192.168.50.0/24]", got)
	}
}

func TestRoutePlannerInjectsPublicHost(t *testing.T) {
	withPhysicalSubnets(t, nil)
	peers := []protocol.Node{{ID: "gateway", IP: "10.88.1.3"}}
	routes := []protocol.Route{{
		TargetNodeID: "gateway",
		CIDR:         "1.1.1.1/32",
		Status:       protocol.RouteStatusActive,
	}}
	out := NewRoutePlanner("self", true).Apply(peers, routes)
	if len(out) != 1 || len(out[0].AllowedIPs) != 1 || out[0].AllowedIPs[0] != "1.1.1.1/32" {
		t.Fatalf("public host route not injected: %+v", out)
	}
}

func TestSameLANPeerIDs(t *testing.T) {
	peers := []protocol.Node{
		{ID: "lan-direct", DirectEndpoint: "172.168.102.134:51823", PublicIPv4: "39.181.5.161"},
		{ID: "lan-local", LocalEndpoint: "192.168.5.9:51821", PublicIPv4: "39.181.5.161"},
		{ID: "overlap-remote", DirectEndpoint: "192.168.5.6:51823", PublicIPv4: "8.8.8.8"},
		{ID: "same-egress", DirectEndpoint: "172.168.102.20:51823", PublicIPv4: "218.108.24.66"},
		{ID: "hub", PublicIPv4: "43.143.11.56"},
	}
	got := sameLANPeerIDs(peers, []string{"172.168.102.0/24", "192.168.5.0/24"}, "39.181.5.161")
	if !got["lan-direct"] || !got["lan-local"] {
		t.Fatalf("same-LAN peers = %+v, want subnet matches", got)
	}
	if got["overlap-remote"] || got["hub"] {
		t.Fatalf("remote peers incorrectly marked same LAN: %+v", got)
	}
	got = sameLANPeerIDs(peers[2:4], nil, "218.108.24.66")
	if got["overlap-remote"] || !got["same-egress"] {
		t.Fatalf("same public egress fallback = %+v, want only same-egress", got)
	}
	if got := sameLANPeerIDs([]protocol.Node{{ID: "no-lan-endpoint", PublicIPv4: "218.108.24.66"}}, nil, "218.108.24.66"); got["no-lan-endpoint"] {
		t.Fatalf("peer without LAN endpoint marked same LAN: %+v", got)
	}
}

func TestRoutePlannerSkipsPublicRoutesToSameLANPeer(t *testing.T) {
	withPhysicalSubnets(t, []string{"172.168.102.0/24"})
	peers := []protocol.Node{{ID: "gateway", IP: "10.10.2.3", DirectEndpoint: "172.168.102.134:51823"}}
	routes := []protocol.Route{
		{TargetNodeID: "gateway", Domain: "iccsxc.spdbccc.com.cn", CIDR: "103.142.97.216/32", Status: protocol.RouteStatusActive},
		{TargetNodeID: "gateway", CIDR: "104.21.5.102/32", Status: protocol.RouteStatusActive},
		{TargetNodeID: "gateway", CIDR: "192.168.50.0/24", Status: protocol.RouteStatusActive},
	}
	p := NewRoutePlanner("self", true)
	p.SetSameLANPeers(sameLANPeerIDs(peers, []string{"172.168.102.0/24"}, ""))
	out := p.Apply(peers, routes)
	if len(out[0].AllowedIPs) != 1 || out[0].AllowedIPs[0] != "192.168.50.0/24" {
		t.Fatalf("same-LAN public routes not skipped: %+v", out[0].AllowedIPs)
	}
	if got := p.Skipped(); len(got) != 2 || got[0] != "103.142.97.216/32" || got[1] != "104.21.5.102/32" {
		t.Fatalf("skipped = %+v", got)
	}
	if got := p.SkippedSameLAN(); len(got) != 2 {
		t.Fatalf("same-LAN skipped = %+v", got)
	}
}
