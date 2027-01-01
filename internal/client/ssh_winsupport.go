package client

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"golang.org/x/crypto/ssh"
)

func isWindowsPlatform(platform string) bool {
	return strings.EqualFold(strings.TrimSpace(platform), "windows")
}

func psSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

func powershellEncodedCommand(script string) string {
	u := utf16.Encode([]rune(script))
	b := make([]byte, len(u)*2)
	for i, v := range u {
		b[i*2] = byte(v)
		b[i*2+1] = byte(v >> 8)
	}
	return base64.StdEncoding.EncodeToString(b)
}

func runRemoteWindowsPowerShell(client *ssh.Client, script, stdin string) ([]byte, error) {
	encoded := powershellEncodedCommand(script)
	var lastErr error
	for _, exe := range []string{"powershell.exe", "pwsh.exe"} {
		sess, err := client.NewSession()
		if err != nil {
			lastErr = err
			continue
		}
		if stdin != "" {
			sess.Stdin = strings.NewReader(stdin)
		}
		out, err := sess.CombinedOutput(exe + " -NoProfile -NonInteractive -EncodedCommand " + encoded)
		_ = sess.Close()
		if err == nil {
			return out, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = errors.New("PowerShell 不可用")
	}
	return nil, lastErr
}

func windowsTempDir(client *ssh.Client) string {
	out, err := runRemoteWindowsPowerShell(client, "[Console]::Out.Write([IO.Path]::GetTempPath())", "")
	if err == nil {
		dir := strings.TrimSpace(string(out))
		if dir != "" {
			if !strings.HasSuffix(dir, "\\") && !strings.HasSuffix(dir, "/") {
				dir += "\\"
			}
			return dir
		}
	}
	return "C:\\Windows\\Temp\\"
}

func windowsWriteTempFile(client *ssh.Client, target, content string) error {
	enc := "(New-Object System.Text.UTF8Encoding($false))"
	if strings.HasSuffix(strings.ToLower(target), ".ps1") {
		// Windows PowerShell 5.1 needs a BOM to treat script files as UTF-8.
		enc = "(New-Object System.Text.UTF8Encoding($true))"
	} else {
		// .cmd batch files are parsed with the system ANSI code page; a BOM
		// would break the first line.
		enc = "[System.Text.Encoding]::Default"
	}
	script := "[IO.File]::WriteAllText(" + psSingleQuote(target) + ",[Console]::In.ReadToEnd()," + enc + ")"
	_, err := runRemoteWindowsPowerShell(client, script, content)
	return err
}

func windowsDeleteFile(client *ssh.Client, target string) {
	_, _ = runRemoteWindowsPowerShell(client, "Remove-Item -LiteralPath "+psSingleQuote(target)+" -Force -ErrorAction SilentlyContinue", "")
}

func (a *sshAISession) windowsShellKind(client *ssh.Client) string {
	a.mu.Lock()
	if a.windowsShellChecked {
		v := a.windowsShell
		a.mu.Unlock()
		return v
	}
	a.mu.Unlock()
	kind := "cmd"
	out, err := runRemoteWindowsPowerShell(client, "$s=(Get-ItemProperty -Path 'HKLM:\\SOFTWARE\\OpenSSH' -Name DefaultShell -ErrorAction SilentlyContinue).DefaultShell; if ($s) { [Console]::Out.Write($s) }", "")
	if err == nil {
		low := strings.ToLower(strings.TrimSpace(string(out)))
		if strings.Contains(low, "powershell") || strings.Contains(low, "pwsh") {
			kind = "powershell"
		} else if strings.Contains(low, "cmd.exe") || low == "" {
			kind = "cmd"
		} else {
			kind = "cmd"
		}
	}
	a.mu.Lock()
	a.windowsShell = kind
	a.windowsShellChecked = true
	a.mu.Unlock()
	return kind
}

func (a *sshAISession) currentWindowsShell() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.windowsShellChecked {
		return ""
	}
	return a.windowsShell
}

