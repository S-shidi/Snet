//go:build linux && !android

package client

import (
	"errors"
	"fmt"
	"net"
	"os/exec"
	"strings"
)

const (
	lanNATMarkChain = "SNET_LAN_NAT_MARK"
	lanNATFwdChain  = "SNET_LAN_NAT_FWD"
	lanNATPostChain = "SNET_LAN_NAT_POST"
	lanNATMarkValue = "0x534e0000/0xffff0000"
	lanNATMarkXMark = "0x534e0000"
	lanNATMarkMask  = "0xffff0000"
)

func lanNATSupported() bool { return true }

// setupLANNAT installs the LAN-to-Snet forwarding and NAT rules. The rules use
// a dedicated mark set on packets entering a LAN interface; this automatically
// covers every source subnet on that interface without a CIDR allow-list.
func setupLANNAT(specs []lanNATSpec, ifaces []string) error {
	if len(specs) == 0 || len(ifaces) == 0 {
		_ = teardownLANNAT()
		if len(specs) == 0 {
			return errors.New("当前网络没有已生效的委派路由")
		}
		return errors.New("未检测到可用的本地 LAN 接口")
	}
	if err := ensureIPForwarding(); err != nil {
		return fmt.Errorf("开启 IP 转发失败: %w", err)
	}
	if err := iptablesEnsureChain("mangle", lanNATMarkChain); err != nil {
		return fmt.Errorf("创建 LAN NAT 标记链失败: %w", err)
	}
	if err := iptablesEnsureChain("filter", lanNATFwdChain); err != nil {
		return fmt.Errorf("创建 LAN NAT 转发链失败: %w", err)
	}
	if err := iptablesEnsureChain("nat", lanNATPostChain); err != nil {
		return fmt.Errorf("创建 LAN NAT 地址转换链失败: %w", err)
	}
	for _, tableChain := range [][2]string{{"mangle", lanNATMarkChain}, {"filter", lanNATFwdChain}, {"nat", lanNATPostChain}} {
		if err := iptablesFlush(tableChain[0], tableChain[1]); err != nil {
			return fmt.Errorf("清空 LAN NAT 链失败: %w", err)
		}
	}

	for _, iface := range ifaces {
		if err := iptablesAdd("mangle", lanNATMarkChain, []string{
			"-i", iface, "-j", "MARK", "--set-xmark", lanNATMarkXMark + "/" + lanNATMarkMask,
		}); err != nil {
			return fmt.Errorf("标记 LAN 接口 %s 失败: %w", iface, err)
		}
	}

	for _, spec := range specs {
		tun := strings.TrimSpace(spec.TUN)
		if tun == "" {
			return fmt.Errorf("网络 %s 的 TUN 接口为空", spec.NetworkID)
		}
		for _, route := range spec.Routes {
			if _, _, err := net.ParseCIDR(route); err != nil {
				return fmt.Errorf("路由 %s 无效: %w", route, err)
			}
			for _, iface := range ifaces {
				if err := iptablesAdd("filter", lanNATFwdChain, []string{
					"-i", iface, "-o", tun, "-d", route, "-j", "ACCEPT",
				}); err != nil {
					return fmt.Errorf("放行 LAN -> %s 失败: %w", route, err)
				}
				if err := iptablesAdd("filter", lanNATFwdChain, []string{
					"-i", tun, "-o", iface, "-m", "conntrack", "--ctstate", "ESTABLISHED,RELATED", "-j", "ACCEPT",
				}); err != nil {
					return fmt.Errorf("放行 %s 回程失败: %w", route, err)
				}
			}
			if err := iptablesAdd("nat", lanNATPostChain, []string{
				"-m", "mark", "--mark", lanNATMarkValue, "-o", tun, "-d", route, "-j", "MASQUERADE",
			}); err != nil {
				return fmt.Errorf("NAT %s 失败: %w", route, err)
			}
		}
	}

	if err := iptablesEnsureJump("mangle", "PREROUTING", lanNATMarkChain); err != nil {
		return fmt.Errorf("挂载 LAN NAT 标记链失败: %w", err)
	}
	if err := iptablesEnsureJump("filter", "FORWARD", lanNATFwdChain); err != nil {
		return fmt.Errorf("挂载 LAN NAT 转发链失败: %w", err)
	}
	if err := iptablesEnsureJump("nat", "POSTROUTING", lanNATPostChain); err != nil {
		return fmt.Errorf("挂载 LAN NAT 地址转换链失败: %w", err)
	}
	if err := ensureOpenWRTFirewall(ifaces); err != nil {
		_ = teardownLANNAT()
		return fmt.Errorf("配置 OpenWrt fw4 转发失败: %w", err)
	}
	return nil
}

func teardownLANNAT() error {
	_ = iptablesRemoveJump("mangle", "PREROUTING", lanNATMarkChain)
	_ = iptablesRemoveJump("filter", "FORWARD", lanNATFwdChain)
	_ = iptablesRemoveJump("nat", "POSTROUTING", lanNATPostChain)
	_ = iptablesFlush("mangle", lanNATMarkChain)
	_ = iptablesFlush("filter", lanNATFwdChain)
	_ = iptablesFlush("nat", lanNATPostChain)
	_ = iptablesDeleteChain("mangle", lanNATMarkChain)
	_ = iptablesDeleteChain("filter", lanNATFwdChain)
	_ = iptablesDeleteChain("nat", lanNATPostChain)
	_ = teardownOpenWRTFirewall()
	return nil
}

func iptablesEnsureChain(table, chain string) error {
	bin := iptablesBin()
	if bin == "" {
		return errors.New("未找到可用的 iptables")
	}
	if err := exec.Command(bin, "-t", table, "-S", chain).Run(); err == nil {
		return nil
	}
	out, err := exec.Command(bin, "-t", table, "-N", chain).CombinedOutput()
	if err != nil {
		return fmt.Errorf("iptables -N %s: %w (%s)", chain, err, strings.TrimSpace(string(out)))
	}
	return nil
}

func iptablesFlush(table, chain string) error {
	bin := iptablesBin()
	if bin == "" {
		return errors.New("未找到可用的 iptables")
	}
	out, err := exec.Command(bin, "-t", table, "-F", chain).CombinedOutput()
	if err != nil {
		return fmt.Errorf("iptables -F %s: %w (%s)", chain, err, strings.TrimSpace(string(out)))
	}
	return nil
}

func iptablesDeleteChain(table, chain string) error {
	bin := iptablesBin()
	if bin == "" {
		return errors.New("未找到可用的 iptables")
	}
	_ = exec.Command(bin, "-t", table, "-X", chain).Run()
	return nil
}

func iptablesEnsureJump(table, parent, chain string) error {
	bin := iptablesBin()
	if bin == "" {
		return errors.New("未找到可用的 iptables")
	}
	if err := exec.Command(bin, "-t", table, "-C", parent, "-j", chain).Run(); err == nil {
		return nil
	}
	out, err := exec.Command(bin, "-t", table, "-I", parent, "1", "-j", chain).CombinedOutput()
	if err != nil {
		return fmt.Errorf("iptables -I %s -j %s: %w (%s)", parent, chain, err, strings.TrimSpace(string(out)))
	}
	return nil
}

func iptablesRemoveJump(table, parent, chain string) error {
	bin := iptablesBin()
	if bin == "" {
		return errors.New("未找到可用的 iptables")
	}
	_ = exec.Command(bin, "-t", table, "-D", parent, "-j", chain).Run()
	return nil
}
