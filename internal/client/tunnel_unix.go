//go:build !windows && !android && !linux

package client

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"
)

// tunDeviceName returns the TUN adapter name used by tun.CreateTUN. macOS
// treats "utun" as a template prefix and allocates a fresh interface; linux
// creates the literal name.
func tunDeviceName(_ string) string { return "utun" }

// configureInterface assigns the private /32 address, MTU and up state on a
// freshly created TUN interface (BSD ifconfig / iproute2 syntax).
func configureInterface(iface, ip string, mtu int) error {
	if err := runCmd("ifconfig", iface, "inet", ip, "255.255.255.255", "up"); err != nil {
		return fmt.Errorf("ifconfig addr: %w", err)
	}
	if err := runCmd("ifconfig", iface, "mtu", fmt.Sprint(mtu)); err != nil {
		return fmt.Errorf("ifconfig mtu: %w", err)
	}
	return nil
}

// configureInterfaceIPv6 assigns the virtual IPv6 /128 to the TUN interface.
func configureInterfaceIPv6(iface, ipv6 string) error {
	_ = runCmd("ifconfig", iface, "inet6", ipv6+"/128")
	return nil
}

// addHostRoute installs a host route to a peer through the TUN interface.
func addHostRoute(iface, ip string) error {
	return ensureDarwinRoute(iface, ip, true)
}

// removeHostRoute removes a host route.
func removeHostRoute(iface, ip string) error {
	if strings.Contains(ip, ":") {
		return runCmd("route", "delete", "-inet6", "-host", ip, "-interface", iface)
	}
	return runCmd("route", "delete", "-host", ip, "-interface", iface)
}

// hostCIDR returns the address when cidr is a single-host IPv4 prefix.
// macOS needs a -host route for /32; -net with a /32 is not portable.
func hostCIDR(cidr string) (string, bool) {
	ip, ipnet, err := net.ParseCIDR(cidr)
	if err != nil || ip.To4() == nil {
		return "", false
	}
	ones, bits := ipnet.Mask.Size()
	if bits != 32 || ones != 32 {
		return "", false
	}
	return ipnet.IP.String(), true
}

// hostCIDR6 returns the address when cidr is a single-host IPv6 prefix.
func hostCIDR6(cidr string) (string, bool) {
	ip, ipnet, err := net.ParseCIDR(cidr)
	if err != nil || ip.To4() != nil {
		return "", false
	}
	ones, bits := ipnet.Mask.Size()
	if bits != 128 || ones != 128 {
		return "", false
	}
	return ipnet.IP.String(), true
}

// addSubnetRoute installs a subnet route through the TUN interface.
func addSubnetRoute(iface, cidr string) error {
	if ip, ok := hostCIDR(cidr); ok {
		return addHostRoute(iface, ip)
	}
	if ip, ok := hostCIDR6(cidr); ok {
		return addHostRoute(iface, ip)
	}
	return ensureDarwinRoute(iface, cidr, false)
}

// ensureDarwinRoute is idempotent: an exact route already pointing at iface is
// success, an exact route on another interface is a conflict, otherwise the
// route is added.
func ensureDarwinRoute(iface, target string, host bool) error {
	if dev, ok := darwinRouteDevice(target, host); ok {
		if dev == iface {
			return nil
		}
		return fmt.Errorf("route %s already exists on %s", target, dev)
	}
	args := []string{"add"}
	if strings.Contains(target, ":") {
		args = append(args, "-inet6")
	}
	if host {
		args = append(args, "-host", target, "-interface", iface)
	} else {
		args = append(args, "-net", target, "-interface", iface)
	}
	return runCmd("route", args...)
}

// darwinRouteDevice looks up the interface for an exact route in netstat.
func darwinRouteDevice(target string, host bool) (string, bool) {
	want := target
	family := "inet"
	if strings.Contains(target, ":") {
		family = "inet6"
	}
	if host {
		if family == "inet6" {
			want = target + "/128"
		} else {
			want = target + "/32"
		}
	} else if _, n, err := net.ParseCIDR(target); err == nil {
		want = n.String()
	} else {
		return "", false
	}
	out, err := exec.Command("netstat", "-rn", "-f", family).CombinedOutput()
	if err != nil {
		return "", false
	}
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) < 4 {
			continue
		}
		if normalizeDarwinDest(f[0]) == want {
			return f[3], true
		}
	}
	return "", false
}

// removeSubnetRoute removes a subnet route.
func removeSubnetRoute(iface, cidr string) error {
	if ip, ok := hostCIDR(cidr); ok {
		return removeHostRoute(iface, ip)
	}
	if ip, ok := hostCIDR6(cidr); ok {
		return removeHostRoute(iface, ip)
	}
	if strings.Contains(cidr, ":") {
		return runCmd("route", "delete", "-inet6", "-net", cidr, "-interface", iface)
	}
	return runCmd("route", "delete", "-net", cidr, "-interface", iface)
}

// enableIPForwarding enables IP forwarding on macOS/Linux (requires root)
// and persists the setting so it survives reboots.
func enableIPForwarding() error {
	if err := runCmd("sysctl", "-w", sysctlForwardKey+"=1"); err != nil {
		return err
	}
	persistSysctl(sysctlForwardKey, "1")
	return nil
}

// sysctlForwardKey is the OS-specific sysctl key for IP forwarding.
const sysctlForwardKey = "net.inet.ip.forwarding"

// persistSysctl appends a key=value line to /etc/sysctl.conf if not already
// present, making the setting survive reboots. Errors are silently ignored
// since this is best-effort (the live sysctl already took effect).
func persistSysctl(key, value string) {
	const path = "/etc/sysctl.conf"
	line := key + "=" + value
	data, err := os.ReadFile(path)
	if err == nil && strings.Contains(string(data), line) {
		return // already persisted
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0644)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "\n%s\n", line)
}
