package client

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/S-shidi/snet/shared/protocol"
)

func TestPathManagerSwitchesSessionAfterAllRelaysAck(t *testing.T) {
	pm := NewPathManager(context.Background(), "net-1", &NetworkCfg{NodeID: "node-a", Token: "tok-a", Port: 1}, "127.0.0.1:9")
	defer pm.Close()

	conn1, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer conn1.Close()
	conn2, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer conn2.Close()

	l1 := &relayLink{endpoint: "relay-1:8092", conn: conn1, ready: true}
	l2 := &relayLink{endpoint: "relay-2:8092", conn: conn2, ready: true}
	oldSID := [16]byte{1}
	newSID := [16]byte{2}
	pm.mu.Lock()
	pm.relayLinks = []*relayLink{l1, l2}
	pm.sessionID = oldSID
	pm.pendingSessionID = newSID
	pm.pendingSince = time.Now()
	pm.pendingAcks = map[*relayLink]bool{l1: false, l2: false}
	pm.mu.Unlock()

	pm.handleHelloAck(l1, conn1, newSID)
	if got := pm.sessionID; got != oldSID {
		t.Fatalf("session switched before all links acked: %x", got)
	}
	pm.handleHelloAck(l2, conn2, newSID)
	if got := pm.sessionID; got != newSID {
		t.Fatalf("session = %x, want %x", got, newSID)
	}
	if !pm.pendingSince.IsZero() || pm.pendingAcks != nil {
		t.Fatalf("pending state not cleared: since=%v acks=%v", pm.pendingSince, pm.pendingAcks)
	}
}

func TestPathManagerStatusRelayFallbackAfterTimeout(t *testing.T) {
	pm := NewPathManager(context.Background(), "net-1", &NetworkCfg{NodeID: "node-a", Token: "tok-a", Port: 1}, "127.0.0.1:9")
	defer pm.Close()
	key := protocol.RelayNodeKey("node-b")
	pm.mu.Lock()
	pm.peerKeys[key] = "node-b"
	pm.relayLinks = []*relayLink{{endpoint: "relay.example:8092", ready: true}}
	pm.directPeers[key] = &directPeer{
		v6Addr:    mustPathAddr(t, "[2001:db8::1]:51820"),
		pathSince: time.Now().Add(-31 * time.Second),
	}
	pm.mu.Unlock()

	entry := peerDirectEntry(t, pm, "node-b")
	if entry["path"] != "relay" {
		t.Fatalf("path = %v, want relay after timeout with ready relay", entry["path"])
	}
}

func TestPathManagerStatusRelayFallbackRequiresReadyRelay(t *testing.T) {
	pm := NewPathManager(context.Background(), "net-1", &NetworkCfg{NodeID: "node-a", Token: "tok-a", Port: 1}, "127.0.0.1:9")
	defer pm.Close()
	key := protocol.RelayNodeKey("node-b")
	pm.mu.Lock()
	pm.peerKeys[key] = "node-b"
	pm.directPeers[key] = &directPeer{
		v6Addr:    mustPathAddr(t, "[2001:db8::1]:51820"),
		pathSince: time.Now().Add(-31 * time.Second),
	}
	pm.mu.Unlock()

	entry := peerDirectEntry(t, pm, "node-b")
	if entry["path"] != "discovering" {
		t.Fatalf("path = %v, want discovering without a ready relay", entry["path"])
	}
}

func TestPathManagerStatusDirectIsNotOverriddenByTimeout(t *testing.T) {
	pm := NewPathManager(context.Background(), "net-1", &NetworkCfg{NodeID: "node-a", Token: "tok-a", Port: 1}, "127.0.0.1:9")
	defer pm.Close()
	key := protocol.RelayNodeKey("node-b")
	addr := mustPathAddr(t, "192.168.1.10:51820")
	pm.mu.Lock()
	pm.peerKeys[key] = "node-b"
	pm.relayLinks = []*relayLink{{endpoint: "relay.example:8092", ready: true}}
	now := time.Now()
	pm.directPeers[key] = &directPeer{
		addr:         addr,
		lanAddr:      addr,
		kind:         "lan",
		ready:        true,
		confirmed:    true,
		confirmSince: now,
		lastData:     now,
		pathSince:    now.Add(-time.Minute),
	}
	pm.mu.Unlock()

	entry := peerDirectEntry(t, pm, "node-b")
	if entry["path"] != "direct" {
		t.Fatalf("path = %v, want direct", entry["path"])
	}
}

func peerDirectEntry(t *testing.T, pm *PathManager, id string) map[string]any {
	t.Helper()
	status := pm.Status()
	peerDirect, ok := status["peerDirect"].(map[string]any)
	if !ok {
		t.Fatalf("peerDirect missing: %+v", status)
	}
	entry, ok := peerDirect[id].(map[string]any)
	if !ok {
		t.Fatalf("peerDirect[%s] missing: %+v", id, peerDirect)
	}
	return entry
}
