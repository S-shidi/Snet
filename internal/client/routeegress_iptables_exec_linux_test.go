//go:build linux && !android

package client

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestApplyIPTablesEgressNetworkIssuesScopedCommands(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "iptables.log")
	bin := filepath.Join(dir, "fake-iptables")
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> \"$FAKE_LOG\"\nexit 0\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_LOG", logPath)
	backend := iptablesEgressBackend{Name: "legacy", V4: bin, V6: bin}
	spec := routeEgressHostSpec{
		NID: "N1", Engine: "iptables", Subnet: "10.10.1.0/24", LocalIP: "10.10.1.1",
		DNSPort: suffixDNSInternalPort, WAN: "eth0",
		IPv4: []string{"1.1.1.1/32"}, IPv6: []string{"2606:4700:4700::1111/128"},
		IPv6Enabled: true, V6Subnet: "fd00:a:a:1::/64",
	}
	v6, err := applyIPTablesEgressNetwork(spec, backend, true)
	if err != nil {
		t.Fatal(err)
	}
	if !v6 {
		t.Fatal("expected IPv6 to be applied")
	}
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	got := string(data)
	for _, want := range []string{
		"-t filter -A SNETE_",
		"-o eth0 -s 10.10.1.0/24 -d 1.1.1.1/32 -j ACCEPT",
		"-t nat -A SNETE_",
		"-o eth0 -s 10.10.1.0/24 -d 1.1.1.1/32 -j MASQUERADE",
		"-p udp --dport 53 -j DNAT --to-destination 10.10.1.1:15353",
		"-i tun+ -o eth0 -s 10.10.1.0/24 -j DROP",
		"-t filter -I FORWARD 1 -j SNETE_",
		"-t nat -I PREROUTING 1 -j SNETE_",
		"-t nat -I POSTROUTING 1 -j SNETE_",
		"-t filter -I INPUT 1 -j SNETE_",
		"-o eth0 -s fd00:a:a:1::/64 -d 2606:4700:4700::1111/128 -j MASQUERADE",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("command log missing %q:\n%s", want, got)
		}
	}
}