func buildWindowsPowerShellScript(cwd, command string) string {
	var b strings.Builder
	if cwd == "" || cwd == "~" {
		b.WriteString("Set-Location -LiteralPath $HOME\n")
	} else {
		b.WriteString("if (Test-Path -LiteralPath " + psSingleQuote(cwd) + ") { Set-Location -LiteralPath " + psSingleQuote(cwd) + " } else { Set-Location -LiteralPath $HOME }\n")
	}
	b.WriteString(command)
	if !strings.HasSuffix(command, "\n") {
		b.WriteString("\n")
	}
	return b.String()
}

func buildWindowsPowerShellInjection(token, scriptPath string) string {
	q := psSingleQuote(scriptPath)
	return fmt.Sprintf("$global:LASTEXITCODE=$null; $__snet_t='%s'; $__e=[char]27; $__b=[char]7; [Console]::Write(\"$__e]9;SNET_START;${__snet_t}${__b}\"); . %s; $__snet_ok=$?; if ($null -ne $LASTEXITCODE) { $__snet_rc=$LASTEXITCODE } elseif ($__snet_ok) { $__snet_rc=0 } else { $__snet_rc=1 }; Remove-Item -LiteralPath %s -Force -ErrorAction SilentlyContinue; $__snet_cwd=(Get-Location).Path; [Console]::Write(\"$__e]9;SNET_END;${__snet_t};${__snet_rc};${__snet_cwd}${__b}\")\n", token, q, q)
}

func cmdBatchPath(s string) string {
	return strings.ReplaceAll(s, "%", "%%")
}

func buildWindowsCmdScript(token, cwd, command string) string {
	var b strings.Builder
	b.WriteString("@echo off\r\n")
	if cwd == "" || cwd == "~" {
		b.WriteString("cd /d \"%USERPROFILE%\"\r\n")
	} else {
		b.WriteString("cd /d \"" + cmdBatchPath(cwd) + "\" 2>nul || cd /d \"%USERPROFILE%\"\r\n")
	}
	b.WriteString("echo __SNET_AI_START__" + token + "__\r\n")
	b.WriteString(command)
	if !strings.HasSuffix(command, "\n") {
		b.WriteString("\r\n")
	}
	b.WriteString("set \"__snet_rc=%errorlevel%\"\r\n")
	b.WriteString("echo __SNET_AI_END__" + token + "__%__snet_rc%__%CD%\r\n")
	return b.String()
}

func buildWindowsCmdInjection(scriptPath string) string {
	return "call \"" + scriptPath + "\" & del /f /q \"" + scriptPath + "\"\n"
}

func (a *sshAISession) interruptWindowsPTY(ex *aiPTYExec, reason string) aiPTYResult {
	s := a.s
	_ = s.writeInputRaw("\x03")
	timer := time.NewTimer(2500 * time.Millisecond)
	defer timer.Stop()
	select {
	case res := <-ex.done:
		if res.exitCode == 0 {
			res.exitCode = 130
		}
		if res.errMsg == "" {
			res.errMsg = reason
		}
		return res
	case <-timer.C:
		s.abortAIPTY(ex)
		_ = s.writeInputRaw("\x03")
		raw := ""
		s.ptyMu.Lock()
		raw = ex.raw.String()
		s.ptyMu.Unlock()
		return aiPTYResult{exitCode: -1, output: raw, errMsg: reason}
	}
}

