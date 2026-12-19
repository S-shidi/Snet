//go:build windows

package client

import (
	"context"
	"fmt"
	"log"
	"os/exec"
	"strings"
	"time"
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

// deleteNetshRoute removes a route from both stores. Older clients created
// routes with netsh's persistent default; clearing both stores prevents those
// entries from surviving reboots or being read back as physical LAN routes.
func deleteNetshRoute(family, prefix, iface string) error {
	var activeErr error
	persistentOK := false
	for _, store := range netshRouteDeleteStores() {
		err := runCmd("netsh", netshRouteDeleteArgs(family, prefix, iface, store)...)
		if store == "persistent" && err == nil {
			persistentOK = true
		}
		if store == "active" {
			activeErr = err
		}
	}
	if activeErr == nil || persistentOK {
		return nil
	}
	return activeErr
}

// addHostRoute installs an on-link host route to a peer through the wintun
// adapter. Delete-then-add keeps it idempotent when the adapter already
// carries routes from a previous daemon run.
func addHostRoute(iface, ip string) error {
	family, prefix := "ipv4", ip+"/32"
	if ipv6Target(ip) {
		family, prefix = "ipv6", ip+"/128"
	}
	_ = deleteNetshRoute(family, prefix, iface)
	if err := runCmd("netsh", netshRouteAddArgs(family, prefix, iface)...); err != nil {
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
	return deleteNetshRoute(family, prefix, iface)
}

// addSubnetRoute installs a subnet route through the wintun adapter.
func addSubnetRoute(iface, cidr string) error {
	family := "ipv4"
	if ipv6Target(cidr) {
		family = "ipv6"
	}
	_ = deleteNetshRoute(family, cidr, iface)
	if err := runCmd("netsh", netshRouteAddArgs(family, cidr, iface)...); err != nil {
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
	return deleteNetshRoute(family, cidr, iface)
}

// cleanupLegacyPersistentRoutes removes Snet persistent routes left behind by
// older clients on snet-* adapters. It is best-effort and never touches
// physical adapters.
func cleanupLegacyPersistentRoutes() {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	const script = `Get-NetRoute -PolicyStore PersistentStore -ErrorAction SilentlyContinue | Where-Object { $_.InterfaceAlias -like 'snet-*' } | ForEach-Object { Remove-NetRoute -InputObject $_ -Confirm:$false -ErrorAction SilentlyContinue }`
	if out, err := exec.CommandContext(ctx, "powershell", "-NoProfile", "-NonInteractive", "-Command", script).CombinedOutput(); err != nil {
		log.Printf("windows: cleanup legacy persistent routes: %v (%s)", err, strings.TrimSpace(string(out)))
	}
}

// enableIPForwarding enables IP forwarding on Windows (requires admin).
func enableIPForwarding() error {
	return runCmd("reg", "add",
		`HKLM\SYSTEM\CurrentControlSet\Services\Tcpip\Parameters`,
		"/v", "IPEnableRouter", "/t", "REG_DWORD", "/d", "1", "/f")
}
