//go:build linux && !android

package client

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const routeEgressHostReconcileInterval = 10 * time.Second

type routeEgressHostSpec struct {
	NID         string
	Engine      string
	Backend     string
	Subnet      string
	LocalIP     string
	DNSPort     int
	WAN         string
	IPv4        []string
	IPv6        []string
	IPv6Enabled bool
	V6Subnet    string
}

var (
	routeEgressHostMu        sync.Mutex
	routeEgressHostSyncMu    sync.Mutex
	routeEgressHostSpecs     = map[string]routeEgressHostSpec{}
	routeEgressHostLastSync  time.Time
	routeEgressHostWasActive bool
)

func ensureRouteEgressIPv6Forwarding() error {
	const path = "/proc/sys/net/ipv6/conf/all/forwarding"
	const key = "net.ipv6.conf.all.forwarding"
	if b, err := os.ReadFile(path); err == nil && strings.TrimSpace(string(b)) == "1" {
		return nil
	}
	if err := os.WriteFile(path, []byte("1\n"), 0o644); err != nil {
		if b, rerr := os.ReadFile(path); rerr != nil || strings.TrimSpace(string(b)) != "1" {
			if out, serr := exec.Command("sysctl", "-w", key+"=1").CombinedOutput(); serr != nil {
				return fmt.Errorf("开启 IPv6 转发失败: %w (%s)", err, strings.TrimSpace(string(out)))
			}
		}
	}
	if b, err := os.ReadFile(path); err != nil || strings.TrimSpace(string(b)) != "1" {
		return fmt.Errorf("IPv6 转发未生效")
	}
	persistSysctl(key, "1")
	return nil
}

func setRouteEgressHostSpec(spec routeEgressHostSpec) {
	routeEgressHostMu.Lock()
	if routeEgressHostSpecs == nil {
		routeEgressHostSpecs = map[string]routeEgressHostSpec{}
	}
	routeEgressHostSpecs[spec.NID] = spec
	routeEgressHostMu.Unlock()
}

func removeRouteEgressHostSpec(nid string) {
	routeEgressHostMu.Lock()
	delete(routeEgressHostSpecs, nid)
	routeEgressHostMu.Unlock()
}

func snapshotRouteEgressHostSpecs() []routeEgressHostSpec {
	routeEgressHostMu.Lock()
	defer routeEgressHostMu.Unlock()
	out := make([]routeEgressHostSpec, 0, len(routeEgressHostSpecs))
	for _, s := range routeEgressHostSpecs {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].NID < out[j].NID })
	return out
}

func resetRouteEgressHostStateForTest() {
	routeEgressHostMu.Lock()
	routeEgressHostSpecs = map[string]routeEgressHostSpec{}
	routeEgressHostWasActive = false
	routeEgressHostLastSync = time.Time{}
	routeEgressHostMu.Unlock()
}

// nftHostChain is a base chain in the host's nftables ruleset that may apply a
// forward or input policy. Snet's own tables are excluded by the parser.
type nftHostChain struct {
	Family string `json:"family"`
	Table  string `json:"table"`
	Name   string `json:"name"`
	Hook   string `json:"hook"`
}

func isXtablesTable(family, table string) bool {
	if family != "ip" && family != "ip6" {
		return false
	}
	switch table {
	case "filter", "nat", "mangle", "raw", "security":
		return true
	}
	return false
}

