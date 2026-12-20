//go:build linux && !android

package client

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"net"
	"os/exec"
	"regexp"
	"strings"
)

var egressIfaceRE = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)

func nftEgressAvailable() bool {
	_, err := exec.LookPath("nft")
	return err == nil
}

func nftEgressUsable() bool {
	if !nftEgressAvailable() {
		return false
	}
	return exec.Command("nft", "list", "ruleset").Run() == nil
}

func routeEgressAvailable() bool {
	return nftEgressAvailable() || iptablesEgressBinariesPresent()
}

func routeEgressTableName(nid string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(nid)))
	return fmt.Sprintf("snet_egress_%x", sum[:6])
}

func isVirtualEgressIface(name string) bool {
	n := strings.ToLower(strings.TrimSpace(name))
	if n == "" || n == "lo" {
		return true
	}
	for _, p := range []string{"tun", "tap", "wg", "utun", "docker", "veth", "virbr"} {
		if strings.HasPrefix(n, p) {
			return true
		}
	}
	return false
}

func defaultRouteDev(family string) (string, bool) {
	args := []string{"-4", "route", "show", "default"}
	if family == "ipv6" {
		args = []string{"-6", "route", "show", "default"}
	}
	out, err := exec.Command("ip", args...).CombinedOutput()
	if err != nil {
		return "", false
	}
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		for i := 0; i+1 < len(f); i++ {
			if f[i] == "dev" {
				dev := f[i+1]
				if !isVirtualEgressIface(dev) && egressIfaceRE.MatchString(dev) {
					return dev, true
				}
			}
		}
	}
	return "", false
}

func routeEgressIPv6Available() bool {
	_, ok := defaultRouteDev("ipv6")
	return ok
}

func virtualIPv6Subnet(subnet string) string {
	ip, _, err := parseIPv4CIDR(subnet)
	if err != nil {
		return ""
	}
	v4 := ip
	if len(v4) != 4 {
		return ""
	}
	return fmt.Sprintf("fd00:%x:%x:%x::/64", v4[0], v4[1], v4[2])
}

func parseIPv4CIDR(subnet string) ([4]byte, bool, error) {
	var out [4]byte
	ip, ipnet, err := net.ParseCIDR(strings.TrimSpace(subnet))
	if err != nil {
		return out, false, err
	}
	v4 := ip.To4()
	if v4 == nil {
		return out, false, errors.New("not IPv4")
	}
	copy(out[:], v4)
	ones, _ := ipnet.Mask.Size()
	return out, ones == 24, nil
}

func nftQuoted(s string) string {
	return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"`
}

func nftHost(prefix string) string {
	prefix = strings.TrimSpace(prefix)
	prefix = strings.TrimSuffix(prefix, "/32")
	prefix = strings.TrimSuffix(prefix, "/128")
	return prefix
}

func nftSet(prefixes []string) string {
	hosts := make([]string, 0, len(prefixes))
	for _, p := range prefixes {
		hosts = append(hosts, nftHost(p))
	}
	return "{ " + strings.Join(hosts, ", ") + " }"
}

