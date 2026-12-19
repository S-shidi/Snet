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
		"fd00:a:58:1::/64", true, suffixDNSInternalPort,
	)
	for _, want := range []string{
		`table inet snet_egress_test`,
		`oifname "br-lan"`,
		`ip saddr 10.88.1.0/24 ip daddr { 103.142.97.216 } accept`,
		`ip saddr 10.88.1.0/24 ip daddr { 103.142.97.216 } masquerade`,
		`ip6 saddr fd00:a:58:1::/64 ip6 daddr { 2606:4700:4700::1111 } accept`,
		`ip6 saddr fd00:a:58:1::/64 ip6 daddr { 2606:4700:4700::1111 } masquerade`,
		`chain dstnat`,
		`type nat hook prerouting priority -150`,
		`iifname "tun*" ip saddr 10.88.1.0/24 ip daddr 10.88.1.2 udp dport 53 dnat ip to 10.88.1.2:15353`,
		`iifname "tun*" ip saddr 10.88.1.0/24 ip daddr 10.88.1.2 tcp dport 53 dnat ip to 10.88.1.2:15353`,
		`iifname "tun*" ip saddr 10.88.1.0/24 ip daddr 10.88.1.2 udp dport 15353 accept`,
		`iifname "tun*" ip saddr 10.88.1.0/24 ip daddr 10.88.1.2 tcp dport 15353 accept`,
		`ct state established,related accept`,
		`iifname "tun*" oifname "br-lan" ip saddr 10.88.1.0/24 drop`,
		`iifname "tun*" oifname "br-lan" ip6 saddr fd00:a:58:1::/64 drop`,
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
	got := buildRouteEgressTable("t", "eth0", "10.88.1.0/24", "10.88.1.2", []string{"1.1.1.1/32"}, []string{"2606:4700:4700::1111/128"}, "fd00:a:58:1::/64", false, suffixDNSPort)
	if strings.Contains(got, "ip6 daddr") || strings.Contains(got, "ip6 saddr fd00:a:58:1::/64 ip6") {
		t.Fatalf("ipv6 forwarding rules rendered without an upstream:\n%s", got)
	}
	if !strings.Contains(got, `iifname "tun*" oifname "eth0" ip6 saddr fd00:a:58:1::/64 drop`) {
		t.Fatalf("scoped IPv6 egress drop missing:\n%s", got)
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

func TestBuildRouteEgressTableDirectDNSPortHasNoRedirect(t *testing.T) {
	got := buildRouteEgressTable("t", "eth0", "10.88.1.0/24", "10.88.1.2", []string{"1.1.1.1/32"}, nil, "", false, suffixDNSPort)
	if strings.Contains(got, "chain dstnat") || strings.Contains(got, "dnat") {
		t.Fatalf("direct port 53 listener must not install redirect:\n%s", got)
	}
	for _, want := range []string{
		`udp dport 53 accept`,
		`tcp dport 53 accept`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("rules missing %q:\n%s", want, got)
		}
	}
}

func TestBuildRouteEgressTableOmitsDNSRulesWithoutListener(t *testing.T) {
	got := buildRouteEgressTable("t", "eth0", "10.88.1.0/24", "10.88.1.2", []string{"1.1.1.1/32"}, nil, "", false, 0)
	if strings.Contains(got, "dport 53") || strings.Contains(got, "dstnat") {
		t.Fatalf("DNS rules rendered without a listener:\n%s", got)
	}
}
