package client

import (
	"fmt"
	"log"
	"net"
	"sort"
	"strings"
)

// openWRTInputRule is one active network that may reach this OpenWrt device's
// management and Snet probe ports through its Snet TUN interfaces.
type openWRTInputRule struct {
	Subnet string
	IP     string
}

// openWRTInputRules renders scoped nftables input rules for Snet TUN traffic.
// Only the device's own virtual IP is opened, only from peers in the same
// network subnet, and only for the Snet probe plus SSH and Web console ports.
// A broad input accept is deliberately avoided.
func openWRTInputRules(entries []openWRTInputRule) string {
	seen := make(map[string]bool, len(entries))
	var lines []string
	for _, e := range entries {
		ip := net.ParseIP(strings.TrimSpace(e.IP))
		if ip == nil || ip.To4() == nil {
			continue
		}
		_, cidr, err := net.ParseCIDR(strings.TrimSpace(e.Subnet))
		if err != nil || cidr.IP.To4() == nil || !cidr.Contains(ip) {
			continue
		}
		ip4 := ip.To4().String()
		subnet := cidr.String()
		key := subnet + "|" + ip4
		if seen[key] {
			continue
		}
		seen[key] = true
		prefix := `iifname "tun*" ip saddr ` + subnet + ` ip daddr ` + ip4 + ` `
		lines = append(lines,
			prefix+`tcp dport { 22, 80, 443 } accept comment "snet-input-services"`,
			prefix+`udp dport 53 accept comment "snet-input-dns"`,
			prefix+`tcp dport 53 accept comment "snet-input-dns"`,
			prefix+fmt.Sprintf(`udp dport %d accept comment "snet-input-dns-internal"`, suffixDNSInternalPort),
			prefix+fmt.Sprintf(`tcp dport %d accept comment "snet-input-dns-internal"`, suffixDNSInternalPort),
			prefix+`udp dport 19433 accept comment "snet-input-probe"`,
			prefix+`icmp type echo-request accept comment "snet-input-icmp"`,
		)
	}
	if len(lines) == 0 {
		return ""
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n") + "\n"
}

// refreshOpenWRTInputRulesLocked reconciles the persistent fw4 input include
// with the currently active Snet networks. Caller must hold d.mu.
func (d *Daemon) refreshOpenWRTInputRulesLocked() {
	if PlatformKind() != PlatformOpenWRT {
		return
	}
	entries := make([]openWRTInputRule, 0, len(d.nets))
	for nid, rt := range d.nets {
		nc := d.cfg.Networks[nid]
		if nc == nil || rt == nil || rt.tun == nil || !nc.Active {
			continue
		}
		entries = append(entries, openWRTInputRule{Subnet: nc.Subnet, IP: nc.IP})
	}
	if err := applyOpenWRTInputRules(entries); err != nil {
		log.Printf("OpenWrt input firewall: %v", err)
	}
}