// buildRouteEgressTable renders the scoped forward + postrouting NAT table.
// Only traffic from the Snet subnet to the delegated/domain prefixes is
// forwarded and masqueraded; no default route is ever installed.
func buildRouteEgressTable(table, wan, subnet, localIP string, ipv4, ipv6 []string, v6subnet string, v6available bool, dnsListenPort int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "table inet %s {\n", table)
	if ip := net.ParseIP(strings.TrimSpace(localIP)).To4(); ip != nil && dnsListenPort > 0 {
		ip4 := ip.String()
		if dnsListenPort != suffixDNSPort {
			fmt.Fprintf(&b, "  chain dstnat {\n    type nat hook prerouting priority -150; policy accept;\n")
			fmt.Fprintf(&b, "    iifname \"tun*\" ip saddr %s ip daddr %s udp dport 53 dnat ip to %s:%d\n", subnet, ip4, ip4, dnsListenPort)
			fmt.Fprintf(&b, "    iifname \"tun*\" ip saddr %s ip daddr %s tcp dport 53 dnat ip to %s:%d\n", subnet, ip4, ip4, dnsListenPort)
			fmt.Fprintf(&b, "  }\n")
		}
		fmt.Fprintf(&b, "  chain input {\n    type filter hook input priority -150; policy accept;\n")
		fmt.Fprintf(&b, "    iifname \"tun*\" ip saddr %s ip daddr %s udp dport %d accept\n", subnet, ip4, dnsListenPort)
		fmt.Fprintf(&b, "    iifname \"tun*\" ip saddr %s ip daddr %s tcp dport %d accept\n", subnet, ip4, dnsListenPort)
		fmt.Fprintf(&b, "  }\n")
	}
	fmt.Fprintf(&b, "  chain forward {\n    type filter hook forward priority -150; policy accept;\n")
	wanQ := nftQuoted(wan)
	if len(ipv4) > 0 {
		fmt.Fprintf(&b, "    iifname \"tun*\" oifname %s ip saddr %s ip daddr %s accept\n", wanQ, subnet, nftSet(ipv4))
		fmt.Fprintf(&b, "    iifname \"tun*\" oifname %s ip saddr %s tcp flags syn tcp option maxseg size set rt mtu\n", wanQ, subnet)
	}
	if len(ipv6) > 0 && v6available && v6subnet != "" {
		fmt.Fprintf(&b, "    iifname \"tun*\" oifname %s ip6 saddr %s ip6 daddr %s accept\n", wanQ, v6subnet, nftSet(ipv6))
		fmt.Fprintf(&b, "    iifname \"tun*\" oifname %s ip6 saddr %s tcp flags syn tcp option maxseg size set 1220\n", wanQ, v6subnet)
	}
	fmt.Fprintf(&b, "    oifname \"tun*\" ct state established,related accept\n")
	fmt.Fprintf(&b, "    iifname \"tun*\" oifname %s ip saddr %s drop\n", wanQ, subnet)
	if v6subnet != "" {
		fmt.Fprintf(&b, "    iifname \"tun*\" oifname %s ip6 saddr %s drop\n", wanQ, v6subnet)
	}
	fmt.Fprintf(&b, "  }\n")
	fmt.Fprintf(&b, "  chain postrouting {\n    type nat hook postrouting priority 100; policy accept;\n")
	if len(ipv4) > 0 {
		fmt.Fprintf(&b, "    iifname \"tun*\" oifname %s ip saddr %s ip daddr %s masquerade\n", wanQ, subnet, nftSet(ipv4))
	}
	if len(ipv6) > 0 && v6available && v6subnet != "" {
		fmt.Fprintf(&b, "    iifname \"tun*\" oifname %s ip6 saddr %s ip6 daddr %s masquerade\n", wanQ, v6subnet, nftSet(ipv6))
	}
	fmt.Fprintf(&b, "  }\n}\n")
	return b.String()
}

func nftTableExists(table string) bool {
	return exec.Command("nft", "list", "table", "inet", table).Run() == nil
}

