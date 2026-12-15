package client

import (
	"net"
	"reflect"
	"testing"

	"github.com/S-shidi/snet/shared/protocol"
)

func TestLANNATRemoteRoutesIncludesAllActiveDestinations(t *testing.T) {
	routes := []protocol.Route{
		{TargetNodeID: "gateway", CIDR: "192.168.1.0/24", Status: protocol.RouteStatusActive},
		{TargetNodeID: "gateway", CIDR: "203.0.113.9/32", Status: protocol.RouteStatusActive},
		{TargetNodeID: "self", CIDR: "10.7.86.0/24", Status: protocol.RouteStatusActive},
		{TargetNodeID: "gateway", CIDR: "192.168.2.0/24", Status: protocol.RouteStatusPending},
		{TargetNodeID: "gateway", CIDR: "192.168.3.0/24", Status: protocol.RouteStatusActive},
	}
	got := lanNATRemoteRoutes(routes, "self", []string{"192.168.3.0/24"})
	want := []string{"192.168.1.0/24", "203.0.113.9/32"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("routes = %v, want %v", got, want)
	}
}

func TestLANNATRuleKeyChangesWithRoutesAndInterfaces(t *testing.T) {
	specs := []lanNATSpec{{NetworkID: "N1", TUN: "snet0", Routes: []string{"192.168.1.0/24"}}}
	ifaces := []string{"eth0"}
	base := lanNATRuleKey(specs, ifaces)
	if got := lanNATRuleKey(specs, ifaces); got != base {
		t.Fatal("key is not stable")
	}
	specs[0].Routes = append(specs[0].Routes, "203.0.113.9/32")
	if got := lanNATRuleKey(specs, ifaces); got == base {
		t.Fatal("key did not change with routes")
	}
	if got := lanNATRuleKey(specs, []string{"eth0", "br-lan"}); got == base {
		t.Fatal("key did not change with interfaces")
	}
}

func TestLANNATSourceIPAcceptsPrivateAndCGNATOnly(t *testing.T) {
	for _, raw := range []string{"10.7.86.11", "192.168.1.1", "172.16.0.1", "100.64.0.1", "100.127.255.254"} {
		if !lanNATSourceIP(parseTestIP(raw)) {
			t.Fatalf("%s should be accepted", raw)
		}
	}
	for _, raw := range []string{"8.8.8.8", "100.0.0.1", "100.128.0.1"} {
		if lanNATSourceIP(parseTestIP(raw)) {
			t.Fatalf("%s should be rejected", raw)
		}
	}
}

func TestSetLANNATAllowsEnableWithoutDelegatedRoutes(t *testing.T) {
	if !lanNATSupported() {
		t.Skip("LAN NAT is not supported on this platform")
	}
	d, cfgPath := newTestDaemon(t)
	d.lanNATClean = true
	d.cfg.Networks = map[string]*NetworkCfg{"N1": {Name: "NoRoutes", Active: true}}
	if err := d.SetLANNAT("N1", true); err != nil {
		t.Fatalf("SetLANNAT enable without routes: %v", err)
	}
	if !d.cfg.Networks["N1"].LANNAT {
		t.Fatal("LAN NAT was not enabled")
	}
	if msg := d.lanNATErrs["N1"]; msg != "" {
		t.Fatalf("unexpected LAN NAT error while waiting for routes: %q", msg)
	}
	reloaded, err := LoadConfigAt(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if !reloaded.Networks["N1"].LANNAT {
		t.Fatal("enabled LAN NAT was not persisted")
	}
	if err := d.SetLANNAT("N1", false); err != nil {
		t.Fatalf("SetLANNAT disable: %v", err)
	}
	if reloaded, err = LoadConfigAt(cfgPath); err != nil {
		t.Fatal(err)
	}
	if reloaded.Networks["N1"].LANNAT {
		t.Fatal("disabled LAN NAT was not persisted")
	}
}

func parseTestIP(raw string) net.IP {
	return net.ParseIP(raw)
}
