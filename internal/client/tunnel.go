package client

import (
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/device"
	"golang.zx2c4.com/wireguard/tun"

	"github.com/S-shidi/snet/shared/protocol"
)

// ErrRouteConflict reports that an OS route could not be installed because a
// conflicting route already exists (typically a physical LAN with the same
// CIDR). Callers surface this as a user-facing network error.
var ErrRouteConflict = errors.New("route conflict")

// addSubnetRouteFn is the route installer used by ApplyPeers. Tests override
// it to exercise the failure path without touching the host routing table.
var addSubnetRouteFn = addSubnetRoute
var removeSubnetRouteFn = removeSubnetRoute

// bsdInetConfigArgs builds the BSD/macOS ifconfig invocation for the virtual
// IPv4 address. The address and destination must both be set explicitly and
// the host netmask must use the netmask keyword; passing 255.255.255.255 as
// the second positional argument is interpreted as a destination address,
// leaving the interface with a classful /8 route that hijacks other 10.x/8
// destinations such as delegated target routes.
func bsdInetConfigArgs(iface, ip string) []string {
	return []string{iface, "inet", ip, ip, "netmask", "255.255.255.255", "up"}
}

// Tunnel owns the utun interface and the WireGuard device.
type Tunnel struct {
	dev   *device.Device
	tun   tun.Device
	iface string
	ip    string
	ipv6  string

	mu         sync.Mutex
	peers      map[string]protocol.Node // nodeID -> node
	subnet     string                   // tunnel subnet routed through iface
	routeRetry bool                     // a previous route install failed; reapply next poll

	// Dynamic keepalive: track last activity to adjust interval
	lastActivity time.Time
	idle         bool
}

// NewTunnel creates the platform TUN interface, assigns the private /32
// address and brings up the WireGuard device. networkID selects the stable
// per-network interface name where the platform supports one.
func NewTunnel(privKeyHex, ip string, port int, mtu int, networkID string) (*Tunnel, error) {
	t, err := tun.CreateTUN(tunDeviceName(networkID), mtu)
	if err != nil {
		return nil, fmt.Errorf("create tun: %w", err)
	}
	name, err := t.Name()
	if err != nil {
		t.Close()
		return nil, fmt.Errorf("tun name: %w", err)
	}

	if err := configureInterface(name, ip, mtu); err != nil {
		t.Close()
		return nil, err
	}

	logger := device.NewLogger(device.LogLevelError, "snetd: ")
	dev := device.NewDevice(t, conn.NewDefaultBind(), logger)
	dev.IpcSet(fmt.Sprintf("private_key=%s\nlisten_port=%d\n", privKeyHex, port))
	if err := dev.Up(); err != nil {
		t.Close()
		return nil, fmt.Errorf("wg up: %w", err)
	}

	return &Tunnel{dev: dev, tun: t, iface: name, ip: ip, peers: make(map[string]protocol.Node)}, nil
}

