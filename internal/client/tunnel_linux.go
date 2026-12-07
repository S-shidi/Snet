//go:build linux && !android

package client

import (
	"fmt"
	"hash/fnv"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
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

// addHostRoute installs a /32 host route to a peer through the TUN interface.
func addHostRoute(iface, ip string) error {
	return ensureRoute(iface, ip+"/32")
}

// removeHostRoute removes a /32 host route.
func removeHostRoute(iface, ip string) error {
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
	return runCmd("ip", "route", "add", prefix, "dev", iface)
}

// routeDevice returns the device of the exact-prefix route, if one exists.
func routeDevice(prefix string) (string, bool) {
	out, err := exec.Command("ip", "route", "show", prefix).CombinedOutput()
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
	return runCmd("ip", "route", "del", cidr, "dev", iface)
}

// Forced routes use a dedicated policy-routing table plus a rule with a
// priority above main. This overrides a physical-LAN connected route without
// mutating the main table, so disabling the override restores local access by
// simply deleting the rule/table entry.
const forcedRoutePref = "1000"

func forcedRouteTable(iface string) string {
	h := fnv.New32a()
	_, _ = h.Write([]byte(iface))
	return strconv.Itoa(10000 + int(h.Sum32()%50000))
}

// A forced CIDR that contains the physical default gateway also captures DNS
// and the default route, so keep the gateway on its physical interface with a
// more-specific host route in the forced table. Without this the machine
// installs the override successfully and then loses Internet access.
var (
	linuxForcedMu   sync.Mutex
	linuxForcedPins = map[string]string{} // iface|cidr -> table|dev|gateway
	linuxPinRefs    = map[string]int{}    // table|dev|gateway -> forced CIDRs
	linuxPinOwned   = map[string]bool{}   // table|dev|gateway -> host route created by us
)

func linuxPinGateway(iface, cidr string) (string, error) {
	gw, dev, ok := forcedGatewayFor(cidr)
	if !ok || dev == iface {
		return "", nil
	}
	table := forcedRouteTable(iface)
	pinKey := table + "|" + dev + "|" + gw
	linuxForcedMu.Lock()
	defer linuxForcedMu.Unlock()
	if linuxPinRefs[pinKey] == 0 {
		owned := false
		if err := runCmd("ip", "route", "add", gw+"/32", "dev", dev, "table", table); err != nil {
			if !routeErrHas(err, "File exists") {
				return "", fmt.Errorf("保留默认网关 %s 路由失败: %w", gw, err)
			}
		} else {
			owned = true
		}
		linuxPinOwned[pinKey] = owned
	}
	linuxPinRefs[pinKey]++
	return pinKey, nil
}

func linuxUnpinGateway(pinKey string) {
	if pinKey == "" {
		return
	}
	parts := strings.SplitN(pinKey, "|", 3)
	if len(parts) != 3 {
		return
	}
	table, dev, gw := parts[0], parts[1], parts[2]
	linuxForcedMu.Lock()
	defer linuxForcedMu.Unlock()
	if linuxPinRefs[pinKey] > 1 {
		linuxPinRefs[pinKey]--
		return
	}
	owned := linuxPinOwned[pinKey]
	delete(linuxPinRefs, pinKey)
	delete(linuxPinOwned, pinKey)
	if owned {
		_ = runCmd("ip", "route", "del", gw+"/32", "dev", dev, "table", table)
	}
}

func addForcedRoute(iface, cidr string) error {
	table := forcedRouteTable(iface)
	pinKey, err := linuxPinGateway(iface, cidr)
	if err != nil {
		return err
	}
	ruleAdded := false
	if err := runCmd("ip", "rule", "add", "to", cidr, "lookup", table, "pref", forcedRoutePref); err != nil {
		if !routeErrHas(err, "File exists") {
			linuxUnpinGateway(pinKey)
			return fmt.Errorf("ip rule add forced: %w", err)
		}
	} else {
		ruleAdded = true
	}
	if err := runCmd("ip", "route", "add", cidr, "dev", iface, "table", table); err != nil && !routeErrHas(err, "File exists") {
		linuxUnpinGateway(pinKey)
		if ruleAdded {
			_ = runCmd("ip", "rule", "del", "to", cidr, "lookup", table, "pref", forcedRoutePref)
		}
		return fmt.Errorf("ip route add forced: %w", err)
	}
	linuxForcedMu.Lock()
	linuxForcedPins[forcedRouteKey(iface, cidr)] = pinKey
	linuxForcedMu.Unlock()
	return nil
}

func removeForcedRoute(iface, cidr string) error {
	table := forcedRouteTable(iface)
	errRule := runCmd("ip", "rule", "del", "to", cidr, "lookup", table, "pref", forcedRoutePref)
	if errRule != nil && !routeErrHas(errRule, "No such file or directory", "No such process") {
		return fmt.Errorf("ip rule del forced: %w", errRule)
	}
	errRoute := runCmd("ip", "route", "del", cidr, "dev", iface, "table", table)
	if errRoute != nil && !routeErrHas(errRoute, "No such file or directory", "No such process") {
		return fmt.Errorf("ip route del forced: %w", errRoute)
	}
	linuxForcedMu.Lock()
	pinKey := linuxForcedPins[forcedRouteKey(iface, cidr)]
	delete(linuxForcedPins, forcedRouteKey(iface, cidr))
	linuxForcedMu.Unlock()
	linuxUnpinGateway(pinKey)
	return nil
}

// routeErrHas reports whether a command error mentions one of the expected
// idempotency messages.
func routeErrHas(err error, needles ...string) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	for _, n := range needles {
		if strings.Contains(msg, n) {
			return true
		}
	}
	return false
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
