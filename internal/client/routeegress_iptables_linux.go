//go:build linux && !android

package client

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

const (
	hostEgressFWDIptChain   = "SNET_ROUTE_FWD"
	hostEgressInputIptChain = "SNET_ROUTE_IN"
)

type iptablesEgressBackend struct {
	Name string
	V4   string
	V6   string
	Nft  bool
}

type iptablesEgressChainRules struct {
	FilterFwd [][]string
	FilterIn  [][]string
	NatPre    [][]string
	NatPost   [][]string
}

func egressIPTablesCandidates(family string) []string {
	names := []string{"iptables-nft", "iptables", "iptables-legacy"}
	dirs := iptablesSearchDirs
	if family == "ipv6" {
		names = []string{"ip6tables-nft", "ip6tables", "ip6tables-legacy"}
	}
	var out []string
	seen := make(map[string]bool)
	add := func(p string) {
		if p == "" {
			return
		}
		// Dedupe by resolved path but execute the original path: multi-call
		// binaries such as xtables-nft-multi select the applet from argv[0].
		key := p
		if real, err := filepath.EvalSymlinks(p); err == nil {
			key = real
		}
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, p)
	}
	for _, name := range names {
		if p, err := exec.LookPath(name); err == nil {
			add(p)
		}
	}
	for _, dir := range dirs {
		for _, name := range names {
			p := filepath.Join(dir, name)
			st, err := os.Stat(p)
			if err != nil || st.IsDir() || st.Mode()&0o111 == 0 {
				continue
			}
			add(p)
		}
	}
	return out
}

func classifyIPTablesVersion(version, name string) string {
	v := strings.ToLower(version)
	if strings.Contains(v, "nf_tables") {
		return "nft"
	}
	if strings.Contains(v, "legacy") {
		return "legacy"
	}
	if strings.Contains(strings.ToLower(name), "nft") {
		return "nft"
	}
	return "legacy"
}

func iptablesBinaryUsable(bin string) bool {
	return exec.Command(bin, "-t", "filter", "-S").Run() == nil
}

func iptablesFamilyBackend(family string) map[string]string {
	out := make(map[string]string)
	for _, bin := range egressIPTablesCandidates(family) {
		ver, _ := exec.Command(bin, "--version").CombinedOutput()
		kind := classifyIPTablesVersion(string(ver), filepath.Base(bin))
		if _, ok := out[kind]; ok {
			continue
		}
		if !iptablesBinaryUsable(bin) {
			continue
		}
		out[kind] = bin
	}
	return out
}

// findIPTablesEgressBackends discovers both iptables backends (nft and
// legacy) that are usable on the current kernel. They are independent rule
// stores, and a host firewall may live in either one, so callers that need to
// bypass host drops must reconcile both.
func findIPTablesEgressBackends() []iptablesEgressBackend {
	v4 := iptablesFamilyBackend("ipv4")
	if len(v4) == 0 {
		return nil
	}
	v6 := iptablesFamilyBackend("ipv6")
	out := make([]iptablesEgressBackend, 0, len(v4))
	for _, kind := range []string{"nft", "legacy"} {
		bin := v4[kind]
		if bin == "" {
			continue
		}
		out = append(out, iptablesEgressBackend{Name: kind, V4: bin, V6: v6[kind], Nft: kind == "nft"})
	}
	return out
}

func iptablesEgressBinariesPresent() bool {
	for _, dir := range append([]string{""}, iptablesSearchDirs...) {
		for _, name := range []string{"iptables-nft", "iptables", "iptables-legacy"} {
			if dir == "" {
				if _, err := exec.LookPath(name); err == nil {
					return true
				}
				continue
			}
			if st, err := os.Stat(filepath.Join(dir, name)); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
				return true
			}
		}
	}
	return false
}

func iptablesEgressAvailable() bool {
	return len(findIPTablesEgressBackends()) > 0
}

func routeEgressIptablesChainNames(nid string) (pre, post, fwd, in string) {
	hash := strings.TrimPrefix(routeEgressTableName(nid), "snet_egress_")
	return "SNETE_" + hash + "_PRE", "SNETE_" + hash + "_POST", "SNETE_" + hash + "_FWD", "SNETE_" + hash + "_IN"
}

func routeEgressDNSPorts(dnsListenPort int) []int {
	if dnsListenPort <= 0 {
		return nil
	}
	ports := []int{suffixDNSPort}
	if dnsListenPort != suffixDNSPort {
		ports = append(ports, dnsListenPort)
	}
	return ports
}

