// SPDX-License-Identifier: BSD-3-Clause
//go:build darwin

package client

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os/exec"
	"strings"
	"time"
)

// lanNATPFAnchor is private to LAN NAT. The relay gateway uses
// com.apple/snet, so the two features can be toggled independently.
const lanNATPFAnchor = "com.apple/snet-lan"

func lanNATSupported() bool { return true }

type lanNATInterfaceSubnet struct {
	Iface  string
	Subnet string
}

func lanNATInterfaceSubnets(ifaces []string) []lanNATInterfaceSubnet {
	seen := make(map[string]struct{})
	var out []lanNATInterfaceSubnet
	for _, name := range ifaces {
		iface, err := net.InterfaceByName(name)
		if err != nil {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			ipNet, ok := addr.(*net.IPNet)
			if !ok || ipNet.IP.To4() == nil || !lanNATSourceIP(ipNet.IP) {
				continue
			}
			network := ipNet.IP.Mask(ipNet.Mask)
			cidr := (&net.IPNet{IP: network, Mask: ipNet.Mask}).String()
			key := name + "|" + cidr
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			out = append(out, lanNATInterfaceSubnet{Iface: name, Subnet: cidr})
		}
	}
	return out
}

// setupLANNAT installs the LAN-to-Snet PF anchor. It intentionally scopes NAT
// to the detected LAN subnets and active delegated routes; it does not replace
// the system's PF rules.
func setupLANNAT(specs []lanNATSpec, ifaces []string) error {
	if len(specs) == 0 {
		_ = teardownLANNAT()
		return errors.New("当前网络没有已生效的委派路由")
	}
	if len(ifaces) == 0 {
		_ = teardownLANNAT()
		return errors.New("未检测到可用的本地 LAN 接口")
	}
	lanSubnets := lanNATInterfaceSubnets(ifaces)
	if len(lanSubnets) == 0 {
		_ = teardownLANNAT()
		return errors.New("未检测到可用的本地 LAN 子网")
	}
	entries := make([]lanNATPFEntry, 0, len(specs)*len(lanSubnets))
	for _, spec := range specs {
		tun := strings.TrimSpace(spec.TUN)
		if tun == "" {
			return fmt.Errorf("网络 %s 的 TUN 接口为空", spec.NetworkID)
		}
		for _, route := range spec.Routes {
			route = strings.TrimSpace(route)
			if route == "" {
				continue
			}
			for _, lan := range lanSubnets {
				entries = append(entries, lanNATPFEntry{
					LANInterface: lan.Iface,
					LANSubnet:    lan.Subnet,
					TUN:          tun,
					Route:        route,
				})
			}
		}
	}
	rules, err := lanNATPFConfig(entries)
	if err != nil {
		return err
	}
	if rules == "" {
		_ = teardownLANNAT()
		return errors.New("没有可用的 IPv4 LAN NAT 规则")
	}
	if err := ensureIPForwardingDarwin(); err != nil {
		return err
	}
	if err := ensurePFEnabled(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/sbin/pfctl", "-a", lanNATPFAnchor, "-f", "-")
	cmd.Stdin = strings.NewReader(rules)
	if out, err := cmd.CombinedOutput(); err != nil {
		_ = teardownLANNAT()
		return fmt.Errorf("加载 LAN NAT PF 规则失败: %w (%s)", err, cleanPFOutput(string(out)))
	}
	return nil
}

func teardownLANNAT() error {
	// Flush only our private anchor. Never disable PF or touch user rules.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = exec.CommandContext(ctx, "/sbin/pfctl", "-a", lanNATPFAnchor, "-F", "rules").Run()
	return nil
}
