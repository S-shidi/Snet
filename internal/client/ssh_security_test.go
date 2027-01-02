package client

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/S-shidi/snet/shared/protocol"
	"golang.org/x/crypto/ssh"
)

func TestSecretStoreEncryptsAndMigratesConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	legacy := `{
		"wireguardPort": 51820,
		"sshProfiles": {
			"N1|NODE1": {
				"username": "alice",
				"authType": "key",
				"password": "pw-secret-value",
				"privateKey": "key-secret-value",
				"passphrase": "pass-secret-value"
			}
		},
		"sshAi": {
			"baseUrl": "http://127.0.0.1:11434/v1",
			"model": "test-model",
			"apiKey": "api-secret-value"
		}
	}`
	if err := os.WriteFile(path, []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfigAt(path)
	if err != nil {
		t.Fatal(err)
	}
	prof := cfg.SSHProfiles["N1|NODE1"]
	if prof.Password != "pw-secret-value" || prof.PrivateKey != "key-secret-value" || prof.Passphrase != "pass-secret-value" {
		t.Fatalf("decrypted profile = %+v", prof)
	}
	if cfg.SSHAI.APIKey != "api-secret-value" {
		t.Fatalf("decrypted api key = %q", cfg.SSHAI.APIKey)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"pw-secret-value", "key-secret-value", "pass-secret-value", "api-secret-value"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("config still contains plaintext secret %q", secret)
		}
	}
	if !strings.Contains(string(raw), secretCipherPrefix) {
		t.Fatalf("config missing encrypted marker: %s", raw)
	}
	keyInfo, err := os.Stat(secretKeyPath(path))
	if err != nil {
		t.Fatal(err)
	}
	if keyInfo.Mode().Perm() != 0o600 {
		t.Fatalf("secret key mode = %o, want 600", keyInfo.Mode().Perm())
	}
	reloaded, err := LoadConfigAt(path)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.SSHProfiles["N1|NODE1"].Passphrase != "pass-secret-value" || reloaded.SSHAI.APIKey != "api-secret-value" {
		t.Fatalf("reloaded secrets mismatch: %+v %+v", reloaded.SSHProfiles["N1|NODE1"], reloaded.SSHAI)
	}
	reloaded.SSHProfiles["N1|NODE1"] = SSHProfile{Username: "alice", AuthType: "password", Password: "new-password"}
	if err := reloaded.SaveAt(path); err != nil {
		t.Fatal(err)
	}
	raw, _ = os.ReadFile(path)
	if strings.Contains(string(raw), "new-password") {
		t.Fatal("updated password was saved in plaintext")
	}
}

