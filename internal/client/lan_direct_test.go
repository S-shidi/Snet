package client

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/S-shidi/snet/shared/protocol"
)

func TestPeerLANAddrAcceptsPublicCodedLANPrefix(t *testing.T) {
	nets := parseLocalNets([]string{"172.168.102.0/24"})
	if got := peerLANAddr("172.168.102.20:51822", nets); got == nil || got.IP.String() != "172.168.102.20" {
		t.Fatalf("peerLANAddr = %v, want 172.168.102.20:51822", got)
	}
	if got := peerLANAddr("172.168.103.20:51822", nets); got != nil {
		t.Fatalf("peerLANAddr outside local subnet = %v, want nil", got)
	}
	if got := peerDirectAddr("172.168.102.20:51822"); got == nil {
		t.Fatal("peerDirectAddr rejected public-coded LAN address")
	}
}

func TestBuildCandidatesKeepsLocalLANAsSingleProbe(t *testing.T) {
	local := []string{"172.168.102.0/24"}
	got := buildCandidates("172.168.102.20:51822", local)
	if len(got) != 1 || got[0] != "172.168.102.20:51822" {
		t.Fatalf("LAN buildCandidates = %v, want single endpoint", got)
	}
	// A public address still gets a port window for NAT hole punching.
	if got := buildCandidates("203.0.113.9:51822", local); len(got) <= 1 {
		t.Fatalf("public buildCandidates = %v, want port window", got)
	}
}

func TestPathManagerCandidatesUseLANForPublicCodedSubnet(t *testing.T) {
	pm := NewPathManager(context.Background(), "net-1", &NetworkCfg{NodeID: "node-a", Token: "tok-a", Port: 1}, "127.0.0.1:9")
	defer pm.Close()
	peer := protocol.Node{ID: "node-b", PublicKey: "pk-b", IP: "10.88.0.2", DirectEndpoint: "172.168.102.20:51822", Online: true}
	pm.UpdatePeersWithContext([]protocol.Node{peer}, []string{"172.168.102.0/24"}, "203.0.113.50")
	key := protocol.RelayNodeKey("node-b")
	pm.mu.Lock()
	dp := pm.directPeers[key]
	pm.mu.Unlock()
	if dp == nil || dp.lanAddr == nil {
		t.Fatalf("direct peer missing LAN candidate: %+v", dp)
	}
	if dp.lanAddr.IP.String() != "172.168.102.20" || dp.lanAddr.Port != 51822 {
		t.Fatalf("lanAddr = %v", dp.lanAddr)
	}
	result := pm.Status()
	peerDirect := result["peerDirect"].(map[string]any)["node-b"].(map[string]any)
	if peerDirect["lan"] != "172.168.102.20:51822" {
		t.Fatalf("status lan = %v", peerDirect["lan"])
	}
}

func TestLocalIPv4Subnet24(t *testing.T) {
	if got := localIPv4Subnet24("192.168.5.9"); got != "192.168.5.0/24" {
		t.Fatalf("localIPv4Subnet24 = %q, want 192.168.5.0/24", got)
	}
	if got := localIPv4Subnet24("240a:42a8:1000:40d9::9"); got != "" {
		t.Fatalf("IPv6 input derived %q, want empty", got)
	}
	if got := localIPv4Subnet24("127.0.0.1"); got != "" {
		t.Fatalf("loopback derived %q, want empty", got)
	}
}

func TestPathManagerAcceptsPeerDirectEndpointWithoutLocalSubnets(t *testing.T) {
	pm := NewPathManager(context.Background(), "net-1", &NetworkCfg{NodeID: "node-a", Token: "tok-a", Port: 45000}, "127.0.0.1:9")
	defer pm.Close()
	peer := protocol.Node{ID: "node-b", PublicKey: "pk-b", IP: "10.88.0.2", DirectEndpoint: "192.168.5.15:51824", Online: true}
	// Simulate Android failing to enumerate its Wi-Fi prefix.
	pm.UpdatePeersWithContext([]protocol.Node{peer}, nil, "203.0.113.50")
	key := protocol.RelayNodeKey("node-b")
	addr := mustPathAddr(t, "192.168.5.15:51824")
	if !pm.noteDirectPeer(key, addr, time.Now(), true) {
		t.Fatal("peer's advertised LAN source was rejected without local subnets")
	}
	pm.mu.RLock()
	dp := pm.directPeers[key]
	ready, kind, lanAddr := dp.ready, dp.kind, dp.lanAddr
	pm.mu.RUnlock()
	if !ready || kind != "lan" || lanAddr == nil || !sameUDPAddr(lanAddr, addr) {
		t.Fatalf("direct peer state ready=%v kind=%q lanAddr=%v", ready, kind, lanAddr)
	}
	// The learned LAN endpoint must survive the next peer refresh even when
	// local subnet enumeration still returns no prefixes.
	pm.UpdatePeersWithContext([]protocol.Node{peer}, nil, "203.0.113.50")
	pm.mu.RLock()
	dp = pm.directPeers[key]
	ready, kind, lanAddr = dp.ready, dp.kind, dp.lanAddr
	pm.mu.RUnlock()
	if !ready || kind != "lan" || lanAddr == nil || !sameUDPAddr(lanAddr, addr) {
		t.Fatalf("LAN path lost after peer refresh ready=%v kind=%q lanAddr=%v", ready, kind, lanAddr)
	}
}

func TestPathManagerSendToPeerFallsBackToRelay(t *testing.T) {
	relay, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer relay.Close()
	conn, err := net.DialUDP("udp", nil, relay.LocalAddr().(*net.UDPAddr))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	pm := NewPathManager(context.Background(), "net-1", &NetworkCfg{NodeID: "node-a", Token: "tok-a", Port: 1}, "127.0.0.1:9")
	defer pm.Close()
	sid := [16]byte{1, 2, 3}
	pm.mu.Lock()
	pm.sessionID = sid
	pm.relayLinks = []*relayLink{{endpoint: "relay.test:8092", conn: conn, ready: true}}
	pm.peerKeys[protocol.RelayNodeKey("node-b")] = "node-b"
	pm.mu.Unlock()

	payload := []byte("wireguard-ciphertext")
	pm.sendToPeer("node-b", payload)
	buf := make([]byte, 2048)
	_ = relay.SetReadDeadline(time.Now().Add(2 * time.Second))
	n, _, err := relay.ReadFromUDP(buf)
	if err != nil {
		t.Fatalf("read relay frame: %v", err)
	}
	f, err := protocol.ParseRelayFrame(buf[:n])
	if err != nil {
		t.Fatalf("parse relay frame: %v", err)
	}
	if f.Type != protocol.RelayTypeData || f.SessionID != sid || f.SenderID != protocol.RelayNodeKey("node-a") || f.RecipientID != protocol.RelayNodeKey("node-b") || string(f.Payload) != string(payload) {
		t.Fatalf("relay frame = %+v payload=%q", f, f.Payload)
	}
	if pm.sendDrops.Load() != 0 || pm.sendFrames.Load() != 1 {
		t.Fatalf("send counters drops=%d frames=%d", pm.sendDrops.Load(), pm.sendFrames.Load())
	}
}
