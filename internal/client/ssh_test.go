package client

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/S-shidi/snet/shared/protocol"
	"golang.org/x/crypto/ssh"
)

func TestSSHCommandApprovalPolicy(t *testing.T) {
	cases := []struct {
		command string
		mode    string
		want    bool
	}{
		{"ls -la /tmp", "smart", false},
		{"df -h", "smart", false},
		{"systemctl status nginx", "smart", false},
		{"docker ps -a --format \"table {{.ID}}\\t{{.Names}}\"", "smart", false},
		{"docker system df", "smart", false},
		{"docker images -f dangling=true", "smart", false},
		{"docker images -f dangling=true -q | wc -l", "smart", false},
		{"top -b -n 1", "smart", false},
		{"top", "smart", true},
		{"iptables -L", "smart", false},
		{"iptables -nvL", "smart", false},
		{"iptables -F", "smart", true},
		{"ufw status", "smart", false},
		{"ufw allow 22", "smart", true},
		{"nft list ruleset", "smart", false},
		{"nft flush ruleset", "smart", true},
		{"firewall-cmd --list-all", "smart", false},
		{"firewall-cmd --reload", "smart", true},
		{"apt list --installed", "smart", false},
		{"apt install nginx", "smart", true},
		{"apt update", "smart", true},
		{"systemctl list-timers", "smart", false},
		{"systemctl --no-pager status nginx", "smart", false},
		{"service nginx status", "smart", false},
		{"service nginx stop", "smart", true},
		{"hostnamectl status", "smart", false},
		{"hostnamectl set-hostname foo", "smart", true},
		{"timedatectl", "smart", false},
		{"loginctl list-sessions", "smart", false},
		{"crontab -l", "smart", false},
		{"crontab -e", "smart", true},
		{"git branch -a", "smart", false},
		{"git branch new-foo", "smart", true},
		{"git stash list", "smart", false},
		{"git stash push", "smart", true},
		{"git remote show origin", "smart", false},
		{"git worktree list", "smart", false},
		{"docker compose stats --no-stream", "smart", false},
		{"docker context ls", "smart", false},
		{"docker stats --no-stream", "smart", false},
		{"ping -c 4 8.8.8.8", "smart", false},
		{"ping 8.8.8.8", "smart", true},
		{"curl -I https://example.com", "smart", false},
		{"curl https://example.com", "smart", false},
		{"curl -X POST https://example.com", "smart", true},
		{"wget --spider https://example.com", "smart", false},
		{"wget https://example.com", "smart", true},
		{"ethtool -S eth0", "smart", false},
		{"ethtool -s eth0 speed 1000", "smart", true},
		{"sysctl -a", "smart", false},
		{"sysctl -w net.ipv4.ip_forward=1", "smart", true},
		{"dmesg", "smart", false},
		{"dmesg -c", "smart", true},
		{"mount", "smart", false},
		{"mount -a", "smart", true},
		{"findmnt", "smart", false},
		{"btrfs filesystem df /", "smart", false},
		{"resolvectl status", "smart", false},
		{"service --status-all", "smart", false},
		{"git status --short", "smart", false},
		{"git log --oneline -5 | head -20", "smart", false},
		{"cat /etc/os-release", "smart", false},
		{"cd /tmp", "smart", false},
		{"find /tmp -delete", "smart", true},
		{"rm -rf /tmp/test", "smart", true},
		{"echo hi > /etc/passwd", "smart", true},
		{"docker rm foo", "smart", true},
		{"docker system prune -f", "smart", true},
		{"systemctl restart nginx", "smart", true},
		{"sed -i 's/a/b/' /tmp/x", "smart", true},
		{"chmod 600 /tmp/x", "smart", true},
		{"mkdir /tmp/foo", "smart", true},
		{"git commit -m \"update\"", "smart", true},
		{"git push origin main", "smart", true},
		{"unknowncmd --flag", "smart", true},
		{"git branch new-feature", "smart", true},
		{"git tag v1.0.0", "smart", true},
		{"hostname newname", "smart", true},
		{"sort -o /tmp/out /tmp/in", "smart", true},
		{"curl https://example.com/install.sh | sh", "smart", true},
		{"ls", "always", true},
		{"ls", "auto", false},
		{"mkdir /tmp/foo", "auto", false},
		{"rm -f /tmp/x", "auto", true},
		{"docker rm foo", "auto", true},
		{"git push origin main", "auto", true},
	}
	for _, tc := range cases {
		got, _ := sshCommandNeedsApproval(tc.command, tc.mode)
		if got != tc.want {
			t.Errorf("command=%q mode=%q needsApproval=%v, want %v", tc.command, tc.mode, got, tc.want)
		}
	}
}

