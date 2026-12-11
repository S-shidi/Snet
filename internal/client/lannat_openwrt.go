//go:build linux && !android

package client

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const (
	openWRTLANFirewallPath = "/etc/nftables.d/90-snet-lan-nat.nft"
	openWRTUCIInclude      = "snet_lan_nat"
)

// openWRTFWReloadPending makes a failed fw4 reload retry on the next apply.
var openWRTFWReloadPending bool

// ensureOpenWRTFirewall keeps fw4 from dropping the forwarded LAN traffic.
// The iptables rules still restrict destinations to active delegated routes;
// this include only opens the forward chain for the Snet TUN interfaces.
func ensureOpenWRTFirewall(ifaces []string) error {
	if !isOpenWRTFirmware() {
		return nil
	}
	if len(ifaces) == 0 {
		return errors.New("未检测到本地 LAN 接口")
	}
	rules := openWRTFirewallRules(ifaces)
	changed := false
	if old, err := os.ReadFile(openWRTLANFirewallPath); err != nil || string(old) != rules {
		if err := os.MkdirAll(filepath.Dir(openWRTLANFirewallPath), 0o755); err != nil {
			return fmt.Errorf("创建 nftables.d 失败: %w", err)
		}
		if err := os.WriteFile(openWRTLANFirewallPath, []byte(rules), 0o644); err != nil {
			return fmt.Errorf("写入 fw4 include 失败: %w", err)
		}
		changed = true
	}
	uciChanged, err := uciSetInclude()
	if err != nil {
		return err
	}
	if changed || uciChanged || openWRTFWReloadPending {
		if err := fw4Reload(); err != nil {
			openWRTFWReloadPending = true
			return err
		}
		openWRTFWReloadPending = false
	}
	return nil
}

func teardownOpenWRTFirewall() error {
	if !isOpenWRTFirmware() {
		return nil
	}
	changed := false
	if err := os.Remove(openWRTLANFirewallPath); err == nil {
		changed = true
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("删除 fw4 include 失败: %w", err)
	}
	uciChanged, err := uciDeleteInclude()
	if err != nil {
		return err
	}
	if changed || uciChanged || openWRTFWReloadPending {
		if err := fw4Reload(); err != nil {
			openWRTFWReloadPending = true
			return err
		}
		openWRTFWReloadPending = false
	}
	return nil
}

func openWRTFirewallRules(ifaces []string) string {
	quoted := make([]string, 0, len(ifaces))
	for _, iface := range ifaces {
		name := strings.TrimSpace(iface)
		if name == "" || strings.ContainsAny(name, "\"\\\n") {
			continue
		}
		quoted = append(quoted, fmt.Sprintf("%q", name))
	}
	if len(quoted) == 0 {
		return ""
	}
	list := strings.Join(quoted, ", ")
	return fmt.Sprintf("iifname { %s } oifname \"tun*\" accept\niifname \"tun*\" oifname { %s } ct state established,related accept\n", list, list)
}

func uciSetInclude() (bool, error) {
	values := [][2]string{
		{"firewall." + openWRTUCIInclude, "include"},
		{"firewall." + openWRTUCIInclude + ".type", "nftables"},
		{"firewall." + openWRTUCIInclude + ".path", openWRTLANFirewallPath},
		{"firewall." + openWRTUCIInclude + ".position", "chain-pre"},
		{"firewall." + openWRTUCIInclude + ".chain", "forward"},
		{"firewall." + openWRTUCIInclude + ".enabled", "1"},
	}
	changed := false
	for _, kv := range values {
		current, _ := exec.Command("uci", "-q", "get", kv[0]).Output()
		if strings.TrimSpace(string(current)) != kv[1] {
			if out, err := exec.Command("uci", "set", kv[0]+"="+kv[1]).CombinedOutput(); err != nil {
				return false, fmt.Errorf("uci set %s: %w (%s)", kv[0], err, strings.TrimSpace(string(out)))
			}
			changed = true
		}
	}
	if !changed {
		return false, nil
	}
	if out, err := exec.Command("uci", "commit", "firewall").CombinedOutput(); err != nil {
		return false, fmt.Errorf("uci commit firewall: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return true, nil
}

func uciDeleteInclude() (bool, error) {
	if err := exec.Command("uci", "-q", "get", "firewall."+openWRTUCIInclude).Run(); err != nil {
		return false, nil
	}
	if out, err := exec.Command("uci", "delete", "firewall."+openWRTUCIInclude).CombinedOutput(); err != nil {
		return false, fmt.Errorf("uci delete firewall.%s: %w (%s)", openWRTUCIInclude, err, strings.TrimSpace(string(out)))
	}
	if out, err := exec.Command("uci", "commit", "firewall").CombinedOutput(); err != nil {
		return false, fmt.Errorf("uci commit firewall: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return true, nil
}

func fw4Reload() error {
	for _, bin := range []string{"fw4", "/sbin/fw4"} {
		cmd := exec.Command(bin, "reload")
		out, err := cmd.CombinedOutput()
		if err == nil {
			return nil
		}
		if errors.Is(err, exec.ErrNotFound) {
			continue
		}
		return fmt.Errorf("fw4 reload 失败: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return errors.New("未找到 fw4")
}