// EnsureIPv6 configures the interface's Snet virtual IPv6 /128 when it is
// known. Android's VpnService handles addresses in its own builder, so the
// platform function is a no-op there.
func (t *Tunnel) EnsureIPv6(ipv6 string) error {
	ipv6 = strings.TrimSpace(ipv6)
	if ipv6 == "" {
		return nil
	}
	ip := net.ParseIP(ipv6)
	if ip == nil || ip.To4() != nil {
		return fmt.Errorf("无效的虚拟 IPv6 地址: %q", ipv6)
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.ipv6 == ipv6 {
		return nil
	}
	if err := configureInterfaceIPv6(t.iface, ipv6); err != nil {
		return err
	}
	t.ipv6 = ipv6
	return nil
}

// ApplyPeers rebuilds the full WireGuard peer set and OS routes, diffing
// against the previous set to add/remove routes as peers join, leave, or
// change their advertised subnets. subnet is the tunnel subnet (e.g.
// "10.88.1.0/24") used to route peer-to-peer traffic through the interface.
// relayEP, when non-empty, is used as the fallback endpoint for peers that
// have no direct endpoint or whose direct endpoint has not been established.
// mergeHubOnlyPeers folds WireGuard-only app clients into the Hub peer's
// AllowedIPs. A device created by "generate WireGuard config" (deviceId
// "wg-*") has no direct endpoint and is only reachable through the embedded
// Hub; routing its /32 to the relay would blackhole it. Folding the address
// into the Hub peer makes the kernel crypto-route that traffic to the Hub and
// accept the Hub's forwarded packets originating from that client. When there
// is no Hub peer (relay-only networks) the list is returned unchanged.
func mergeHubOnlyPeers(peers []protocol.Node) []protocol.Node {
	hubIdx := -1
	for i := range peers {
		if peers[i].IsHub && peers[i].Endpoint != "" {
			hubIdx = i
			break
		}
	}
	if hubIdx < 0 {
		return peers
	}
	out := make([]protocol.Node, 0, len(peers))
	extra := make([]string, 0, 2)
	seen := make(map[string]bool)
	add := func(cidr string) {
		if cidr != "" && !seen[cidr] {
			seen[cidr] = true
			extra = append(extra, cidr)
		}
	}
	for i := range peers {
		p := peers[i]
		if i != hubIdx && !p.IsHub && strings.HasPrefix(p.DeviceID, "wg-") {
			add(p.IP + "/32")
			if p.IPv6 != "" {
				add(p.IPv6 + "/128")
			}
			// A generated WireGuard client can be the gateway for a delegated
			// subnet. Those CIDRs were merged into its AllowedIPs by the route
			// planner; fold them into the Hub too, otherwise the route is
			// silently dropped together with the wg-only peer.
			for _, sub := range p.AllowedIPs {
				add(sub)
			}
			continue
		}
		out = append(out, p)
	}
	if len(extra) == 0 {
		return peers
	}
	for i := range out {
		if out[i].IsHub {
			merged := append([]string(nil), out[i].AllowedIPs...)
			merged = append(merged, extra...)
			out[i].AllowedIPs = merged
			break
		}
	}
	return out
}

func (t *Tunnel) ApplyPeers(peers []protocol.Node, subnet, relayEP string) error {
	peers = mergeHubOnlyPeers(peers)
	t.mu.Lock()
	defer t.mu.Unlock()

	next := make(map[string]protocol.Node, len(peers))
	for _, p := range peers {
		next[p.ID] = p
	}

	// Build WireGuard IPC configuration.
	var sb strings.Builder
	for _, p := range peers {
		// Skip peers without a usable public key: a coordination server may
		// withhold peer keys (member-scoped views), and writing an empty key
		// would make wireguard-go reject the whole config. Such peers simply
		// cannot be reached directly and stay relay-only.
		pub, err := pubToHex(p.PublicKey)
		if err != nil || pub == "" {
			continue
		}
		sb.WriteString("public_key=" + pub + "\n")
		// Always accept packets from the peer's tunnel IP (needed for replies).
		sb.WriteString("allowed_ip=" + p.IP + "/32\n")
		if p.IPv6 != "" {
			sb.WriteString("allowed_ip=" + p.IPv6 + "/128\n")
		}
		// Also accept packets from any advertised subnets.
		for _, sub := range p.AllowedIPs {
			sb.WriteString("allowed_ip=" + sub + "\n")
		}
		ep := ""
		if p.Endpoint != "" {
			ep = wgEndpoint(p.Endpoint)
		} else if relayEP != "" {
			ep = wgEndpoint(relayEP)
		}
		if ep != "" {
			sb.WriteString("endpoint=" + ep + "\n")
		}
		// Dynamic keepalive: use longer interval when idle to save battery on mobile
		keepalive := protocol.KeepaliveInterval
		if t.idle {
			keepalive = protocol.KeepaliveIntervalIdle
		}
		sb.WriteString(fmt.Sprintf("persistent_keepalive_interval=%d\n", keepalive))
	}
	// Update activity state based on recent traffic
	stats, _ := t.Stats()
	now := time.Now()
	hasTraffic := false
	for _, s := range stats {
		if s.RxBytes > 0 || s.TxBytes > 0 {
			hasTraffic = true
			break
		}
	}
	if hasTraffic {
		t.lastActivity = now
		t.idle = false
	} else if now.Sub(t.lastActivity) > 60*time.Second {
		t.idle = true
	}
	if err := t.dev.IpcSet(sb.String()); err != nil {
		return fmt.Errorf("wg config: %w", err)
	}

	// OS route diff: remove routes for departed peers.
	for id, old := range t.peers {
		if _, ok := next[id]; !ok {
			removePeerRoutes(t.iface, old)
		}
	}
	// OS route diff: add/change routes for current peers. The first failure is
	// kept and returned so the daemon can mark the network as errored instead
	// of silently blackholing traffic. A failed install must be retried on the
	// next poll: otherwise t.peers already records the peer, the AllowedIPs no
	// longer look changed, and the missing route would never be installed.
	retry := t.routeRetry
	t.routeRetry = false
	var routeErr error
	for id, p := range next {
		old, existed := t.peers[id]
		changed := !existed || retry || subnetsChanged(old.AllowedIPs, p.AllowedIPs) || old.IP != p.IP
		if !changed {
			continue
		}
		// On a retry the previous attempt already removed the old routes;
		// re-adding is idempotent, so avoid tearing them down again and
		// flapping the tunnel when a route command keeps failing.
		if existed && !retry {
			removePeerRoutes(t.iface, old)
		}
		if err := addPeerRoutes(t.iface, p); err != nil && routeErr == nil {
			routeErr = err
		} else if err == nil && len(p.AllowedIPs) > 0 {
			log.Printf("route apply %s: peer=%s allowed=%v", t.iface, p.ID, p.AllowedIPs)
		}
	}
	// Ensure the tunnel subnet is routed through the interface so that
	// packets to any peer's tunnel IP reach the WireGuard device. Drop the
	// previous network subnet when the server changes it, otherwise a stale
	// route would survive a network reconfiguration.
	if t.subnet != "" && t.subnet != subnet {
		removeSubnetRouteFn(t.iface, t.subnet)
		t.subnet = ""
	}
	if subnet != "" {
		if err := addSubnetRouteFn(t.iface, subnet); err != nil && routeErr == nil {
			routeErr = err
		}
		t.subnet = subnet
	}
	t.peers = next
	if routeErr != nil {
		t.routeRetry = true
		return fmt.Errorf("%w: %v", ErrRouteConflict, routeErr)
	}
	return nil
}

// PeerSubnets returns the deduplicated CIDR subnets advertised by every
// current peer, sorted for stable comparison. Android uses this set to rebuild
// its VpnService routes when peers join/leave or change their advertised LANs.
func (t *Tunnel) PeerSubnets() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	seen := make(map[string]struct{})
	for _, p := range t.peers {
		for _, sub := range p.AllowedIPs {
			if sub != "" {
				seen[sub] = struct{}{}
			}
		}
	}
	out := make([]string, 0, len(seen))
	for sub := range seen {
		out = append(out, sub)
	}
	sort.Strings(out)
	return out
}

