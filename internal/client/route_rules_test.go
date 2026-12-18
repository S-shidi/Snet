package client

import (
	"testing"
	"time"

	"github.com/S-shidi/snet/shared/protocol"
)

func TestExpandRelayRoutesDomainV4V6AndLocalToggle(t *testing.T) {
	routes := []protocol.Route{
		{TargetNodeID: "gw", CIDR: "192.168.50.0/24", Status: protocol.RouteStatusActive},
		{
			TargetNodeID: "gw",
			Domain:       "example.com",
			Status:       protocol.RouteStatusActive,
			ResolvedIPv4: []string{"103.142.97.216/32"},
			ResolvedIPv6: []string{"2606:4700:4700::1111/128"},
		},
		{
			TargetNodeID: "gw",
			Domain:       "pending.example.com",
			Status:       protocol.RouteStatusPending,
			ResolvedIPv4: []string{"203.0.113.10/32"},
		},
	}
	allowed := func(r protocol.Route) bool { return routeRuleKey(r) != "domain:example.com" }
	out := expandRelayRoutes(routes, allowed)
	if len(out) != 1 || out[0].CIDR != "192.168.50.0/24" {
		t.Fatalf("disabled domain route leaked: %+v", out)
	}
	all := expandRelayRoutes(routes, func(protocol.Route) bool { return true })
	if len(all) != 3 {
		t.Fatalf("expanded routes = %+v, want static + v4 + v6", all)
	}
	got := map[string]bool{}
	for _, r := range all {
		got[r.CIDR] = true
	}
	for _, want := range []string{"192.168.50.0/24", "103.142.97.216/32", "2606:4700:4700::1111/128"} {
		if !got[want] {
			t.Fatalf("missing %s in %+v", want, all)
		}
	}
	if got["203.0.113.10/32"] {
		t.Fatal("pending domain route must not be installed")
	}
}

func TestRouteRuleKeyAndConfigToggle(t *testing.T) {
	cfg := &Config{}
	if routeRuleKey(protocol.Route{CIDR: "192.168.1.0/24"}) != "192.168.1.0/24" {
		t.Fatal("CIDR key changed")
	}
	if routeRuleKey(protocol.Route{Domain: "Example.COM"}) != "domain:example.com" {
		t.Fatal("domain key not normalized")
	}
	if !cfg.RouteAllowed("n1", "domain:example.com") {
		t.Fatal("route should default enabled")
	}
	if !cfg.SetRouteAllowed("n1", "domain:example.com", false) {
		t.Fatal("SetRouteAllowed should change")
	}
	if cfg.RouteAllowed("n1", "domain:example.com") {
		t.Fatal("route should be disabled")
	}
}

func TestExpandRelayRoutesSkipsUnavailableFamilies(t *testing.T) {
	routes := []protocol.Route{{
		TargetNodeID: "gw",
		Domain:       "checkmyip.com",
		Status:       protocol.RouteStatusActive,
		IPv4Status:   protocol.RouteFamilyActive,
		IPv6Status:   protocol.RouteFamilyUnavailable,
		ResolvedIPv4: []string{"104.21.5.102/32"},
		ResolvedIPv6: []string{"2606:4700:3032::6815:566/128"},
	}}
	out := expandRelayRoutes(routes, func(protocol.Route) bool { return true })
	if len(out) != 1 || out[0].CIDR != "104.21.5.102/32" {
		t.Fatalf("expanded routes = %+v, want only active IPv4 prefix", out)
	}
}

func TestRouteEgressReportRateLimitAndSignature(t *testing.T) {
	now := time.Unix(1000, 0)
	req1 := protocol.UpdateRouteEgressReq{Reports: []protocol.RouteEgressReport{
		{Domain: "b.com", IPv4: []string{"1.1.1.1/32"}, IPv4Status: protocol.RouteFamilyActive, Applied: true},
		{Domain: "a.com", IPv4: []string{"2.2.2.2/32"}, IPv4Status: protocol.RouteFamilyActive, Applied: true},
	}}
	req2 := protocol.UpdateRouteEgressReq{Reports: []protocol.RouteEgressReport{
		{Domain: "a.com", IPv4: []string{"2.2.2.2/32"}, IPv4Status: protocol.RouteFamilyActive, Applied: true},
		{Domain: "b.com", IPv4: []string{"1.1.1.1/32"}, IPv4Status: protocol.RouteFamilyActive, Applied: true},
	}}
	sig := routeEgressReportsSignature(req1)
	if sig != routeEgressReportsSignature(req2) {
		t.Fatal("report signature must not depend on rule order")
	}
	st := &routeEgressReportState{AttemptSig: sig, Sig: sig, LastSuccess: now}
	if routeEgressReportDue(st, sig, now.Add(10*time.Second)) {
		t.Fatal("unchanged report sent before heartbeat")
	}
	if !routeEgressReportDue(st, sig, now.Add(routeEgressReportHeartbeat)) {
		t.Fatal("unchanged report not sent at heartbeat")
	}
	if !routeEgressReportDue(st, sig+"changed", now.Add(time.Second)) {
		t.Fatal("changed report should bypass heartbeat")
	}
	st.RetryAt = now.Add(15 * time.Second)
	if routeEgressReportDue(st, sig, now.Add(14*time.Second)) {
		t.Fatal("failed report sent before retry time")
	}
	if !routeEgressReportDue(st, sig, now.Add(15*time.Second)) {
		t.Fatal("failed report not retried when backoff elapsed")
	}
}
