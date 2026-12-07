//go:build darwin

package client

import (
	"os/exec"
	"strings"
)

// defaultGatewayIP returns the IPv4 default gateway from the BSD routing
// table as reported by netstat. An empty result simply skips NAT-PMP/PCP.
func defaultGatewayIP() string {
	gw, _ := defaultRouteInfo()
	return gw
}

// defaultRouteInfo returns the IPv4 default gateway and the interface that
// carries it, so a forced conflicting route can keep that gateway local.
func defaultRouteInfo() (string, string) {
	out, err := exec.Command("/sbin/route", "-n", "get", "default").Output()
	if err != nil {
		out, err = exec.Command("route", "-n", "get", "default").Output()
	}
	if err != nil {
		return "", ""
	}
	gw, dev := "", ""
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "gateway:") {
			gw = strings.TrimSpace(strings.TrimPrefix(line, "gateway:"))
		} else if strings.HasPrefix(line, "interface:") {
			dev = strings.TrimSpace(strings.TrimPrefix(line, "interface:"))
		}
	}
	if strings.Contains(gw, ":") || gw == "" {
		return "", ""
	}
	return gw, dev
}
