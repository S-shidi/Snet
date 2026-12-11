//go:build linux && !android

package client

import (
	"strings"
	"testing"
)

func TestOpenWRTFirewallRules(t *testing.T) {
	rules := openWRTFirewallRules([]string{"br-lan", "eth0"})
	for _, want := range []string{
		`iifname { "br-lan", "eth0" } oifname "tun*" accept`,
		`iifname "tun*" oifname { "br-lan", "eth0" } ct state established,related accept`,
	} {
		if !strings.Contains(rules, want) {
			t.Fatalf("rules missing %q:\n%s", want, rules)
		}
	}
}

func TestOpenWRTFirewallRulesRejectsUnsafeNames(t *testing.T) {
	rules := openWRTFirewallRules([]string{`br-lan" accept; drop table`, ""})
	if strings.Contains(rules, "drop table") || strings.Contains(rules, `br-lan"`) {
		t.Fatalf("unsafe interface name leaked into rules:\n%s", rules)
	}
}