func buildIPTablesEgressRulesV4(subnet, localIP, wan string, ipv4 []string, dnsListenPort int) iptablesEgressChainRules {
	var r iptablesEgressChainRules
	subnet = strings.TrimSpace(subnet)
	localIP = strings.TrimSpace(localIP)
	wan = strings.TrimSpace(wan)
	if len(ipv4) > 0 {
		r.FilterFwd = append(r.FilterFwd, []string{
			"-i", "tun+", "-o", wan, "-s", subnet,
			"-p", "tcp", "--tcp-flags", "SYN,RST", "SYN",
			"-j", "TCPMSS", "--clamp-mss-to-pmtu",
		})
	}
	for _, p := range ipv4 {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		r.FilterFwd = append(r.FilterFwd, []string{
			"-i", "tun+", "-o", wan, "-s", subnet, "-d", p, "-j", "ACCEPT",
		})
		r.NatPost = append(r.NatPost, []string{
			"-i", "tun+", "-o", wan, "-s", subnet, "-d", p, "-j", "MASQUERADE",
		})
	}
	r.FilterFwd = append(r.FilterFwd, []string{
		"-i", wan, "-o", "tun+", "-d", subnet, "-m", "conntrack", "--ctstate", "ESTABLISHED,RELATED", "-j", "ACCEPT",
	})
	r.FilterFwd = append(r.FilterFwd, []string{
		"-i", "tun+", "-o", wan, "-s", subnet, "-j", "DROP",
	})
	if dnsListenPort > 0 {
		for _, p := range routeEgressDNSPorts(dnsListenPort) {
			ps := strconv.Itoa(p)
			r.FilterIn = append(r.FilterIn,
				[]string{"-i", "tun+", "-s", subnet, "-d", localIP, "-p", "udp", "--dport", ps, "-j", "ACCEPT"},
				[]string{"-i", "tun+", "-s", subnet, "-d", localIP, "-p", "tcp", "--dport", ps, "-j", "ACCEPT"},
			)
		}
		if dnsListenPort != suffixDNSPort {
			dst := localIP + ":" + strconv.Itoa(dnsListenPort)
			r.NatPre = append(r.NatPre,
				[]string{"-i", "tun+", "-s", subnet, "-d", localIP, "-p", "udp", "--dport", "53", "-j", "DNAT", "--to-destination", dst},
				[]string{"-i", "tun+", "-s", subnet, "-d", localIP, "-p", "tcp", "--dport", "53", "-j", "DNAT", "--to-destination", dst},
			)
		}
	}
	return r
}

func buildIPTablesEgressRulesV6(v6subnet, wan string, ipv6 []string) iptablesEgressChainRules {
	var r iptablesEgressChainRules
	v6subnet = strings.TrimSpace(v6subnet)
	wan = strings.TrimSpace(wan)
	if len(ipv6) > 0 {
		r.FilterFwd = append(r.FilterFwd, []string{
			"-i", "tun+", "-o", wan, "-s", v6subnet,
			"-p", "tcp", "--tcp-flags", "SYN,RST", "SYN",
			"-j", "TCPMSS", "--set-mss", "1220",
		})
	}
	for _, p := range ipv6 {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		r.FilterFwd = append(r.FilterFwd, []string{
			"-i", "tun+", "-o", wan, "-s", v6subnet, "-d", p, "-j", "ACCEPT",
		})
		r.NatPost = append(r.NatPost, []string{
			"-i", "tun+", "-o", wan, "-s", v6subnet, "-d", p, "-j", "MASQUERADE",
		})
	}
	r.FilterFwd = append(r.FilterFwd, []string{
		"-i", wan, "-o", "tun+", "-d", v6subnet, "-m", "conntrack", "--ctstate", "ESTABLISHED,RELATED", "-j", "ACCEPT",
	})
	r.FilterFwd = append(r.FilterFwd, []string{
		"-i", "tun+", "-o", wan, "-s", v6subnet, "-j", "DROP",
	})
	return r
}

func iptablesChainExists(bin, table, chain string) bool {
	return exec.Command(bin, "-t", table, "-S", chain).Run() == nil
}