func (a *sshAISession) runSSHCommandWindowsInPTY(ctx context.Context, client *ssh.Client, id, command string, timeoutSec int) (aiCommandOutcome, bool) {
	s := a.s
	s.mu.Lock()
	shell := s.shell
	stdin := s.stdin
	closed := s.closed
	s.mu.Unlock()
	if closed || shell == nil || stdin == nil {
		return aiCommandOutcome{}, false
	}
	shellKind := a.windowsShellKind(client)
	tempDir := windowsTempDir(client)
	if tempDir == "" {
		return aiCommandOutcome{}, false
	}
	token := randomToken()
	ext := ".ps1"
	if shellKind == "cmd" {
		ext = ".cmd"
	}
	scriptPath := strings.TrimRight(tempDir, "\\/") + "\\snet-ai-" + token + ext
	var script string
	if shellKind == "powershell" {
		script = buildWindowsPowerShellScript(a.currentCwd(), command)
	} else {
		script = buildWindowsCmdScript(token, a.currentCwd(), command)
	}
	if err := windowsWriteTempFile(client, scriptPath, script); err != nil {
		log.Printf("windows ai: write script failed: %v", err)
		return aiCommandOutcome{}, false
	}
	ex := newAIPTYExec(id, token, command)
	if shellKind == "cmd" {
		ex.useCmdMarkers()
	}
	s.ptyMu.Lock()
	if s.aiPTY != nil || s.closed {
		s.ptyMu.Unlock()
		windowsDeleteFile(client, scriptPath)
		return aiCommandOutcome{}, false
	}
	s.aiPTY = ex
	s.ptyMu.Unlock()
	s.setAITerminalLocked(true)
	inject := buildWindowsPowerShellInjection(token, scriptPath)
	if shellKind == "cmd" {
		inject = buildWindowsCmdInjection(scriptPath)
	}
	if err := s.writeInputRaw(inject); err != nil {
		s.abortAIPTY(ex)
		windowsDeleteFile(client, scriptPath)
		return aiCommandOutcome{}, false
	}
	startTimer := time.NewTimer(3 * time.Second)
	select {
	case <-ex.started:
		startTimer.Stop()
	case <-startTimer.C:
		_ = s.writeInputRaw("\x03")
		s.abortAIPTY(ex)
		windowsDeleteFile(client, scriptPath)
		return aiCommandOutcome{}, false
	case <-ctx.Done():
		startTimer.Stop()
		_ = s.writeInputRaw("\x03")
		s.abortAIPTY(ex)
		windowsDeleteFile(client, scriptPath)
		return aiCommandOutcome{exitCode: -1, errMsg: "已取消"}, true
	}
	timer := time.NewTimer(time.Duration(timeoutSec) * time.Second)
	defer timer.Stop()
	var res aiPTYResult
	select {
	case res = <-ex.done:
	case <-timer.C:
		select {
		case res = <-ex.done:
		default:
			res = a.interruptWindowsPTY(ex, "命令超时")
			windowsDeleteFile(client, scriptPath)
		}
	case <-ctx.Done():
		select {
		case res = <-ex.done:
		default:
			res = a.interruptWindowsPTY(ex, "已取消")
			windowsDeleteFile(client, scriptPath)
		}
	}
	return aiCommandOutcome{exitCode: res.exitCode, cwd: res.cwd, output: res.output, errMsg: res.errMsg}, true
}

func buildWindowsPowerShellMarkedScript(cwd, command string) string {
	var b strings.Builder
	if cwd == "" || cwd == "~" {
		b.WriteString("Set-Location -LiteralPath $HOME\n")
	} else {
		b.WriteString("if (Test-Path -LiteralPath " + psSingleQuote(cwd) + ") { Set-Location -LiteralPath " + psSingleQuote(cwd) + " } else { Set-Location -LiteralPath $HOME }\n")
	}
	b.WriteString("$global:LASTEXITCODE=$null\n")
	b.WriteString(command)
	if !strings.HasSuffix(command, "\n") {
		b.WriteString("\n")
	}
	b.WriteString("$__snet_ok=$?; if ($null -ne $LASTEXITCODE) { $__snet_rc=$LASTEXITCODE } elseif ($__snet_ok) { $__snet_rc=0 } else { $__snet_rc=1 }\n")
	b.WriteString("[Console]::Out.WriteLine('')\n")
	b.WriteString("[Console]::Out.WriteLine('__SNET_CWD__' + (Get-Location).Path)\n")
	b.WriteString("[Console]::Out.WriteLine('__SNET_RC__' + $__snet_rc)\n")
	return b.String()
}

func buildWindowsCmdMarkedScript(cwd, command string) string {
	var b strings.Builder
	b.WriteString("@echo off\r\n")
	if cwd == "" || cwd == "~" {
		b.WriteString("cd /d \"%USERPROFILE%\"\r\n")
	} else {
		b.WriteString("cd /d \"" + cmdBatchPath(cwd) + "\" 2>nul || cd /d \"%USERPROFILE%\"\r\n")
	}
	b.WriteString(command)
	if !strings.HasSuffix(command, "\n") {
		b.WriteString("\r\n")
	}
	b.WriteString("set \"__snet_rc=%errorlevel%\"\r\n")
	b.WriteString("echo.\r\n")
	b.WriteString("echo __SNET_CWD__%CD%\r\n")
	b.WriteString("echo __SNET_RC__%__snet_rc%\r\n")
	return b.String()
}

