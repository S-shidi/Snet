//go:build windows

package client

import (
	"os/exec"
	"strings"
)

// defaultGatewayIP is best-effort; an empty result simply skips NAT-PMP/PCP.
func defaultGatewayIP() string {
	gw, _ := defaultRouteInfo()
	return gw
}

// defaultRouteInfo returns the IPv4 default gateway and its interface alias.
// PowerShell's object fields are locale-independent, unlike parsing localized
// `route print` / `netsh` text. The alias can be passed straight to netsh when
// pinning the gateway outside a forced conflicting route.
func defaultRouteInfo() (string, string) {
	script := "$r = Get-NetRoute -AddressFamily IPv4 -DestinationPrefix '0.0.0.0/0' | " +
		"Sort-Object RouteMetric | Select-Object -First 1; " +
		"if ($r) { '{0}|{1}' -f $r.NextHop,$r.InterfaceAlias }"
	out, err := exec.Command(
		"powershell.exe", "-NoProfile", "-NonInteractive", "-Command", script,
	).Output()
	if err != nil {
		return "", ""
	}
	line := strings.TrimSpace(string(out))
	parts := strings.SplitN(line, "|", 2)
	if len(parts) != 2 {
		return "", ""
	}
	gw := strings.TrimSpace(parts[0])
	dev := strings.TrimSpace(parts[1])
	if gw == "" || dev == "" || strings.Contains(gw, ":") {
		return "", ""
	}
	return gw, dev
}