func parseNFTHostChains(data []byte) ([]nftHostChain, error) {
	var doc struct {
		Nftables []map[string]json.RawMessage `json:"nftables"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	var out []nftHostChain
	lastFamily, lastTable := "", ""
	for _, entry := range doc.Nftables {
		if raw, ok := entry["table"]; ok {
			var t struct {
				Family string `json:"family"`
				Name   string `json:"name"`
			}
			if json.Unmarshal(raw, &t) == nil {
				lastFamily, lastTable = t.Family, t.Name
			}
			continue
		}
		raw, ok := entry["chain"]
		if !ok {
			continue
		}
		var c nftHostChain
		if err := json.Unmarshal(raw, &c); err != nil {
			continue
		}
		if c.Family == "" {
			c.Family = lastFamily
		}
		if c.Table == "" {
			c.Table = lastTable
		}
		if c.Hook != "forward" && c.Hook != "input" {
			continue
		}
		if c.Family == "" || c.Table == "" || c.Name == "" {
			continue
		}
		if strings.HasPrefix(c.Table, "snet_egress_") {
			continue
		}
		if isXtablesTable(c.Family, c.Table) {
			continue
		}
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Family != out[j].Family {
			return out[i].Family < out[j].Family
		}
		if out[i].Table != out[j].Table {
			return out[i].Table < out[j].Table
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

func listNFTHostChains() ([]nftHostChain, error) {
	out, err := exec.Command("nft", "-j", "list", "ruleset").CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("nft list ruleset: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	chains, err := parseNFTHostChains(out)
	if err != nil {
		return nil, fmt.Errorf("解析 nft ruleset: %w", err)
	}
	return chains, nil
}

func buildNFTHostForwardRules(specs []routeEgressHostSpec) []string {
	type key struct {
		wan, addr string
		v6        bool
	}
	seen := map[key]bool{}
	var keys []key
	for _, s := range specs {
		wan := strings.TrimSpace(s.WAN)
		subnet := strings.TrimSpace(s.Subnet)
		if wan == "" || subnet == "" {
			continue
		}
		k := key{wan: wan, addr: subnet}
		if !seen[k] {
			seen[k] = true
			keys = append(keys, k)
		}
		if s.IPv6Enabled && strings.TrimSpace(s.V6Subnet) != "" {
			k6 := key{wan: wan, addr: strings.TrimSpace(s.V6Subnet), v6: true}
			if !seen[k6] {
				seen[k6] = true
				keys = append(keys, k6)
			}
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].wan != keys[j].wan {
			return keys[i].wan < keys[j].wan
		}
		if keys[i].v6 != keys[j].v6 {
			return !keys[i].v6
		}
		return keys[i].addr < keys[j].addr
	})
	var rules []string
	for _, k := range keys {
		w := nftQuoted(k.wan)
		family := "ip"
		if k.v6 {
			family = "ip6"
		}
		rules = append(rules,
			fmt.Sprintf(`iifname "tun*" oifname %s %s saddr %s accept`, w, family, k.addr),
			fmt.Sprintf(`iifname %s oifname "tun*" %s daddr %s ct state established,related accept`, w, family, k.addr),
		)
	}
	return rules
}

func buildNFTHostInputRules(specs []routeEgressHostSpec) []string {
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
		if subnet == "" || ip == "" {
			continue
		}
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
	var rules []string
	for _, e := range endpoints {
		ps := strconv.Itoa(e.port)
		rules = append(rules,
			fmt.Sprintf(`iifname "tun*" ip saddr %s ip daddr %s udp dport %s accept`, e.subnet, e.ip, ps),
			fmt.Sprintf(`iifname "tun*" ip saddr %s ip daddr %s tcp dport %s accept`, e.subnet, e.ip, ps),
		)
	}
	return rules
}

type nftRuleWithHandle struct {
	Handle int
	Text   string
}

func parseNFTChainRuleLines(out string) []nftRuleWithHandle {
	var rules []nftRuleWithHandle
	for _, raw := range strings.Split(out, "\n") {
		line := strings.TrimSpace(raw)
		idx := strings.LastIndex(line, "# handle ")
		if idx < 0 {
			continue
		}
		n, err := strconv.Atoi(strings.TrimSpace(line[idx+len("# handle "):]))
		if err != nil {
			continue
		}
		rules = append(rules, nftRuleWithHandle{Handle: n, Text: strings.TrimSpace(line[:idx])})
	}
	return rules
}

func nftEgressRuleTag(hash string) string {
	return "snet-route-egress:" + hash
}

func nftRulesHash(rules []string) string {
	sum := sha256.Sum256([]byte(strings.Join(rules, "\n")))
	return fmt.Sprintf("%x", sum[:4])
}

func nftChainRuleComment(text string) string {
	// The generated rules always include the quoted comment token.
	const marker = `comment "`
	i := strings.Index(text, marker)
	if i < 0 {
		return ""
	}
	rest := text[i+len(marker):]
	j := strings.Index(rest, `"`)
	if j < 0 {
		return ""
	}
	return rest[:j]
}

func nftChainRulesHealthy(lines []nftRuleWithHandle, tag string, count int) bool {
	if count == 0 {
		for _, l := range lines {
			if strings.HasPrefix(nftChainRuleComment(l.Text), "snet-route-egress:") {
				return false
			}
		}
		return true
	}
	if len(lines) < count {
		return false
	}
	for i := 0; i < count; i++ {
		if nftChainRuleComment(lines[i].Text) != tag {
			return false
		}
	}
	// No stale or duplicate tagged rules may remain below the managed block.
	for i := count; i < len(lines); i++ {
		if strings.HasPrefix(nftChainRuleComment(lines[i].Text), "snet-route-egress:") {
			return false
		}
	}
	return true
}

func listNFTChainRules(family, table, chain string) ([]nftRuleWithHandle, error) {
	out, err := exec.Command("nft", "-a", "list", "chain", family, table, chain).CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("nft list chain %s %s %s: %w (%s)", family, table, chain, err, strings.TrimSpace(string(out)))
	}
	return parseNFTChainRuleLines(string(out)), nil
}

