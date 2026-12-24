//go:build darwin

package main

import (
	"fmt"
	"math"
	"net"
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"
)

func helperPeerUID(conn net.Conn) (uint32, error) {
	uc, ok := conn.(*net.UnixConn)
	if !ok {
		return 0, fmt.Errorf("unexpected unix connection type")
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return 0, err
	}
	var uid uint32
	var getErr error
	if err := raw.Control(func(fd uintptr) {
		cred, err := unix.GetsockoptXucred(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
		if err != nil {
			getErr = err
			return
		}
		uid = cred.Uid
	}); err != nil {
		return 0, err
	}
	return uid, getErr
}

func helperFreeBytes(dir string) (int64, error) {
	p := filepath.Clean(dir)
	for {
		info, err := os.Stat(p)
		if err == nil && info.IsDir() {
			var st syscall.Statfs_t
			if err := syscall.Statfs(p, &st); err != nil {
				return 0, fmt.Errorf("检查磁盘空间失败：%w", err)
			}
			free := uint64(st.Bavail) * uint64(st.Bsize)
			if free > math.MaxInt64 {
				return math.MaxInt64, nil
			}
			return int64(free), nil
		}
		parent := filepath.Dir(p)
		if parent == p {
			break
		}
		p = parent
	}
	return 0, fmt.Errorf("找不到可用的目录：%s", dir)
}
