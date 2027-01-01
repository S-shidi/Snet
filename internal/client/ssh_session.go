package client

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/S-shidi/snet/shared/protocol"
	"golang.org/x/crypto/ssh"
)

const (
	sshMaxEventBuffer = 2000
	sshMaxEventBytes  = 2 << 20 // 2 MiB per SSH session event buffer
	sshEventsMaxCount = 200
	sshEventsMaxBytes = 128 << 10 // 128 KiB per poll response
	sshMaxOutputEvent = 8 << 10   // mirror PTY read chunk size for sizing
)

// SSHEvent is one item in a session's ordered event stream. Terminal output
// uses DataB64 so arbitrary binary/escape sequences survive JSON transport;
// control and AI events use Data (plain UTF-8/JSON).
type SSHEvent struct {
	Seq     int64  `json:"seq"`
	Type    string `json:"type"`
	Data    string `json:"data,omitempty"`
	DataB64 string `json:"dataB64,omitempty"`
}

type sshHostKeyUnknownError struct {
	fingerprint string
}

func (e *sshHostKeyUnknownError) Error() string {
	return "首次连接需要确认主机密钥指纹: " + e.fingerprint
}

type sshSession struct {
	mgr      *sshSessionManager
	id       string
	nid      string
	nodeID   string
	nodeName string
	host     string
	port     int
	platform string

	mu            sync.Mutex
	events        []SSHEvent
	eventsBytes   int
	nextSeq       int64
	trimmedUpTo   int64
	notify        chan struct{}
	closed        bool
	status        string
	client        *ssh.Client
	shell         *ssh.Session
	stdin         io.WriteCloser
	closeFn       func()
	ai            *sshAISession
	cwd           string
	created       time.Time
	lastUsed      time.Time
	outputBytes   int64
	droppedEvents int64

	ptyMu    sync.Mutex
	aiPTY    *aiPTYExec
	aiLocked bool // guarded by mu; true while an AI command owns the PTY
}

func newSSHSession(mgr *sshSessionManager, nid, nodeID, nodeName, host, platform string, port int) *sshSession {
	return &sshSession{
		mgr:      mgr,
		nid:      nid,
		nodeID:   nodeID,
		nodeName: nodeName,
		host:     host,
		port:     port,
		platform: platform,
		nextSeq:  1,
		notify:   make(chan struct{}),
		status:   "connecting",
		cwd:      "~",
		created:  time.Now(),
		lastUsed: time.Now(),
	}
}

func sshEventSize(ev SSHEvent) int {
	return len(ev.Data) + len(ev.DataB64) + 64
}

func (s *sshSession) appendEventRecordLocked(ev SSHEvent) int64 {
	seq := s.nextSeq
	s.nextSeq++
	ev.Seq = seq
	s.events = append(s.events, ev)
	s.eventsBytes += sshEventSize(ev)
	drop := 0
	for drop < len(s.events) && (len(s.events)-drop > sshMaxEventBuffer || s.eventsBytes > sshMaxEventBytes) {
		old := s.events[drop]
		s.eventsBytes -= sshEventSize(old)
		if old.Seq > s.trimmedUpTo {
			s.trimmedUpTo = old.Seq
		}
		s.droppedEvents++
		drop++
	}
	if drop > 0 {
		n := copy(s.events, s.events[drop:])
		s.events = s.events[:n]
	}
	if s.notify != nil {
		close(s.notify)
		s.notify = make(chan struct{})
	}
	s.lastUsed = time.Now()
	return seq
}

func (s *sshSession) appendEventLocked(evType, data string) int64 {
	return s.appendEventRecordLocked(SSHEvent{Type: evType, Data: data})
}

func (s *sshSession) appendEvent(evType, data string) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.appendEventLocked(evType, data)
}

func (s *sshSession) appendOutput(chunk []byte) {
	if len(chunk) == 0 {
		return
	}
	s.mu.Lock()
	s.outputBytes += int64(len(chunk))
	s.appendEventRecordLocked(SSHEvent{
		Type:    "output",
		DataB64: base64.StdEncoding.EncodeToString(chunk),
	})
	s.mu.Unlock()
}

func (s *sshSession) appendEventJSON(evType string, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	s.appendEvent(evType, string(b))
}