func (a *sshAISession) runSSHCommandWindowsExec(ctx context.Context, client *ssh.Client, id, command string, timeoutSec int, started time.Time) string {
	shellKind := a.windowsShellKind(client)
	var runCmd string
	var tempPath string
	if shellKind == "powershell" {
		script := buildWindowsPowerShellMarkedScript(a.currentCwd(), command)
		runCmd = "powershell.exe -NoProfile -NonInteractive -EncodedCommand " + powershellEncodedCommand(script)
	} else {
		tempDir := windowsTempDir(client)
		token := randomToken()
		tempPath = strings.TrimRight(tempDir, "\\/") + "\\snet-ai-exec-" + token + ".cmd"
		script := buildWindowsCmdMarkedScript(a.currentCwd(), command)
		if err := windowsWriteTempFile(client, tempPath, script); err != nil {
			return a.finishAICommand(id, command, started, aiCommandOutcome{exitCode: -1, errMsg: "写入 Windows 临时脚本失败：" + err.Error()})
		}
		ps := `& cmd.exe /d /s /c ('call "' + ` + psSingleQuote(tempPath) + ` + '"'); Remove-Item -LiteralPath ` + psSingleQuote(tempPath) + ` -Force -ErrorAction SilentlyContinue`
		runCmd = "powershell.exe -NoProfile -NonInteractive -EncodedCommand " + powershellEncodedCommand(ps)
	}
	session, err := client.NewSession()
	if err != nil {
		return a.finishAICommand(id, command, started, aiCommandOutcome{exitCode: -1, errMsg: "创建命令通道失败：" + err.Error()})
	}
	defer session.Close()
	stdout, err := session.StdoutPipe()
	if err != nil {
		return a.finishAICommand(id, command, started, aiCommandOutcome{exitCode: -1, errMsg: err.Error()})
	}
	stderr, err := session.StderrPipe()
	if err != nil {
		return a.finishAICommand(id, command, started, aiCommandOutcome{exitCode: -1, errMsg: err.Error()})
	}
	if err := session.Start(runCmd); err != nil {
		if tempPath != "" {
			windowsDeleteFile(client, tempPath)
		}
		return a.finishAICommand(id, command, started, aiCommandOutcome{exitCode: -1, errMsg: "启动命令失败：" + err.Error()})
	}
	var mu sync.Mutex
	var buf bytes.Buffer
	var readers sync.WaitGroup
	emit := func(data []byte) {
		if len(data) > 0 {
			mu.Lock()
			if buf.Len() < 1024*1024 {
				buf.Write(data)
			}
			mu.Unlock()
			a.s.appendAICommandOutput(id, data)
		}
	}
	read := func(r io.Reader) {
		defer readers.Done()
		chunk := make([]byte, 4096)
		for {
			n, err := r.Read(chunk)
			if n > 0 {
				emit(chunk[:n])
			}
			if err != nil {
				return
			}
		}
	}
	readers.Add(2)
	go read(stdout)
	go read(stderr)
	waitDone := make(chan error, 1)
	go func() { waitDone <- session.Wait() }()
	timer := time.NewTimer(time.Duration(timeoutSec) * time.Second)
	defer timer.Stop()
	exitCode := 0
	var waitErr error
	select {
	case waitErr = <-waitDone:
	case <-timer.C:
		_ = session.Close()
		waitErr = errors.New("命令超时")
	case <-ctx.Done():
		_ = session.Close()
		waitErr = errors.New("已取消")
	}
	readers.Wait()
	if waitErr != nil {
		exitCode = -1
	}
	mu.Lock()
	raw := buf.String()
	mu.Unlock()
	cwd, rc, clean := parseAICommandMarkers(raw)
	if rc >= 0 {
		exitCode = rc
	}
	errMsg := ""
	if waitErr != nil {
		errMsg = waitErr.Error()
	}
	return a.finishAICommand(id, command, started, aiCommandOutcome{exitCode: exitCode, cwd: cwd, output: clean, errMsg: errMsg})
}