func deleteNFTChainRule(family, table, chain string, handle int) error {
	out, err := exec.Command("nft", "delete", "rule", family, table, chain, "handle", strconv.Itoa(handle)).CombinedOutput()
	if err != nil {
		return fmt.Errorf("nft delete rule %s %s %s handle %d: %w (%s)", family, table, chain, handle, err, strings.TrimSpace(string(out)))
	}
	return nil
}

func reconcileNFTHostChain(chain nftHostChain, desired []string) error {
	lines, err := listNFTChainRules(chain.Family, chain.Table, chain.Name)
	if err != nil {
		return err
	}
	tag := ""
	if len(desired) > 0 {
		tag = nftEgressRuleTag(nftRulesHash(desired))
	}
	if nftChainRulesHealthy(lines, tag, len(desired)) {
		return nil
	}
	var script strings.Builder
	for _, l := range lines {
		if strings.HasPrefix(nftChainRuleComment(l.Text), "snet-route-egress:") {
			fmt.Fprintf(&script, "delete rule %s %s %s handle %d\n", chain.Family, chain.Table, chain.Name, l.Handle)
		}
	}
	if script.Len() > 0 {
		cmd := exec.Command("nft", "-f", "-")
		cmd.Stdin = strings.NewReader(script.String())
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("清理 nft 主机规则 %s %s %s 失败: %w (%s)", chain.Family, chain.Table, chain.Name, err, strings.TrimSpace(string(out)))
		}
	}
	if len(desired) == 0 {
		return nil
	}
	script.Reset()
	comment := nftQuoted(tag)
	for i := len(desired) - 1; i >= 0; i-- {
		fmt.Fprintf(&script, "insert rule %s %s %s %s comment %s\n", chain.Family, chain.Table, chain.Name, desired[i], comment)
	}
	cmd := exec.Command("nft", "-f", "-")
	cmd.Stdin = strings.NewReader(script.String())
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("写入 nft 主机规则 %s %s %s 失败: %w (%s)", chain.Family, chain.Table, chain.Name, err, strings.TrimSpace(string(out)))
	}
	return nil
}

func reconcileNFTHostFirewall(specs []routeEgressHostSpec) error {
	if !nftEgressUsable() {
		if len(specs) == 0 {
			return nil
		}
		return fmt.Errorf("nftables 不可用，无法同步主机 nft 防火墙")
	}
	chains, err := listNFTHostChains()
	if err != nil {
		return err
	}
	forward := buildNFTHostForwardRules(specs)
	input := buildNFTHostInputRules(specs)
	for _, c := range chains {
		desired := forward
		if c.Hook == "input" {
			desired = input
		}
		if err := reconcileNFTHostChain(c, desired); err != nil {
			return err
		}
	}
	return nil
}