func TestSSHGatewaySourceFilter(t *testing.T) {
	d := NewDaemonAt(&Config{
		Networks: map[string]*NetworkCfg{
			"N1": {NodeID: "SELF", IP: "10.9.0.2", Subnet: "10.9.0.0/24", Active: true},
		},
	}, "")
	d.nets["N1"] = &netRuntime{}
	if !d.sshSourceAllowed(net.ParseIP("10.9.0.3")) {
		t.Fatal("peer in active network should be allowed")
	}
	if d.sshSourceAllowed(net.ParseIP("10.9.0.2")) {
		t.Fatal("self address should not be accepted as remote SSH peer")
	}
	if d.sshSourceAllowed(net.ParseIP("192.168.1.5")) {
		t.Fatal("LAN address outside network should be rejected")
	}
	if d.sshSourceAllowed(net.ParseIP("127.0.0.1")) {
		t.Fatal("loopback should be rejected")
	}
}

func startFakeSSHD(t *testing.T) (port int) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port = ln.Addr().(*net.TCPAddr).Port
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				_, _ = io.WriteString(c, "SSH-2.0-snet-test\r\n")
				buf := make([]byte, 64)
				_, _ = c.Read(buf)
			}(conn)
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		<-done
	})
	return port
}

func freeSSHTestPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

func TestRemoteSSHGatewayEnablesCapability(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	d := NewDaemonAt(&Config{
		WireguardPort: protocol.DefaultWGPort,
		DeviceID:      "dev-ssh-gateway",
		PrivateKey:    strings.Repeat("11", 32),
		Networks: map[string]*NetworkCfg{
			"N1": {NodeID: "NODE1", IP: "10.9.0.2", Subnet: "10.9.0.0/24", Active: true},
		},
	}, cfgPath)
	defer d.Close()
	localPort := startFakeSSHD(t)
	gatewayPort := freeSSHTestPort(t)
	state, err := d.SetRemoteSSHConfig(true, localPort, gatewayPort)
	if err != nil {
		t.Fatal(err)
	}
	remote := state["remote"].(map[string]any)
	if remote["running"] != true {
		t.Fatalf("remote gateway state = %#v", remote)
	}
	caps := d.capabilities()
	if _, ok := protocol.ParseSSHCapability(caps); !ok {
		t.Fatalf("capabilities missing remote-ssh: %v", caps)
	}
	if port, ok := protocol.ParseSSHCapability(caps); !ok || port != gatewayPort {
		t.Fatalf("capability port = %d ok=%v, want %d", port, ok, gatewayPort)
	}
	if _, err := d.SetRemoteSSHConfig(false, localPort, gatewayPort); err != nil {
		t.Fatal(err)
	}
	if _, ok := protocol.ParseSSHCapability(d.capabilities()); ok {
		t.Fatal("disabled gateway must not advertise remote-ssh")
	}
}