func (s *sshSession) collectEventsLocked(after int64, maxCount, maxBytes int) []SSHEvent {
	out := make([]SSHEvent, 0, 16)
	if s.trimmedUpTo > after {
		out = append(out, SSHEvent{Seq: s.trimmedUpTo, Type: "output_reset", Data: "终端输出过多，已丢弃部分旧输出"})
	}
	total := 0
	for _, ev := range s.events {
		if ev.Seq <= after {
			continue
		}
		sz := sshEventSize(ev)
		if len(out) > 0 && (len(out) >= maxCount || total+sz > maxBytes) {
			break
		}
		out = append(out, ev)
		total += sz
		if len(out) >= maxCount || total >= maxBytes {
			break
		}
	}
	return out
}

func (s *sshSession) snapshotEvents(after int64) []SSHEvent {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]SSHEvent, 0, len(s.events))
	for _, ev := range s.events {
		if ev.Seq > after {
			out = append(out, ev)
		}
	}
	return out
}

func (s *sshSession) waitEvents(ctx context.Context, after int64, wait time.Duration) []SSHEvent {
	deadline := time.NewTimer(wait)
	defer deadline.Stop()
	for {
		s.mu.Lock()
		out := s.collectEventsLocked(after, sshEventsMaxCount, sshEventsMaxBytes)
		closed := s.closed
		ch := s.notify
		s.mu.Unlock()
		if len(out) > 0 || closed {
			return out
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ch:
		case <-deadline.C:
			return nil
		}
	}
}

func (s *sshSession) markClosed(reason string) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	s.status = "closed"
	client := s.client
	shell := s.shell
	s.client = nil
	s.shell = nil
	s.stdin = nil
	s.appendEventLocked("closed", reason)
	outputBytes := s.outputBytes
	droppedEvents := s.droppedEvents
	duration := time.Since(s.created).Round(time.Second)
	sessionID := s.id
	closeFn := s.closeFn
	s.closeFn = nil
	s.mu.Unlock()
	log.Printf("ssh session %s closed: reason=%s duration=%s outputBytes=%d droppedEvents=%d", sessionID, reason, duration, outputBytes, droppedEvents)
	if closeFn != nil {
		closeFn()
	}
	if shell != nil {
		_ = shell.Close()
	}
	if client != nil {
		_ = client.Close()
	}
	s.abortAIPTYOnClose("SSH 会话已关闭")
}

func (s *sshSession) close() {
	s.markClosed("会话已关闭")
}

func (s *sshSession) writeInput(data string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.stdin == nil {
		return errors.New("SSH 会话已关闭")
	}
	if s.aiLocked {
		return errors.New("AI 正在终端执行命令，键盘输入已锁定")
	}
	_, err := io.WriteString(s.stdin, data)
	return err
}

// writeInputRaw bypasses the AI terminal lock and is only used by the daemon
// to inject AI commands and interrupt signals into the interactive shell.
func (s *sshSession) writeInputRaw(data string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.stdin == nil {
		return errors.New("SSH 会话已关闭")
	}
	_, err := io.WriteString(s.stdin, data)
	return err
}

func (s *sshSession) resize(cols, rows int) error {
	if cols <= 0 || rows <= 0 {
		cols, rows = 80, 24
	}
	if cols > 500 {
		cols = 500
	}
	if rows > 300 {
		rows = 300
	}
	s.mu.Lock()
	shell := s.shell
	s.mu.Unlock()
	if shell == nil {
		return errors.New("SSH 会话尚未连接")
	}
	return shell.WindowChange(rows, cols)
}

type sshSessionManager struct {
	mu       sync.Mutex
	d        *Daemon
	sessions map[string]*sshSession
}

func newSSHSessionManager(d *Daemon) *sshSessionManager {
	return &sshSessionManager{d: d, sessions: make(map[string]*sshSession)}
}

func (m *sshSessionManager) get(id string) *sshSession {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sessions[id]
}

func (m *sshSessionManager) closeAll() {
	m.mu.Lock()
	sessions := make([]*sshSession, 0, len(m.sessions))
	for _, s := range m.sessions {
		sessions = append(sessions, s)
	}
	m.sessions = make(map[string]*sshSession)
	m.mu.Unlock()
	for _, s := range sessions {
		s.close()
	}
}

