//go:build darwin

package client

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"
)

// The macOS gateway uses PF instead of iptables. Rules are kept in a private
// anchor below com.apple so the system's default /etc/pf.conf (which already
// contains the wildcard anchors) evaluates them without replacing the user's
// firewall configuration. Loading the anchor is idempotent: every call
// replaces exactly this anchor.
const relayPFAnchor = "com.apple/snet"

// macPFMu serializes changes to distinct PF anchors. pfctl updates the
// system-wide firewall; overlapping LAN NAT and relay-gateway updates can
// otherwise block each other and produce long UI stalls.
var macPFMu sync.Mutex

var pfInterfaceRe = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)

// darwinRouteInterfaceLookup resolves the egress interface for a route
// target. Tests override it to avoid depending on the host routing table.
var darwinRouteInterfaceLookup = func(target string) string {
	out, err := exec.Command("/sbin/route", "-n", "get", target).Output()
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) == 2 && f[0] == "interface:" && pfInterfaceRe.MatchString(f[1]) {
			return f[1]
		}
	}
	return ""
}

// defaultRouteInterface returns the interface used by the IPv4 default route.
func defaultRouteInterface() string {
	return darwinRouteInterfaceLookup("default")
}

// relayRouteProbeIP returns the IPv4 probe address for a delegated CIDR.
func relayRouteProbeIP(cidr string) string {
	_, ipnet, err := net.ParseCIDR(strings.TrimSpace(cidr))
	if err != nil || ipnet == nil {
		return ""
	}
	if v4 := ipnet.IP.To4(); v4 != nil {
		return v4.String()
	}
	return ""
}

// pfGatewayRulesForInterfaces builds PF rules for every egress interface that
// may carry traffic from the Snet mesh towards delegated LANs.
func pfGatewayRulesForInterfaces(ifaces, subnets []string) string {
	var b strings.Builder
	// PF requires translation (nat) rules before filtering (pass) rules.
	seenIface := make(map[string]bool)
	for _, rawIface := range ifaces {
		iface := strings.TrimSpace(rawIface)
		if iface == "" || !pfInterfaceRe.MatchString(iface) || seenIface[iface] {
			continue
		}
		seenIface[iface] = true
		for _, rawSub := range subnets {
			sub := strings.TrimSpace(rawSub)
			if sub == "" {
				continue
			}
			// Members send traffic from the Snet virtual subnet towards the
			// delegated destination. Translate the Snet source address to the
			// gateway's physical address so the destination can reply.
			fmt.Fprintf(&b, "nat on %s inet from %s to any -> (%s)\n", iface, sub, iface)
		}
	}
	for _, raw := range subnets {
		sub := strings.TrimSpace(raw)
		if sub == "" {
			continue
		}
		fmt.Fprintf(&b, "pass in quick inet from %s to any keep state\n", sub)
		fmt.Fprintf(&b, "pass out quick inet from %s to any keep state\n", sub)
		fmt.Fprintf(&b, "pass in quick inet from any to %s keep state\n", sub)
		fmt.Fprintf(&b, "pass out quick inet from any to %s keep state\n", sub)
	}
	return b.String()
}

// pfGatewayRules keeps the single-interface helper for tests and callers that
// only have the default route interface.
func pfGatewayRules(iface string, subnets []string) string {
	return pfGatewayRulesForInterfaces([]string{iface}, subnets)
}

// relayPFEgressInterfaces picks the default interface plus the real egress
// interface of every delegated destination, excluding local Snet tunnels.
func relayPFEgressInterfaces(plan relayGatewayPlan, defaultIface string) []string {
	excluded := make(map[string]bool, len(plan.TunnelInterfaces))
	for _, name := range plan.TunnelInterfaces {
		if name = strings.TrimSpace(name); name != "" {
			excluded[name] = true
		}
	}
	var out []string
	seen := make(map[string]bool)
	add := func(name string) {
		name = strings.TrimSpace(name)
		if name == "" || excluded[name] || seen[name] || !pfInterfaceRe.MatchString(name) {
			return
		}
		seen[name] = true
		out = append(out, name)
	}
	add(defaultIface)
	for _, dest := range plan.Destinations {
		ip := relayRouteProbeIP(dest)
		if ip == "" {
			continue
		}
		add(darwinRouteInterfaceLookup(ip))
	}
	return out
}

