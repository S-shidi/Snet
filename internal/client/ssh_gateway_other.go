//go:build !windows

package client

import "fmt"

func platformLocalSSHDFailure(port int) localSSHDFailure {
	return localSSHDFailure{
		Problem: fmt.Sprintf("未检测到本机 SSH 服务（端口 %d）", port),
		Hint:    "请确认 sshd 已安装并启动，然后点击「重新检测」。",
	}
}
