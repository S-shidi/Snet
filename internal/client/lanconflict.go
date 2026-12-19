package client

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// physicalSubnetsFn is the source of the machine's real (non-tunnel) IPv4
// subnets. Tests override it so attach can be exercised without depending on
// the host's routing table.
var physicalSubnetsFn = physicalSubnets

// physicalSubnets returns the IPv4 CIDRs of the machine's real interfaces.
// It combines the OS routing table with the interfaces' own addresses so a
// delegated prefix remains detectable even when a route-table entry is moved
// or missing.
func physicalSubnets() []string {
	switch runtime.GOOS {
	case "linux":
		return mergeCIDRs(linuxRouteSubnets(), interfaceSubnets())
	case "darwin":
		return mergeCIDRs(darwinRouteSubnets(), interfaceSubnets())
	case "windows":
		return mergeCIDRs(windowsRouteSubnets(), interfaceSubnets())
	}
	return interfaceSubnets()
}

// windowsRouteSubnets parses the numeric IPv4 route table columns
// (destination, netmask, gateway, interface, metric) so it is independent of
// the Windows display language. Only Active Routes rows are accepted. Windows
// prints Persistent Routes with four columns (destination, netmask, gateway,
// metric), so the four-column check plus the numeric metric requirement keeps
// persistent Snet routes from being mistaken for physical LAN subnets.
// Host routes and routes on Snet/Wintun adapters are excluded. The subprocess
// output is cached briefly because the poll loop asks for local subnets every
// tick.
var windowsSubnetsMu sync.Mutex
var windowsSubnetsCache []string
var windowsSubnetsAt time.Time

func windowsRouteSubnets() []string {
	windowsSubnetsMu.Lock()
	defer windowsSubnetsMu.Unlock()
	if !windowsSubnetsAt.IsZero() && time.Since(windowsSubnetsAt) < 5*time.Second {
		return append([]string(nil), windowsSubnetsCache...)
	}
	virtualIPs := map[string]bool{}
	if ifaces, err := net.Interfaces(); err == nil {
		for _, iface := range ifaces {
			if !isVirtualIface(iface.Name) {
				continue
			}
			addrs, _ := iface.Addrs()
			for _, addr := range addrs {
				if ipNet, ok := addr.(*net.IPNet); ok && ipNet.IP.To4() != nil {
					virtualIPs[ipNet.IP.To4().String()] = true
				}
			}
		}
	}
	out, err := exec.Command("route", "print", "-4").CombinedOutput()
	if err != nil {
		windowsSubnetsAt = time.Now()
		windowsSubnetsCache = nil
		return nil
	}
	result := parseWindowsRouteSubnets(string(out), virtualIPs)
	windowsSubnetsAt = time.Now()
	windowsSubnetsCache = append([]string(nil), result...)
	return result
}

// parseWindowsRouteSubnets extracts physical IPv4 LAN subnets from
// `route print -4`. Active routes have five fields; persistent routes have
// only four and are intentionally ignored.
func parseWindowsRouteSubnets(output string, virtualIPs map[string]bool) []string {
	seen := map[string]struct{}{}
	var result []string
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r", ""), "\n") {
		f := strings.Fields(line)
		if len(f) < 5 {
			continue
		}
		dest := net.ParseIP(f[0]).To4()
		maskIP := net.ParseIP(f[1]).To4()
		ifaceIP := net.ParseIP(f[3]).To4()
		if dest == nil || maskIP == nil || ifaceIP == nil || dest.IsUnspecified() {
			continue
		}
		if _, err := strconv.Atoi(f[4]); err != nil {
			continue
		}
		if virtualIPs[ifaceIP.String()] {
			continue
		}
		mask := net.IPMask(maskIP)
		ones, bits := mask.Size()
		if bits != 32 || ones < 8 || ones > 31 {
			continue
		}
		cidr := (&net.IPNet{IP: dest.Mask(mask), Mask: mask}).String()
		if _, dup := seen[cidr]; dup {
			continue
		}
		seen[cidr] = struct{}{}
		result = append(result, cidr)
	}
	return result
}