func ensureIPForwardingDarwin() error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/sbin/sysctl", "-w", "net.inet.ip.forwarding=1").CombinedOutput()
	if err != nil {
		return fmt.Errorf("开启 IP 转发失败: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func cleanPFOutput(out string) string {
	var keep []string
	for _, line := range strings.Split(out, "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case trimmed == "":
			continue
		case strings.Contains(trimmed, "Use of -f option"):
			continue
		case strings.Contains(trimmed, "present in the main ruleset"):
			continue
		case strings.HasPrefix(trimmed, "See /etc/pf.conf"):
			continue
		case strings.HasPrefix(trimmed, "No ALTQ support"):
			continue
		case strings.HasPrefix(trimmed, "ALTQ related functions"):
			continue
		}
		keep = append(keep, trimmed)
	}
	return strings.Join(keep, " ")
}

func ensurePFEnabled() error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/sbin/pfctl", "-E").CombinedOutput()
	if err == nil {
		return nil
	}
	// -E fails when PF is already enabled on some macOS versions. Verify the
	// current state before treating it as an error.
	state, _ := exec.CommandContext(ctx, "/sbin/pfctl", "-s", "info").CombinedOutput()
	if strings.Contains(string(state), "Status: Enabled") {
		return nil
	}
	return fmt.Errorf("启用 PF 失败: %w (%s)", err, strings.TrimSpace(string(out)))
}

// setupRelayGateway prepares macOS to forward and NAT traffic for delegated
// subnets. Unlike Linux there is no per-rule insertion API: the private PF
// anchor is replaced as a whole, which also keeps repeated calls idempotent.
func setupRelayGateway(plan relayGatewayPlan) error {
	macPFMu.Lock()
	defer macPFMu.Unlock()
	valid := make([]string, 0, len(plan.Subnets))
	for _, raw := range plan.Subnets {
		sub := strings.TrimSpace(raw)
		if sub == "" {
			continue
		}
		if _, _, err := net.ParseCIDR(sub); err != nil {
			return fmt.Errorf("网段 %q 无效: %w", sub, err)
		}
		valid = append(valid, sub)
	}
	if len(valid) == 0 {
		return nil
	}
	if err := ensureIPForwardingDarwin(); err != nil {
		return err
	}
	if err := ensurePFEnabled(); err != nil {
		return err
	}
	defaultIface := defaultRouteInterface()
	if defaultIface == "" {
		return errors.New("未找到 IPv4 默认路由接口，无法配置 PF NAT")
	}
	plan.Subnets = valid
	ifaces := relayPFEgressInterfaces(plan, defaultIface)
	if len(ifaces) == 0 {
		return errors.New("未找到可用的 IPv4 出口接口，无法配置 PF NAT")
	}
	rules := pfGatewayRulesForInterfaces(ifaces, valid)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/sbin/pfctl", "-a", relayPFAnchor, "-f", "-")
	cmd.Stdin = strings.NewReader(rules)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("加载 PF 规则失败 (%v): %w (%s)", ifaces, err, cleanPFOutput(string(out)))
	}
	// Drop translated/filter states belonging to the previous rule set so an
	// old (non-NATed) connection or ICMP state cannot keep bypassing the new
	// translation rules after an upgrade.
	flushCtx, flushCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer flushCancel()
	_ = exec.CommandContext(flushCtx, "/sbin/pfctl", "-a", relayPFAnchor, "-F", "states").Run()
	log.Printf("PF relay gateway active: ifaces=%v subnets=%v destinations=%v", ifaces, valid, plan.Destinations)
	return nil
}

func teardownRelayGateway(_ []string) error {
	macPFMu.Lock()
	defer macPFMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/sbin/pfctl", "-a", relayPFAnchor, "-F", "all").CombinedOutput()
	if err == nil {
		return nil
	}
	msg := cleanPFOutput(string(out))
	if strings.Contains(msg, "No such file") || strings.Contains(msg, "not found") {
		return nil
	}
	return fmt.Errorf("清理中继网关 PF 规则失败: %w (%s)", err, msg)
}

func relayGatewaySupported() bool { return true }
