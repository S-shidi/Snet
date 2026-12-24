//go:build android

package client

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"syscall"
	"time"
)

var (
	androidProtectorMu sync.RWMutex
	androidProtectorFn func(fd int) bool

	physicalDNSMu      sync.RWMutex
	physicalDNSServers []string
)

// SetAndroidSocketProtector installs the VpnService.protect callback used for
// sockets that must bypass the Android VPN (tunnel transport, direct/relay
// sockets, control plane and DNS). Passing nil disables protection.
func SetAndroidSocketProtector(fn func(fd int) bool) {
	androidProtectorMu.Lock()
	androidProtectorFn = fn
	androidProtectorMu.Unlock()
}

// SetAndroidPhysicalDNS stores the underlying (non-VPN) DNS servers so the Go
// daemon can resolve coordination/relay hostnames without sending DNS through
// the Snet tunnel.
func SetAndroidPhysicalDNS(servers []string) {
	cleaned := make([]string, 0, len(servers))
	seen := make(map[string]bool, len(servers))
	for _, raw := range servers {
		ip := net.ParseIP(strings.TrimSpace(raw))
		if ip == nil {
			continue
		}
		key := ip.String()
		if seen[key] {
			continue
		}
		seen[key] = true
		cleaned = append(cleaned, key)
	}
	physicalDNSMu.Lock()
	physicalDNSServers = cleaned
	physicalDNSMu.Unlock()
	installAndroidResolverOnce.Do(installAndroidResolver)
}

func protectAndroidFD(fd int) error {
	androidProtectorMu.RLock()
	fn := androidProtectorFn
	androidProtectorMu.RUnlock()
	if fn == nil {
		return nil
	}
	if !fn(fd) {
		return fmt.Errorf("VpnService.protect failed for fd %d", fd)
	}
	return nil
}

func protectSocketControl(_, _ string, c syscall.RawConn) error {
	var protectErr error
	if err := c.Control(func(fd uintptr) {
		protectErr = protectAndroidFD(int(fd))
	}); err != nil {
		return err
	}
	return protectErr
}

func dialUDPProtected(network string, laddr, raddr *net.UDPAddr) (*net.UDPConn, error) {
	if raddr == nil {
		return nil, errors.New("missing UDP destination")
	}
	d := net.Dialer{Control: protectSocketControl}
	if laddr != nil {
		d.LocalAddr = laddr
	}
	conn, err := d.DialContext(context.Background(), network, raddr.String())
	if err != nil {
		return nil, err
	}
	udp, ok := conn.(*net.UDPConn)
	if !ok {
		_ = conn.Close()
		return nil, errors.New("unexpected UDP connection type")
	}
	return udp, nil
}

func listenUDPProtected(network string, laddr *net.UDPAddr) (*net.UDPConn, error) {
	addr := ":0"
	if laddr != nil {
		addr = laddr.String()
	}
	lc := net.ListenConfig{Control: protectSocketControl}
	pc, err := lc.ListenPacket(context.Background(), network, addr)
	if err != nil {
		return nil, err
	}
	udp, ok := pc.(*net.UDPConn)
	if !ok {
		_ = pc.Close()
		return nil, errors.New("unexpected UDP packet connection type")
	}
	return udp, nil
}

func dialPhysicalDNS(ctx context.Context, network, address string) (net.Conn, error) {
	physicalDNSMu.RLock()
	servers := append([]string(nil), physicalDNSServers...)
	physicalDNSMu.RUnlock()
	if len(servers) == 0 {
		servers = []string{"1.1.1.1", "8.8.8.8"}
	}
	base := "udp"
	if len(network) >= 3 && network[:3] == "tcp" {
		base = "tcp"
	}
	var lastErr error
	for _, server := range servers {
		ip := net.ParseIP(server)
		if ip == nil {
			continue
		}
		proto := base + "4"
		if ip.To4() == nil {
			proto = base + "6"
		}
		d := net.Dialer{Timeout: 4 * time.Second, Control: protectSocketControl}
		conn, err := d.DialContext(ctx, proto, net.JoinHostPort(server, "53"))
		if err == nil {
			return conn, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = errors.New("no usable physical DNS server")
	}
	return nil, lastErr
}