func (m *sshSessionManager) add(s *sshSession) {
	m.mu.Lock()
	for id, old := range m.sessions {
		old.mu.Lock()
		closed := old.closed
		old.mu.Unlock()
		if closed && time.Since(old.lastUsed) > 10*time.Minute {
			delete(m.sessions, id)
		}
	}
	m.sessions[s.id] = s
	m.mu.Unlock()
}

// SSHSessionReq opens a terminal session to a peer's Snet-side SSH gateway.
type SSHSessionReq struct {
	NID          string `json:"nid"`
	NodeID       string `json:"nodeId"`
	NodeName     string `json:"nodeName,omitempty"`
	Host         string `json:"host"`
	Port         int    `json:"port,omitempty"`
	Platform     string `json:"platform,omitempty"`
	Username     string `json:"username,omitempty"`
	Password     string `json:"password,omitempty"`
	PrivateKey   string `json:"privateKey,omitempty"`
	AuthType     string `json:"authType,omitempty"`
	Cols         int    `json:"cols,omitempty"`
	Rows         int    `json:"rows,omitempty"`
	SaveProfile  bool   `json:"saveProfile,omitempty"`
	ClearProfile bool   `json:"clearProfile,omitempty"`
	Local        bool   `json:"local,omitempty"`
}

// SSHSessionResp is returned when a session is opened, or when a first-use
// host key must be confirmed by the user before authentication proceeds.
type SSHSessionResp struct {
	SessionID   string `json:"sessionId,omitempty"`
	Status      string `json:"status"` // connected | host_key_required | closed
	Fingerprint string `json:"fingerprint,omitempty"`
	Host        string `json:"host,omitempty"`
	Port        int    `json:"port,omitempty"`
}

func sshProfileKey(nid, nodeID string) string { return nid + "|" + nodeID }

func (d *Daemon) sshProfileInfo(nid, nodeID string) map[string]any {
	d.mu.RLock()
	defer d.mu.RUnlock()
	key := sshProfileKey(nid, nodeID)
	p := d.cfg.SSHProfiles[key]
	fp := d.cfg.SSHKnownHosts[key]
	return map[string]any{
		"username":    p.Username,
		"authType":    p.AuthType,
		"hasPassword": p.Password != "",
		"hasKey":      p.PrivateKey != "",
		"hasHostKey":  fp != "",
		"hostKey":     fp,
	}
}

