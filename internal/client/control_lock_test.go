package client

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/S-shidi/snet/shared/protocol"
)

// TestSlowRemoteCallDoesNotBlockControl verifies a hung coordination request
// cannot hold d.mu and stall Status or local-only route switches.
func TestSlowRemoteCallDoesNotBlockControl(t *testing.T) {
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case started <- struct{}{}:
		default:
		}
		select {
		case <-release:
		case <-r.Context().Done():
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	defer close(release)

	dir := t.TempDir()
	cfg := &Config{
		DeviceID: "TESTDEVICE123",
		Networks: map[string]*NetworkCfg{
			"N1": {
				Name:        "slow",
				NodeID:      "NODE12345678",
				Token:       "token",
				Subnet:      "10.7.86.0/24",
				Active:      true,
				SnetServURL: srv.URL,
			},
		},
	}
	d := NewDaemonAt(cfg, filepath.Join(dir, "config.json"))
	d.SetDeviceIDFile("")
	defer d.Close()

	ctx, cancel := context.WithCancel(context.Background())
	ingressDone := make(chan error, 1)
	go func() {
		_, err := d.IngressRoutesContext(ctx, "N1")
		ingressDone <- err
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("ingress request never reached fake server")
	}

	statusDone := make(chan error, 1)
	go func() {
		_, err := d.Status()
		statusDone <- err
	}()
	select {
	case err := <-statusDone:
		if err != nil {
			t.Fatalf("Status: %v", err)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("Status blocked behind remote ingress request")
	}

	routeDone := make(chan error, 1)
	go func() { routeDone <- d.SetRouteEnabled("N1", "203.0.113.9/32", true) }()
	select {
	case err := <-routeDone:
		if err != nil {
			t.Fatalf("SetRouteEnabled: %v", err)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("target route toggle blocked behind remote request")
	}

	cancel()
	select {
	case <-ingressDone:
	case <-time.After(2 * time.Second):
		t.Fatal("canceled ingress request did not return")
	}
}

func TestRoutePlannerSkipsPrefixOwnedByAnotherNetwork(t *testing.T) {
	peers := []protocol.Node{{ID: "T1", IP: "10.7.86.5"}}
	routes := []protocol.Route{{
		TargetNodeID: "T1",
		CIDR:         "103.142.97.216/32",
		Status:       protocol.RouteStatusActive,
	}}
	p := NewRoutePlanner("SELF", true)
	p.SetBlockedPrefixes(map[string]string{"103.142.97.216/32": "OTHER"})
	out := p.Apply(peers, routes)
	if len(out) != 1 || len(out[0].AllowedIPs) != 0 {
		t.Fatalf("conflicting prefix was injected: %+v", out)
	}
	if got := p.Conflicts()["103.142.97.216/32"]; got != "OTHER" {
		t.Fatalf("conflict owner = %q, want OTHER", got)
	}
	if len(p.Skipped()) != 1 {
		t.Fatalf("skipped = %v, want the conflicting prefix", p.Skipped())
	}
}

func TestRouteEnabledCopyReportsCrossNetworkConflict(t *testing.T) {
	d, _ := newTestDaemon(t)
	d.cfg.Networks = map[string]*NetworkCfg{
		"A": {Name: "a", NodeID: "SELF", IP: "10.7.86.2", Token: "ta", Subnet: "10.7.86.0/24", Active: true},
		"B": {Name: "b", NodeID: "OTHER", IP: "10.8.86.2", Token: "tb", Subnet: "10.8.86.0/24", Active: true},
	}
	d.sameLANPeers = map[string]map[string]bool{"A": {}}
	d.routePrefixConflicts = map[string]map[string]string{
		"A": {"103.142.97.216/32": "B"},
	}
	routes := []protocol.Route{{
		TargetNodeID: "OTHER",
		CIDR:         "103.142.97.216/32",
		Status:       protocol.RouteStatusActive,
	}}
	out := d.routeEnabledCopy("A", routes, nil)
	if len(out) != 1 || out[0].LocalState != protocol.RouteLocalLANConflict {
		t.Fatalf("local state = %+v, want local LAN conflict", out)
	}
	if !strings.Contains(out[0].LocalReason, "B") {
		t.Fatalf("local reason = %q, want owning network B", out[0].LocalReason)
	}
}

func TestPlanRelayRoutesSkipsPrefixOnOtherActiveTunnel(t *testing.T) {
	d, _ := newTestDaemon(t)
	cfg := &Config{
		DeviceID: "TESTDEVICE123",
		Networks: map[string]*NetworkCfg{
			"A": {Name: "a", NodeID: "SELF", IP: "10.7.86.2", Token: "ta", Subnet: "10.7.86.0/24", Active: true},
			"B": {Name: "b", NodeID: "SELF", IP: "10.8.86.2", Token: "tb", Subnet: "10.8.86.0/24", Active: true},
		},
	}
	d.cfg = cfg
	d.nets = map[string]*netRuntime{
		"B": {tun: &Tunnel{peers: map[string]protocol.Node{
			"T1": {ID: "T1", IP: "10.8.86.5", AllowedIPs: []string{"103.142.97.216/32"}},
		}}},
	}
	peers := []protocol.Node{{ID: "T1", IP: "10.7.86.5"}}
	routes := []protocol.Route{{TargetNodeID: "T1", CIDR: "103.142.97.216/32", Status: protocol.RouteStatusActive}}
	d.mu.Lock()
	out, skipped, _ := d.planRelayRoutesLocked("A", cfg.Networks["A"], routes, peers, nil, "")
	conflicts := d.routePrefixConflicts["A"]
	d.mu.Unlock()
	if len(out) != 1 || len(out[0].AllowedIPs) != 0 {
		t.Fatalf("owned prefix was injected into A: %+v", out)
	}
	if len(skipped) != 1 {
		t.Fatalf("skipped = %v, want one conflict", skipped)
	}
	if conflicts["103.142.97.216/32"] != "B" {
		t.Fatalf("conflicts = %v, want owner B", conflicts)
	}
}