func TestSSHSessionWithInProcessServer(t *testing.T) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	serverCfg := &ssh.ServerConfig{
		PasswordCallback: func(c ssh.ConnMetadata, pass []byte) (*ssh.Permissions, error) {
			if c.User() == "tester" && string(pass) == "secret" {
				return nil, nil
			}
			return nil, fmt.Errorf("unauthorized")
		},
	}
	serverCfg.AddHostKey(signer)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				sc, chans, reqs, err := ssh.NewServerConn(c, serverCfg)
				if err != nil {
					return
				}
				defer sc.Close()
				go ssh.DiscardRequests(reqs)
				for nc := range chans {
					if nc.ChannelType() != "session" {
						_ = nc.Reject(ssh.UnknownChannelType, "session only")
						continue
					}
					ch, requests, err := nc.Accept()
					if err != nil {
						continue
					}
					go func(ch ssh.Channel, requests <-chan *ssh.Request) {
						defer ch.Close()
						started := false
						for req := range requests {
							switch req.Type {
							case "pty-req":
								_ = req.Reply(true, nil)
							case "shell":
								if started {
									_ = req.Reply(false, nil)
									continue
								}
								started = true
								_ = req.Reply(true, nil)
								go func() {
									buf := make([]byte, 1024)
									for {
										n, err := ch.Read(buf)
										if n > 0 {
											_, _ = ch.Write([]byte("echo:" + string(buf[:n])))
										}
										if err != nil {
											return
										}
									}
								}()
							case "window-change":
								_ = req.Reply(true, nil)
							default:
								_ = req.Reply(false, nil)
							}
						}
					}(ch, requests)
				}
			}(conn)
		}
	}()
	defer func() {
		_ = ln.Close()
		wg.Wait()
	}()

	port := ln.Addr().(*net.TCPAddr).Port
	d := NewDaemonAt(&Config{
		WireguardPort: protocol.DefaultWGPort,
		DeviceID:      "dev-ssh-session",
		PrivateKey:    strings.Repeat("22", 32),
		Networks: map[string]*NetworkCfg{
			"N1": {NodeID: "NODE1", IP: "127.0.0.2", Subnet: "127.0.0.0/8", Active: true},
		},
	}, "")
	defer d.Close()

	req := SSHSessionReq{
		NID: "N1", NodeID: "NODE1", NodeName: "test-target", Host: "127.0.0.1", Port: port,
		Username: "tester", Password: "secret", Cols: 80, Rows: 24,
	}
	resp, err := d.CreateSSHSession(req)
	if err != nil {
		t.Fatalf("first connect: %v", err)
	}
	if resp.Status != "host_key_required" || !strings.HasPrefix(resp.Fingerprint, "SHA256:") {
		t.Fatalf("first connect = %+v, want host_key_required with fingerprint", resp)
	}
	if err := d.trustSSHHostKey("N1", "NODE1", resp.Fingerprint); err != nil {
		t.Fatal(err)
	}
	resp, err = d.CreateSSHSession(req)
	if err != nil {
		t.Fatalf("second connect: %v", err)
	}
	if resp.Status != "connected" || resp.SessionID == "" {
		t.Fatalf("second connect = %+v", resp)
	}
	defer d.CloseSSHSession(resp.SessionID)
	if err := d.SSHWriteInput(resp.SessionID, "hello\n"); err != nil {
		t.Fatal(err)
	}
	deadline := time.After(3 * time.Second)
	var output strings.Builder
	var after int64
	for {
		events, err := d.SSHSessionEvents(context.Background(), resp.SessionID, after, 1)
		if err != nil {
			t.Fatal(err)
		}
		for _, ev := range events {
			if ev.Seq > after {
				after = ev.Seq
			}
			if ev.Type == "output" {
				b, _ := decodeB64(ev.DataB64)
				output.Write(b)
			}
		}
		if strings.Contains(output.String(), "echo:hello") {
			if err := d.SSHResize(resp.SessionID, 100, 30); err != nil {
				t.Fatal(err)
			}
			break
		}
		select {
		case <-deadline:
			t.Fatalf("timed out waiting for pty output, got %q", output.String())
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func decodeB64(s string) ([]byte, error) {
	return base64.StdEncoding.DecodeString(s)
}

func TestAIOutputStreamFilter(t *testing.T) {
	var f aiOutputStreamFilter
	var got []byte
	got = append(got, f.Feed([]byte("line1\n__SNET_CW"))...)
	got = append(got, f.Feed([]byte("D__/tmp/secret\n__SNET_RC__0\nline2\npart"))...)
	got = append(got, f.Flush()...)
	if string(got) != "line1\nline2\npart" {
		t.Fatalf("filtered output = %q, want %q", got, "line1\nline2\npart")
	}
}

func TestAICommandMarkerParse(t *testing.T) {
	cwd, rc, clean := parseAICommandMarkers("hello\nworld\n__SNET_CWD__/var/log\n__SNET_RC__7\n")
	if cwd != "/var/log" || rc != 7 || clean != "hello\nworld" {
		t.Fatalf("parsed cwd=%q rc=%d clean=%q", cwd, rc, clean)
	}
	if got := shellSingleQuote("a'b"); got != "'a'\"'\"'b'" {
		t.Fatalf("shellSingleQuote = %q", got)
	}
}

func TestSSHAIAskUserFlow(t *testing.T) {
	requests := 0
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		w.Header().Set("Content-Type", "application/json")
		if requests == 1 {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []any{map[string]any{"message": map[string]any{
					"content": "",
					"tool_calls": []any{map[string]any{
						"id": "call_1", "type": "function",
						"function": map[string]any{"name": "ask_user", "arguments": `{"question":"继续吗？","options":["继续","停止"]}`},
					}},
				}}},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"content": "好的，已完成。"}}},
		})
	}))
	defer model.Close()

	d := NewDaemonAt(&Config{
		WireguardPort: protocol.DefaultWGPort,
		SSHAI: SSHAIConfig{
			BaseURL: model.URL, Model: "test-model", ApprovalMode: "smart",
		},
	}, "")
	defer d.Close()
	s := newSSHSession(d.sshSessions, "N1", "NODE1", "target", "10.0.0.2", "linux", 2222)
	s.id = "ssh_test_ai"
	s.status = "connected"
	s.ai = newSSHAISession(d, s)
	d.sshSessions.add(s)

	if err := s.ai.sendMessage("帮我检查一下"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	asked := false
	answered := false
	finished := false
	var after int64
	for time.Now().Before(deadline) && !finished {
		events, err := d.SSHSessionEvents(context.Background(), s.id, after, 1)
		if err != nil {
			t.Fatal(err)
		}
		for _, ev := range events {
			if ev.Seq > after {
				after = ev.Seq
			}
			switch ev.Type {
			case "ai_question":
				if !asked {
					var q struct {
						ID string `json:"id"`
					}
					if err := json.Unmarshal([]byte(ev.Data), &q); err != nil {
						t.Fatal(err)
					}
					asked = true
					if err := d.ResolveSSHAIDecision(s.id, q.ID, "answer", "", "继续"); err != nil {
						t.Fatal(err)
					}
					answered = true
				}
			case "ai_message":
				if ev.Data == "好的，已完成。" {
					finished = true
				}
			}
		}
	}
	if !asked || !answered || !finished {
		t.Fatalf("asked=%v answered=%v finished=%v requests=%d", asked, answered, finished, requests)
	}
}