func TestSecretStoreMissingKeyFailsDecrypt(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	cfg := &Config{
		WireguardPort: protocol.DefaultWGPort,
		SSHProfiles: map[string]SSHProfile{
			"N1|NODE1": {Username: "alice", AuthType: "password", Password: "pw"},
		},
	}
	if err := cfg.SaveAt(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(secretKeyPath(path)); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadConfigAt(path); err == nil || !strings.Contains(err.Error(), "密钥") {
		t.Fatalf("LoadConfigAt error = %v, want key error", err)
	}
}

func TestClearSSHProfileAndHostKey(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	cfg := &Config{
		WireguardPort: protocol.DefaultWGPort,
		SSHProfiles: map[string]SSHProfile{
			"N1|NODE1": {Username: "alice", AuthType: "password", Password: "pw"},
		},
		SSHKnownHosts: map[string]string{"N1|NODE1": "SHA256:host"},
	}
	d := NewDaemonAt(cfg, path)
	defer d.Close()
	if err := d.save(); err != nil {
		t.Fatal(err)
	}
	if err := d.clearSSHProfile("N1", "NODE1"); err != nil {
		t.Fatal(err)
	}
	if err := d.clearSSHHostKey("N1", "NODE1"); err != nil {
		t.Fatal(err)
	}
	info := d.sshProfileInfo("N1", "NODE1")
	if info["hasPassword"] != false || info["hasKey"] != false || info["hasHostKey"] != false {
		t.Fatalf("profile info after clear = %#v", info)
	}
	reloaded, err := LoadConfigAt(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := reloaded.SSHProfiles["N1|NODE1"]; ok {
		t.Fatal("profile still persisted after clear")
	}
	if _, ok := reloaded.SSHKnownHosts["N1|NODE1"]; ok {
		t.Fatal("host key still persisted after clear")
	}
}

func TestSSHAIConfigMasksAndPreservesAPIKey(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	d := NewDaemonAt(&Config{WireguardPort: protocol.DefaultWGPort}, path)
	defer d.Close()
	if _, err := d.SetSSHAIConfigUpdate("http://127.0.0.1:11434/v1", "m1", "sk-secret", "smart", false, false); err != nil {
		t.Fatal(err)
	}
	state := d.sshConfigState()
	ai := state["ai"].(map[string]any)
	if ai["apiKey"] != "" || ai["hasApiKey"] != true {
		t.Fatalf("api state not masked: %#v", ai)
	}
	if _, err := d.SetSSHAIConfigUpdate("http://127.0.0.1:11434/v1", "m2", "", "smart", true, false); err != nil {
		t.Fatal(err)
	}
	if d.cfg.SSHAI.APIKey != "sk-secret" {
		t.Fatalf("preserve failed: %q", d.cfg.SSHAI.APIKey)
	}
	if _, err := d.SetSSHAIConfigUpdate("http://127.0.0.1:11434/v1", "m2", "", "smart", false, true); err != nil {
		t.Fatal(err)
	}
	if d.cfg.SSHAI.APIKey != "" {
		t.Fatalf("clear failed: %q", d.cfg.SSHAI.APIKey)
	}
	raw, _ := os.ReadFile(path)
	if strings.Contains(string(raw), "sk-secret") {
		t.Fatal("API key saved in plaintext")
	}
}

func TestSSHPrivateKeyPassphrase(t *testing.T) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKeyWithPassphrase(priv, "test", []byte("correct-pass"))
	if err != nil {
		t.Fatal(err)
	}
	keyPEM := string(pem.EncodeToMemory(block))
	if _, err := buildSSHAuthMethods("", keyPEM, ""); err == nil || !strings.Contains(err.Error(), "口令") {
		t.Fatalf("missing passphrase err = %v", err)
	}
	if _, err := buildSSHAuthMethods("", keyPEM, "wrong-pass"); err == nil || !strings.Contains(err.Error(), "口令错误") {
		t.Fatalf("wrong passphrase err = %v", err)
	}
	methods, err := buildSSHAuthMethods("", keyPEM, "correct-pass")
	if err != nil || len(methods) != 1 {
		t.Fatalf("correct passphrase methods=%d err=%v", len(methods), err)
	}
}

func startReconnectTestSSHServer(t *testing.T) (int, chan *ssh.ServerConn) {
	t.Helper()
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
	accepted := make(chan *ssh.ServerConn, 4)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				sc, chans, reqs, err := ssh.NewServerConn(c, serverCfg)
				if err != nil {
					_ = c.Close()
					return
				}
				select {
				case accepted <- sc:
				default:
				}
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
	t.Cleanup(func() { _ = ln.Close() })
	return ln.Addr().(*net.TCPAddr).Port, accepted
}

func TestSSHReconnectKeepsSessionAndAIHistory(t *testing.T) {
	port, accepted := startReconnectTestSSHServer(t)
	path := filepath.Join(t.TempDir(), "config.json")
	d := NewDaemonAt(&Config{
		WireguardPort: protocol.DefaultWGPort,
		DeviceID:      "dev-ssh-reconnect",
		PrivateKey:    strings.Repeat("33", 32),
		Networks: map[string]*NetworkCfg{
			"N1": {NodeID: "NODE1", IP: "127.0.0.2", Subnet: "127.0.0.0/8", Active: true},
		},
	}, path)
	defer d.Close()

	req := SSHSessionReq{
		NID: "N1", NodeID: "NODE1", NodeName: "target", Host: "127.0.0.1", Port: port,
		Username: "tester", Password: "secret", Cols: 80, Rows: 24,
	}
	resp, err := d.CreateSSHSession(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Status != "host_key_required" {
		t.Fatalf("first status = %s", resp.Status)
	}
	if err := d.trustSSHHostKey("N1", "NODE1", resp.Fingerprint); err != nil {
		t.Fatal(err)
	}
	resp, err = d.CreateSSHSession(req)
	if err != nil {
		t.Fatal(err)
	}
	sid := resp.SessionID
	if sid == "" {
		t.Fatal("missing session id")
	}
	defer d.CloseSSHSession(sid)
	firstServerConn := <-accepted
	sess := d.sshSessions.get(sid)
	if sess == nil {
		t.Fatal("session missing")
	}
	sess.ai.mu.Lock()
	sess.ai.msgs = append(sess.ai.msgs, aiChatMessage{Role: "user", Content: "keep-me"})
	sess.ai.mu.Unlock()
	beforeEvents := sess.snapshotEvents(0)
	var beforeSeq int64
	for _, ev := range beforeEvents {
		if ev.Seq > beforeSeq {
			beforeSeq = ev.Seq
		}
	}

	_ = firstServerConn.Close()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		sess.mu.Lock()
		closed := sess.closed
		sess.mu.Unlock()
		if closed {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	sess.mu.Lock()
	wasClosed := sess.closed
	sess.mu.Unlock()
	if !wasClosed {
		t.Fatal("session did not close after server disconnect")
	}
	if err := d.ReconnectSSHSession(sid); err != nil {
		t.Fatalf("reconnect: %v", err)
	}
	sess.mu.Lock()
	if sess.closed || sess.status != "connected" {
		t.Fatalf("session after reconnect closed=%v status=%s", sess.closed, sess.status)
	}
	sess.mu.Unlock()
	if got := d.sshSessions.get(sid); got != sess {
		t.Fatal("reconnect changed session id/object")
	}
	sess.ai.mu.Lock()
	if len(sess.ai.msgs) == 0 || sess.ai.msgs[0].Content != "keep-me" {
		t.Fatalf("AI history lost: %+v", sess.ai.msgs)
	}
	sess.ai.mu.Unlock()

	events := sess.snapshotEvents(0)
	reconnectedAfter := false
	var latestSeq int64
	for _, ev := range events {
		if ev.Seq > beforeSeq && ev.Type == "reconnected" {
			reconnectedAfter = true
		}
		if ev.Seq > latestSeq {
			latestSeq = ev.Seq
		}
	}
	if !reconnectedAfter {
		t.Fatal("missing reconnected event after old sequence")
	}
	_ = <-accepted
	if err := d.SSHWriteInput(sid, "hello\n"); err != nil {
		t.Fatalf("write after reconnect: %v", err)
	}
	deadline = time.Now().Add(3 * time.Second)
	gotEcho := false
	for time.Now().Before(deadline) && !gotEcho {
		events, err := d.SSHSessionEvents(context.Background(), sid, latestSeq, 1)
		if err != nil {
			t.Fatal(err)
		}
		for _, ev := range events {
			if ev.Seq > latestSeq {
				latestSeq = ev.Seq
			}
			if ev.Type == "output" {
				b, _ := decodeB64(ev.DataB64)
				if strings.Contains(string(b), "echo:hello") {
					gotEcho = true
				}
			}
		}
	}
	if !gotEcho {
		t.Fatal("did not receive shell output after reconnect")
	}
}

func TestSSHAIDecisionResolvedOnCancel(t *testing.T) {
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
						"function": map[string]any{"name": "ask_user", "arguments": `{"question":"继续吗？"}`},
					}},
				}}},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"content": "done"}}},
		})
	}))
	defer model.Close()

	d := NewDaemonAt(&Config{
		WireguardPort: protocol.DefaultWGPort,
		SSHAI:         SSHAIConfig{BaseURL: model.URL, Model: "m", ApprovalMode: "smart"},
	}, "")
	defer d.Close()
	s := newSSHSession(d.sshSessions, "N1", "NODE1", "target", "10.0.0.2", "linux", 2222)
	s.id = "ssh_test_ai_cancel"
	s.status = "connected"
	s.ai = newSSHAISession(d, s)
	d.sshSessions.add(s)
	if err := s.ai.sendMessage("test"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	asked := false
	var questionID string
	var after int64
	for time.Now().Before(deadline) && !asked {
		events, _ := d.SSHSessionEvents(context.Background(), s.id, after, 1)
		for _, ev := range events {
			if ev.Seq > after {
				after = ev.Seq
			}
			if ev.Type == "ai_question" {
				var q struct {
					ID string `json:"id"`
				}
				_ = json.Unmarshal([]byte(ev.Data), &q)
				questionID = q.ID
				asked = true
			}
		}
	}
	if !asked || questionID == "" {
		t.Fatal("question not emitted")
	}
	d.CancelSSHAI(s.id)
	deadline = time.Now().Add(3 * time.Second)
	resolved := false
	for time.Now().Before(deadline) && !resolved {
		events, _ := d.SSHSessionEvents(context.Background(), s.id, after, 1)
		for _, ev := range events {
			if ev.Seq > after {
				after = ev.Seq
			}
			if ev.Type != "ai_decision_resolved" {
				continue
			}
			var res struct {
				ID     string `json:"id"`
				Kind   string `json:"kind"`
				Status string `json:"status"`
			}
			_ = json.Unmarshal([]byte(ev.Data), &res)
			if res.ID == questionID && res.Kind == "question" && res.Status == "cancelled" {
				resolved = true
			}
		}
	}
	if !resolved {
		t.Fatal("missing cancelled ai_decision_resolved event")
	}
}

