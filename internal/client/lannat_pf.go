// SPDX-License-Identifier: BSD-3-Clause
package client

import (
	"fmt"
	"net"
	"regexp"
	"runtime"
	"strings"
)

// lanNATPFEntry is one LAN interface/subnet to one delegated route on a TUN.
// It is kept platform-neutral so the PF rule builder can be tested anywhere.
type lanNATPFEntry struct {
	LANInterface string
	LANSubnet    string
	TUN          string
	Route        string
}

var pfLANInterfaceRe = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)

// lanNATPFConfig builds the PF rules for the macOS LAN NAT anchor. Only IPv4
// is supported. Rules are scoped to the LAN subnet and the delegated route so
// they do not become a general-purpose NAT policy.
func lanNATPFConfig(entries []lanNATPFEntry) (string, error) {
	seen := make(map[string]struct{}, len(entries))
	var nat, pass strings.Builder
	for _, e := range entries {
		iface := strings.TrimSpace(e.LANInterface)
		tun := strings.TrimSpace(e.TUN)
		lan := strings.TrimSpace(e.LANSubnet)
		route := strings.TrimSpace(e.Route)
		if iface == "" || tun == "" || lan == "" || route == "" {
			continue
		}
		if !pfLANInterfaceRe.MatchString(iface) || !pfLANInterfaceRe.MatchString(tun) {
			return "", fmt.Errorf("无效的 PF 接口名: %q/%q", iface, tun)
		}
		if _, _, err := net.ParseCIDR(lan); err != nil {
			return "", fmt.Errorf("无效的 LAN 网段 %q: %w", lan, err)
		}
		ip, _, err := net.ParseCIDR(route)
		if err != nil || ip.To4() == nil {
			continue
		}
		key := iface + "|" + lan + "|" + tun + "|" + route
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		fmt.Fprintf(&nat, "nat on %s inet from %s to %s -> (%s)\n", tun, lan, route, tun)
		fmt.Fprintf(&pass, "pass in quick on %s inet from %s to %s keep state\n", iface, lan, route)
		fmt.Fprintf(&pass, "pass out quick on %s inet from %s to %s keep state\n", tun, lan, route)
		fmt.Fprintf(&pass, "pass in quick on %s inet from %s to %s keep state\n", tun, route, lan)
		fmt.Fprintf(&pass, "pass out quick on %s inet from %s to %s keep state\n", iface, route, lan)
	}
	if nat.Len() == 0 {
		return "", nil
	}
	return nat.String() + pass.String(), nil
}

// lanNATAsync reports whether LAN NAT commands must be serialized off the
// daemon mutex. macOS pfctl can block on system firewall state; Linux
// iptables/nft commands are fast enough to keep the existing synchronous path.
func lanNATAsync() bool { return runtime.GOOS == "darwin" }