func reconcileHostIPTablesFirewall(specs []routeEgressHostSpec, force bool) error {
	backends := findIPTablesEgressBackends()
	if len(backends) == 0 {
		if len(specs) == 0 {
			return nil
		}
		// No iptables binary is fine on a host that only uses native nftables;
		// only fail if an xtables table actually exists in the ruleset.
		if nftEgressUsable() {
			out, err := exec.Command("nft", "list", "tables").CombinedOutput()
			if err == nil {
				text := string(out)
				if strings.Contains(text, "table ip filter") || strings.Contains(text, "table ip6 filter") {
					return fmt.Errorf("检测到 iptables 规则，但未找到可用的 iptables 命令")
				}
			}
		}
		return nil
	}
	fwd := buildHostIPTablesForwardRules(specs)
	in := buildHostIPTablesInputRules(specs)
	anyV6 := false
	for _, s := range specs {
		if s.IPv6Enabled {
			anyV6 = true
			break
		}
	}
	var v6Fwd [][]string
	if anyV6 {
		v6Fwd = buildHostIPTablesForwardRulesV6(specs)
	}
	rebuild := force || len(specs) == 0
	for _, b := range backends {
		if err := iptablesReconcileChain(b.V4, "filter", hostEgressFWDIptChain, fwd, "FORWARD", rebuild, true); err != nil {
			return err
		}
		if err := iptablesReconcileChain(b.V4, "filter", hostEgressInputIptChain, in, "INPUT", rebuild, true); err != nil {
			return err
		}
		if b.V6 != "" {
			if err := iptablesReconcileChain(b.V6, "filter", hostEgressFWDIptChain, v6Fwd, "FORWARD", rebuild, true); err != nil {
				return err
			}
			// DNS input rules are IPv4-only; remove a stale v6 input chain.
			if err := iptablesReconcileChain(b.V6, "filter", hostEgressInputIptChain, nil, "INPUT", rebuild, true); err != nil {
				return err
			}
		}
	}
	return nil
}

func reconcileIPTablesEngineSpecs(specs []routeEgressHostSpec) error {
	backends := findIPTablesEgressBackends()
	for _, s := range specs {
		if s.Engine != "iptables" {
			continue
		}
		if len(backends) == 0 {
			return fmt.Errorf("iptables 后端不可用")
		}
		for _, b := range backends {
			if _, err := applyIPTablesEgressNetwork(s, b, false); err != nil {
				return err
			}
		}
	}
	return nil
}

// reconcileRouteEgressHostFirewall fixes the host-side firewall holes for
// active route-egress targets. On OpenWrt fw4 the nft include is managed by
// reconcileOpenWRTRouteEgressFirewall instead. On other Linux hosts it adds
// scoped allow rules to every active nftables forward/input base chain and to
// both usable iptables backends (covering ufw, firewalld, Docker and custom
// NAS rules). The Snet egress table remains the prefix-level authority.
func reconcileRouteEgressHostFirewall(force bool) error {
	routeEgressHostSyncMu.Lock()
	defer routeEgressHostSyncMu.Unlock()
	specs := snapshotRouteEgressHostSpecs()
	now := time.Now()
	if !force {
		routeEgressHostMu.Lock()
		last := routeEgressHostLastSync
		active := routeEgressHostWasActive
		routeEgressHostMu.Unlock()
		if len(specs) == 0 && !active {
			return nil
		}
		if !last.IsZero() && now.Sub(last) < routeEgressHostReconcileInterval {
			return nil
		}
	}
	routeEgressHostMu.Lock()
	routeEgressHostLastSync = now
	routeEgressHostMu.Unlock()

	var nftSpecs, ipSpecs []routeEgressHostSpec
	for _, s := range specs {
		if s.Engine == "iptables" {
			ipSpecs = append(ipSpecs, s)
		} else {
			nftSpecs = append(nftSpecs, s)
		}
	}
	var firstErr error
	setErr := func(err error) {
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if isOpenWRTFirmware() {
		setErr(reconcileIPTablesEngineSpecs(ipSpecs))
		return firstErr
	}
	if force || len(nftSpecs) > 0 || len(specs) == 0 {
		setErr(reconcileNFTHostFirewall(nftSpecs))
		setErr(reconcileHostIPTablesFirewall(nftSpecs, force))
	}
	setErr(reconcileIPTablesEngineSpecs(ipSpecs))

	routeEgressHostMu.Lock()
	wasActive := routeEgressHostWasActive
	if firstErr == nil {
		routeEgressHostWasActive = len(specs) > 0
	}
	routeEgressHostMu.Unlock()
	if firstErr == nil {
		if len(specs) > 0 && !wasActive {
			log.Printf("route egress host firewall: enabled (%d network(s), %d nft / %d iptables)", len(specs), len(nftSpecs), len(ipSpecs))
		} else if len(specs) == 0 && wasActive {
			log.Printf("route egress host firewall: cleared")
		}
	}
	return firstErr
}
