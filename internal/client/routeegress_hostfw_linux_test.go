//go:build linux && !android

package client

import (
	"strings"
	"testing"
)

func TestParseNFTHostChainsSkipsSnetAndXtables(t *testing.T) {
	data := []byte(`{"nftables":[
		{"metainfo":{"version":"1.0.9"}},
		{"table":{"family":"inet","name":"firewalld","handle":1}},
		{"chain":{"family":"inet","table":"firewalld","name":"filter_FORWARD","handle":2,"type":"filter","hook":"forward","prio":10,"policy":"drop"}},
		{"chain":{"family":"inet","table":"firewalld","name":"filter_INPUT","handle":3,"type":"filter","hook":"input","prio":10,"policy":"drop"}},
		{"chain":{"family":"inet","table":"firewalld","name":"helper","handle":4}},
		{"chain":{"family":"inet","table":"snet_egress_abcdef","name":"forward","handle":5,"type":"filter","hook":"forward","prio":-150,"policy":"accept"}},
		{"chain":{"family":"ip","table":"filter","name":"FORWARD","handle":6,"type":"filter","hook":"forward","prio":0,"policy":"drop"}}
	]}`)
	chains, err := parseNFTHostChains(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(chains) != 2 {
		t.Fatalf("chains = %+v, want firewalld forward+input only", chains)
	}
	if chains[0].Table != "firewalld" || chains[0].Hook != "forward" || chains[1].Hook != "input" {
		t.Fatalf("unexpected chains: %+v", chains)
	}
}

func TestBuildNFTHostRules(t *testing.T) {
	specs := []routeEgressHostSpec{
		{NID: "n1", WAN: "eth0", Subnet: "10.10.1.0/24", LocalIP: "10.10.1.1", DNSPort: suffixDNSInternalPort},
		{NID: "n2", WAN: "eth0", Subnet: "10.10.1.0/24", LocalIP: "10.10.1.1", DNSPort: suffixDNSInternalPort},
	}
	fwd := buildNFTHostForwardRules(specs)
	if len(fwd) != 2 {
		t.Fatalf("forward rules = %v", fwd)
	}
	if !strings.Contains(strings.Join(fwd, "\n"), `iifname "tun*" oifname "eth0" ip saddr 10.10.1.0/24 accept`) {
		t.Fatalf("forward rules missing scoped tun->wan: %v", fwd)
	}
	if !strings.Contains(strings.Join(fwd, "\n"), `iifname "eth0" oifname "tun*" ip daddr 10.10.1.0/24 ct state established,related accept`) {
		t.Fatalf("forward rules missing scoped established return: %v", fwd)
	}
	in := buildNFTHostInputRules(specs)
	if len(in) != 4 {
		t.Fatalf("input rules = %v, want 4 (53 + 15353, udp/tcp)", in)
	}
	if !strings.Contains(strings.Join(in, "\n"), `udp dport 15353 accept`) {
		t.Fatalf("input rules missing internal DNS: %v", in)
	}
}

func TestNFTChainRuleParsingAndHealth(t *testing.T) {
	out := `table inet firewalld {
  chain filter_FORWARD {
    type filter hook forward priority filter + 10; policy drop;
    iifname "tun*" oifname "eth0" accept comment "snet-route-egress:abcd1234" # handle 10
    iifname "eth0" oifname "tun*" ct state established,related accept comment "snet-route-egress:abcd1234" # handle 11
    jump filter_FORWARD_INTERNAL # handle 12
  }
}`
	lines := parseNFTChainRuleLines(out)
	if len(lines) != 3 {
		t.Fatalf("parsed %d rules: %+v", len(lines), lines)
	}
	if lines[0].Handle != 10 || lines[2].Handle != 12 {
		t.Fatalf("unexpected handles: %+v", lines)
	}
	if !nftChainRulesHealthy(lines, "snet-route-egress:abcd1234", 2) {
		t.Fatal("healthy tagged top block was not accepted")
	}
	if nftChainRulesHealthy(lines, "snet-route-egress:newtag", 2) {
		t.Fatal("stale tag must require rewrite")
	}
	// A host rule above our block means our accept does not precede it.
	withDropFirst := `iifname "eth0" jump drop # handle 1
iifname "tun*" oifname "eth0" accept comment "snet-route-egress:abcd1234" # handle 10`
	lines = parseNFTChainRuleLines(withDropFirst)
	if nftChainRulesHealthy(lines, "snet-route-egress:abcd1234", 1) {
		t.Fatal("tagged rule not at top must require rewrite")
	}
	if nftRulesHash([]string{"a"}) == nftRulesHash([]string{"b"}) {
		t.Fatal("hash collision for different rules")
	}
}