func (d *Daemon) trustSSHHostKey(nid, nodeID, fingerprint string) error {
	nid = strings.TrimSpace(nid)
	nodeID = strings.TrimSpace(nodeID)
	fingerprint = strings.TrimSpace(fingerprint)
	if nid == "" || nodeID == "" || !strings.HasPrefix(fingerprint, "SHA256:") {
		return errors.New("无效的主机密钥指纹")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.cfg.SSHKnownHosts == nil {
		d.cfg.SSHKnownHosts = make(map[string]string)
	}
	d.cfg.SSHKnownHosts[sshProfileKey(nid, nodeID)] = fingerprint
	return d.save()
}

func (d *Daemon) sshHostKey(nid, nodeID string) string {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.cfg.SSHKnownHosts[sshProfileKey(nid, nodeID)]
}

func (d *Daemon) CreateSSHSession(req SSHSessionReq) (SSHSessionResp, error) {
	if d.sshSessions == nil {
		return SSHSessionResp{}, errors.New("SSH 会话管理器未初始化")
	}
	nid := strings.TrimSpace(req.NID)
	nodeID := strings.TrimSpace(req.NodeID)
	host := strings.TrimSpace(req.Host)
	if nid == "" || nodeID == "" || (!req.Local && host == "") {
		return SSHSessionResp{}, errors.New("缺少网络或目标设备信息")
	}
	d.mu.RLock()
	nc := d.cfg.Networks[nid]
	if nc == nil {
		d.mu.RUnlock()
		return SSHSessionResp{}, errors.New("网络不存在")
	}
	localPort := d.cfg.RemoteSSH.EffectiveLocalPort()
	if req.Local {
		if nc.NodeID == "" || nodeID != nc.NodeID {
			d.mu.RUnlock()
			return SSHSessionResp{}, errors.New("只能连接本机设备")
		}
		host = "127.0.0.1"
	} else {
		ip := net.ParseIP(host)
		_, cidr, _ := net.ParseCIDR(nc.Subnet)
		if ip == nil || cidr == nil || !cidr.Contains(ip) {
			d.mu.RUnlock()
			return SSHSessionResp{}, errors.New("目标地址不在该网络网段内")
		}
	}
	profile := d.cfg.SSHProfiles[sshProfileKey(nid, nodeID)]
	knownHostKey := d.cfg.SSHKnownHosts[sshProfileKey(nid, nodeID)]
	d.mu.RUnlock()

	username := strings.TrimSpace(req.Username)
	if username == "" {
		username = profile.Username
	}
	password := req.Password
	privateKey := req.PrivateKey
	authType := strings.ToLower(strings.TrimSpace(req.AuthType))
	if password == "" && privateKey == "" {
		password = profile.Password
		privateKey = profile.PrivateKey
		if authType == "" {
			authType = profile.AuthType
		}
	}
	if username == "" {
		return SSHSessionResp{}, errors.New("请输入 SSH 用户名")
	}
	if password == "" && privateKey == "" {
		return SSHSessionResp{}, errors.New("请输入 SSH 密码或私钥")
	}
	if req.ClearProfile {
		d.mu.Lock()
		delete(d.cfg.SSHProfiles, sshProfileKey(nid, nodeID))
		_ = d.save()
		d.mu.Unlock()
	} else if req.SaveProfile && (req.Password != "" || req.PrivateKey != "") {
		d.mu.Lock()
		if d.cfg.SSHProfiles == nil {
			d.cfg.SSHProfiles = make(map[string]SSHProfile)
		}
		p := SSHProfile{Username: username, Password: password, PrivateKey: privateKey, AuthType: authType, UpdatedAt: time.Now().Unix()}
		if authType == "" {
			if privateKey != "" {
				p.AuthType = "key"
			} else {
				p.AuthType = "password"
			}
		}
		d.cfg.SSHProfiles[sshProfileKey(nid, nodeID)] = p
		_ = d.save()
		d.mu.Unlock()
	}

	var authMethods []ssh.AuthMethod
	if password != "" {
		authMethods = append(authMethods, ssh.Password(password))
		authMethods = append(authMethods, ssh.KeyboardInteractive(func(user, instruction string, questions []string, echos []bool) ([]string, error) {
			answers := make([]string, len(questions))
			for i := range questions {
				answers[i] = password
			}
			return answers, nil
		}))
	}
	if strings.TrimSpace(privateKey) != "" {
		signer, err := ssh.ParsePrivateKey([]byte(privateKey))
		if err != nil {
			return SSHSessionResp{}, fmt.Errorf("私钥解析失败：%w", err)
		}
		authMethods = append(authMethods, ssh.PublicKeys(signer))
	}
	if len(authMethods) == 0 {
		return SSHSessionResp{}, errors.New("没有可用的 SSH 认证方式")
	}

	gatewayPort := req.Port
	if req.Local {
		if gatewayPort <= 0 || gatewayPort > 65535 {
			gatewayPort = localPort
		}
	}
	if gatewayPort <= 0 || gatewayPort > 65535 {
		gatewayPort = protocol.DefaultSSHGatewayPort
	}
	addr := net.JoinHostPort(host, fmt.Sprintf("%d", gatewayPort))
	clientCfg := &ssh.ClientConfig{
		User: username,
		Auth: authMethods,
		HostKeyCallback: func(hostname string, remote net.Addr, key ssh.PublicKey) error {
			fp := ssh.FingerprintSHA256(key)
			if knownHostKey == "" {
				return &sshHostKeyUnknownError{fingerprint: fp}
			}
			if knownHostKey != fp {
				return fmt.Errorf("目标主机密钥已变化：本地记录 %s，当前 %s", knownHostKey, fp)
			}
			return nil
		},
		Timeout: 8 * time.Second,
	}
	var conn net.Conn
	var err error
	if req.Local {
		conn, err = dialLocalSSHD(gatewayPort, 8*time.Second)
		if err != nil {
			log.Printf("local ssh session connect port=%d failed: %v", gatewayPort, err)
			return SSHSessionResp{}, errors.New(localSSHDFailureFor(gatewayPort))
		}
	} else {
		conn, err = net.DialTimeout("tcp", addr, 8*time.Second)
		if err != nil {
			return SSHSessionResp{}, fmt.Errorf("无法连接目标 SSH 网关 %s：%w", addr, err)
		}
	}
	sshConn, chans, reqs, err := ssh.NewClientConn(conn, addr, clientCfg)
	if err != nil {
		_ = conn.Close()
		var unknown *sshHostKeyUnknownError
		if errors.As(err, &unknown) {
			return SSHSessionResp{Status: "host_key_required", Fingerprint: unknown.fingerprint, Host: host, Port: gatewayPort}, nil
		}
		return SSHSessionResp{}, fmt.Errorf("SSH 握手失败：%w", err)
	}
	client := ssh.NewClient(sshConn, chans, reqs)
	shell, err := client.NewSession()
	if err != nil {
		_ = client.Close()
		return SSHSessionResp{}, fmt.Errorf("创建 SSH shell 失败：%w", err)
	}
	cols, rows := req.Cols, req.Rows
	if cols <= 0 {
		cols = 100
	}
	if rows <= 0 {
		rows = 30
	}
	if err := shell.RequestPty("xterm-256color", rows, cols, ssh.TerminalModes{
		ssh.ECHO:          1,
		ssh.TTY_OP_ISPEED: 14400,
		ssh.TTY_OP_OSPEED: 14400,
	}); err != nil {
		_ = shell.Close()
		_ = client.Close()
		return SSHSessionResp{}, fmt.Errorf("请求 PTY 失败：%w", err)
	}
	stdin, err := shell.StdinPipe()
	if err != nil {
		_ = shell.Close()
		_ = client.Close()
		return SSHSessionResp{}, fmt.Errorf("打开 SSH stdin 失败：%w", err)
	}
	stdout, err := shell.StdoutPipe()
	if err != nil {
		_ = shell.Close()
		_ = client.Close()
		return SSHSessionResp{}, fmt.Errorf("打开 SSH stdout 失败：%w", err)
	}
	stderr, err := shell.StderrPipe()
	if err != nil {
		_ = shell.Close()
		_ = client.Close()
		return SSHSessionResp{}, fmt.Errorf("打开 SSH stderr 失败：%w", err)
	}
	if err := shell.Shell(); err != nil {
		_ = shell.Close()
		_ = client.Close()
		return SSHSessionResp{}, fmt.Errorf("启动远程 shell 失败：%w", err)
	}
	rawID := make([]byte, 16)
	if _, err := rand.Read(rawID); err != nil {
		_ = shell.Close()
		_ = client.Close()
		return SSHSessionResp{}, err
	}
	sessionID := "ssh_" + hex.EncodeToString(rawID)
	sess := newSSHSession(d.sshSessions, nid, nodeID, req.NodeName, host, req.Platform, gatewayPort)
	sess.id = sessionID
	sess.client = client
	sess.shell = shell
	sess.stdin = stdin
	sess.status = "connected"
	sess.cwd = "~"
	sess.ai = newSSHAISession(d, sess)
	d.sshSessions.add(sess)
	log.Printf("ssh session %s opened: node=%s host=%s port=%d local=%v", sessionID, nodeID, host, gatewayPort, req.Local)

	go func() {
		defer sess.markClosed("远程 shell 已退出")
		done := make(chan struct{}, 2)
		readPipe := func(r io.Reader) {
			buf := make([]byte, 8192)
			for {
				n, err := r.Read(buf)
				if n > 0 {
					sess.handlePTYOutput(buf[:n])
				}
				if err != nil {
					select {
					case done <- struct{}{}:
					default:
					}
					return
				}
			}
		}
		go readPipe(stdout)
		go readPipe(stderr)
		if err := shell.Wait(); err != nil {
			sess.appendEvent("status", "exit: "+err.Error())
		}
		select {
		case <-done:
		case <-time.After(150 * time.Millisecond):
		}
	}()
	return SSHSessionResp{SessionID: sessionID, Status: "connected", Host: host, Port: gatewayPort}, nil
}

func (d *Daemon) SSHSessionEvents(ctx context.Context, sessionID string, after int64, wait int) ([]SSHEvent, error) {
	if d.sshSessions == nil {
		return nil, errors.New("SSH 会话管理器未初始化")
	}
	s := d.sshSessions.get(strings.TrimSpace(sessionID))
	if s == nil {
		return nil, errors.New("SSH 会话不存在")
	}
	if wait <= 0 {
		wait = 6
	}
	if wait > 30 {
		wait = 30
	}
	if after < 0 {
		after = 0
	}
	events := s.waitEvents(ctx, after, time.Duration(wait)*time.Second)
	if events == nil {
		events = []SSHEvent{}
	}
	return events, nil
}

func (d *Daemon) SSHWriteInput(sessionID, data string) error {
	s := d.sshSessions.get(strings.TrimSpace(sessionID))
	if s == nil {
		return errors.New("SSH 会话不存在")
	}
	return s.writeInput(data)
}

func (d *Daemon) SSHResize(sessionID string, cols, rows int) error {
	s := d.sshSessions.get(strings.TrimSpace(sessionID))
	if s == nil {
		return errors.New("SSH 会话不存在")
	}
	return s.resize(cols, rows)
}

func (d *Daemon) CloseSSHSession(sessionID string) {
	if d.sshSessions == nil {
		return
	}
	if s := d.sshSessions.get(strings.TrimSpace(sessionID)); s != nil {
		s.close()
	}
}

func (d *Daemon) sshConfigState() map[string]any {
	d.mu.RLock()
	cfg := d.cfg.RemoteSSH
	ai := d.cfg.SSHAI
	d.mu.RUnlock()
	running, port, errMsg, errHint, errCommand := false, cfg.EffectiveGatewayPort(), "", "", ""
	if d.sshGateway != nil {
		running, port, errMsg, errHint, errCommand = d.sshGateway.state()
	}
	return map[string]any{
		"remote": map[string]any{
			"enabled":      cfg.Enabled,
			"localPort":    cfg.EffectiveLocalPort(),
			"gatewayPort":  cfg.EffectiveGatewayPort(),
			"running":      running,
			"activePort":   port,
			"error":        errMsg,
			"errorHint":    errHint,
			"errorCommand": errCommand,
		},
		"ai": map[string]any{
			"baseUrl":      ai.BaseURL,
			"model":        ai.Model,
			"apiKey":       ai.APIKey,
			"approvalMode": ai.EffectiveApprovalMode(),
			"configured":   ai.Configured(),
		},
	}
}

func (d *Daemon) SetRemoteSSHConfig(enabled bool, localPort, gatewayPort int) (map[string]any, error) {
	if localPort <= 0 {
		localPort = 22
	}
	if gatewayPort <= 0 {
		gatewayPort = 2222
	}
	if localPort > 65535 || gatewayPort > 65535 {
		return nil, errors.New("端口范围无效")
	}
	if localPort == gatewayPort {
		return nil, errors.New("本机 SSH 端口与 Snet 网关端口不能相同")
	}
	d.mu.Lock()
	d.cfg.RemoteSSH = RemoteSSHConfig{Enabled: enabled, LocalPort: localPort, GatewayPort: gatewayPort}
	err := d.save()
	d.mu.Unlock()
	if err != nil {
		return nil, err
	}
	d.applySSHGateway()
	d.publishDeviceProfileAsync()
	return d.sshConfigState(), nil
}

func (d *Daemon) SetSSHAIConfig(cfg SSHAIConfig) (map[string]any, error) {
	cfg.BaseURL = strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	cfg.Model = strings.TrimSpace(cfg.Model)
	cfg.APIKey = strings.TrimSpace(cfg.APIKey)
	if cfg.BaseURL != "" && !strings.HasPrefix(cfg.BaseURL, "http://") && !strings.HasPrefix(cfg.BaseURL, "https://") {
		return nil, errors.New("AI Base URL 必须以 http:// 或 https:// 开头")
	}
	cfg.ApprovalMode = cfg.EffectiveApprovalMode()
	d.mu.Lock()
	d.cfg.SSHAI = cfg
	err := d.save()
	d.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return d.sshConfigState(), nil
}

func (d *Daemon) sshSessionInfo(sessionID string) map[string]any {
	s := d.sshSessions.get(strings.TrimSpace(sessionID))
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return map[string]any{
		"id": s.id, "status": s.status, "closed": s.closed,
		"host": s.host, "port": s.port, "nodeId": s.nodeID, "nid": s.nid,
		"outputBytes": s.outputBytes, "droppedEvents": s.droppedEvents,
	}
}

func logSSHError(context string, err error) {
	if err != nil {
		log.Printf("ssh %s: %v", context, err)
	}
}
