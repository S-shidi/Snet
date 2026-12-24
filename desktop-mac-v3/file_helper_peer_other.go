//go:build !darwin

package main

import (
	"errors"
	"net"
)

func helperPeerUID(_ net.Conn) (uint32, error) { return 0, nil }

func helperFreeBytes(_ string) (int64, error) {
	return 0, errors.New("文件助手仅支持 macOS")
}
