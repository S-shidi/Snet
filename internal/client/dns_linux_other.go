//go:build !linux

package client

func applyDNSLinux(settings []dnsSetting) error { return nil }

func restoreLinuxDNS() {}