func iptablesChainRuleCount(bin, table, chain string) int {
	out, err := exec.Command(bin, "-t", table, "-S", chain).CombinedOutput()
	if err != nil {
		return -1
	}
	n := 0
	for _, line := range strings.Split(string(out), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "-A "+chain+" ") {
			n++
		}
	}
	return n
}

func iptablesChainRulesEqual(bin, table, chain string, wanted [][]string) bool {
	// iptables -S normalizes option spelling/order, so compare the rule count
	// here. Callers force a rebuild whenever the desired rule set changes and
	// use this check to repair chains cleared by a firewall or Docker restart.
	return iptablesChainRuleCount(bin, table, chain) == len(wanted)
}

func egressIPTablesEnsureChain(bin, table, chain string) error {
	if iptablesChainExists(bin, table, chain) {
		return nil
	}
	out, err := exec.Command(bin, "-t", table, "-N", chain).CombinedOutput()
	if err != nil {
		return fmt.Errorf("iptables -t %s -N %s: %w (%s)", table, chain, err, strings.TrimSpace(string(out)))
	}
	return nil
}

func iptablesFlushChain(bin, table, chain string) error {
	out, err := exec.Command(bin, "-t", table, "-F", chain).CombinedOutput()
	if err != nil {
		return fmt.Errorf("iptables -t %s -F %s: %w (%s)", table, chain, err, strings.TrimSpace(string(out)))
	}
	return nil
}

func egressIPTablesDeleteChain(bin, table, chain string) {
	_ = exec.Command(bin, "-t", table, "-F", chain).Run()
	_ = exec.Command(bin, "-t", table, "-X", chain).Run()
}

func iptablesParentRuleLines(bin, table, parent string) []string {
	out, err := exec.Command(bin, "-t", table, "-S", parent).CombinedOutput()
	if err != nil {
		return nil
	}
	var lines []string
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "-A "+parent+" ") {
			lines = append(lines, line)
		}
	}
	return lines
}

func iptablesRuleTargetsChain(line, parent, chain string) bool {
	fields := strings.Fields(line)
	for i := 0; i+1 < len(fields); i++ {
		if fields[i] == "-j" && fields[i+1] == chain {
			return true
		}
	}
	return false
}

func iptablesRemoveJumpAll(bin, table, parent, chain string) {
	for i := 0; i < 16; i++ {
		if exec.Command(bin, "-t", table, "-C", parent, "-j", chain).Run() != nil {
			return
		}
		_ = exec.Command(bin, "-t", table, "-D", parent, "-j", chain).Run()
	}
}

func iptablesEnsureJumpAbsolutFirst(bin, table, parent, chain string) error {
	lines := iptablesParentRuleLines(bin, table, parent)
	if len(lines) > 0 && iptablesRuleTargetsChain(lines[0], parent, chain) {
		return nil
	}
	iptablesRemoveJumpAll(bin, table, parent, chain)
	out, err := exec.Command(bin, "-t", table, "-I", parent, "1", "-j", chain).CombinedOutput()
	if err != nil {
		return fmt.Errorf("iptables -t %s -I %s -j %s: %w (%s)", table, parent, chain, err, strings.TrimSpace(string(out)))
	}
	return nil
}

func iptablesEnsureJumpBeforeHostRules(bin, table, parent, chain string) error {
	lines := iptablesParentRuleLines(bin, table, parent)
	present := false
	for _, line := range lines {
		if iptablesRuleTargetsChain(line, parent, chain) {
			present = true
		}
		if present {
			break
		}
		// All other Snet egress chain jumps may precede this one. Any host
		// firewall rule before our jump could drop the traffic first.
		fields := strings.Fields(line)
		target := ""
		for j := 0; j+1 < len(fields); j++ {
			if fields[j] == "-j" {
				target = fields[j+1]
				break
			}
		}
		if !strings.HasPrefix(target, "SNETE_") {
			return iptablesJumpInsertFirst(bin, table, parent, chain)
		}
	}
	if present {
		return nil
	}
	return iptablesJumpInsertFirst(bin, table, parent, chain)
}

func iptablesJumpInsertFirst(bin, table, parent, chain string) error {
	iptablesRemoveJumpAll(bin, table, parent, chain)
	out, err := exec.Command(bin, "-t", table, "-I", parent, "1", "-j", chain).CombinedOutput()
	if err != nil {
		return fmt.Errorf("iptables -t %s -I %s -j %s: %w (%s)", table, parent, chain, err, strings.TrimSpace(string(out)))
	}
	return nil
}

