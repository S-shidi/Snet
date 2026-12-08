//go:build linux

package client

import (
	"fmt"
	"syscall"
)

func checkDiskSpace(path string, need uint64) error {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return fmt.Errorf("检查磁盘空间失败: %w", err)
	}
	free := uint64(st.Bavail) * uint64(st.Bsize)
	if free < need {
		return fmt.Errorf("磁盘空间不足: 剩余 %d MB，需要 %d MB", free>>20, need>>20)
	}
	return nil
}