// RemoveAllPeers removes all OS routes for every peer in the tunnel and the
// network subnet route. Used during tunnel teardown before closing the
// interface.
func (t *Tunnel) RemoveAllPeers() {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, p := range t.peers {
		removePeerRoutes(t.iface, p)
	}
	t.routeRetry = false
	if t.subnet != "" {
		removeSubnetRouteFn(t.iface, t.subnet)
		t.subnet = ""
	}
	t.peers = make(map[string]protocol.Node)
}

// addPeerRoutes installs OS routes for a peer's tunnel IPs and any advertised
// subnets. IPv4 and IPv6 prefixes both flow through the platform installer.
func addPeerRoutes(iface string, p protocol.Node) error {
	for _, host := range []string{p.IP, p.IPv6} {
		if host == "" {
			continue
		}
		if err := addHostRoute(iface, host); err != nil {
			return err
		}
	}
	for _, sub := range p.AllowedIPs {
		if err := addSubnetRouteFn(iface, sub); err != nil {
			return err
		}
	}
	return nil
}

// removePeerRoutes removes OS routes for a peer's tunnel IPs and any advertised
// subnets.
func removePeerRoutes(iface string, p protocol.Node) {
	for _, sub := range p.AllowedIPs {
		removeSubnetRoute(iface, sub)
	}
	for _, host := range []string{p.IP, p.IPv6} {
		if host != "" {
			removeHostRoute(iface, host)
		}
	}
}

// subnetsChanged reports whether two subnet slices differ.
func subnetsChanged(a, b []string) bool {
	if len(a) != len(b) {
		return true
	}
	m := make(map[string]struct{}, len(a))
	for _, s := range a {
		m[s] = struct{}{}
	}
	for _, s := range b {
		if _, ok := m[s]; !ok {
			return true
		}
	}
	return false
}