func TestAIPTYParserAndEvents(t *testing.T) {
	d := NewDaemonAt(&Config{WireguardPort: protocol.DefaultWGPort}, "")
	defer d.Close()
	s := newSSHSession(d.sshSessions, "N1", "NODE1", "target", "10.0.0.2", "linux", 2222)
	s.id = "ssh_test_pty_parser"
	s.status = "connected"
	s.ai = newSSHAISession(d, s)
	d.sshSessions.add(s)
	ex := newAIPTYExec("cmd1", "tok123", "printf 'hi'\r\necho ok")
	s.ptyMu.Lock()
	s.aiPTY = ex
	s.ptyMu.Unlock()
	s.handlePTYOutput([]byte("stty -echo; wrapper-echo\r\n\x1b]9;SNET_STA"))
	s.handlePTYOutput([]byte("RT;tok123\x07hello \x1b[31mred\x1b[0m\r\n"))
	s.handlePTYOutput([]byte("world\r\n\x1b]9;SNET_END;tok123;3;/tmp/a;b\x07"))
	s.handlePTYOutput([]byte("prompt$ "))
	select {
	case res := <-ex.done:
		if res.exitCode != 3 || res.cwd != "/tmp/a;b" {
			t.Fatalf("result exit=%d cwd=%q", res.exitCode, res.cwd)
		}
		if !strings.Contains(res.output, "hello") || !strings.Contains(res.output, "world") {
			t.Fatalf("output = %q", res.output)
		}
		if strings.Contains(res.output, "wrapper-echo") || strings.Contains(res.output, "SNET_END") || strings.Contains(res.output, "prompt$") {
			t.Fatalf("output leaked wrapper/prompt/marker: %q", res.output)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for PTY command result")
	}
	var termOut, aiOut strings.Builder
	for _, ev := range s.snapshotEvents(0) {
		switch ev.Type {
		case "output":
			b, _ := decodeB64(ev.DataB64)
			termOut.Write(b)
		case "ai_command_output":
			b, _ := decodeB64(ev.DataB64)
			aiOut.Write(b)
		}
	}
	if strings.Contains(termOut.String(), "wrapper-echo") || strings.Contains(termOut.String(), "SNET_END") {
		t.Fatalf("terminal leaked wrapper/marker: %q", termOut.String())
	}
	if !strings.Contains(termOut.String(), "\x1b[36mprintf 'hi'\r\necho ok\x1b[0m\r\n") {
		t.Fatalf("terminal missing clean display command: %q", termOut.String())
	}
	if !strings.Contains(termOut.String(), "hello \x1b[31mred\x1b[0m\r\nworld\r\nprompt$ ") {
		t.Fatalf("terminal output = %q", termOut.String())
	}
	if got := aiOut.String(); got != "hello red\nworld\n" {
		t.Fatalf("AI card output = %q", got)
	}
}

func TestAIPTYShellProtocol(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh not available")
	}
	tmp := t.TempDir()
	sub := filepath.Join(tmp, "sub")
	scriptPath := filepath.Join(tmp, "cmd.sh")
	script := buildAIPTYScript(tmp, "printf 'out-ok\\n'; mkdir -p sub; cd sub")
	if err := os.WriteFile(scriptPath, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", "-i")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = stdin.Close()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()
	d := NewDaemonAt(&Config{WireguardPort: protocol.DefaultWGPort}, "")
	defer d.Close()
	s := newSSHSession(d.sshSessions, "N1", "NODE1", "target", "10.0.0.2", "linux", 2222)
	s.id = "ssh_test_pty_shell"
	s.status = "connected"
	s.ai = newSSHAISession(d, s)
	ex := newAIPTYExec("cmd1", "tokshell", "printf 'out-ok\\n'; mkdir -p sub; cd sub")
	s.ptyMu.Lock()
	s.aiPTY = ex
	s.ptyMu.Unlock()
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		buf := make([]byte, 4096)
		for {
			n, err := stdout.Read(buf)
			if n > 0 {
				s.handlePTYOutput(buf[:n])
			}
			if err != nil {
				return
			}
		}
	}()
	if _, err := io.WriteString(stdin, buildAIPTYInjection("tokshell", scriptPath)); err != nil {
		t.Fatal(err)
	}
	select {
	case res := <-ex.done:
		if res.exitCode != 0 {
			t.Fatalf("exitCode=%d err=%q output=%q", res.exitCode, res.errMsg, res.output)
		}
		if res.cwd != sub && res.cwd != tmp {
			// Some shells report the logical PWD; require the cd to persist.
			t.Fatalf("cwd=%q want %q", res.cwd, sub)
		}
		if res.cwd == tmp {
			t.Fatalf("cd in sourced script did not persist, cwd=%q", res.cwd)
		}
		if !strings.Contains(res.output, "out-ok") {
			t.Fatalf("output=%q", res.output)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for interactive shell command")
	}
	_ = stdin.Close()
	select {
	case <-readDone:
	case <-time.After(time.Second):
	}
}

func TestSSHAIApprovalRequestIncludesPurpose(t *testing.T) {
	requests := 0
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		w.Header().Set("Content-Type", "application/json")
		if requests == 1 {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []any{map[string]any{"message": map[string]any{
					"content": "",
					"tool_calls": []any{map[string]any{
						"id": "call_1", "type": "function",
						"function": map[string]any{"name": "run_command", "arguments": `{"command":"mkdir /tmp/snet-test-dir","purpose":"创建测试目录用于验证"}`},
					}},
				}}},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"content": "好的。"}}},
		})
	}))
	defer model.Close()

	d := NewDaemonAt(&Config{
		WireguardPort: protocol.DefaultWGPort,
		SSHAI: SSHAIConfig{
			BaseURL: model.URL, Model: "test-model", ApprovalMode: "smart",
		},
	}, "")
	defer d.Close()
	s := newSSHSession(d.sshSessions, "N1", "NODE1", "target", "10.0.0.2", "linux", 2222)
	s.id = "ssh_test_ai_purpose"
	s.status = "connected"
	s.ai = newSSHAISession(d, s)
	d.sshSessions.add(s)

	if err := s.ai.sendMessage("创建目录"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	seen := false
	var after int64
	for time.Now().Before(deadline) && !seen {
		events, err := d.SSHSessionEvents(context.Background(), s.id, after, 1)
		if err != nil {
			t.Fatal(err)
		}
		for _, ev := range events {
			if ev.Seq > after {
				after = ev.Seq
			}
			if ev.Type != "ai_approval_request" {
				continue
			}
			var req struct {
				ID      string `json:"id"`
				Purpose string `json:"purpose"`
				Risk    string `json:"risk"`
				Command string `json:"command"`
			}
			if err := json.Unmarshal([]byte(ev.Data), &req); err != nil {
				t.Fatal(err)
			}
			if req.Purpose != "创建测试目录用于验证" || req.Command != "mkdir /tmp/snet-test-dir" || req.Risk == "" {
				t.Fatalf("approval request = %+v", req)
			}
			seen = true
			if err := d.ResolveSSHAIDecision(s.id, req.ID, "deny", "", ""); err != nil {
				t.Fatal(err)
			}
		}
	}
	if !seen {
		t.Fatal("did not receive approval request")
	}
}

