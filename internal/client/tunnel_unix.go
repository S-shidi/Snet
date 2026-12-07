//go:build !windows && !android && !linux

package client

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"
	"sync"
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

// addHostRoute installs a /32 host route to a peer through the TUN interface.
func addHostRoute(iface, ip string) error {
	return ensureDarwinRoute(iface, ip, true)
}

// removeHostRoute removes a /32 host route.
func removeHostRoute(iface, ip string) error {
	return runCmd("route", "delete", "-host", ip, "-interface", iface)
}

// addSubnetRoute installs a subnet route through the TUN interface.
func addSubnetRoute(iface, cidr string) error {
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
	if host {
		return runCmd("route", "add", "-host", target, "-interface", iface)
	}
	return runCmd("route", "add", "-net", target, "-interface", iface)
}

// darwinRouteDevice looks up the interface for an exact route in netstat.
func darwinRouteDevice(target string, host bool) (string, bool) {
	want := target
	if host {
		want = target + "/32"
	} else if _, n, err := net.ParseCIDR(target); err == nil {
		want = n.String()
	} else {
		return "", false
	}
	out, err := exec.Command("netstat", "-rn", "-f", "inet").CombinedOutput()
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
	return runCmd("route", "delete", "-net", cidr, "-interface", iface)
}

// Forced routes use "route change" to move an existing exact prefix onto the
// tunnel and remember the original interface so disabling the override can
// restore local access. A forced CIDR that contains the physical default
// gateway would also send DNS and the default route into the tunnel, so the
// gateway gets a more-specific /32 route pinned to its physical interface.
var (
	darwinForcedMu   sync.Mutex
	darwinForcedOrig = map[string]string{}
	darwinForcedPins = map[string]string{} // iface|cidr -> dev|gateway
	darwinPinRefs    = map[string]int{}    // dev|gateway -> forced CIDRs using it
	darwinPinOwned   = map[string]bool{}   // dev|gateway -> host route created by us
)

// darwinPhysicalOwner returns the physical interface whose configured subnet
// exactly matches cidr. darwinRouteDevice only reads the live routing table,
// which stops showing the physical prefix once a forced route has moved it to
// the tunnel. The interface address remains, so it can still restore the LAN
// route after a restart or a failed teardown.
func darwinPhysicalOwner(cidr string) string {
	_, want, err := net.ParseCIDR(cidr)
	if err != nil {
		return ""
	}
	ifaces, err := net.Interfaces()
	if err != nil {
		return ""
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 || iface.Flags&net.FlagPointToPoint != 0 {
			continue
		}
		if isVirtualIface(iface.Name) {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			ipNet, ok := addr.(*net.IPNet)
			if !ok || ipNet.IP.To4() == nil {
				continue
			}
			if ipNetCIDR(ipNet) == want.String() {
				return iface.Name
			}
		}
	}
	return ""
}

// darwinPinGateway keeps the default gateway reachable through its physical
// interface when a forced CIDR covers it. Pinning before the route change
// means a failure leaves the machine's Internet access untouched.
func darwinPinGateway(cidr, iface string) (string, error) {
	gw, dev, ok := forcedGatewayFor(cidr)
	if !ok || dev == iface {
		return "", nil
	}
	pinKey := dev + "|" + gw
	darwinForcedMu.Lock()
	defer darwinForcedMu.Unlock()
	if darwinPinRefs[pinKey] == 0 {
		owned := false
		if err := runCmd("route", "add", "-host", gw, "-interface", dev); err != nil {
			if !strings.Contains(err.Error(), "File exists") {
				return "", fmt.Errorf("保留默认网关 %s 路由失败: %w", gw, err)
			}
		} else {
			owned = true
		}
		darwinPinOwned[pinKey] = owned
	}
	darwinPinRefs[pinKey]++
	return pinKey, nil
}

func darwinUnpinGateway(pinKey string) {
	if pinKey == "" {
		return
	}
	parts := strings.SplitN(pinKey, "|", 2)
	if len(parts) != 2 {
		return
	}
	darwinForcedMu.Lock()
	defer darwinForcedMu.Unlock()
	if darwinPinRefs[pinKey] > 1 {
		darwinPinRefs[pinKey]--
		return
	}
	owned := darwinPinOwned[pinKey]
	delete(darwinPinRefs, pinKey)
	delete(darwinPinOwned, pinKey)
	if owned {
		_ = runCmd("route", "delete", "-host", parts[1], "-interface", parts[0])
	}
}

func addForcedRoute(iface, cidr string) error {
	key := forcedRouteKey(iface, cidr)
	orig := ""
	if dev, ok := darwinRouteDevice(cidr, false); ok && dev != iface {
		orig = dev
	}
	if orig == "" {
		if dev := darwinPhysicalOwner(cidr); dev != "" && dev != iface {
			orig = dev
		}
	}
	darwinForcedMu.Lock()
	if orig != "" {
		darwinForcedOrig[key] = orig
	}
	darwinForcedMu.Unlock()
	pinKey, err := darwinPinGateway(cidr, iface)
	if err != nil {
		return err
	}
	if err := runCmd("route", "change", "-net", cidr, "-interface", iface); err == nil {
		darwinForcedMu.Lock()
		darwinForcedPins[key] = pinKey
		darwinForcedMu.Unlock()
		return nil
	}
	if err := runCmd("route", "add", "-net", cidr, "-interface", iface); err != nil {
		darwinUnpinGateway(pinKey)
		return fmt.Errorf("route add forced: %w", err)
	}
	darwinForcedMu.Lock()
	darwinForcedPins[key] = pinKey
	darwinForcedMu.Unlock()
	return nil
}

func removeForcedRoute(iface, cidr string) error {
	key := forcedRouteKey(iface, cidr)
	_ = runCmd("route", "delete", "-net", cidr, "-interface", iface)
	darwinForcedMu.Lock()
	orig := darwinForcedOrig[key]
	pinKey := darwinForcedPins[key]
	delete(darwinForcedOrig, key)
	delete(darwinForcedPins, key)
	darwinForcedMu.Unlock()
	if orig == "" {
		orig = darwinPhysicalOwner(cidr)
	}
	if orig != "" && orig != iface {
		if err := runCmd("route", "add", "-net", cidr, "-interface", orig); err != nil {
			_ = runCmd("route", "change", "-net", cidr, "-interface", orig)
		}
	}
	darwinUnpinGateway(pinKey)
	return nil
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
