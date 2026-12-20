//go:build linux && !android

package client

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReconcileNFTHostFirewallInjectsIntoHostChains(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "nft.log")
	script := `#!/bin/sh
printf 'ARGS:%s\n' "$*" >> "$FAKE_NFT_LOG"
if [ "$1" = "-j" ]; then
  cat <<'JSON'
{"nftables":[
 {"table":{"family":"inet","name":"firewalld","handle":1}},
 {"chain":{"family":"inet","table":"firewalld","name":"filter_FORWARD","handle":2,"type":"filter","hook":"forward","prio":10,"policy":"drop"}},
 {"chain":{"family":"inet","table":"firewalld","name":"filter_INPUT","handle":3,"type":"filter","hook":"input","prio":10,"policy":"drop"}}
]}
JSON
  exit 0
fi
if [ "$1" = "-a" ]; then
  printf 'table inet firewalld {\n  chain %s {\n    type filter hook forward priority filter + 10; policy drop;\n  }\n}\n' "$6"
  exit 0
fi
if [ "$1" = "-f" ]; then
  printf 'SCRIPT:' >> "$FAKE_NFT_LOG"
  cat >> "$FAKE_NFT_LOG"
  exit 0
fi
exit 0
`
	nftPath := filepath.Join(dir, "nft")
	if err := os.WriteFile(nftPath, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	t.Setenv("FAKE_NFT_LOG", logPath)
	specs := []routeEgressHostSpec{
		{NID: "n1", Engine: "nft", Subnet: "10.10.1.0/24", LocalIP: "10.10.1.1", DNSPort: suffixDNSInternalPort, WAN: "eth0"},
	}
	if err := reconcileNFTHostFirewall(specs); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	got := string(data)
	for _, want := range []string{
		`insert rule inet firewalld filter_FORWARD iifname "tun*" oifname "eth0" ip saddr 10.10.1.0/24 accept comment "snet-route-egress:`,
		`insert rule inet firewalld filter_FORWARD iifname "eth0" oifname "tun*" ip daddr 10.10.1.0/24 ct state established,related accept comment "snet-route-egress:`,
		`insert rule inet firewalld filter_INPUT iifname "tun*" ip saddr 10.10.1.0/24 ip daddr 10.10.1.1 udp dport 15353 accept comment "snet-route-egress:`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("nft log missing %q:\n%s", want, got)
		}
	}
}