func iptablesReconcileChain(bin, table, chain string, rules [][]string, parent string, force, beforeHost bool) error {
	if len(rules) == 0 {
		if parent != "" {
			iptablesRemoveJumpAll(bin, table, parent, chain)
		}
		if iptablesChainExists(bin, table, chain) {
			egressIPTablesDeleteChain(bin, table, chain)
		}
		return nil
	}
	if err := egressIPTablesEnsureChain(bin, table, chain); err != nil {
		return err
	}
	needsRules := force || !iptablesChainRulesEqual(bin, table, chain, rules)
	if needsRules {
		if err := iptablesFlushChain(bin, table, chain); err != nil {
			return err
		}
		for _, rule := range rules {
			args := append([]string{"-t", table, "-A", chain}, rule...)
			out, err := exec.Command(bin, args...).CombinedOutput()
			if err != nil {
				return fmt.Errorf("iptables -t %s -A %s: %w (%s)", table, chain, err, strings.TrimSpace(string(out)))
			}
		}
	}
	if parent == "" {
		return nil
	}
	// If rules were rebuilt, ignore the old jump position check only for the
	// actual placement. A present jump still has to precede host firewall
	// drops.
	if beforeHost {
		return iptablesEnsureJumpBeforeHostRules(bin, table, parent, chain)
	}
	return iptablesEnsureJumpAbsolutFirst(bin, table, parent, chain)
}

func applyIPTablesChainSet(bin string, r iptablesEgressChainRules, pre, post, fwd, in string, force bool) error {
	if err := iptablesReconcileChain(bin, "filter", fwd, r.FilterFwd, "FORWARD", force, true); err != nil {
		return err
	}
	if err := iptablesReconcileChain(bin, "filter", in, r.FilterIn, "INPUT", force, true); err != nil {
		return err
	}
	if err := iptablesReconcileChain(bin, "nat", pre, r.NatPre, "PREROUTING", force, true); err != nil {
		return err
	}
	if err := iptablesReconcileChain(bin, "nat", post, r.NatPost, "POSTROUTING", force, true); err != nil {
		return err
	}
	return nil
}

func applyIPTablesEgressNetwork(spec routeEgressHostSpec, backend iptablesEgressBackend, force bool) (bool, error) {
	if strings.TrimSpace(spec.WAN) == "" {
		return false, errors.New("未找到可用的 IPv4 物理出口接口")
	}
	pre, post, fwd, in := routeEgressIptablesChainNames(spec.NID)
	r4 := buildIPTablesEgressRulesV4(spec.Subnet, spec.LocalIP, spec.WAN, spec.IPv4, spec.DNSPort)
	if err := applyIPTablesChainSet(backend.V4, r4, pre, post, fwd, in, force); err != nil {
		return false, fmt.Errorf("应用 iptables 出口规则失败: %w", err)
	}
	v6Applied := false
	if len(spec.IPv6) > 0 && spec.IPv6Enabled && strings.TrimSpace(spec.V6Subnet) != "" {
		if backend.V6 == "" {
			return false, errors.New("未找到可用的 ip6tables")
		}
		r6 := buildIPTablesEgressRulesV6(spec.V6Subnet, spec.WAN, spec.IPv6)
		if err := applyIPTablesChainSet(backend.V6, r6, pre, post, fwd+"6", in+"6", force); err != nil {
			return false, fmt.Errorf("应用 ip6tables 出口规则失败: %w", err)
		}
		v6Applied = true
	} else if backend.V6 != "" {
		cleanupIPTablesEgressFamily(backend.V6, pre, post, fwd+"6", in+"6")
	}
	return v6Applied, nil
}

func cleanupIPTablesEgressFamily(bin, pre, post, fwd, in string) {
	iptablesRemoveJumpAll(bin, "filter", "FORWARD", fwd)
	iptablesRemoveJumpAll(bin, "filter", "INPUT", in)
	iptablesRemoveJumpAll(bin, "nat", "PREROUTING", pre)
	iptablesRemoveJumpAll(bin, "nat", "POSTROUTING", post)
	for _, tc := range [][2]string{
		{"filter", fwd}, {"filter", in}, {"nat", pre}, {"nat", post},
	} {
		if iptablesChainExists(bin, tc[0], tc[1]) {
			egressIPTablesDeleteChain(bin, tc[0], tc[1])
		}
	}
}

