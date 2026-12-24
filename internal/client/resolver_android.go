//go:build android

package client

import (
	"net"
	"sync"
)

var installAndroidResolverOnce sync.Once

// installAndroidResolver replaces Go's default resolver on Android with a
// pure-Go resolver that sends queries through protected sockets to the
// underlying network's DNS servers. Without this, once the app itself is
// routed through the Snet VpnService, resolving coordination/relay hostnames
// would query the VPN's Snet DNS server or be captured by Snet routes.
func installAndroidResolver() {
	net.DefaultResolver = &net.Resolver{
		PreferGo: true,
		Dial:     dialPhysicalDNS,
	}
}
