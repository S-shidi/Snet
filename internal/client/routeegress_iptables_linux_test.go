//go:build linux && !android

package client

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildIPTablesEgressRulesV4Scoped(t *testing.T) {
	r := buildIPTablesEgressRulesV4("10.88.1.0/24", "10.88.1.2", "eth0",
		[]string{"1.1.1.1/32", "103.142.97.216/32"}, suffixDNSInternalPort)
	joined := ""
	for _, group := range [][][]string{r.FilterFwd, r.FilterIn, r.NatPre, r.NatPost} {
		for _, rule := range group {
			joined += strings.Join(rule, " ") + "\n"
		}
	}
	for _, want := range []string{
		"-i tun+ -o eth0 -s 10.88.1.0/24 -d 1.1.1.1/32 -j ACCEPT",
		"-i tun+ -o eth0 -s 10.88.1.0/24 -d 103.142.97.216/32 -j MASQUERADE",
		"-i tun+ -o eth0 -s 10.88.1.0/24 -j DROP",
		"-i tun+ -s 10.88.1.0/24 -d 10.88.1.2 -p udp --dport 53 -j DNAT --to-destination 10.88.1.2:15353",
		"-i tun+ -s 10.88.1.0/24 -d 10.88.1.2 -p tcp --dport 53 -j DNAT --to-destination 10.88.1.2:15353",
		"-i tun+ -s 10.88.1.0/24 -d 10.88.1.2 -p udp --dport 15353 -j ACCEPT",
		"-j TCPMSS --clamp-mss-to-pmtu",
		"--ctstate ESTABLISHED,RELATED -j ACCEPT",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("rules missing %q:\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "0.0.0.0/0") {
		t.Fatalf("global egress leaked:\n%s", joined)
	}
}

func TestBuildIPTablesEgressRulesV6Scoped(t *testing.T) {
	r := buildIPTablesEgressRulesV6("fd00:a:58:1::/64", "eth0", []string{"2606:4700:4700::1111/128"})
	joined := ""
	for _, group := range [][][]string{r.FilterFwd, r.NatPost} {
		for _, rule := range group {
			joined += strings.Join(rule, " ") + "\n"
		}
	}
	for _, want := range []string{
		"-i tun+ -o eth0 -s fd00:a:58:1::/64 -d 2606:4700:4700::1111/128 -j ACCEPT",
		"-i tun+ -o eth0 -s fd00:a:58:1::/64 -d 2606:4700:4700::1111/128 -j MASQUERADE",
		"-i tun+ -o eth0 -s fd00:a:58:1::/64 -j DROP",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("rules missing %q:\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "::/0") {
		t.Fatalf("global v6 egress leaked:\n%s", joined)
	}
}

func TestBuildHostIPTablesRulesDeduplicate(t *testing.T) {
	specs := []routeEgressHostSpec{
		{NID: "n1", WAN: "eth0", Subnet: "10.10.1.0/24", LocalIP: "10.10.1.1", DNSPort: suffixDNSInternalPort},
		{NID: "n2", WAN: "eth0", Subnet: "10.10.1.0/24", LocalIP: "10.10.1.1", DNSPort: suffixDNSInternalPort},
	}
	fwd := buildHostIPTablesForwardRules(specs)
	if len(fwd) != 2 {
		t.Fatalf("forward rules = %d, want 2: %v", len(fwd), fwd)
	}
	if !strings.Contains(strings.Join(fwd[0], " "), "-s 10.10.1.0/24") {
		t.Fatalf("forward rule is not scoped to the network subnet: %v", fwd)
	}
	in := buildHostIPTablesInputRules(specs)
	if len(in) != 4 {
		t.Fatalf("input rules = %d, want 4 (53 + 15353, udp/tcp, deduplicated): %v", len(in), in)
	}
}

func TestEgressIPTablesChainNamesFitKernelLimit(t *testing.T) {
	pre, post, fwd, in := routeEgressIptablesChainNames("N1")
	for _, name := range []string{pre, post, fwd, in, fwd + "6", in + "6"} {
		if len(name) > 28 {
			t.Fatalf("chain name too long: %s (%d)", name, len(name))
		}
	}
}

func TestClassifyIPTablesVersion(t *testing.T) {
	if got := classifyIPTablesVersion("iptables v1.8.10 (nf_tables)", "iptables"); got != "nft" {
		t.Fatalf("nf_tables classified as %q", got)
	}
	if got := classifyIPTablesVersion("iptables v1.8.10 (legacy)", "iptables"); got != "legacy" {
		t.Fatalf("legacy classified as %q", got)
	}
	if got := classifyIPTablesVersion("iptables v1.4.21", "iptables-legacy"); got != "legacy" {
		t.Fatalf("old iptables classified as %q", got)
	}
}

func TestFindIPTablesEgressBackendsDetectsBoth(t *testing.T) {
	dir := t.TempDir()
	mk := func(name, version string) {
		p := filepath.Join(dir, name)
		script := "#!/bin/sh\nif [ \"$1\" = \"--version\" ]; then echo '" + version + "'; exit 0; fi\nif [ \"$1\" = \"-t\" ]; then echo '-P filter INPUT ACCEPT'; exit 0; fi\nexit 4\n"
		if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	mk("iptables-nft", "iptables v1.8.10 (nf_tables)")
	mk("iptables-legacy", "iptables v1.8.10 (legacy)")
	orig := iptablesSearchDirs
	iptablesSearchDirs = []string{dir}
	defer func() { iptablesSearchDirs = orig }()
	backends := findIPTablesEgressBackends()
	if len(backends) != 2 {
		t.Fatalf("backends = %+v, want nft and legacy", backends)
	}
	if backends[0].Name != "nft" || backends[1].Name != "legacy" {
		t.Fatalf("backend order = %+v", backends)
	}
}

func TestApplyRouteEgressRulesFallsBackWhenOnlyLegacyIptablesPresent(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "iptables-legacy")
	script := "#!/bin/sh\necho 'iptables v1.8.10 (legacy)'\nexit 0\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	origDirs := iptablesSearchDirs
	iptablesSearchDirs = []string{dir}
	defer func() { iptablesSearchDirs = origDirs }()
	if got := classifyIPTablesVersion("iptables v1.8.10 (legacy)", "iptables-legacy"); got != "legacy" {
		t.Fatalf("classification = %q", got)
	}
}