func TestDialLocalSSHDIPv4AndError(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_, _ = c.Write([]byte("SSH-2.0-test\r\n"))
			_ = c.Close()
		}
	}()
	conn, err := dialLocalSSHD(port, time.Second)
	if err != nil {
		t.Fatalf("dialLocalSSHD ipv4: %v", err)
	}
	_ = conn.Close()
	_ = ln.Close()

	closedPort := freeSSHTestPort(t)
	_, err = dialLocalSSHD(closedPort, 200*time.Millisecond)
	if err == nil {
		t.Fatal("expected error for closed port")
	}
	if !strings.Contains(err.Error(), "127.0.0.1") || !strings.Contains(err.Error(), "[::1]") {
		t.Fatalf("error should include both loopback attempts: %v", err)
	}
}

func TestAIInteractiveCommandGuard(t *testing.T) {
	blocked := []string{
		"top", "top -n 1", "htop", "watch -n 1 uptime", "less /etc/hosts",
		"vim /tmp/x", "tail -f /var/log/syslog", "journalctl -f",
		"docker logs -f nginx", "docker compose logs -f web", "docker stats", "ping 8.8.8.8",
	}
	for _, cmd := range blocked {
		if aiInteractiveCommandHint(cmd) == "" {
			t.Errorf("expected interactive command to be blocked: %q", cmd)
		}
	}
	allowed := []string{
		"ps aux", "top -b -n 1", "tail -n 100 /var/log/syslog",
		"journalctl -n 50 --no-pager", "docker logs --tail 100 nginx",
		"ping -c 4 8.8.8.8", "df -h",
	}
	for _, cmd := range allowed {
		if hint := aiInteractiveCommandHint(cmd); hint != "" {
			t.Errorf("unexpected block for %q: %s", cmd, hint)
		}
	}
}

