//go:build !android

package client

import (
	"net"
	"syscall"
)

// SetAndroidSocketProtector is a no-op outside Android.
func SetAndroidSocketProtector(fn func(fd int) bool) {}

// SetAndroidPhysicalDNS is a no-op outside Android.
func SetAndroidPhysicalDNS(servers []string) {}

func protectSocketControl(_, _ string, _ syscall.RawConn) error { return nil }

func dialUDPProtected(network string, laddr, raddr *net.UDPAddr) (*net.UDPConn, error) {
	return net.DialUDP(network, laddr, raddr)
}

func listenUDPProtected(network string, laddr *net.UDPAddr) (*net.UDPConn, error) {
	return net.ListenUDP(network, laddr)
}
