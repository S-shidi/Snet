package client

import (
	"strings"
	"testing"
)

func TestOpenWRTInputRulesScoped(t *testing.T) {
	rules := openWRTInputRules([]openWRTInputRule{
		{Subnet: "10.10.2.0/24", IP: "10.10.2.3"},
		{Subnet: "10.10.2.0/24", IP: "10.10.2.3"},
		{Subnet: "10.88.0.0/24", IP: "10.10.2.3"},
		{Subnet: "10.10.2.0/24", IP: "not-an-ip"},
		{Subnet: "10.10.2.0/24", IP: "10.10.2.4"},
	})
	for _, want := range []string{
		`iifname "tun*" ip saddr 10.10.2.0/24 ip daddr 10.10.2.3 tcp dport { 22, 80, 443 } accept`,
		`iifname "tun*" ip saddr 10.10.2.0/24 ip daddr 10.10.2.3 udp dport 53 accept`,
		`iifname "tun*" ip saddr 10.10.2.0/24 ip daddr 10.10.2.3 tcp dport 53 accept`,
		`iifname "tun*" ip saddr 10.10.2.0/24 ip daddr 10.10.2.3 udp dport 15353 accept comment "snet-input-dns-internal"`,
		`iifname "tun*" ip saddr 10.10.2.0/24 ip daddr 10.10.2.3 tcp dport 15353 accept comment "snet-input-dns-internal"`,
		`iifname "tun*" ip saddr 10.10.2.0/24 ip daddr 10.10.2.3 udp dport 19433 accept`,
		`iifname "tun*" ip saddr 10.10.2.0/24 ip daddr 10.10.2.3 icmp type echo-request accept`,
		`iifname "tun*" ip saddr 10.10.2.0/24 ip daddr 10.10.2.4 tcp dport { 22, 80, 443 } accept`,
	} {
		if !strings.Contains(rules, want) {
			t.Fatalf("rules missing %q:\n%s", want, rules)
		}
	}
	if strings.Contains(rules, "10.88.0.0/24") {
		t.Fatalf("rule allowed a subnet that does not contain the destination IP:\n%s", rules)
	}
	if strings.Count(rules, "ip daddr 10.10.2.3 tcp dport { 22, 80, 443 }") != 1 {
		t.Fatalf("duplicate network entry was not deduplicated:\n%s", rules)
	}
	if strings.Contains(rules, "not-an-ip") {
		t.Fatalf("invalid entry leaked into rules:\n%s", rules)
	}
}

func TestOpenWRTInputRulesEmpty(t *testing.T) {
	if got := openWRTInputRules(nil); got != "" {
		t.Fatalf("empty entries returned %q", got)
	}
}
