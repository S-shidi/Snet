//go:build !linux && !android && !darwin && !windows

package client

// defaultGatewayIP is best-effort on other platforms; an empty result simply
// skips NAT-PMP/PCP. UPnP discovery does not need the gateway address, so
// mapping still works anywhere the router answers SSDP.
func defaultGatewayIP() string {
	return ""
}

// defaultRouteInfo is unavailable on this platform. Forced routes still work,
// but a route that captures the default gateway cannot be pinned.
func defaultRouteInfo() (string, string) {
	return "", ""
}
