//go:build windows

package client

import (
	"errors"
	"fmt"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

const windowsOpenSSHInstallCommand = "Add-WindowsCapability -Online -Name OpenSSH.Server~~~~0.0.1.0; Start-Service sshd; Set-Service sshd -StartupType Automatic"
const windowsOpenSSHStartCommand = "Start-Service sshd; Set-Service sshd -StartupType Automatic"

func platformLocalSSHDFailure(port int) localSSHDFailure {
	generic := localSSHDFailure{
		Problem: fmt.Sprintf("未检测到本机 SSH 服务（端口 %d）", port),
		Hint:    "请确认已安装并启动 OpenSSH 服务器，然后点击「重新检测」。",
		Command: windowsOpenSSHInstallCommand,
	}
	m, err := mgr.Connect()
	if err != nil {
		return generic
	}
	defer m.Disconnect()
	s, err := m.OpenService("sshd")
	if err != nil {
		if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
			return localSSHDFailure{
				Problem: "未安装本机 OpenSSH 服务器",
				Hint:    "请以管理员身份在 PowerShell 执行安装命令，完成后点击「重新检测」。",
				Command: windowsOpenSSHInstallCommand,
			}
		}
		return generic
	}
	defer s.Close()
	st, err := s.Query()
	if err != nil {
		return generic
	}
	switch st.State {
	case svc.Stopped, svc.StopPending:
		return localSSHDFailure{
			Problem: "本机 SSH 服务（sshd）未启动",
			Hint:    "请以管理员身份在 PowerShell 执行启动命令，完成后点击「重新检测」。",
			Command: windowsOpenSSHStartCommand,
		}
	case svc.Running:
		return localSSHDFailure{
			Problem: fmt.Sprintf("本机 SSH 服务已运行，但未监听端口 %d", port),
			Hint:    "请确认 sshd 配置，或修改上方的「本机 sshd 端口」后点击「重新检测」。",
		}
	default:
		return generic
	}
}
