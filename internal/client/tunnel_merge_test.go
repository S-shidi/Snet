package client

import (
	"testing"

	"github.com/S-shidi/snet/shared/protocol"
)

func TestMergeHubOnlyPeersFoldsWGClientIntoHub(t *testing.T) {
	peers := []protocol.Node{
		{ID: "hub", IP: "10.88.0.254", IsHub: true, DeviceID: "snet-hub", Endpoint: "hub.example:51821"},
		{ID: "wg1", IP: "10.88.0.3", DeviceID: "wg-abc", IPv6: "fd00:a:58::3", Endpoint: "relay:51820", AllowedIPs: []string{"192.168.50.0/24"}},
		{ID: "dev", IP: "10.88.0.4", DeviceID: "dev-x", Endpoint: "1.2.3.4:51820"},
	}
	got := mergeHubOnlyPeers(peers)
	if len(got) != 2 {
		t.Fatalf("peers = %d, want 2 (hub + dev)", len(got))
	}
	var hub *protocol.Node
	for i := range got {
		if got[i].IsHub {
			hub = &got[i]
		}
		if got[i].ID == "wg1" {
			t.Fatal("wg-only peer must be folded into the hub peer")
		}
	}
	if hub == nil {
		t.Fatal("hub peer missing")
	}
	want := map[string]bool{"10.88.0.3/32": true, "fd00:a:58::3/128": true, "192.168.50.0/24": true}
	for _, c := range hub.AllowedIPs {
		delete(want, c)
	}
	if len(want) != 0 {
		t.Fatalf("hub AllowedIPs missing %v (got %v)", want, hub.AllowedIPs)
	}
}

func TestMergeHubOnlyPeersNoHubUnchanged(t *testing.T) {
	peers := []protocol.Node{
		{ID: "wg1", IP: "10.88.0.3", DeviceID: "wg-abc"},
		{ID: "dev", IP: "10.88.0.4", DeviceID: "dev-x"},
	}
	got := mergeHubOnlyPeers(peers)
	if len(got) != 2 {
		t.Fatalf("peers = %d, want 2 unchanged", len(got))
	}
}
