//go:build windows

package client

import (
	"errors"
	"fmt"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

func sshLocalSSHDHint(port int) string {
	const installHint = "。Windows 默认未启用 OpenSSH 服务器：请以管理员身份运行 PowerShell，执行 Add-WindowsCapability -Online -Name OpenSSH.Server~~~~0.0.1.0；Start-Service sshd；Set-Service sshd -StartupType Automatic"
	m, err := mgr.Connect()
	if err != nil {
		return installHint
	}
	defer m.Disconnect()
	s, err := m.OpenService("sshd")
	if err != nil {
		if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
			return "。Windows 未安装 OpenSSH 服务器：" + "请以管理员身份运行 PowerShell，执行 Add-WindowsCapability -Online -Name OpenSSH.Server~~~~0.0.1.0；Start-Service sshd；Set-Service sshd -StartupType Automatic"
		}
		return installHint
	}
	defer s.Close()
	st, err := s.Query()
	if err == nil {
		switch st.State {
		case svc.Stopped, svc.StopPending:
			return "。Windows 的 OpenSSH 服务器服务 sshd 未启动，请以管理员身份运行 PowerShell：Start-Service sshd；Set-Service sshd -StartupType Automatic"
		case svc.Running:
			return fmt.Sprintf("。Windows 的 OpenSSH 服务器服务 sshd 正在运行，请确认其监听本机端口 %d", port)
		}
	}
	return installHint
}
