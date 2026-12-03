package client

import (
	"errors"
	"testing"

	"github.com/S-shidi/snet/shared/protocol"
)

func TestAddPeerRoutesReportsRouteConflict(t *testing.T) {
	orig := addSubnetRouteFn
	addSubnetRouteFn = func(string, string) error { return errors.New("RTNETLINK answers: File exists") }
	t.Cleanup(func() { addSubnetRouteFn = orig })

	err := addPeerRoutes("tun0", protocol.Node{IP: "10.88.0.2", AllowedIPs: []string{"192.168.1.0/24"}})
	if err == nil {
		t.Fatal("expected addPeerRoutes to return the route error")
	}
}

func TestNoteApplyErrMarksNetworkError(t *testing.T) {
	d, _ := newTestDaemon(t)
	d.cfg.Networks = map[string]*NetworkCfg{
		"NET1": {
			Name:   "home",
			NodeID: "node1",
			IP:     "10.88.0.2",
			Token:  "tok",
			Subnet: "10.88.0.0/24",
			Active: true,
		},
	}

	d.mu.Lock()
	d.noteApplyErrLocked("NET1", ErrRouteConflict)
	d.mu.Unlock()

	status, err := d.Status()
	if err != nil {
		t.Fatal(err)
	}
	nets, _ := status["networks"].([]map[string]any)
	if len(nets) != 1 {
		t.Fatalf("networks = %d, want 1", len(nets))
	}
	if nets[0]["state"] != "error" {
		t.Fatalf("state = %v, want error", nets[0]["state"])
	}
	if nets[0]["error"] != "路由安装失败，可能与本机其他网络冲突" {
		t.Fatalf("error = %v", nets[0]["error"])
	}

	// A successful apply clears the error.
	d.mu.Lock()
	d.noteApplyErrLocked("NET1", nil)
	d.mu.Unlock()
	status, _ = d.Status()
	nets, _ = status["networks"].([]map[string]any)
	if nets[0]["state"] == "error" {
		t.Fatalf("state should clear after success, got %v", nets[0]["state"])
	}
}

func TestRemoveAllPeersRemovesSubnetRoute(t *testing.T) {
	orig := removeSubnetRouteFn
	var gotIface, gotSubnet string
	removeSubnetRouteFn = func(iface, subnet string) error {
		gotIface, gotSubnet = iface, subnet
		return nil
	}
	t.Cleanup(func() { removeSubnetRouteFn = orig })

	tn := &Tunnel{iface: "snet-net1", subnet: "10.88.0.0/24"}
	tn.RemoveAllPeers()
	if gotIface != "snet-net1" || gotSubnet != "10.88.0.0/24" {
		t.Fatalf("removed route = %s %s, want snet-net1 10.88.0.0/24", gotIface, gotSubnet)
	}
	if tn.subnet != "" {
		t.Fatalf("subnet not cleared: %q", tn.subnet)
	}
}

func TestAddAndRemovePeerRoutesForced(t *testing.T) {
	origAdd, origRemove, origSubnet := addForcedRouteFn, removeForcedRouteFn, addSubnetRouteFn
	addForcedRouteFn = func(iface, cidr string) error { return nil }
	addSubnetRouteFn = func(iface, cidr string) error { return nil }
	removeForcedRouteFn = func(iface, cidr string) error { return nil }
	t.Cleanup(func() {
		addForcedRouteFn, removeForcedRouteFn, addSubnetRouteFn = origAdd, origRemove, origSubnet
	})

	node := protocol.Node{IP: "10.88.0.2", AllowedIPs: []string{"192.168.1.0/24", "192.168.2.0/24"}}
	installed := make(map[string]bool)
	if err := addPeerRoutesForced("tun0", node, map[string]bool{"192.168.1.0/24": true}, installed); err != nil {
		t.Fatal(err)
	}
	if !installed["192.168.1.0/24"] {
		t.Fatalf("forced CIDR not tracked: %+v", installed)
	}
	if installed["192.168.2.0/24"] {
		t.Fatalf("normal CIDR wrongly tracked: %+v", installed)
	}
	removePeerRoutesForced("tun0", node, installed)
	if len(installed) != 0 {
		t.Fatalf("forced tracking not cleared: %+v", installed)
	}
}
