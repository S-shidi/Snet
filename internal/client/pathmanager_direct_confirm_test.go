package client

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/S-shidi/snet/shared/protocol"
)

func newDirectConfirmTestManager(t *testing.T) (*PathManager, uint64) {
	t.Helper()
	pm := NewPathManager(context.Background(), "net-1", &NetworkCfg{NodeID: "node-a", Token: "tok-a", Port: 45000}, "127.0.0.1:9")
	t.Cleanup(pm.Close)
	key := protocol.RelayNodeKey("node-b")
	pm.mu.Lock()
	pm.peerKeys[key] = "node-b"
	pm.selfPublicIP = net.ParseIP("198.51.100.5")
	pm.directPeers[key] = &directPeer{
		online:    true,
		relayAddr: mustPathAddr(t, "203.0.113.9:2072"),
	}
	pm.mu.Unlock()
	return pm, key
}

func TestPathManagerDirectStatusRequiresDataConfirmation(t *testing.T) {
	pm, key := newDirectConfirmTestManager(t)
	ack := mustPathAddr(t, "203.0.113.9:2061")
	now := time.Now()
	if !pm.noteDirectPeer(key, ack, now, true) {
		t.Fatal("nearby NAT source port should match the public candidate")
	}
	entry := peerDirectEntry(t, pm, "node-b")
	if entry["path"] != "probing" {
		t.Fatalf("path before data = %v, want probing", entry["path"])
	}
	if entry["probeReady"] != true || entry["confirmed"] != false {
		t.Fatalf("probe state = %+v, want probeReady=true confirmed=false", entry)
	}

	pm.confirmDirectData(key, ack, now.Add(time.Second))
	entry = peerDirectEntry(t, pm, "node-b")
	if entry["path"] != "direct" || entry["confirmed"] != true {
		t.Fatalf("path after direct data = %+v, want confirmed direct", entry)
	}
}

func TestPathManagerRejectsUnrelatedPublicSourcePort(t *testing.T) {
	pm, key := newDirectConfirmTestManager(t)
	if pm.noteDirectPeer(key, mustPathAddr(t, "203.0.113.9:30000"), time.Now(), true) {
		t.Fatal("unrelated source port on a shared public IP must not match")
	}
	entry := peerDirectEntry(t, pm, "node-b")
	if entry["path"] == "direct" {
		t.Fatalf("unrelated source port established direct path: %+v", entry)
	}
}

func TestPathManagerDemotesUnconfirmedDirectProbe(t *testing.T) {
	pm, key := newDirectConfirmTestManager(t)
	now := time.Now()
	pm.mu.Lock()
	dp := pm.directPeers[key]
	dp.ready = true
	dp.addr = mustPathAddr(t, "203.0.113.9:2061")
	dp.kind = "public"
	dp.confirmSince = now.Add(-directConfirmTimeout - time.Second)
	dp.lastRecv = now
	pm.mu.Unlock()

	pm.maintainDirect(now)
	pm.mu.RLock()
	ready, confirmed, addr := dp.ready, dp.confirmed, dp.addr
	pm.mu.RUnlock()
	if ready || confirmed || addr != nil {
		t.Fatalf("unconfirmed probe not demoted: ready=%v confirmed=%v addr=%v", ready, confirmed, addr)
	}
}

func TestPathManagerDemotesDirectAfterDataSilence(t *testing.T) {
	pm, key := newDirectConfirmTestManager(t)
	now := time.Now()
	pm.mu.Lock()
	dp := pm.directPeers[key]
	dp.ready = true
	dp.confirmed = true
	dp.addr = mustPathAddr(t, "203.0.113.9:2061")
	dp.kind = "public"
	dp.confirmSince = now.Add(-time.Minute)
	dp.lastData = now.Add(-directDataDeadAfter - time.Second)
	dp.lastRecv = now
	pm.mu.Unlock()

	pm.maintainDirect(now)
	pm.mu.RLock()
	ready, confirmed, addr := dp.ready, dp.confirmed, dp.addr
	pm.mu.RUnlock()
	if ready || confirmed || addr != nil {
		t.Fatalf("silent direct data path not demoted: ready=%v confirmed=%v addr=%v", ready, confirmed, addr)
	}
}
func TestPathManagerDirectDataFrameConfirmsPath(t *testing.T) {
	pm, key := newDirectConfirmTestManager(t)
	shim, err := newPeerShim(pm, "node-b")
	if err != nil {
		t.Fatal(err)
	}
	defer shim.close()
	pm.mu.Lock()
	pm.ownKey = 0x1234
	pm.shims["node-b"] = shim
	pm.mu.Unlock()

	ack := mustPathAddr(t, "203.0.113.9:2061")
	pm.handleDirectFrame(nil, protocol.RelayFrame{
		Type:        protocol.RelayTypeDirectProbeAck,
		SessionID:   [16]byte{1},
		SenderID:    key,
		RecipientID: pm.ownKey,
	}, ack)
	if entry := peerDirectEntry(t, pm, "node-b"); entry["path"] == "direct" {
		t.Fatalf("probe ack alone confirmed direct path: %+v", entry)
	}

	pm.handleDirectFrame(nil, protocol.RelayFrame{
		Type:        protocol.RelayTypeData,
		SessionID:   [16]byte{1},
		SenderID:    key,
		RecipientID: pm.ownKey,
		Payload:     []byte("wireguard-ciphertext"),
	}, ack)
	if entry := peerDirectEntry(t, pm, "node-b"); entry["path"] != "direct" || entry["confirmed"] != true {
		t.Fatalf("direct data frame did not confirm path: %+v", entry)
	}
}
