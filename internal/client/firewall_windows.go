//go:build windows

package client

import (
	"context"
	"encoding/base64"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf16"
)

const windowsFirewallRuleName = "Snet snetd"

func encodeWindowsPowerShell(script string) string {
	units := utf16.Encode([]rune(script))
	buf := make([]byte, len(units)*2)
	for i, u := range units {
		buf[i*2] = byte(u)
		buf[i*2+1] = byte(u >> 8)
	}
	return base64.StdEncoding.EncodeToString(buf)
}

func runWindowsPowerShell(script string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-EncodedCommand", encodeWindowsPowerShell(script))
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("%w: %s", err, msg)
	}
	return nil
}

// InstallWindowsFirewallRule creates an inbound allow rule for this snetd.exe.
// The file-transfer listener uses an ephemeral TCP port on the WireGuard
// virtual IP, so a program-scoped rule is required instead of a fixed port.
// The rule is idempotent and replaced on upgrade so the program path stays
// current.
func InstallWindowsFirewallRule() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	exe, err = filepath.Abs(exe)
	if err != nil {
		return err
	}
	quoted := strings.ReplaceAll(exe, "'", "''")
	script := fmt.Sprintf(`$ErrorActionPreference = 'Stop'
Get-NetFirewallRule -DisplayName '%s' -ErrorAction SilentlyContinue | Remove-NetFirewallRule -ErrorAction SilentlyContinue
New-NetFirewallRule -DisplayName '%s' -Direction Inbound -Action Allow -Program '%s' -Profile Any -Protocol Any -Enabled True | Out-Null
`, windowsFirewallRuleName, windowsFirewallRuleName, quoted)
	return runWindowsPowerShell(script)
}

func UninstallWindowsFirewallRule() error {
	script := fmt.Sprintf(`$ErrorActionPreference = 'SilentlyContinue'
Get-NetFirewallRule -DisplayName '%s' -ErrorAction SilentlyContinue | Remove-NetFirewallRule -ErrorAction SilentlyContinue
`, windowsFirewallRuleName)
	return runWindowsPowerShell(script)
}

func startPlatformFileTransferFirewall() {
	go func() {
		if err := InstallWindowsFirewallRule(); err != nil {
			log.Printf("windows firewall: ensure inbound rule failed: %v", err)
			return
		}
		log.Printf("windows firewall: inbound rule ensured for snetd.exe")
	}()
}
