package client

import (
	"net"
	"sort"
	"strings"

	"github.com/S-shidi/snet/shared/protocol"
)

// lanNATSpec is one network's local-LAN NAT rule set: traffic entering a LAN
// interface is forwarded to this network's TUN for the listed delegated
// routes. Routes include public /32 exits when the network owner configured
// them.
type lanNATSpec struct {
	NetworkID string
	TUN       string
	Routes    []string
}

// lanNATInterfaces returns the physical LAN interfaces that can originate
// local-LAN NAT traffic. TUN/TAP, WireGuard, Docker, veth and loopback are
// excluded; OpenWrt's br-lan bridge is intentionally included.
func lanNATInterfaces() []string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 || iface.Flags&net.FlagPointToPoint != 0 {
			continue
		}
		name := strings.ToLower(iface.Name)
		if isLANNATVirtualInterface(name) {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			ipNet, ok := addr.(*net.IPNet)
			if !ok || ipNet.IP.To4() == nil {
				continue
			}
			if !lanNATSourceIP(ipNet.IP) {
				continue
			}
			if !seen[name] {
				seen[name] = true
				out = append(out, iface.Name)
			}
			break
		}
	}
	sort.Strings(out)
	return out
}

func isLANNATVirtualInterface(name string) bool {
	switch name {
	case "lo", "lo0":
		return true
	}
	for _, prefix := range []string{"tun", "tap", "wg", "utun", "docker", "veth", "virbr", "snet", "tailscale"} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	// OpenWrt's LAN bridge is br-lan; Docker bridge names are br-<random>.
	if strings.HasPrefix(name, "br-") && name != "br-lan" {
		return true
	}
	return false
}

func lanNATSourceIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	if ip.IsPrivate() {
		return true
	}
	v4 := ip.To4()
	if v4 == nil {
		return false
	}
	// RFC 6598 shared address space (CGNAT), often used by carrier LANs.
	return v4[0] == 100 && v4[1] >= 64 && v4[1] <= 127
}

func lanNATRuleKey(specs []lanNATSpec, ifaces []string) string {
	var b strings.Builder
	for _, iface := range ifaces {
		b.WriteString("i=")
		b.WriteString(iface)
		b.WriteByte('\n')
	}
	for _, spec := range specs {
		b.WriteString("n=")
		b.WriteString(spec.NetworkID)
		b.WriteString("|t=")
		b.WriteString(spec.TUN)
		for _, route := range spec.Routes {
			b.WriteString("|d=")
			b.WriteString(route)
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func lanNATRemoteRoutes(routes []protocol.Route, selfID string, skipped []string) []string {
	skip := make(map[string]bool, len(skipped))
	for _, cidr := range skipped {
		skip[cidr] = true
	}
	seen := make(map[string]bool, len(routes))
	out := make([]string, 0, len(routes))
	for _, route := range routes {
		if route.Status != protocol.RouteStatusActive || route.CIDR == "" || route.TargetNodeID == "" {
			continue
		}
		if route.TargetNodeID == selfID || skip[route.CIDR] || seen[route.CIDR] {
			continue
		}
		seen[route.CIDR] = true
		out = append(out, route.CIDR)
	}
	sort.Strings(out)
	return out
}

func equalStringSlices(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
