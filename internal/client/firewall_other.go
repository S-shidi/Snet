//go:build !windows

package client

// InstallWindowsFirewallRule is only meaningful on Windows.
func InstallWindowsFirewallRule() error { return nil }

// UninstallWindowsFirewallRule is only meaningful on Windows.
func UninstallWindowsFirewallRule() error { return nil }

func startPlatformFileTransferFirewall() {}