func cleanupIPTablesEgressNetwork(nid string) {
	pre, post, fwd, in := routeEgressIptablesChainNames(nid)
	for _, b := range findIPTablesEgressBackends() {
		if b.V4 != "" {
			cleanupIPTablesEgressFamily(b.V4, pre, post, fwd, in)
		}
		if b.V6 != "" {
			cleanupIPTablesEgressFamily(b.V6, pre, post, fwd+"6", in+"6")
		}
	}
}

// buildHostIPTablesForwardRules renders interface- and subnet-scoped allow
// rules for the host firewall. Prefix scoping remains in the Snet nftables
// table (or in the iptables engine's per-network chains when nft is
// unavailable).
func buildHostIPTablesForwardRules(specs []routeEgressHostSpec) [][]string {
	type key struct{ wan, subnet string }
	seen := map[key]bool{}
	var keys []key
	for _, s := range specs {
		wan := strings.TrimSpace(s.WAN)
		subnet := strings.TrimSpace(s.Subnet)
		if wan == "" || subnet == "" {
			continue
		}
		k := key{wan: wan, subnet: subnet}
		if !seen[k] {
			seen[k] = true
			keys = append(keys, k)
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].wan != keys[j].wan {
			return keys[i].wan < keys[j].wan
		}
		return keys[i].subnet < keys[j].subnet
	})
	var rules [][]string
	for _, k := range keys {
		rules = append(rules,
			[]string{"-i", "tun+", "-o", k.wan, "-s", k.subnet, "-j", "ACCEPT"},
			[]string{"-i", k.wan, "-o", "tun+", "-d", k.subnet, "-m", "conntrack", "--ctstate", "ESTABLISHED,RELATED", "-j", "ACCEPT"},
		)
	}
	return rules
}

func buildHostIPTablesForwardRulesV6(specs []routeEgressHostSpec) [][]string {
	type key struct{ wan, subnet string }
	seen := map[key]bool{}
	var keys []key
	for _, s := range specs {
		wan := strings.TrimSpace(s.WAN)
		subnet := strings.TrimSpace(s.V6Subnet)
		if !s.IPv6Enabled || wan == "" || subnet == "" {
			continue
		}
		k := key{wan: wan, subnet: subnet}
		if !seen[k] {
			seen[k] = true
			keys = append(keys, k)
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].wan != keys[j].wan {
			return keys[i].wan < keys[j].wan
		}
		return keys[i].subnet < keys[j].subnet
	})
	var rules [][]string
	for _, k := range keys {
		rules = append(rules,
			[]string{"-i", "tun+", "-o", k.wan, "-s", k.subnet, "-j", "ACCEPT"},
			[]string{"-i", k.wan, "-o", "tun+", "-d", k.subnet, "-m", "conntrack", "--ctstate", "ESTABLISHED,RELATED", "-j", "ACCEPT"},
		)
	}
	return rules
}

func buildHostIPTablesInputRules(specs []routeEgressHostSpec) [][]string {
	type endpoint struct {
		subnet, ip string
		port       int
	}
	seen := map[string]bool{}
	var endpoints []endpoint
	for _, s := range specs {
		if s.DNSPort <= 0 {
			continue
		}
		subnet := strings.TrimSpace(s.Subnet)
		ip := strings.TrimSpace(s.LocalIP)
		for _, p := range routeEgressDNSPorts(s.DNSPort) {
			key := subnet + "|" + ip + "|" + strconv.Itoa(p)
			if seen[key] {
				continue
			}
			seen[key] = true
			endpoints = append(endpoints, endpoint{subnet: subnet, ip: ip, port: p})
		}
	}
	sort.Slice(endpoints, func(i, j int) bool {
		if endpoints[i].subnet != endpoints[j].subnet {
			return endpoints[i].subnet < endpoints[j].subnet
		}
		if endpoints[i].ip != endpoints[j].ip {
			return endpoints[i].ip < endpoints[j].ip
		}
		return endpoints[i].port < endpoints[j].port
	})
	var rules [][]string
	for _, e := range endpoints {
		ps := strconv.Itoa(e.port)
		rules = append(rules,
			[]string{"-i", "tun+", "-s", e.subnet, "-d", e.ip, "-p", "udp", "--dport", ps, "-j", "ACCEPT"},
			[]string{"-i", "tun+", "-s", e.subnet, "-d", e.ip, "-p", "tcp", "--dport", ps, "-j", "ACCEPT"},
		)
	}
	return rules
}
