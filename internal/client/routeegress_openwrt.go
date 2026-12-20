//go:build linux && !android

package client

import (
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const openWRTEgressForwardPath = "/usr/share/nftables.d/chain-pre/forward/20-snet-route-egress.nft"

var openWRTEgressReloadPending bool

// openWRTEgressForwardRules allows route-egress traffic into the fw4 forward
// chain. The Snet egress table remains the authority for which destinations
// are allowed and drops any other tun->WAN packet from this network.
func openWRTEgressForwardRules(wan string) string {
	wan = strings.TrimSpace(wan)
	if wan == "" {
		return ""
	}
	return fmt.Sprintf("iifname \"tun*\" oifname %s accept comment \"snet-route-egress\"\n", nftQuoted(wan))
}

func hasSnetEgressTable(nftTables string) bool {
	for _, line := range strings.Split(nftTables, "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 3 && fields[0] == "table" && fields[1] == "inet" && strings.HasPrefix(fields[2], "snet_egress_") {
			return true
		}
	}
	return false
}

func routeEgressTablesPresent() bool {
	out, err := exec.Command("nft", "list", "tables").CombinedOutput()
	if err != nil {
		// Do not remove the forward include when the table list cannot be read.
		return true
	}
	return hasSnetEgressTable(string(out))
}

// reconcileOpenWRTRouteEgressFirewall installs or removes the persistent fw4
// forward include. fw4 automatically sources chain-pre/forward/*.nft, so no
// UCI section or reload of unrelated firewall state is required beyond fw4
// reload. The include is present only while at least one Snet egress table
// exists.
func reconcileOpenWRTRouteEgressFirewall() error {
	if !isOpenWRTFirmware() {
		return nil
	}
	// OpenWrt fw3/iptables-only images use the iptables egress backend and have
	// no fw4 include to maintain.
	if !nftEgressUsable() {
		return nil
	}
	want := ""
	wan := ""
	if routeEgressTablesPresent() {
		if dev, ok := defaultRouteDev("ipv4"); ok {
			wan = strings.TrimSpace(dev)
			want = openWRTEgressForwardRules(wan)
		}
	}
	old, readErr := os.ReadFile(openWRTEgressForwardPath)
	changed := false
	if want == "" {
		if readErr == nil {
			if err := os.Remove(openWRTEgressForwardPath); err != nil && !os.IsNotExist(err) {
				return fmt.Errorf("删除 fw4 出口转发 include 失败: %w", err)
			}
			changed = true
		} else if !os.IsNotExist(readErr) {
			return fmt.Errorf("读取 fw4 出口转发 include 失败: %w", readErr)
		}
	} else if readErr != nil || string(old) != want {
		dir := filepath.Dir(openWRTEgressForwardPath)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("创建 fw4 出口转发 include 目录失败: %w", err)
		}
		tmp := openWRTEgressForwardPath + ".tmp"
		if err := os.WriteFile(tmp, []byte(want), 0o644); err != nil {
			return fmt.Errorf("写入 fw4 出口转发 include 失败: %w", err)
		}
		if err := os.Rename(tmp, openWRTEgressForwardPath); err != nil {
			_ = os.Remove(tmp)
			return fmt.Errorf("替换 fw4 出口转发 include 失败: %w", err)
		}
		changed = true
	}
	if !changed && !openWRTEgressReloadPending {
		return nil
	}
	if err := fw4Reload(); err != nil {
		openWRTEgressReloadPending = true
		return err
	}
	openWRTEgressReloadPending = false
	if want == "" {
		log.Printf("OpenWrt route egress forward firewall: cleared")
	} else {
		log.Printf("OpenWrt route egress forward firewall: enabled (tun* -> %s)", wan)
	}
	return nil
}
