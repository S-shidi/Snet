package client

import (
	"testing"

	"github.com/S-shidi/snet/shared/protocol"
)

func TestRouteEnabledCopyAnnotatesLocalState(t *testing.T) {
	withPhysicalSubnets(t, []string{"10.7.86.0/24"})
	d, _ := newTestDaemon(t)
	d.cfg.Networks = map[string]*NetworkCfg{
		"NET1": {
			Name:   "home",
			NodeID: "self",
			IP:     "10.88.0.44",
			Token:  "tok",
			Subnet: "10.88.0.0/24",
			Active: true,
		},
	}

	out := d.routeEnabledCopy("NET1", []protocol.Route{
		{TargetNodeID: "self", CIDR: "10.7.86.0/24", Status: protocol.RouteStatusActive},
		{TargetNodeID: "other", CIDR: "10.7.86.0/24", Status: protocol.RouteStatusActive},
		{TargetNodeID: "other", CIDR: "192.168.50.0/24", Status: protocol.RouteStatusActive},
		{TargetNodeID: "other", CIDR: "10.7.86.0/24", Status: protocol.RouteStatusPending},
	}, nil)
	if out[0].LocalState != protocol.RouteLocalSelf {
		t.Fatalf("self route local state = %q, want %q", out[0].LocalState, protocol.RouteLocalSelf)
	}
	if out[1].LocalState != protocol.RouteLocalLANConflict {
		t.Fatalf("LAN route local state = %q, want %q", out[1].LocalState, protocol.RouteLocalLANConflict)
	}
	if out[2].LocalState != "" {
		t.Fatalf("unrelated route local state = %q, want empty", out[2].LocalState)
	}
	if out[3].LocalState != "" {
		t.Fatalf("pending route local state = %q, want empty", out[3].LocalState)
	}
}

func TestRouteEnabledCopyMarksSameLANPublicTarget(t *testing.T) {
	withPhysicalSubnets(t, []string{"172.168.102.0/24"})
	d, _ := newTestDaemon(t)
	d.cfg.Networks = map[string]*NetworkCfg{
		"NET1": {NodeID: "self", IP: "10.10.2.2", Subnet: "10.10.2.0/24", Active: true},
	}
	d.sameLANPeers = map[string]map[string]bool{"NET1": {"gateway": true}}
	out := d.routeEnabledCopy("NET1", []protocol.Route{
		{TargetNodeID: "gateway", Domain: "iccsxc.spdbccc.com.cn", Status: protocol.RouteStatusActive},
		{TargetNodeID: "gateway", CIDR: "103.142.97.216/32", Status: protocol.RouteStatusActive},
		{TargetNodeID: "gateway", CIDR: "192.168.50.0/24", Status: protocol.RouteStatusActive},
	}, []protocol.Node{{ID: "gateway", DirectEndpoint: "172.168.102.134:51823"}})
	if out[0].LocalState != protocol.RouteLocalLANConflict || out[1].LocalState != protocol.RouteLocalLANConflict {
		t.Fatalf("same-LAN public routes local state = %+v", out[:2])
	}
	if out[0].LocalReason != "目标设备与本机在同一局域网，无需经 Snet 转发" {
		t.Fatalf("local reason = %q", out[0].LocalReason)
	}
	if out[2].LocalState != "" {
		t.Fatalf("private network route should not be skipped for same LAN: %+v", out[2])
	}
}
