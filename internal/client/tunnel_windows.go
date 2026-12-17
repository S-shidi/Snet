//go:build windows

package client

import (
	"fmt"
	"strings"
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

// configureInterfaceIPv6 assigns the virtual IPv6 /128 to the wintun adapter.
func configureInterfaceIPv6(iface, ipv6 string) error {
	_ = runCmd("netsh", "interface", "ipv6", "delete", "address", "name="+iface, "address="+ipv6)
	if err := runCmd("netsh", "interface", "ipv6", "add", "address", "name="+iface, "address="+ipv6+"/128"); err != nil {
		return fmt.Errorf("netsh set ipv6 address: %w", err)
	}
	return nil
}

func ipv6Target(s string) bool { return strings.Contains(s, ":") }

// addHostRoute installs an on-link host route to a peer through the wintun
// adapter. Delete-then-add keeps it idempotent when the adapter already
// carries routes from a previous daemon run.
func addHostRoute(iface, ip string) error {
	family, prefix := "ipv4", ip+"/32"
	if ipv6Target(ip) {
		family, prefix = "ipv6", ip+"/128"
	}
	_ = runCmd("netsh", "interface", family, "delete", "route", prefix, "interface="+iface)
	if err := runCmd("netsh", "interface", family, "add", "route", prefix, "interface="+iface); err != nil {
		return fmt.Errorf("netsh add route: %w", err)
	}
	return nil
}

// removeHostRoute removes a host route.
func removeHostRoute(iface, ip string) error {
	family, prefix := "ipv4", ip+"/32"
	if ipv6Target(ip) {
		family, prefix = "ipv6", ip+"/128"
	}
	return runCmd("netsh", "interface", family, "delete", "route", prefix, "interface="+iface)
}

// addSubnetRoute installs a subnet route through the wintun adapter.
func addSubnetRoute(iface, cidr string) error {
	family := "ipv4"
	if ipv6Target(cidr) {
		family = "ipv6"
	}
	_ = runCmd("netsh", "interface", family, "delete", "route", cidr, "interface="+iface)
	if err := runCmd("netsh", "interface", family, "add", "route", cidr, "interface="+iface); err != nil {
		return fmt.Errorf("netsh add route: %w", err)
	}
	return nil
}

// removeSubnetRoute removes a subnet route.
func removeSubnetRoute(iface, cidr string) error {
	family := "ipv4"
	if ipv6Target(cidr) {
		family = "ipv6"
	}
	return runCmd("netsh", "interface", family, "delete", "route", cidr, "interface="+iface)
}

// enableIPForwarding enables IP forwarding on Windows (requires admin).
func enableIPForwarding() error {
	return runCmd("reg", "add",
		`HKLM\SYSTEM\CurrentControlSet\Services\Tcpip\Parameters`,
		"/v", "IPEnableRouter", "/t", "REG_DWORD", "/d", "1", "/f")
}
