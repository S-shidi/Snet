//go:build !windows

package client

func sshLocalSSHDHint(port int) string { return "" }
