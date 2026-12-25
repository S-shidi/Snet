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

func TestPathManagerDerivesDirectEndpointFromLocalEndpoint(t *testing.T) {
	pm := NewPathManager(context.Background(), "net-1", &NetworkCfg{NodeID: "node-a", Token: "tok-a", Port: 51820}, "127.0.0.1:9")
	defer pm.Close()
	peer := protocol.Node{
		ID:            "node-android",
		PublicKey:     "pk-android",
		IP:            "10.7.88.3",
		LocalEndpoint: "10.7.86.12:51820",
		PublicIPv4:    "39.180.139.96",
		Online:        true,
	}
	pm.UpdatePeersWithContext([]protocol.Node{peer}, []string{"10.7.86.0/24"}, "39.180.139.96")
	key := protocol.RelayNodeKey(peer.ID)
	pm.mu.RLock()
	dp := pm.directPeers[key]
	var lan, direct *net.UDPAddr
	if dp != nil {
		lan, direct = cloneUDPAddr(dp.lanAddr), cloneUDPAddr(dp.directAddr)
	}
	pm.mu.RUnlock()
	if lan == nil || lan.String() != "10.7.86.12:51822" {
		t.Fatalf("derived lanAddr = %v, want 10.7.86.12:51822", lan)
	}
	if direct == nil || !sameUDPAddr(lan, direct) {
		t.Fatalf("derived directAddr = %v, want %v", direct, lan)
	}
	// Incoming LAN frames from the derived direct socket must match.
	addr := mustPathAddr(t, "10.7.86.12:51822")
	if !pm.noteDirectPeer(key, addr, time.Now(), true) {
		t.Fatal("derived LAN direct endpoint was rejected")
	}
}

func TestPathManagerDerivesDirectEndpointFromSameEgress(t *testing.T) {
	pm := NewPathManager(context.Background(), "net-1", &NetworkCfg{NodeID: "node-a", Token: "tok-a", Port: 51820}, "127.0.0.1:9")
	defer pm.Close()
	peer := protocol.Node{
		ID:            "node-b",
		PublicKey:     "pk-b",
		IP:            "10.88.0.2",
		LocalEndpoint: "192.168.5.15:51822",
		PublicIPv4:    "39.180.139.96",
		Online:        true,
	}
	// Simulate Android failing to enumerate the Wi-Fi subnet: same public
	// egress is enough to trust the peer's LocalEndpoint host.
	pm.UpdatePeersWithContext([]protocol.Node{peer}, nil, "39.180.139.96")
	key := protocol.RelayNodeKey(peer.ID)
	pm.mu.RLock()
	dp := pm.directPeers[key]
	pm.mu.RUnlock()
	if dp == nil || dp.lanAddr == nil || dp.lanAddr.String() != "192.168.5.15:51824" {
		t.Fatalf("same-egress lanAddr = %+v, want 192.168.5.15:51824", dp)
	}
	// A remote peer with an overlapping private range must not be derived.
	remote := peer
	remote.ID = "node-remote"
	remote.PublicKey = "pk-remote"
	remote.PublicIPv4 = "203.0.113.50"
	pm.UpdatePeersWithContext([]protocol.Node{remote}, nil, "39.180.139.96")
	pm.mu.RLock()
	remoteDP := pm.directPeers[protocol.RelayNodeKey(remote.ID)]
	pm.mu.RUnlock()
	if remoteDP == nil || remoteDP.lanAddr != nil {
		t.Fatalf("remote overlapping LAN was derived: %+v", remoteDP)
	}
}

func TestPathManagerPrefersAdvertisedDirectEndpoint(t *testing.T) {
	pm := NewPathManager(context.Background(), "net-1", &NetworkCfg{NodeID: "node-a", Token: "tok-a", Port: 51820}, "127.0.0.1:9")
	defer pm.Close()
	peer := protocol.Node{
		ID:               "node-b",
		PublicKey:        "pk-b",
		IP:               "10.88.0.2",
		LocalEndpoint:    "10.7.86.12:51820",
		DirectEndpoint:   "10.7.86.12:51824",
		DirectEndpointV6: "[2001:db8::2]:51823",
		Online:           true,
	}
	pm.UpdatePeersWithContext([]protocol.Node{peer}, []string{"10.7.86.0/24"}, "39.180.139.96")
	key := protocol.RelayNodeKey(peer.ID)
	pm.mu.RLock()
	dp := pm.directPeers[key]
	pm.mu.RUnlock()
	if dp == nil || dp.lanAddr == nil || dp.lanAddr.String() != "10.7.86.12:51824" {
		t.Fatalf("advertised DirectEndpoint not preferred: %+v", dp)
	}
	if dp.directAddr == nil || dp.directAddr.String() != "10.7.86.12:51824" {
		t.Fatalf("directAddr = %v, want 10.7.86.12:51824", dp.directAddr)
	}
}

func TestDirectPubNeedsServerSync(t *testing.T) {
	if directPubNeedsServerSync(nil, "10.7.86.15:51822", "") {
		t.Fatal("nil self must not force sync")
	}
	self := &protocol.Node{DirectEndpoint: "10.7.86.15:51822", DirectEndpointV6: "[2001:db8::5]:51823"}
	if directPubNeedsServerSync(self, "10.7.86.15:51822", "[2001:db8::5]:51823") {
		t.Fatal("matching server self view forced sync")
	}
	if !directPubNeedsServerSync(&protocol.Node{}, "10.7.86.15:51822", "") {
		t.Fatal("missing server directEndpoint did not force sync")
	}
	if !directPubNeedsServerSync(&protocol.Node{DirectEndpoint: "10.7.86.15:51822"}, "10.7.86.15:51822", "[2001:db8::5]:51823") {
		t.Fatal("missing server directEndpointV6 did not force sync")
	}
	if directPubNeedsServerSync(&protocol.Node{DirectEndpoint: "10.7.86.15:51822"}, "", "") {
		t.Fatal("empty local endpoint must not force clearing server state")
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
