//go:build !linux

package client

func checkDiskSpace(path string, need uint64) error {
	return nil
}

func firmwareApplyRunning() bool { return false }
