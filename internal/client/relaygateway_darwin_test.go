//go:build darwin

package client

import (
	"strings"
	"testing"
)

func TestPFGatewayRules(t *testing.T) {
	rules := pfGatewayRules("en0", []string{"10.88.1.0/24", "192.168.50.0/24"})
	for _, want := range []string{
		"pass in quick inet from 10.88.1.0/24 to any keep state",
		"pass out quick inet from 10.88.1.0/24 to any keep state",
		"pass in quick inet from any to 10.88.1.0/24 keep state",
		"pass out quick inet from any to 192.168.50.0/24 keep state",
		"nat on en0 inet from 10.88.1.0/24 to any -> (en0)",
		"nat on en0 inet from 192.168.50.0/24 to any -> (en0)",
	} {
		if !strings.Contains(rules, want) {
			t.Fatalf("rules missing %q:\n%s", want, rules)
		}
	}
	if strings.Contains(rules, "from any to 10.88.1.0/24 ->") || strings.Contains(rules, "from any to 192.168.50.0/24 ->") {
		t.Fatalf("PF NAT must translate Snet source traffic, got:\n%s", rules)
	}
	if strings.Index(rules, "nat on") > strings.Index(rules, "pass in") {
		t.Fatalf("PF translation rules must come before filter rules:\n%s", rules)
	}
}

func TestPFGatewayRulesMultipleInterfaces(t *testing.T) {
	rules := pfGatewayRulesForInterfaces([]string{"en0", "en5", "en0"}, []string{"10.18.18.0/24"})
	for _, want := range []string{
		"nat on en0 inet from 10.18.18.0/24 to any -> (en0)",
		"nat on en5 inet from 10.18.18.0/24 to any -> (en5)",
	} {
		if !strings.Contains(rules, want) {
			t.Fatalf("rules missing %q:\n%s", want, rules)
		}
	}
	if strings.Count(rules, "nat on en0") != 1 {
		t.Fatalf("duplicate interface rule generated:\n%s", rules)
	}
}

func TestRelayPFEgressInterfacesUsesDelegatedRouteInterface(t *testing.T) {
	orig := darwinRouteInterfaceLookup
	defer func() { darwinRouteInterfaceLookup = orig }()
	darwinRouteInterfaceLookup = func(target string) string {
		switch target {
		case "default":
			return "en0"
		case "10.111.111.0":
			return "en5"
		case "10.88.1.0":
			return "utun4"
		}
		return ""
	}
	plan := relayGatewayPlan{
		Subnets:          []string{"10.18.18.0/24"},
		Destinations:     []string{"10.111.111.0/24", "10.88.1.0/24"},
		TunnelInterfaces: []string{"utun4"},
	}
	got := relayPFEgressInterfaces(plan, "en0")
	if len(got) != 2 || got[0] != "en0" || got[1] != "en5" {
		t.Fatalf("egress interfaces = %v, want [en0 en5] (utun4 excluded)", got)
	}
}
