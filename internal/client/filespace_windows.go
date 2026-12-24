//go:build windows

package client

import (
	"fmt"
	"math"

	"golang.org/x/sys/windows"
)

func freeDiskBytes(path string) (int64, error) {
	dir, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, fmt.Errorf("检查磁盘空间失败：%w", err)
	}
	var free, total, totalFree uint64
	if err := windows.GetDiskFreeSpaceEx(dir, &free, &total, &totalFree); err != nil {
		return 0, fmt.Errorf("检查磁盘空间失败：%w", err)
	}
	if free > math.MaxInt64 {
		return math.MaxInt64, nil
	}
	return int64(free), nil
}