// interfaceSubnets enumerates up, non-loopback, non-point-to-point interfaces
// and returns their IPv4 CIDRs, excluding virtual/tunnel/bridge interfaces.
func interfaceSubnets() []string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	seen := map[string]struct{}{}
	var out []string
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
			cidr := ipNetCIDR(ipNet)
			if cidr == "" {
				continue
			}
			if _, dup := seen[cidr]; dup {
				continue
			}
			seen[cidr] = struct{}{}
			out = append(out, cidr)
		}
	}
	return out
}

// linuxRouteSubnets parses `ip -4 route show` and keeps connected routes on
// real interfaces (it drops default routes and tun/wg/docker/bridge devices).
func linuxRouteSubnets() []string {
	out, err := exec.Command("ip", "-4", "route", "show").CombinedOutput()
	if err != nil {
		return nil
	}
	seen := map[string]struct{}{}
	var result []string
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) < 3 || f[0] == "default" || !strings.Contains(f[0], "/") {
			continue
		}
		if _, _, err := net.ParseCIDR(f[0]); err != nil {
			continue
		}
		dev := ""
		for i := 0; i+1 < len(f); i++ {
			if f[i] == "dev" {
				dev = f[i+1]
				break
			}
		}
		if dev == "" || isVirtualIface(dev) {
			continue
		}
		if _, dup := seen[f[0]]; dup {
			continue
		}
		seen[f[0]] = struct{}{}
		result = append(result, f[0])
	}
	return result
}

// darwinRouteSubnets parses `netstat -rn -f inet` and keeps destinations on
// real interfaces.
func darwinRouteSubnets() []string {
	out, err := exec.Command("netstat", "-rn", "-f", "inet").CombinedOutput()
	if err != nil {
		return nil
	}
	seen := map[string]struct{}{}
	var result []string
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) < 4 || f[0] == "Destination" || f[0] == "default" {
			continue
		}
		if isVirtualIface(f[3]) {
			continue
		}
		cidr := normalizeDarwinDest(f[0])
		if cidr == "" {
			continue
		}
		if _, dup := seen[cidr]; dup {
			continue
		}
		seen[cidr] = struct{}{}
		result = append(result, cidr)
	}
	return result
}

// normalizeDarwinDest turns a netstat destination into a CIDR. macOS prints
// connected networks classfully (e.g. "192.168.1" for a /24), so short forms
// are expanded.
func normalizeDarwinDest(dest string) string {
	if strings.Contains(dest, "/") {
		if _, n, err := net.ParseCIDR(dest); err == nil {
			return n.String()
		}
		return ""
	}
	ip := net.ParseIP(dest)
	if ip == nil || ip.To4() == nil {
		return ""
	}
	switch len(strings.Split(dest, ".")) {
	case 4:
		return ip.String() + "/32"
	case 3:
		return dest + ".0/24"
	case 2:
		return dest + ".0.0/16"
	case 1:
		return dest + ".0.0.0/8"
	}
	return ""
}

// localLANConflict reports whether cidr overlaps a real local subnet. The
// explicit SNET_IGNORE_LAN_CONFLICT escape hatch applies here too so a user
// who deliberately wants an overlapping route can still get it.
func localLANConflict(cidr string) bool {
	if cidr == "" {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(os.Getenv("SNET_IGNORE_LAN_CONFLICT"))) {
	case "1", "true", "yes":
		return false
	}
	for _, lan := range physicalSubnetsFn() {
		if subnetsOverlap(cidr, lan) {
			return true
		}
	}
	return false
}

// checkLANConflict rejects a virtual subnet that overlaps a real local subnet.
// Advanced users can bypass it with SNET_IGNORE_LAN_CONFLICT=1.
func checkLANConflict(subnet string) error {
	if localLANConflict(subnet) {
		return fmt.Errorf("网段 %s 与本机物理局域网冲突，无法加入", subnet)
	}
	return nil
}
