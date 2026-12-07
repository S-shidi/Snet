//go:build windows

package client

import (
	"fmt"
	"strings"
	"sync"
)

// tunDeviceName returns a stable, per-network wintun adapter name. Keeping the
// name deterministic lets a daemon reuse an adapter left behind by a crash,
// while the network ID keeps independent networks on separate adapters and
// therefore on separate WireGuard devices and routes. A normal Close removes
// the adapter created by tun.CreateTUN.
func tunDeviceName(networkID string) string {
	id := strings.ToLower(strings.TrimSpace(networkID))
	var b strings.Builder
	for _, r := range id {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	id = b.String()
	if id == "" {
		id = "default"
	}
	if len(id) > 48 {
		id = id[:48]
	}
	return "snet-" + id
}

// configureInterface assigns the private /32 address and brings the adapter up.
// MTU is applied by wireguard-go when the wintun adapter is created; netsh only
// needs to manage the address here.
func configureInterface(iface, ip string, mtu int) error {
	// Delete-then-set keeps this idempotent across daemon restarts, since the
	// adapter (and its addresses) survives between runs.
	_ = runCmd("netsh", "interface", "ipv4", "delete", "address", "name="+iface, "addr="+ip)
	if err := runCmd("netsh", "interface", "ipv4", "set", "address", "name="+iface, "static", ip, "255.255.255.255"); err != nil {
		return fmt.Errorf("netsh set address: %w", err)
	}
	return nil
}

// addHostRoute installs a /32 on-link route to a peer through the wintun
// adapter. Delete-then-add keeps it idempotent when the adapter already
// carries routes from a previous daemon run.
func addHostRoute(iface, ip string) error {
	_ = runCmd("netsh", "interface", "ipv4", "delete", "route", ip+"/32", "interface="+iface)
	if err := runCmd("netsh", "interface", "ipv4", "add", "route", ip+"/32", "interface="+iface); err != nil {
		return fmt.Errorf("netsh add route: %w", err)
	}
	return nil
}

// removeHostRoute removes a /32 host route.
func removeHostRoute(iface, ip string) error {
	return runCmd("netsh", "interface", "ipv4", "delete", "route", ip+"/32", "interface="+iface)
}

// addSubnetRoute installs a subnet route through the wintun adapter.
func addSubnetRoute(iface, cidr string) error {
	_ = runCmd("netsh", "interface", "ipv4", "delete", "route", cidr, "interface="+iface)
	if err := runCmd("netsh", "interface", "ipv4", "add", "route", cidr, "interface="+iface); err != nil {
		return fmt.Errorf("netsh add route: %w", err)
	}
	return nil
}

// removeSubnetRoute removes a subnet route.
func removeSubnetRoute(iface, cidr string) error {
	return runCmd("netsh", "interface", "ipv4", "delete", "route", cidr, "interface="+iface)
}

// A forced CIDR that contains the physical default gateway also captures DNS
// and the default route. Pin the gateway with a more-specific host route on
// its physical adapter so the override does not disconnect the machine.
var (
	windowsForcedMu   sync.Mutex
	windowsForcedPins = map[string]string{} // iface|cidr -> adapter|gateway
	windowsPinRefs    = map[string]int{}    // adapter|gateway -> forced CIDRs
)

func windowsPinGateway(iface, cidr string) (string, error) {
	gw, dev, ok := forcedGatewayFor(cidr)
	if !ok || dev == iface {
		return "", nil
	}
	pinKey := dev + "|" + gw
	windowsForcedMu.Lock()
	defer windowsForcedMu.Unlock()
	if windowsPinRefs[pinKey] == 0 {
		_ = runCmd("netsh", "interface", "ipv4", "delete", "route", gw+"/32", "interface="+dev)
		if err := runCmd("netsh", "interface", "ipv4", "add", "route", gw+"/32", "interface="+dev, "metric=1", "store=active"); err != nil {
			return "", fmt.Errorf("保留默认网关 %s 路由失败: %w", gw, err)
		}
	}
	windowsPinRefs[pinKey]++
	return pinKey, nil
}

func windowsUnpinGateway(pinKey string) {
	if pinKey == "" {
		return
	}
	parts := strings.SplitN(pinKey, "|", 2)
	if len(parts) != 2 {
		return
	}
	windowsForcedMu.Lock()
	defer windowsForcedMu.Unlock()
	if windowsPinRefs[pinKey] > 1 {
		windowsPinRefs[pinKey]--
		return
	}
	delete(windowsPinRefs, pinKey)
	_ = runCmd("netsh", "interface", "ipv4", "delete", "route", parts[1]+"/32", "interface="+parts[0])
}

// addForcedRoute installs a low-metric route so it wins over the existing
// on-link LAN route. Deleting it on disable lets Windows fall back to the
// original connected route.
func addForcedRoute(iface, cidr string) error {
	pinKey, err := windowsPinGateway(iface, cidr)
	if err != nil {
		return err
	}
	_ = runCmd("netsh", "interface", "ipv4", "delete", "route", cidr, "interface="+iface)
	if err := runCmd("netsh", "interface", "ipv4", "add", "route", cidr, "interface="+iface, "metric=1", "store=active"); err != nil {
		windowsUnpinGateway(pinKey)
		return fmt.Errorf("netsh add forced route: %w", err)
	}
	windowsForcedMu.Lock()
	windowsForcedPins[forcedRouteKey(iface, cidr)] = pinKey
	windowsForcedMu.Unlock()
	return nil
}

// removeForcedRoute removes the override route.
func removeForcedRoute(iface, cidr string) error {
	err := runCmd("netsh", "interface", "ipv4", "delete", "route", cidr, "interface="+iface)
	windowsForcedMu.Lock()
	pinKey := windowsForcedPins[forcedRouteKey(iface, cidr)]
	delete(windowsForcedPins, forcedRouteKey(iface, cidr))
	windowsForcedMu.Unlock()
	windowsUnpinGateway(pinKey)
	return err
}

// enableIPForwarding enables IP forwarding on Windows (requires admin).
func enableIPForwarding() error {
	return runCmd("reg", "add",
		`HKLM\SYSTEM\CurrentControlSet\Services\Tcpip\Parameters`,
		"/v", "IPEnableRouter", "/t", "REG_DWORD", "/d", "1", "/f")
}
