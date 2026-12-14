// SPDX-License-Identifier: BSD-3-Clause
package client

import (
	"strings"
	"testing"
)

func TestLANNATPFConfigScopesNATAndPassRules(t *testing.T) {
	got, err := lanNATPFConfig([]lanNATPFEntry{{
		LANInterface: "en0",
		LANSubnet:    "192.168.1.0/24",
		TUN:          "utun8",
		Route:        "10.20.0.0/24",
	}})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"nat on utun8 inet from 192.168.1.0/24 to 10.20.0.0/24 -> (utun8)",
		"pass in quick on en0 inet from 192.168.1.0/24 to 10.20.0.0/24 keep state",
		"pass out quick on utun8 inet from 192.168.1.0/24 to 10.20.0.0/24 keep state",
		"pass in quick on utun8 inet from 10.20.0.0/24 to 192.168.1.0/24 keep state",
		"pass out quick on en0 inet from 10.20.0.0/24 to 192.168.1.0/24 keep state",
	}
	for _, line := range want {
		if !strings.Contains(got, line) {
			t.Fatalf("missing %q in:\n%s", line, got)
		}
	}
}

func TestLANNATPFConfigSkipsIPv6AndDeduplicates(t *testing.T) {
	got, err := lanNATPFConfig([]lanNATPFEntry{
		{LANInterface: "en0", LANSubnet: "192.168.1.0/24", TUN: "utun8", Route: "10.20.0.0/24"},
		{LANInterface: "en0", LANSubnet: "192.168.1.0/24", TUN: "utun8", Route: "10.20.0.0/24"},
		{LANInterface: "en0", LANSubnet: "192.168.1.0/24", TUN: "utun8", Route: "fd00::/64"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(got, "nat on utun8") != 1 {
		t.Fatalf("want one deduplicated NAT rule, got:\n%s", got)
	}
	if strings.Contains(got, "fd00::/64") {
		t.Fatalf("IPv6 route leaked into PF config: %s", got)
	}
}