// Stats returns per-peer transfer and handshake info for status display.
func (t *Tunnel) Stats() (map[string]PeerStats, error) {
	out, err := t.dev.IpcGet()
	if err != nil {
		return nil, err
	}
	stats := make(map[string]PeerStats)
	var cur *PeerStats
	var curPub string
	for _, line := range strings.Split(out, "\n") {
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		switch k {
		case "public_key":
			if cur != nil {
				stats[curPub] = *cur
			}
			curPub = hexToB64(v)
			cur = &PeerStats{}
		case "rx_bytes", "tx_bytes", "last_handshake_time_sec", "endpoint":
			if cur == nil {
				continue
			}
			switch k {
			case "rx_bytes":
				fmt.Sscanf(v, "%d", &cur.RxBytes)
			case "tx_bytes":
				fmt.Sscanf(v, "%d", &cur.TxBytes)
			case "last_handshake_time_sec":
				var sec int64
				fmt.Sscanf(v, "%d", &sec)
				cur.LastHandshakeSec = sec
			case "endpoint":
				cur.Endpoint = strings.TrimSuffix(strings.TrimSpace(v), "(udp)")
			}
		}
	}
	if cur != nil {
		stats[curPub] = *cur
	}
	return stats, nil
}

type PeerStats struct {
	RxBytes          int64
	TxBytes          int64
	LastHandshakeSec int64
	// Endpoint is the remote endpoint wireguard-go last associated with the
	// peer (set by the last received packet / handshake), used to tell a
	// relay-delivered handshake apart from one that arrived directly.
	Endpoint string
}

func (t *Tunnel) InterfaceName() string { return t.iface }

func (t *Tunnel) Close() {
	// Remove routes before closing the device. On Windows this also lets the
	// Wintun adapter disappear cleanly when its final handle is closed.
	t.RemoveAllPeers()
	if t.dev != nil {
		t.dev.Close()
	}
	if t.tun != nil {
		t.tun.Close()
	}
}

func pubToHex(b64 string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return "", fmt.Errorf("decode pubkey: %w", err)
	}
	return hex.EncodeToString(raw), nil
}

// resolveEndpoint turns "host:port" into "ip:port" so it can be passed to the
// WireGuard device, whose IPC parser only accepts numeric addresses.
func resolveEndpoint(ep string) string {
	addr, err := net.ResolveUDPAddr("udp", ep)
	if err != nil {
		return ep
	}
	return addr.String()
}

// wgEndpoint resolves ep to a literal ip:port for the WireGuard IPC config.
// wireguard-go rejects a hostname with a hard error that fails the ENTIRE
// config apply (IPC error -22), so an unresolvable endpoint is dropped instead
// of written. The peer simply retries on the next apply. This keeps one bad
// DNS answer (e.g. a flaky embedded resolver) from tearing down every peer.
func wgEndpoint(ep string) string {
	if strings.TrimSpace(ep) == "" {
		return ""
	}
	addr, err := net.ResolveUDPAddr("udp", ep)
	if err != nil {
		return ""
	}
	return addr.String()
}

func hexToB64(h string) string {
	raw, err := hex.DecodeString(h)
	if err != nil {
		return h
	}
	return base64.StdEncoding.EncodeToString(raw)
}

func runCmd(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %s: %w (%s)", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

// LocalIPForServer returns the source IP that routes to the given server,
// used as the local endpoint candidate.
func LocalIPForServer(serverAddr string) (string, error) {
	serverAddr = strings.TrimSpace(serverAddr)
	if serverAddr == "" {
		return "", errors.New("server address required")
	}
	host := serverAddr
	if strings.HasPrefix(host, "http://") {
		host = strings.TrimPrefix(host, "http://")
	}
	if strings.HasPrefix(host, "https://") {
		host = strings.TrimPrefix(host, "https://")
	}
	if i := strings.Index(host, "/"); i > 0 {
		host = host[:i]
	}
	if i := strings.Index(host, ":"); i > 0 {
		host = host[:i]
	}
	if host == "localhost" {
		host = "127.0.0.1"
	}
	if strings.TrimSpace(host) == "" {
		return "", fmt.Errorf("server address %q has no host", serverAddr)
	}
	d := net.Dialer{Control: protectSocketControl}
	conn, err := d.Dial("udp4", net.JoinHostPort(host, "9"))
	if err != nil {
		return "", err
	}
	defer conn.Close()
	local, ok := conn.LocalAddr().(*net.UDPAddr)
	if !ok {
		return "", fmt.Errorf("unexpected local addr type")
	}
	return local.IP.String(), nil
}
