//go:build linux && !android

package client

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// tunDeviceName returns the TUN adapter name used by tun.CreateTUN on Linux.
// An empty name lets the kernel auto-assign a unique tun%d interface so
// multiple networks can coexist (a fixed "utun" would collide).
func tunDeviceName(_ string) string { return "" }

// configureInterface assigns the private /32 address, MTU and up state on a
// freshly created TUN interface using iproute2 commands.
func configureInterface(iface, ip string, mtu int) error {
	if err := runCmd("ip", "addr", "add", ip+"/32", "dev", iface); err != nil {
		return fmt.Errorf("ip addr add: %w", err)
	}
	if err := runCmd("ip", "link", "set", iface, "mtu", fmt.Sprint(mtu)); err != nil {
		return fmt.Errorf("ip link mtu: %w", err)
	}
	if err := runCmd("ip", "link", "set", iface, "up"); err != nil {
		return fmt.Errorf("ip link up: %w", err)
	}
	return nil
}

// addHostRoute installs a host route to a peer through the TUN interface.
func addHostRoute(iface, ip string) error {
	if strings.Contains(ip, ":") {
		return ensureRoute(iface, ip+"/128")
	}
	return ensureRoute(iface, ip+"/32")
}

// removeHostRoute removes a host route.
func removeHostRoute(iface, ip string) error {
	if strings.Contains(ip, ":") {
		return runCmd("ip", "-6", "route", "del", ip+"/128", "dev", iface)
	}
	return runCmd("ip", "route", "del", ip+"/32", "dev", iface)
}

// addSubnetRoute installs a subnet route through the TUN interface.
func addSubnetRoute(iface, cidr string) error {
	return ensureRoute(iface, cidr)
}

// ensureRoute is idempotent: it succeeds when the exact prefix is already
// routed via iface, returns a conflict error when the exact prefix is routed
// via another interface (e.g. the physical LAN), and otherwise adds the route.
// Without the "already via our iface" branch every poll would re-add the
// tunnel subnet and report a spurious "File exists".
func ensureRoute(iface, prefix string) error {
	if dev, ok := routeDevice(prefix); ok {
		if dev == iface {
			return nil
		}
		return fmt.Errorf("route %s already exists on %s", prefix, dev)
	}
	if strings.Contains(prefix, ":") {
		return runCmd("ip", "-6", "route", "add", prefix, "dev", iface)
	}
	return runCmd("ip", "route", "add", prefix, "dev", iface)
}

// routeDevice returns the device of the exact-prefix route, if one exists.
func routeDevice(prefix string) (string, bool) {
	args := []string{"route", "show", prefix}
	if strings.Contains(prefix, ":") {
		args = []string{"-6", "route", "show", prefix}
	}
	out, err := exec.Command("ip", args...).CombinedOutput()
	if err != nil {
		return "", false
	}
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) == 0 || f[0] != prefix {
			continue
		}
		for i := 0; i+1 < len(f); i++ {
			if f[i] == "dev" {
				return f[i+1], true
			}
		}
	}
	return "", false
}

// removeSubnetRoute removes a subnet route.
func removeSubnetRoute(iface, cidr string) error {
	if strings.Contains(cidr, ":") {
		return runCmd("ip", "-6", "route", "del", cidr, "dev", iface)
	}
	return runCmd("ip", "route", "del", cidr, "dev", iface)
}

// configureInterfaceIPv6 assigns the virtual IPv6 /128 to the TUN interface.
func configureInterfaceIPv6(iface, ipv6 string) error {
	_ = runCmd("ip", "-6", "addr", "replace", ipv6+"/128", "dev", iface)
	return nil
}

// enableIPForwarding enables IP forwarding on Linux (requires root)
// and persists the setting so it survives reboots.
func enableIPForwarding() error {
	if err := runCmd("sysctl", "-w", "net.ipv4.ip_forward=1"); err != nil {
		return err
	}
	persistSysctl("net.ipv4.ip_forward", "1")
	return nil
}

// persistSysctl writes a sysctl key=value to a drop-in file.
func persistSysctl(key, value string) {
	dir := "/etc/sysctl.d"
	_ = os.MkdirAll(dir, 0755)
	path := dir + "/99-snet.conf"
	line := key + " = " + value
	data, err := os.ReadFile(path)
	if err == nil && strings.Contains(string(data), line) {
		return
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0644)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s\n", line)
}
