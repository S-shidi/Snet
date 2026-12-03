package client

import (
	"strings"
	"testing"

	"github.com/S-shidi/snet/shared/protocol"
)

func TestRouteAllowedDefaultsToEnabledAndPersistsToggle(t *testing.T) {
	cfg := &Config{}
	if !cfg.RouteAllowed("NET1", "10.20.30.0/24") {
		t.Fatal("new route should default to enabled")
	}
	if !cfg.SetRouteAllowed("NET1", "10.20.30.0/24", false) {
		t.Fatal("toggle to disabled should change state")
	}
	if cfg.RouteAllowed("NET1", "10.20.30.0/24") {
		t.Fatal("disabled route should be off")
	}
	if cfg.SetRouteAllowed("NET1", "10.20.30.0/24", false) {
		t.Fatal("setting the same state should not report a change")
	}
	if !cfg.SetRouteAllowed("NET1", "10.20.30.0/24", true) {
		t.Fatal("toggle back to enabled should change state")
	}
}

func TestPlanRelayRoutesHonorsPerRouteSwitch(t *testing.T) {
	d, _ := newTestDaemon(t)
	d.cfg.Networks = map[string]*NetworkCfg{
		"NET1": {NodeID: "self", IP: "10.88.1.2", Subnet: "10.88.1.0/24", Active: true},
	}
	nc := d.cfg.Networks["NET1"]
	peers := []protocol.Node{{ID: "gateway", IP: "10.88.1.3"}}
	routes := []protocol.Route{{
		TargetNodeID: "gateway",
		CIDR:         "10.20.30.0/24",
		Status:       protocol.RouteStatusActive,
	}}

	d.cfg.SetRouteAllowed("NET1", "10.20.30.0/24", false)
	out, _ := d.planRelayRoutesLocked("NET1", nc, routes, peers)
	if len(out) != 1 || len(out[0].AllowedIPs) != 0 {
		t.Fatalf("disabled route still injected: %+v", out)
	}

	d.cfg.SetRouteAllowed("NET1", "10.20.30.0/24", true)
	out, _ = d.planRelayRoutesLocked("NET1", nc, routes, peers)
	if len(out) != 1 || len(out[0].AllowedIPs) != 1 || out[0].AllowedIPs[0] != "10.20.30.0/24" {
		t.Fatalf("enabled route not injected: %+v", out)
	}
}

func TestSetRouteForcedRejectsControlPlaneOverlap(t *testing.T) {
	d, _ := newTestDaemon(t)
	d.cfg.Networks = map[string]*NetworkCfg{
		"NET1": {NodeID: "self", IP: "10.88.0.2", Subnet: "10.88.0.0/24", Active: true, SnetServIP: "10.7.86.9"},
	}
	err := d.SetRouteForced("NET1", "10.7.86.0/24", true)
	if err == nil || !strings.Contains(err.Error(), "协调服务器") {
		t.Fatalf("expected control-plane overlap rejection, got %v", err)
	}
}

func TestRouteForcedDefaultsFalseAndPersists(t *testing.T) {
	cfg := &Config{}
	if cfg.RouteForced("NET1", "10.20.30.0/24") {
		t.Fatal("routes must not be forced by default")
	}
	if !cfg.SetRouteForced("NET1", "10.20.30.0/24", true) {
		t.Fatal("enabling force should change state")
	}
	if !cfg.RouteForced("NET1", "10.20.30.0/24") {
		t.Fatal("force did not persist")
	}
	if !cfg.SetRouteForced("NET1", "10.20.30.0/24", false) {
		t.Fatal("disabling force should change state")
	}
	if cfg.RouteForced("NET1", "10.20.30.0/24") {
		t.Fatal("force should be removed")
	}
}