func TestTrimAIChatHistory(t *testing.T) {
	msgs := []aiChatMessage{
		{Role: "user", Content: strings.Repeat("old", 100)},
		{Role: "assistant", ToolCalls: []aiToolCall{{ID: "c1", Type: "function", Function: aiToolFunction{Name: "run_command", Arguments: strings.Repeat("a", 80)}}}},
		{Role: "tool", ToolCallID: "c1", Name: "run_command", Content: strings.Repeat("b", 80)},
		{Role: "assistant", Content: "recent"},
	}
	got := trimAIChatHistory(msgs, 400)
	if len(got) != 3 || got[0].Role != "assistant" || len(got[0].ToolCalls) != 1 || got[1].Role != "tool" || got[2].Content != "recent" {
		t.Fatalf("trimmed = %+v", got)
	}
	small := trimAIChatHistory(msgs, 100)
	if len(small) != 1 || small[0].Content != "recent" {
		t.Fatalf("small trimmed = %+v", small)
	}
	if all := trimAIChatHistory(msgs, 10000); len(all) != len(msgs) {
		t.Fatalf("short history trimmed to %d", len(all))
	}
	if empty := trimAIChatHistory(nil, 100); empty != nil {
		t.Fatalf("nil history = %#v", empty)
	}
}

func TestClearSSHAIConversation(t *testing.T) {
	d := NewDaemonAt(&Config{WireguardPort: protocol.DefaultWGPort}, "")
	defer d.Close()
	s := newSSHSession(d.sshSessions, "N1", "NODE1", "target", "10.0.0.2", "linux", 2222)
	s.id = "ssh_test_ai_clear"
	s.status = "connected"
	s.ai = newSSHAISession(d, s)
	s.ai.msgs = []aiChatMessage{{Role: "user", Content: "hello"}, {Role: "assistant", Content: "hi"}}
	d.sshSessions.add(s)
	if err := d.ClearSSHAIConversation(s.id); err != nil {
		t.Fatal(err)
	}
	s.ai.mu.Lock()
	left := len(s.ai.msgs)
	s.ai.mu.Unlock()
	if left != 0 {
		t.Fatalf("msgs left = %d", left)
	}
	events := s.snapshotEvents(0)
	found := false
	for _, ev := range events {
		if ev.Type == "ai_cleared" {
			found = true
		}
	}
	if !found {
		t.Fatal("missing ai_cleared event")
	}
}