var (
	windowsHighPatterns = []struct {
		re   *regexp.Regexp
		risk string
	}{
		{regexp.MustCompile(`(?i)(^|[;&|]\s*)(del|erase|rd|rmdir|diskpart|bcdedit|shutdown|restart-computer|stop-computer|taskkill|stop-process|remove-item|clear-disk|remove-partition|format-volume|initialize-disk|clear-content)\b`), "包含删除、磁盘写入或停止系统等破坏性操作"},
		{regexp.MustCompile(`(?i)(^|[;&|]\s*)format(\.com)?(\s|$)`), "包含格式化磁盘等破坏性操作"},
		{regexp.MustCompile(`(?i)\b(remove-item|stop-process|restart-service|stop-service|set-service|new-service|set-executionpolicy|enable-psremoting|remove-windowscapability|add-windowscapability|new-localuser|set-localuser|remove-localuser|add-localgroupmember|remove-localgroupmember|invoke-expression|iex|invoke-command|start-process|format-volume|clear-disk|initialize-disk|remove-partition)\b`), "将执行变更、提权或动态脚本命令"},
		{regexp.MustCompile(`(?i)(^|[;&|]\s*)(reg(\.exe)?\s+(add|delete|import)|schtasks(\.exe)?\s+/(create|delete|change|run)|sc(\.exe)?\s+(create|delete|config|start|stop)|netsh\s+.*(set|add|delete|advfirewall\s+set)|set-netfirewallprofile|new-netfirewallrule|remove-netfirewallrule)\b`), "将修改注册表、计划任务、服务或防火墙配置"},
		{regexp.MustCompile(`(?i)(^|[;&|]\s*)(winget\s+(install|uninstall|upgrade)|choco\s+(install|uninstall|upgrade)|msiexec\b)`), "将安装或卸载软件"},
	}
	windowsModifyPatterns = []struct {
		re   *regexp.Regexp
		risk string
	}{
		{regexp.MustCompile(`(?i)(^|[;&|]\s*)(copy|copy-item|xcopy|robocopy|move|move-item|mkdir|md|ren|rename|rename-item|new-item|set-content|add-content|out-file|tee-object|setx|set-itemproperty|new-itemproperty|icacls|takeown|attrib|expand-archive|compress-archive)\b`), "将修改文件或目录"},
		{regexp.MustCompile(`(?i)(^|[^>])>>?\s*[^\s&]`), "将写入或覆盖文件"},
	}
)

func sshCommandNeedsApprovalForPlatform(command, mode, platform string) (bool, string) {
	if isWindowsPlatform(platform) {
		return sshCommandNeedsApprovalWindows(command, mode)
	}
	return sshCommandNeedsApproval(command, mode)
}

func sshCommandNeedsApprovalWindows(command, mode string) (bool, string) {
	cmd := strings.TrimSpace(command)
	mode = strings.ToLower(strings.TrimSpace(mode))
	if cmd == "" {
		return false, ""
	}
	if mode == "always" {
		return true, "当前策略要求每条命令都确认"
	}
	for _, p := range append(append([]struct {
		re   *regexp.Regexp
		risk string
	}{}, sshHighRiskPatterns...), windowsHighPatterns...) {
		if p.re.MatchString(cmd) {
			return true, p.risk
		}
	}
	if isReadOnlyWindowsCommand(cmd) {
		return false, ""
	}
	if mode == "auto" {
		return false, ""
	}
	for _, p := range append(append([]struct {
		re   *regexp.Regexp
		risk string
	}{}, sshModifyPatterns...), windowsModifyPatterns...) {
		if p.re.MatchString(cmd) {
			return true, p.risk
		}
	}
	return true, "尚未归类的 Windows 命令，确认后执行"
}

func splitWindowsSegments(cmd string) ([]string, bool) {
	var parts []string
	var cur strings.Builder
	var quote byte
	for i := 0; i < len(cmd); i++ {
		c := cmd[i]
		if quote != 0 {
			cur.WriteByte(c)
			if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case '\'', '"':
			quote = c
			cur.WriteByte(c)
		case ';', '|':
			part := strings.TrimSpace(cur.String())
			if part == "" {
				return nil, false
			}
			parts = append(parts, part)
			cur.Reset()
		case '&':
			if i+1 < len(cmd) && cmd[i+1] == '&' {
				part := strings.TrimSpace(cur.String())
				if part == "" {
					return nil, false
				}
				parts = append(parts, part)
				cur.Reset()
				i++
			} else {
				return nil, false
			}
		default:
			cur.WriteByte(c)
		}
	}
	if quote != 0 {
		return nil, false
	}
	part := strings.TrimSpace(cur.String())
	if part == "" {
		return nil, false
	}
	parts = append(parts, part)
	return parts, true
}

