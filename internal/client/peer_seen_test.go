package client

import (
	"testing"

	"github.com/S-shidi/snet/shared/protocol"
)

func TestFreshPeerSeenIDsReportsOnlyChangedActivity(t *testing.T) {
	peers := []protocol.Node{{ID: "wg-1", PublicKey: "pk1"}, {ID: "node-2", PublicKey: "pk2"}}
	marks := make(map[string]peerSeenMark)
	stats := map[string]PeerStats{
		"pk1": {LastHandshakeSec: 100, RxBytes: 10, TxBytes: 20},
		"pk2": {LastHandshakeSec: 100, RxBytes: 10, TxBytes: 20},
	}
	now := int64(150)
	ids := freshPeerSeenIDs(peers, stats, marks, now)
	if len(ids) != 2 {
		t.Fatalf("first report ids=%v, want both peers", ids)
	}
	if ids := freshPeerSeenIDs(peers, stats, marks, now+15); len(ids) != 0 {
		t.Fatalf("unchanged activity reported again: %v", ids)
	}

	// Bytes changed (keepalive/data) -> report again.
	st := stats["pk1"]
	st.RxBytes = 100
	stats["pk1"] = st
	if ids := freshPeerSeenIDs(peers, stats, marks, now+30); len(ids) != 1 || ids[0] != "wg-1" {
		t.Fatalf("changed activity ids=%v, want [wg-1]", ids)
	}

	// Stale handshake and zero handshake are never reported.
	stats["pk1"] = PeerStats{LastHandshakeSec: 100, RxBytes: 200, TxBytes: 300}
	if ids := freshPeerSeenIDs(peers, stats, marks, 281); len(ids) != 0 {
		t.Fatalf("stale handshake reported: %v", ids)
	}
	stats["pk1"] = PeerStats{LastHandshakeSec: 100, RxBytes: 100, TxBytes: 20}
	stats["pk2"] = PeerStats{RxBytes: 999}
	if ids := freshPeerSeenIDs(peers, stats, marks, now+45); len(ids) != 0 {
		t.Fatalf("zero/stale handshake reported: %v", ids)
	}
}
