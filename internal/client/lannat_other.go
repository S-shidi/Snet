//go:build (!linux && !darwin) || android

package client

import "errors"

func lanNATSupported() bool { return false }

func setupLANNAT(_ []lanNATSpec, _ []string) error {
	return errors.New("当前系统不支持 LAN NAT")
}

func teardownLANNAT() error { return nil }