func isReadOnlyWindowsCommand(command string) bool {
	cmd := strings.TrimSpace(command)
	if cmd == "" || strings.Contains(cmd, "$(") || strings.Contains(cmd, "::") || strings.ContainsAny(cmd, "`\n\r<>") {
		return false
	}
	parts, ok := splitWindowsSegments(cmd)
	if !ok || len(parts) == 0 {
		return false
	}
	for _, part := range parts {
		if !isReadOnlyWindowsSegment(part) {
			return false
		}
	}
	return true
}

func isReadOnlyWindowsSegment(seg string) bool {
	fields := strings.Fields(strings.TrimSpace(seg))
	if len(fields) == 0 {
		return false
	}
	base := strings.ToLower(fields[0])
	if idx := strings.LastIndexAny(base, "\\/"); idx >= 0 {
		base = base[idx+1:]
	}
	base = strings.TrimSuffix(base, ".exe")
	low := strings.ToLower(seg)
	switch {
	case strings.HasPrefix(base, "get-"), strings.HasPrefix(base, "test-"), strings.HasPrefix(base, "resolve-"),
		strings.HasPrefix(base, "measure-"), strings.HasPrefix(base, "select-"), strings.HasPrefix(base, "where-"),
		strings.HasPrefix(base, "sort-"), strings.HasPrefix(base, "group-"), strings.HasPrefix(base, "format-"),
		strings.HasPrefix(base, "convertto-"), strings.HasPrefix(base, "convertfrom-"), strings.HasPrefix(base, "compare-"),
		strings.HasPrefix(base, "find-"), strings.HasPrefix(base, "show-"):
		if base == "get-credential" || base == "get-help" && strings.Contains(low, " -online") {
			return false
		}
		return true
	case base == "out-string" || base == "write-output" || base == "write-host" || base == "cd" || base == "set-location" || base == "sl":
		return true
	case base == "dir", base == "type", base == "findstr", base == "tree", base == "where", base == "whoami",
		base == "hostname", base == "ver", base == "systeminfo", base == "ipconfig", base == "tasklist",
		base == "driverquery", base == "chcp", base == "echo", base == "nslookup", base == "tracert",
		base == "traceroute", base == "netstat":
		return true
	case base == "route":
		return !containsAnyLower(low, " add", " delete", " del", " change", " flush")
	case base == "arp":
		return !containsAnyLower(low, " -s", " -d")
	case base == "ping":
		return hasFlagToken(fields, "-n") || hasFlagToken(fields, "-t")
	case base == "sc":
		return len(fields) >= 2 && isOneOf(strings.ToLower(fields[1]), "query", "queryex", "qc")
	case base == "reg":
		return len(fields) >= 2 && strings.EqualFold(fields[1], "query")
	case base == "schtasks":
		return hasFlagToken(fields, "/query", "-query")
	case base == "wmic":
		return (strings.Contains(low, " get ") || strings.Contains(low, " list ")) && !containsAnyLower(low, " call ", " delete ", " create ", " set ")
	case base == "net":
		if len(fields) < 2 {
			return true
		}
		sub := strings.ToLower(fields[1])
		if sub == "view" || sub == "statistics" {
			return true
		}
		if sub == "share" {
			return len(fields) <= 2
		}
		if sub == "user" || sub == "localgroup" {
			return len(fields) <= 2 || (len(fields) == 3 && !strings.HasPrefix(fields[2], "/") && !strings.Contains(fields[2], "="))
		}
		return false
	case base == "netsh":
		return len(fields) >= 2 && strings.EqualFold(fields[1], "show")
	case base == "winget":
		return len(fields) >= 2 && isOneOf(strings.ToLower(fields[1]), "list", "show", "search")
	case base == "choco":
		return len(fields) >= 2 && isOneOf(strings.ToLower(fields[1]), "list", "search", "info")
	}
	return false
}
