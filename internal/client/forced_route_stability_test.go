package client

import (
	"testing"

	"github.com/S-shidi/snet/shared/protocol"
)

// TestForcedRouteSurvivesPhysicalRouteDisappearing reproduces the forced-route
// flap: installing the override moves the physical prefix onto the tunnel, so
// a live netstat probe no longer sees the local LAN. The explicit user force
// must remain authoritative across polls.
func TestForcedRouteSurvivesPhysicalRouteDisappearing(t *testing.T) {
	subnets := []string{"192.168.50.0/24", "192.168.1.0/24"}
	orig := physicalSubnetsFn
	physicalSubnetsFn = func() []string { return subnets }
	t.Cleanup(func() { physicalSubnetsFn = orig })

	d, _ := newTestDaemon(t)
	d.cfg.SetRouteForced("NET1", "192.168.50.0/24", true)
	routes := []protocol.Route{{
		TargetNodeID: "gateway",
		CIDR:         "192.168.50.0/24",
		Status:       protocol.RouteStatusActive,
	}}

	d.mu.Lock()
	forced := d.forcedRoutesLocked("NET1", routes)
	d.mu.Unlock()
	if !forced["192.168.50.0/24"] {
		t.Fatalf("forced route missing before override: %+v", forced)
	}

	// The forced route is now on utun; only the unrelated physical LAN remains.
	subnets = []string{"192.168.1.0/24"}
	d.mu.Lock()
	forced = d.forcedRoutesLocked("NET1", routes)
	d.mu.Unlock()
	if !forced["192.168.50.0/24"] {
		t.Fatalf("forced route lost after the physical prefix moved: %+v", forced)
	}
}

// TestRoutePlannerForceIsAuthoritative makes sure a user-forced route is
// injected even when the live conflict probe has already stopped seeing the
// physical prefix.
func TestRoutePlannerForceIsAuthoritative(t *testing.T) {
	withPhysicalSubnets(t, []string{"192.168.1.0/24"})
	peers := []protocol.Node{{ID: "gateway", IP: "10.88.1.3"}}
	routes := []protocol.Route{{
		TargetNodeID: "gateway",
		CIDR:         "192.168.50.0/24",
		Status:       protocol.RouteStatusActive,
	}}

	p := NewRoutePlanner("self", true, func(cidr string) bool { return cidr == "192.168.50.0/24" })
	out := p.Apply(peers, routes)
	if len(out) != 1 || len(out[0].AllowedIPs) != 1 || out[0].AllowedIPs[0] != "192.168.50.0/24" {
		t.Fatalf("forced route not injected: %+v", out)
	}
	if forced := p.Forced(); len(forced) != 1 || forced[0] != "192.168.50.0/24" {
		t.Fatalf("forced = %+v, want the explicit override", forced)
	}
	if skipped := p.Skipped(); len(skipped) != 0 {
		t.Fatalf("forced route was reported skipped: %+v", skipped)
	}
}

// TestRouteEnabledCopyForcedWithoutLiveConflict keeps the UI's forced state
// and "恢复" control available after the live route-table conflict vanishes.
func TestRouteEnabledCopyForcedWithoutLiveConflict(t *testing.T) {
	withPhysicalSubnets(t, []string{"192.168.1.0/24"})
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
	d.cfg.SetRouteForced("NET1", "192.168.50.0/24", true)

	out := d.routeEnabledCopy("NET1", []protocol.Route{{
		TargetNodeID: "other",
		CIDR:         "192.168.50.0/24",
		Status:       protocol.RouteStatusActive,
	}})
	if out[0].LocalState != protocol.RouteLocalLANConflictForced {
		t.Fatalf("local state = %q, want %q", out[0].LocalState, protocol.RouteLocalLANConflictForced)
	}
}

// TestTunnelSetForcedRoutesStableKeepsPeers ensures a poll that recomputes the
// same forced set does not tear down the peer/routing state.
func TestTunnelSetForcedRoutesStableKeepsPeers(t *testing.T) {
	tn := &Tunnel{
		iface:     "utun9",
		peers:     map[string]protocol.Node{"node": {ID: "node", IP: "10.88.0.2"}},
		forced:    map[string]bool{"192.168.50.0/24": true},
		forcedSet: map[string]bool{},
	}
	tn.SetForcedRoutes(map[string]bool{"192.168.50.0/24": true})
	if len(tn.peers) != 1 {
		t.Fatalf("stable forced set cleared peers: %+v", tn.peers)
	}
}