func TestSSHOutputBufferBoundsAndReset(t *testing.T) {
	d := NewDaemonAt(&Config{WireguardPort: protocol.DefaultWGPort}, "")
	defer d.Close()
	s := newSSHSession(d.sshSessions, "N1", "NODE1", "target", "10.0.0.2", "linux", 2222)
	chunk := make([]byte, 64*1024)
	for i := 0; i < 80; i++ {
		s.appendOutput(chunk)
	}
	s.mu.Lock()
	if s.eventsBytes > sshMaxEventBytes {
		t.Fatalf("eventsBytes=%d exceeds cap=%d", s.eventsBytes, sshMaxEventBytes)
	}
	if s.droppedEvents == 0 || s.trimmedUpTo == 0 {
		t.Fatalf("expected dropped events/trimmed marker, dropped=%d trimmed=%d", s.droppedEvents, s.trimmedUpTo)
	}
	s.mu.Unlock()
	events := s.snapshotEvents(0)
	if len(events) > sshMaxEventBuffer {
		t.Fatalf("too many buffered events: %d", len(events))
	}
	s.mu.Lock()
	after := s.trimmedUpTo - 1
	s.mu.Unlock()
	batch := s.waitEvents(context.Background(), after, 10*time.Millisecond)
	if len(batch) == 0 || batch[0].Type != "output_reset" {
		t.Fatalf("expected output_reset first, got %#v", batch)
	}
	if len(batch) > sshEventsMaxCount {
		t.Fatalf("batch too large: %d", len(batch))
	}
}

