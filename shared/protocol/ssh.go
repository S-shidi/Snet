package protocol

import (
	"fmt"
	"strconv"
	"strings"
)

const (
	// RemoteSSHCapability is advertised by devices that expose their local SSH
	// server through the Snet SSH gateway. The capability may carry the gateway
	// port as a suffix, e.g. "remote-ssh:2222".
	RemoteSSHCapability = "remote-ssh"
	// DefaultSSHGatewayPort is the default Snet-side gateway port on a target
	// device. It intentionally differs from the local sshd port (22) so the
	// gateway can bind even when the host sshd listens on 0.0.0.0:22.
	DefaultSSHGatewayPort = 2222
	// DefaultSSHLocalPort is the local sshd port the gateway forwards to.
	DefaultSSHLocalPort = 22
)

// SSHCapability builds the capability token for a target SSH gateway.
func SSHCapability(port int) string {
	if port <= 0 || port > 65535 {
		port = DefaultSSHGatewayPort
	}
	return fmt.Sprintf("%s:%d", RemoteSSHCapability, port)
}

// ParseSSHCapability returns the Snet-side SSH gateway port advertised by a
// peer. The bool is false when the peer does not advertise remote SSH support.
func ParseSSHCapability(caps []string) (int, bool) {
	for _, raw := range caps {
		c := strings.ToLower(strings.TrimSpace(raw))
		if c == RemoteSSHCapability {
			return DefaultSSHGatewayPort, true
		}
		if strings.HasPrefix(c, RemoteSSHCapability+":") {
			port, err := strconv.Atoi(strings.TrimPrefix(c, RemoteSSHCapability+":"))
			if err == nil && port > 0 && port <= 65535 {
				return port, true
			}
		}
	}
	return 0, false
}
