//go:build linux && !android

package client

import (
	"strings"
	"testing"
)

func TestOpenWRTEgressForwardRules(t *testing.T) {
	got := openWRTEgressForwardRules("eth0")
	if got != "iifname \"tun*\" oifname \"eth0\" accept comment \"snet-route-egress\"\n" {
		t.Fatalf("rules = %q", got)
	}
	if got := openWRTEgressForwardRules(`eth"0`); !strings.Contains(got, `oifname "eth\"0"`) {
		t.Fatalf("wan was not quoted: %q", got)
	}
	if got := openWRTEgressForwardRules(" "); got != "" {
		t.Fatalf("empty wan returned %q", got)
	}
}

func TestHasSnetEgressTable(t *testing.T) {
	if hasSnetEgressTable("table inet fw4\ntable inet snet_egress_abcdef\n") != true {
		t.Fatal("expected snet egress table to be detected")
	}
	if hasSnetEgressTable("table inet fw4\ntable ip nat\n") {
		t.Fatal("unrelated tables must not match")
	}
	if hasSnetEgressTable("") {
		t.Fatal("empty output must not match")
	}
}