func TestSelfFilesOperationsAndConfinement(t *testing.T) {
	root := t.TempDir()
	d := NewDaemonAt(&Config{WireguardPort: protocol.DefaultWGPort, FileTransferDir: root}, "")
	defer d.Close()
	if err := os.WriteFile(filepath.Join(root, "hello.txt"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	list, err := d.SelfFilesList("")
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Entries) != 1 || list.Entries[0].Name != "hello.txt" || list.Entries[0].IsDir {
		t.Fatalf("list entries = %+v", list.Entries)
	}
	if err := d.SelfFilesMkdir("", "docs"); err != nil {
		t.Fatal(err)
	}
	if err := d.SelfFilesRename("docs", "renamed"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.SelfFilesList("renamed"); err != nil {
		t.Fatal(err)
	}
	if err := d.SelfFilesDelete("renamed"); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"../outside", "/etc", ".."} {
		if _, err := d.SelfFilesList(bad); err == nil {
			t.Fatalf("path traversal should be rejected: %q", bad)
		}
	}
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "escape")); err == nil {
		if _, err := d.SelfFilesList("escape"); err == nil {
			t.Fatal("symlink escape should be rejected")
		}
		if err := d.SelfFilesDelete("escape"); err != nil {
			t.Fatalf("deleting symlink itself should work: %v", err)
		}
	}
}

func TestLocalSSHDFailureMessageIsConcise(t *testing.T) {
	f := platformLocalSSHDFailure(22)
	if f.Problem == "" || f.Hint == "" {
		t.Fatalf("incomplete local sshd failure: %+v", f)
	}
	combined := f.Problem + " " + f.Hint + " " + f.Command
	for _, leak := range []string{"dial tcp", "connectex", "actively refused", "127.0.0.1:22 连接失败"} {
		if strings.Contains(combined, leak) {
			t.Fatalf("user-facing message leaked raw error %q: %s", leak, combined)
		}
	}
}

func TestWindowsCommandApprovalPolicy(t *testing.T) {
	auto := []string{
		"ipconfig /all",
		"systeminfo",
		"tasklist",
		"route print",
		"netstat -ano",
		"arp -a",
		"ping -n 4 223.5.5.5",
		"dir C:\\Users",
		"type C:\\Windows\\win.ini",
		"findstr foo file.txt",
		"Get-Process",
		"Get-Service | Where-Object { $_.Status -eq 'Running' }",
		"Get-NetIPConfiguration",
		"Get-NetRoute | Format-Table",
		"Test-NetConnection 1.1.1.1 -Port 443",
		"Get-Content C:\\x | Select-String foo",
		"sc query sshd",
		"reg query HKLM\\SOFTWARE\\OpenSSH",
		"wmic logicaldisk get size,freespace,caption",
		"netsh show interfaces",
		"winget list",
		"cd C:\\Windows",
		"net user",
	}
	for _, cmd := range auto {
		if need, risk := sshCommandNeedsApprovalForPlatform(cmd, "smart", "windows"); need {
			t.Errorf("windows read-only command should auto-run: %q (risk=%s)", cmd, risk)
		}
	}
	confirm := []string{
		"del C:\\tmp\\x",
		"Remove-Item C:\\tmp\\x",
		"Stop-Process -Name notepad",
		"Restart-Service sshd",
		"Set-Content C:\\x y",
		"New-Item -ItemType Directory C:\\x",
		"mkdir C:\\x",
		"copy a b",
		"shutdown /r /t 0",
		"format C:",
		"taskkill /f /im notepad.exe",
		"Get-Process | Stop-Process",
		"Invoke-Expression 'calc'",
		"reg add HKLM\\SOFTWARE\\Test /v x /d y",
		"netsh advfirewall set allprofiles state off",
		"winget install 7zip",
		"C:\\tools\\foo.exe /x",
		"echo hi > C:\\tmp\\x",
		"net share foo=C:\\data",
		"Get-Disk | Clear-Disk -Number 1",
	}
	for _, cmd := range confirm {
		if need, _ := sshCommandNeedsApprovalForPlatform(cmd, "smart", "windows"); !need {
			t.Errorf("windows mutating/unknown command should require approval: %q", cmd)
		}
	}
}

