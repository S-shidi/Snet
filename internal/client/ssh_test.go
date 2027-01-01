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
		{"find /tmp -delete", "smart", true},
		{"rm -rf /tmp/test", "smart", true},
		{"echo hi > /etc/passwd", "smart", true},
		{"ls", "always", true},
		{"ls", "auto", false},
		{"rm -f /tmp/x", "auto", true},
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
