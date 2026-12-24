package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"
)

func encodePowerShell(script string) string {
	units := utf16.Encode([]rune(script))
	buf := make([]byte, len(units)*2)
	for i, u := range units {
		buf[i*2] = byte(u)
		buf[i*2+1] = byte(u >> 8)
	}
	return base64.StdEncoding.EncodeToString(buf)
}

func runPowerShellScript(ctx context.Context, script string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-STA", "-WindowStyle", "Hidden", "-ExecutionPolicy", "Bypass", "-EncodedCommand", encodePowerShell(script))
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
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

func runWindowsPicker(ctx context.Context, script string) ([]string, error) {
	tmp, err := os.CreateTemp("", "snet-picker-*.txt")
	if err != nil {
		return nil, err
	}
	outPath := tmp.Name()
	_ = tmp.Close()
	defer os.Remove(outPath)
	quoted := strings.ReplaceAll(outPath, "'", "''")
	full := fmt.Sprintf("$ErrorActionPreference = 'Stop'\n$out = '%s'\n%s\n", quoted, script)
	if err := runPowerShellScript(ctx, full); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		return nil, err
	}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	lines := make([]string, 0, 8)
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			lines = append(lines, line)
		}
	}
	return lines, nil
}

func pickFilesWithNativeDialog(ctx context.Context) ([]string, error) {
	script := `Add-Type -AssemblyName System.Windows.Forms
$paths = @()
$dlg = New-Object System.Windows.Forms.OpenFileDialog
$dlg.Title = '选择要发送的文件'
$dlg.Multiselect = $true
$dlg.CheckFileExists = $true
$dlg.CheckPathExists = $true
$dlg.Filter = '所有文件 (*.*)|*.*'
if ($dlg.ShowDialog() -eq [System.Windows.Forms.DialogResult]::OK) {
  $paths = @($dlg.FileNames)
}
$enc = New-Object System.Text.UTF8Encoding($false)
if ($paths.Count -gt 0) { [System.IO.File]::WriteAllLines($out, [string[]]$paths, $enc) } else { [System.IO.File]::WriteAllText($out, '', $enc) }`
	lines, err := runWindowsPicker(ctx, script)
	if err != nil {
		return nil, err
	}
	paths := make([]string, 0, len(lines))
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		info, statErr := os.Stat(line)
		if statErr != nil || !info.Mode().IsRegular() {
			continue
		}
		paths = append(paths, filepath.Clean(line))
	}
	return paths, nil
}

func pickDirectoryWithNativeDialog(ctx context.Context) (string, error) {
	script := `Add-Type -AssemblyName System.Windows.Forms
$selected = ''
$dlg = New-Object System.Windows.Forms.FolderBrowserDialog
$dlg.Description = '选择接收文件的保存目录'
$dlg.ShowNewFolderButton = $true
if ($dlg.ShowDialog() -eq [System.Windows.Forms.DialogResult]::OK) {
  $selected = $dlg.SelectedPath
}
$enc = New-Object System.Text.UTF8Encoding($false)
[System.IO.File]::WriteAllText($out, $selected, $enc)`
	lines, err := runWindowsPicker(ctx, script)
	if err != nil {
		return "", err
	}
	if len(lines) == 0 {
		return "", nil
	}
	dir := filepath.Clean(lines[0])
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return "", errors.New("选择的目录不可用")
	}
	return dir, nil
}
