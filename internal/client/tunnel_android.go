//go:build android

package client

import (
	"fmt"
	"log"

	"golang.org/x/sys/unix"
	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/device"
	"golang.zx2c4.com/wireguard/tun"

	"github.com/S-shidi/snet/shared/protocol"
)

// tunDeviceName is unused on Android (TUN fd comes from VpnService).
func tunDeviceName(_ string) string { return "" }

// configureInterface is a no-op on Android; VpnService.Builder handles it.
func configureInterface(_, _ string, _ int) error { return nil }

// configureInterfaceIPv6 is a no-op: Android VpnService.Builder assigns both
// virtual IPv4 and IPv6 addresses when it rebuilds the TUN.
func configureInterfaceIPv6(_, _ string) error { return nil }

// addHostRoute / removeHostRoute / addSubnetRoute / removeSubnetRoute are
// no-ops on Android; VpnService.Builder.addRoute() handles routing.
func addHostRoute(_, _ string) error      { return nil }
func removeHostRoute(_, _ string) error   { return nil }
func addSubnetRoute(_, _ string) error    { return nil }
func removeSubnetRoute(_, _ string) error { return nil }

// enableIPForwarding is a no-op on Android; the kernel handles it.
func enableIPForwarding() error { return nil }

// NewTunnelFromFD creates a WireGuard tunnel from a TUN file descriptor
// provided by Android's VpnService. The fd is owned by the caller (VpnService,
// via a ParcelFileDescriptor) and must never be touched by Go: wrapping a
// PFD-owned fd in os.NewFile attaches a finalizer that closes it on GC, which
// trips Android's fdsan ownership check and SIGABRTs the process. We therefore
// take an independent duplicate that Go owns for the tunnel's entire lifetime.
func NewTunnelFromFD(fd int, privKeyHex, ip string, port, mtu int) (*Tunnel, error) {
	gofd, err := unix.Dup(fd)
	if err != nil {
		return nil, fmt.Errorf("dup tun fd %d: %w", fd, err)
	}
	t, name, err := tun.CreateUnmonitoredTUNFromFD(gofd)
	if err != nil {
		unix.Close(gofd)
		return nil, fmt.Errorf("create tun from fd: %w", err)
	}

	logger := device.NewLogger(device.LogLevelError, "snetd: ")
	bind := conn.NewDefaultBind()
	dev := device.NewDevice(t, bind, logger)
	dev.IpcSet(fmt.Sprintf("private_key=%s\nlisten_port=%d\n", privKeyHex, port))
	if err := dev.Up(); err != nil {
		t.Close()
		return nil, fmt.Errorf("wg up: %w", err)
	}
	// Keep the WireGuard transport socket outside the Snet VPN even though the
	// app itself is now routed through it (needed for peer virtual-IP sockets).
	if peek, ok := bind.(conn.PeekLookAtSocketFd); ok {
		if fd, err := peek.PeekLookAtSocketFd4(); err == nil {
			if err := protectAndroidFD(fd); err != nil {
				log.Printf("protect wg socket4: %v", err)
			}
		}
		if fd, err := peek.PeekLookAtSocketFd6(); err == nil {
			if err := protectAndroidFD(fd); err != nil {
				log.Printf("protect wg socket6: %v", err)
			}
		}
	}

	return &Tunnel{dev: dev, tun: t, iface: name, ip: ip, peers: make(map[string]protocol.Node)}, nil
}
