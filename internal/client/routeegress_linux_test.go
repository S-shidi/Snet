//go:build linux && !android

package client

import (
	"strings"
	"testing"
)

func TestBuildRouteEgressTableScopedV4V6(t *testing.T) {
	got := buildRouteEgressTable(
		"snet_egress_test", "br-lan", "10.88.1.0/24", "10.88.1.2",
		[]string{"103.142.97.216/32"},
		[]string{"2606:4700:4700::1111/128"},
		"fd00:a:58:1::/64", true,
	)
	for _, want := range []string{
		`table inet snet_egress_test`,
		`oifname "br-lan"`,
		`ip saddr 10.88.1.0/24 ip daddr { 103.142.97.216 } accept`,
		`ip saddr 10.88.1.0/24 ip daddr { 103.142.97.216 } masquerade`,
		`ip6 saddr fd00:a:58:1::/64 ip6 daddr { 2606:4700:4700::1111 } accept`,
		`ip6 saddr fd00:a:58:1::/64 ip6 daddr { 2606:4700:4700::1111 } masquerade`,
		`iifname "tun*" ip saddr 10.88.1.0/24 ip daddr 10.88.1.2 udp dport 53 accept`,
		`iifname "tun*" ip saddr 10.88.1.0/24 ip daddr 10.88.1.2 tcp dport 53 accept`,
		`ct state established,related accept`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("rules missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "0.0.0.0/0") || strings.Contains(got, "::/0") {
		t.Fatalf("global egress rule leaked:\n%s", got)
	}
}

func TestBuildRouteEgressTableOmitsV6WhenUnavailable(t *testing.T) {
	got := buildRouteEgressTable("t", "eth0", "10.88.1.0/24", "10.88.1.2", []string{"1.1.1.1/32"}, []string{"2606:4700:4700::1111/128"}, "fd00:a:58:1::/64", false)
	if strings.Contains(got, "ip6 ") {
		t.Fatalf("ipv6 rules rendered without an upstream:\n%s", got)
	}
	if !strings.Contains(got, "ip daddr { 1.1.1.1 }") {
		t.Fatalf("IPv4 rule missing:\n%s", got)
	}
}

func TestVirtualIPv6SubnetMatchesServerDerivation(t *testing.T) {
	if got := virtualIPv6Subnet("10.88.1.0/24"); got != "fd00:a:58:1::/64" {
		t.Fatalf("virtualIPv6Subnet = %q", got)
	}
}