// applyNftRouteEgressTable atomically replaces this network's scoped egress
// table through the nftables backend.
func applyNftRouteEgressTable(nid, wan, subnet, localIP string, ipv4, ipv6 []string, v6subnet string, v6available bool, dnsListenPort int) error {
	table := routeEgressTableName(nid)
	var script strings.Builder
	if nftTableExists(table) {
		fmt.Fprintf(&script, "delete table inet %s\n", table)
	}
	script.WriteString(buildRouteEgressTable(table, wan, subnet, localIP, ipv4, ipv6, v6subnet, v6available, dnsListenPort))
	cmd := exec.Command("nft", "-f", "-")
	cmd.Stdin = strings.NewReader(script.String())
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("应用 nft 出口规则失败: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// applyRouteEgressRules replaces this network's scoped egress rules. It uses
// nftables when the kernel supports it and falls back to an equivalent
// iptables/ip6tables rule set on legacy/Linux NAS kernels. With no prefixes it
// deletes both forms and reconciles the host firewall. It returns whether an
// IPv6 upstream interface is configured so callers can report IPv6 status.
func applyRouteEgressRules(nid, subnet, localIP string, dnsListenPort int, ipv4, ipv6 []string) (bool, error) {
	v6available := routeEgressIPv6Available()
	if len(ipv4) == 0 && len(ipv6) == 0 {
		removeRouteEgressHostSpec(nid)
		var firstErr error
		table := routeEgressTableName(nid)
		if nftEgressAvailable() && nftTableExists(table) {
			if out, err := exec.Command("nft", "delete", "table", "inet", table).CombinedOutput(); err != nil {
				firstErr = fmt.Errorf("删除出口规则失败: %w (%s)", err, strings.TrimSpace(string(out)))
			}
		}
		cleanupIPTablesEgressNetwork(nid)
		if err := reconcileOpenWRTRouteEgressFirewall(); err != nil {
			return v6available, fmt.Errorf("同步 OpenWrt 出口转发防火墙失败: %w", err)
		}
		if err := reconcileRouteEgressHostFirewall(true); err != nil && firstErr == nil {
			firstErr = fmt.Errorf("同步主机出口防火墙失败: %w", err)
		}
		return v6available, firstErr
	}
	if err := ensureIPForwarding(); err != nil {
		return v6available, fmt.Errorf("开启 IP 转发失败: %w", err)
	}
	wan, ok := defaultRouteDev("ipv4")
	if !ok {
		return v6available, errors.New("未找到可用的 IPv4 物理出口接口")
	}
	if v6available && len(ipv6) > 0 {
		if err := ensureRouteEgressIPv6Forwarding(); err != nil {
			return v6available, err
		}
	}
	v6subnet := virtualIPv6Subnet(subnet)
	baseSpec := routeEgressHostSpec{
		NID: nid, Subnet: subnet, LocalIP: localIP, DNSPort: dnsListenPort,
		WAN: wan, IPv4: append([]string(nil), ipv4...), IPv6: append([]string(nil), ipv6...),
		V6Subnet: v6subnet,
	}

	var nftErr error
	if nftEgressUsable() {
		nftErr = applyNftRouteEgressTable(nid, wan, subnet, localIP, ipv4, ipv6, v6subnet, v6available, dnsListenPort)
		if nftErr == nil {
			cleanupIPTablesEgressNetwork(nid)
			spec := baseSpec
			spec.Engine = "nft"
			spec.IPv6Enabled = v6available && len(ipv6) > 0
			setRouteEgressHostSpec(spec)
			if err := reconcileOpenWRTRouteEgressFirewall(); err != nil {
				return v6available, fmt.Errorf("同步 OpenWrt 出口转发防火墙失败: %w", err)
			}
			if err := reconcileRouteEgressHostFirewall(true); err != nil {
				return v6available, fmt.Errorf("同步主机出口防火墙失败: %w", err)
			}
			return v6available, nil
		}
	}

	backends := findIPTablesEgressBackends()
	if len(backends) == 0 {
		if nftErr != nil {
			return v6available, nftErr
		}
		return v6available, errors.New("未找到可用的 nftables 或 iptables，当前系统不支持出口网关")
	}
	if nftEgressAvailable() && nftTableExists(routeEgressTableName(nid)) {
		_ = exec.Command("nft", "delete", "table", "inet", routeEgressTableName(nid)).Run()
	}
	spec := baseSpec
	spec.Engine = "iptables"
	spec.Backend = backends[0].Name
	v6Applied := false
	for _, backend := range backends {
		applied, err := applyIPTablesEgressNetwork(spec, backend, true)
		if err != nil {
			cleanupIPTablesEgressNetwork(nid)
			if nftErr != nil {
				return v6available, fmt.Errorf("%v；回退 iptables 也失败: %w", nftErr, err)
			}
			return v6available, err
		}
		v6Applied = v6Applied || applied
	}
	spec.IPv6Enabled = v6Applied
	setRouteEgressHostSpec(spec)
	if err := reconcileOpenWRTRouteEgressFirewall(); err != nil {
		return v6available, fmt.Errorf("同步 OpenWrt 出口转发防火墙失败: %w", err)
	}
	if err := reconcileRouteEgressHostFirewall(true); err != nil {
		return v6available, fmt.Errorf("同步主机出口防火墙失败: %w", err)
	}
	return v6available, nil
}

func routeEgressIPv6Ready() bool { return routeEgressIPv6Available() }
