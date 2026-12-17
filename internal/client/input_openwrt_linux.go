//go:build linux && !android

package client

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
)

const openWRTInputFirewallPath = "/usr/share/nftables.d/chain-pre/input/10-snet-input.nft"

// openWRTInputReloadPending ensures a failed fw4 reload is retried even when
// the include file content has not changed since the previous attempt.
var openWRTInputReloadPending bool

func applyOpenWRTInputRules(entries []openWRTInputRule) error {
	if !isOpenWRTFirmware() {
		return nil
	}
	want := openWRTInputRules(entries)
	old, readErr := os.ReadFile(openWRTInputFirewallPath)
	changed := false
	if want == "" {
		if readErr == nil {
			if err := os.Remove(openWRTInputFirewallPath); err != nil && !os.IsNotExist(err) {
				return fmt.Errorf("删除 fw4 输入 include 失败: %w", err)
			}
			changed = true
		} else if !os.IsNotExist(readErr) {
			return fmt.Errorf("读取 fw4 输入 include 失败: %w", readErr)
		}
	} else if readErr != nil || string(old) != want {
		dir := filepath.Dir(openWRTInputFirewallPath)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("创建 fw4 输入 include 目录失败: %w", err)
		}
		tmp := openWRTInputFirewallPath + ".tmp"
		if err := os.WriteFile(tmp, []byte(want), 0o644); err != nil {
			return fmt.Errorf("写入 fw4 输入 include 失败: %w", err)
		}
		if err := os.Rename(tmp, openWRTInputFirewallPath); err != nil {
			_ = os.Remove(tmp)
			return fmt.Errorf("替换 fw4 输入 include 失败: %w", err)
		}
		changed = true
	}
	if !changed && !openWRTInputReloadPending {
		return nil
	}
	if err := fw4Reload(); err != nil {
		openWRTInputReloadPending = true
		return err
	}
	openWRTInputReloadPending = false
	if want == "" {
		log.Printf("OpenWrt input firewall: cleared Snet input rules")
	} else {
		log.Printf("OpenWrt input firewall: enabled Snet input rules for %d network(s)", len(entries))
	}
	return nil
}