func TestRerunSSHAICommandApprovalFlow(t *testing.T) {
	d := NewDaemonAt(&Config{
		WireguardPort: protocol.DefaultWGPort,
		SSHAI:         SSHAIConfig{ApprovalMode: "smart"},
	}, "")
	defer d.Close()
	s := newSSHSession(d.sshSessions, "N1", "NODE1", "target", "10.0.0.2", "linux", 2222)
	s.id = "ssh_test_ai_rerun"
	s.status = "connected"
	s.ai = newSSHAISession(d, s)
	d.sshSessions.add(s)
	if err := d.RerunSSHAICommand(s.id, "mkdir /tmp/rerun-test", "重新执行测试", 10); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	var after int64
	var reqID string
	for time.Now().Before(deadline) && reqID == "" {
		events, _ := d.SSHSessionEvents(context.Background(), s.id, after, 1)
		for _, ev := range events {
			if ev.Seq > after {
				after = ev.Seq
			}
			if ev.Type != "ai_approval_request" {
				continue
			}
			var req struct {
				ID      string `json:"id"`
				Command string `json:"command"`
				Purpose string `json:"purpose"`
			}
			_ = json.Unmarshal([]byte(ev.Data), &req)
			if req.Command != "mkdir /tmp/rerun-test" || req.Purpose != "重新执行测试" {
				t.Fatalf("rerun approval = %+v", req)
			}
			reqID = req.ID
		}
	}
	if reqID == "" {
		t.Fatal("rerun did not emit approval request")
	}
	if err := d.ResolveSSHAIDecision(s.id, reqID, "deny", "", ""); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		s.ai.mu.Lock()
		busy := s.ai.busy
		s.ai.mu.Unlock()
		if !busy {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("rerun did not finish after deny")
}