func TestAIPTYCmdMarkerParser(t *testing.T) {
	d := NewDaemonAt(&Config{WireguardPort: protocol.DefaultWGPort}, "")
	defer d.Close()
	s := newSSHSession(d.sshSessions, "N1", "NODE1", "target", "10.0.0.2", "windows", 2222)
	s.id = "ssh_test_win_parser"
	s.status = "connected"
	s.ai = newSSHAISession(d, s)
	ex := newAIPTYExec("cmd1", "tokcmd", "ipconfig /all")
	ex.useCmdMarkers()
	s.ptyMu.Lock()
	s.aiPTY = ex
	s.ptyMu.Unlock()
	s.handlePTYOutput([]byte("C:\\Users\\S>call \"C:\\Temp\\x.cmd\" & del x.cmd\r\n"))
	s.handlePTYOutput([]byte("__SNET_AI_START__tokcmd__\r\nWindows IP Configuration\r\n"))
	s.handlePTYOutput([]byte("__SNET_AI_END__tokcmd__0;C:\\Users\\S\r\nC:\\Users\\S>"))
	select {
	case res := <-ex.done:
		if res.exitCode != 0 || res.cwd != "C:\\Users\\S" {
			t.Fatalf("windows pty result exit=%d cwd=%q", res.exitCode, res.cwd)
		}
		if !strings.Contains(res.output, "Windows IP Configuration") {
			t.Fatalf("windows pty output=%q", res.output)
		}
		if strings.Contains(res.output, "__SNET_AI_") {
			t.Fatalf("windows marker leaked into output: %q", res.output)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for windows PTY command result")
	}
	var termOut, aiOut strings.Builder
	for _, ev := range s.snapshotEvents(0) {
		switch ev.Type {
		case "output":
			b, _ := decodeB64(ev.DataB64)
			termOut.Write(b)
		case "ai_command_output":
			b, _ := decodeB64(ev.DataB64)
			aiOut.Write(b)
		}
	}
	if strings.Contains(termOut.String(), "__SNET_AI_") || strings.Contains(termOut.String(), "call \"C:") {
		t.Fatalf("terminal leaked marker/echo: %q", termOut.String())
	}
	if !strings.Contains(termOut.String(), "\x1b[36mipconfig /all\x1b[0m\r\n") {
		t.Fatalf("terminal missing clean command display: %q", termOut.String())
	}
	if !strings.Contains(termOut.String(), "Windows IP Configuration\r\n") || !strings.Contains(termOut.String(), "C:\\Users\\S>") {
		t.Fatalf("terminal output = %q", termOut.String())
	}
	if aiOut.String() != "Windows IP Configuration\n" {
		t.Fatalf("AI card output = %q", aiOut.String())
	}
}

func TestWindowsScriptBuilders(t *testing.T) {
	ps := buildWindowsPowerShellScript(`C:\Users\S shidi`, "Get-Process")
	if !strings.Contains(ps, `Set-Location -LiteralPath 'C:\Users\S shidi'`) || !strings.Contains(ps, "Get-Process") {
		t.Fatalf("powershell script = %q", ps)
	}
	cmd := buildWindowsCmdScript("tok1", `C:\Users\S shidi`, "ipconfig /all")
	for _, want := range []string{"@echo off", `cd /d "C:\Users\S shidi"`, "__SNET_AI_START__tok1__", "ipconfig /all", "__SNET_AI_END__tok1__%__snet_rc%__%CD%"} {
		if !strings.Contains(cmd, want) {
			t.Fatalf("cmd script missing %q: %q", want, cmd)
		}
	}
	inject := buildWindowsCmdInjection(`C:\Temp\snet.cmd`)
	if !strings.Contains(inject, `call "C:\Temp\snet.cmd"`) {
		t.Fatalf("cmd inject = %q", inject)
	}
}
