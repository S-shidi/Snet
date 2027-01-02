package client

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/S-shidi/snet/shared/constants"
	"github.com/S-shidi/snet/shared/protocol"
	"golang.org/x/crypto/bcrypt"
)

// resolveServer normalizes a server embedded in an invite link. Legacy links
// without a server binding fall back to the legacy official server so old
// invites keep working; new networks never use this fallback.
func resolveServer(server string) string {
	if strings.TrimSpace(server) == "" {
		return constants.DefaultServer
	}
	return normalizeServer(server)
}

// shutdownGraceDelay is the pause between flushing the shutdown HTTP
// response and actually stopping the server.  Tests may override it.
var shutdownGraceDelay = 200 * time.Millisecond

var (
	pingLossRE      = regexp.MustCompile(`([0-9]+(?:\.[0-9]+)?)%\s+(?:packet )?loss`)
	pingAvgRE       = regexp.MustCompile(`(?:rtt|round-trip)[^=]*=\s*[0-9.]+\/([0-9.]+)\/`)
	pingAvgSimpleRE = regexp.MustCompile(`(?i)(?:average|avg)\s*=\s*([0-9.]+)\s*ms`)
)

func pingBinary() string {
	if p, err := exec.LookPath("ping"); err == nil {
		return p
	}
	for _, p := range []string{"/sbin/ping", "/bin/ping", "/usr/bin/ping", "/usr/local/bin/ping"} {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return ""
}

func parsePingOutput(out string) (float64, float64) {
	loss, avg := 100.0, 0.0
	if m := pingLossRE.FindStringSubmatch(out); len(m) == 2 {
		if v, err := strconv.ParseFloat(m[1], 64); err == nil {
			loss = v
		}
	}
	if m := pingAvgRE.FindStringSubmatch(out); len(m) == 2 {
		if v, err := strconv.ParseFloat(m[1], 64); err == nil {
			avg = v
		}
	} else if m := pingAvgSimpleRE.FindStringSubmatch(out); len(m) == 2 {
		// Windows: "Average = 12ms".
		if v, err := strconv.ParseFloat(m[1], 64); err == nil {
			avg = v
		}
	}
	return loss, avg
}

// icmpPing runs the platform ping binary three times and returns loss percent
// plus average RTT. It needs CAP_NET_RAW on Linux, so callers must treat a
// failure as "not measurable" rather than "unreachable".
func icmpPing(ctx context.Context, target string) (float64, float64, error) {
	bin := pingBinary()
	if bin == "" {
		return 0, 0, errors.New("未找到 ping 命令")
	}
	args := []string{"-c", "3", "-i", "0.3", "-W", "1"}
	switch runtime.GOOS {
	case "darwin":
		// macOS ping waits in milliseconds; sub-second intervals need root.
		args = []string{"-c", "3", "-W", "1000"}
	case "windows":
		// Windows uses -n for count and -w for timeout, both in milliseconds.
		args = []string{"-n", "3", "-w", "1000"}
	}
	out, err := exec.CommandContext(ctx, bin, append(args, target)...).CombinedOutput()
	if err != nil && len(out) == 0 {
		return 0, 0, fmt.Errorf("无法执行 ping：%w", err)
	}
	loss, avg := parsePingOutput(string(out))
	if loss >= 100 {
		return loss, avg, errors.New("目标不可达")
	}
	return loss, avg, nil
}

func (d *Daemon) logText(n int) string {
	d.mu.RLock()
	explicit := d.logFilePath
	configPath := d.configPath
	d.mu.RUnlock()

	var candidates []string
	add := func(path string) {
		if strings.TrimSpace(path) == "" {
			return
		}
		for _, prev := range candidates {
			if prev == path {
				return
			}
		}
		candidates = append(candidates, path)
	}
	add(explicit)
	if configPath != "" {
		dir := filepath.Dir(configPath)
		add(filepath.Join(dir, "snetd.log"))
		// Windows service mode writes here; keep it as a platform-neutral
		// candidate so tests and cross-platform configs work unchanged.
		add(filepath.Join(dir, "daemon.log"))
		add(filepath.Join(dir, "Snet-startup.log"))
	}
	var sections []string
	for _, path := range candidates {
		b, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		text := tailLogLines(string(b), n)
		if text == "" {
			continue
		}
		sections = append(sections, "===== "+filepath.Base(path)+" ("+path+") =====\n"+text)
	}
	if len(sections) > 0 {
		return strings.Join(sections, "\n")
	}
	return LogTail(n)
}

func tailLogLines(text string, n int) string {
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	if len(lines) == 1 && lines[0] == "" {
		return ""
	}
	if n > 0 && len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n") + "\n"
}

// CtlReq is the request body for create/join control endpoints.
type CtlReq struct {
	Server string `json:"server"`
	Port   int    `json:"port"`
	Link   string `json:"link"`
	Nid    string `json:"nid"`
	Name   string `json:"name"`
	Subnet string `json:"subnet"`
	NodeID string `json:"nodeId"`

	ApprovalRequired *bool    `json:"approvalRequired"`
	AllowOverlap     *bool    `json:"allowOverlap"`
	CreateCode       string   `json:"createCode"`
	DNSLabel         string   `json:"dnsLabel"`
	DNSEnabled       *bool    `json:"dnsEnabled"`
	PendingID        string   `json:"pendingId"`
	Subnets          []string `json:"subnets"`
	Enabled          *bool    `json:"enabled"`

	// Community-sharing metadata. Pointers distinguish "omitted" (leave
	// unchanged) from an explicit empty value (clear), so the desktop and
	// Android UIs can both update and remove descriptions, tags and visibility.
	Description *string   `json:"description"`
	Tags        *[]string `json:"tags"`
	Visibility  *string   `json:"visibility"`
	// Screen-sharing signaling fields.
	To              string `json:"to,omitempty"`
	Kind            string `json:"kind,omitempty"`
	Payload         string `json:"payload,omitempty"`
	RequireApproval bool   `json:"requireApproval,omitempty"`
	RequestID       string `json:"requestId,omitempty"`
	TargetNodeID    string `json:"targetNodeId,omitempty"`
	// Peer-to-peer file transfer fields.
	TransferID string   `json:"transferId,omitempty"`
	SessionID  string   `json:"sessionId,omitempty"`
	Paths      []string `json:"paths,omitempty"`
	Dir        string   `json:"dir,omitempty"`
}

// CtlJoinReq is the request body of the join endpoint. An invite link is the
// only accepted way in: the network id, the pairing code and the target
// server all travel inside the link, so nothing can be tampered with one by
// one.
type CtlJoinReq struct {
	Port int    `json:"port"`
	Link string `json:"link"`
}

type CtlInspectInviteReq struct {
	Link string `json:"link"`
}

type CtlInspectInviteResp struct {
	NetworkID string `json:"networkId"`
	Name      string `json:"name,omitempty"`
	Server    string `json:"server"`
}

// ServeCtl exposes the local control API for snetctl and the desktop UI.
// The listener is bound to 127.0.0.1 only (no network exposure).
// ctlToken is a shared secret written by the daemon to a 0644 file (readable
// by the desktop GUI which runs as a different privilege domain than the root
// / LocalSystem daemon) and read by all clients; every operational /ctl/*
// request (except /ctl/auth/*) must carry it via the X-Ctl-Token header. Auth
// endpoints (/ctl/auth/*) are protected by their own session mechanism.
// onShutdown is invoked (with the running server) shortly after the
// /ctl/shutdown handler has flushed its response; the caller decides how to
// terminate: a foreground daemon exits the process, while a Windows service
// stops the HTTP server so the service control manager sees a clean stop.
func ServeCtl(d *Daemon, ctlToken, addr string, onShutdown func(*http.Server)) error {
	var srv *http.Server
	mux := http.NewServeMux()

	// Timeout configuration to prevent client hangs and connection leaks.
	// These values are tuned for local control API usage (no network latency).
	const (
		readTimeout = 10 * time.Second // Time to read request headers/body
		// Remote coordination calls (join/create/check-update) can take up to
		// the API client's 30s timeout; a shorter local write timeout makes the
		// Android reverse proxy surface a misleading HTTP 502.
		writeTimeout = 45 * time.Second // Time to write response
		idleTimeout  = 60 * time.Second // Time to keep idle connections alive
	)

	// The web console is proxied by nginx, which injects the ctl-token. That
	// token proves the request reached the local daemon, not that the browser
	// user completed the web login. Requests marked as web-proxied therefore
	// also need a valid web session; native clients (desktop/Android/snetctl)
	// keep using the ctl-token alone.
	auth := &authManager{d: d}
	ctlAuthMux := newCtlAuthHandler(mux, ctlToken, auth)

	mux.HandleFunc("POST /ctl/create", func(w http.ResponseWriter, r *http.Request) {
		var req CtlReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		approval := false
		if req.ApprovalRequired != nil {
			approval = *req.ApprovalRequired
		}
		// An empty address is resolved by Daemon.Create from the configured
		// default server, which new clients preset to the official Cell.
		server := req.Server
		var tags []string
		if req.Tags != nil {
			tags = *req.Tags
		}
		createOpts := []shareOpt{
			ShareOpt(req.Description, tags, req.Visibility),
			AllowOverlapOpt(req.AllowOverlap != nil && *req.AllowOverlap),
			CreateCodeOpt(req.CreateCode),
			DNSLabelOpt(req.DNSLabel),
		}
		if req.DNSEnabled != nil {
			createOpts = append(createOpts, DNSEnabledOpt(*req.DNSEnabled))
		}
		resp, err := d.Create(server, req.Port, req.Name, req.Subnet, approval, createOpts...)
		if err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		writeCtlJSON(w, 200, resp)
	})

	mux.HandleFunc("POST /ctl/create-policy", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Server string `json:"server"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		policy, err := d.CreatePolicy(req.Server)
		if err != nil {
			writeCtlErr(w, 502, err)
			return
		}
		writeCtlJSON(w, 200, policy)
	})

	mux.HandleFunc("POST /ctl/verify-create-code", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Server string `json:"server"`
			Code   string `json:"code"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if err := d.VerifyCreateCode(req.Server, req.Code); err != nil {
			var se *httpStatusErr
			if errors.As(err, &se) && se.code == http.StatusUnauthorized {
				writeCtlErr(w, 401, err)
			} else {
				writeCtlErr(w, 502, err)
			}
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("POST /ctl/join", func(w http.ResponseWriter, r *http.Request) {
		var req CtlJoinReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		// The invite link is the only accepted credential: it carries the
		// network id, the pairing code and the server to join.
		nid, code, linkServer, _, err := protocol.ParseInviteLink(req.Link)
		if err != nil {
			writeCtlErr(w, 400, fmt.Errorf("邀请链接无效: %w", err))
			return
		}
		// The encrypted server reference in the invite is the only server
		// selection for a join. A link without one falls back to the official
		// default, never to a configurable global default.
		server := resolveServer(linkServer)
		resp, err := d.Join(server, req.Port, nid, code)
		if err != nil {
			status, msg := joinErrorDetails(err, server)
			writeCtlErr(w, status, errors.New(msg))
			return
		}
		writeCtlJSON(w, 200, resp)
	})

	// InspectInvite decrypts the server binding without joining. The UI uses
	// this to warn before binding a network to a different SnetServ.
	mux.HandleFunc("POST /ctl/inspect-invite", func(w http.ResponseWriter, r *http.Request) {
		var req CtlInspectInviteReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		nid, _, linkServer, name, err := protocol.ParseInviteLink(req.Link)
		if err != nil {
			writeCtlErr(w, 400, fmt.Errorf("邀请链接无效: %w", err))
			return
		}
		writeCtlJSON(w, 200, CtlInspectInviteResp{
			NetworkID: nid,
			Name:      name,
			Server:    resolveServer(linkServer),
		})
	})

	// InviteLink returns the current invite link of a network. The pairing
	// code and the network id are never handed out separately.
	mux.HandleFunc("GET /ctl/invite", func(w http.ResponseWriter, r *http.Request) {
		nid := r.URL.Query().Get("nid")
		if nid == "" {
			writeCtlErr(w, 400, errors.New("nid is required"))
			return
		}
		resp, err := d.InviteLink(nid)
		if err != nil {
			if errors.Is(err, ErrInviteExpired) {
				writeCtlErr(w, 409, err)
				return
			}
			writeCtlErr(w, 500, err)
			return
		}
		writeCtlJSON(w, 200, resp)
	})

	// RotateInvite replaces the invite link of a network. Every link shared
	// before the rotation stops working immediately.
	mux.HandleFunc("POST /ctl/rotate-invite", func(w http.ResponseWriter, r *http.Request) {
		var req CtlReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		resp, err := d.RotateInvite(req.Nid)
		if err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		writeCtlJSON(w, 200, resp)
	})

	mux.HandleFunc("GET /ctl/status", func(w http.ResponseWriter, r *http.Request) {
		st, err := d.Status()
		if err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		writeCtlJSON(w, 200, st)
	})

	mux.HandleFunc("GET /ctl/check-update", func(w http.ResponseWriter, r *http.Request) {
		platform := strings.TrimSpace(r.URL.Query().Get("platform"))
		resp, err := CheckUpdate(r.Context(), platform)
		if err != nil {
			writeCtlErr(w, 502, err)
			return
		}
		writeCtlJSON(w, 200, resp)
	})

	d.registerNotificationCtl(mux)
	d.registerSSHCtl(mux)
	d.registerSSHSFTPCtl(mux)
	d.registerSelfFilesCtl(mux)

	mux.HandleFunc("POST /ctl/upgrade/download", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Version        string `json:"version"`
			AssetURL       string `json:"assetUrl"`
			SHA256URL      string `json:"sha256Url"`
			ExpectedSHA256 string `json:"expectedSha256"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		st, err := defaultUpgradeDownloader.start(req.Version, req.AssetURL, req.SHA256URL, req.ExpectedSHA256)
		if err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		writeCtlJSON(w, 200, st)
	})

	mux.HandleFunc("GET /ctl/upgrade/progress", func(w http.ResponseWriter, r *http.Request) {
		if PlatformKind() == PlatformOpenWRT {
			writeCtlJSON(w, 200, defaultFirmwareUpdater.status())
			return
		}
		writeCtlJSON(w, 200, defaultUpgradeDownloader.status())
	})

	mux.HandleFunc("GET /ctl/upgrade/result", func(w http.ResponseWriter, r *http.Request) {
		st, err := readFirmwareUpdateResult()
		if err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		if st == nil {
			writeCtlJSON(w, 200, FirmwareUpdateState{State: "idle"})
			return
		}
		writeCtlJSON(w, 200, st)
	})

	mux.HandleFunc("POST /ctl/upgrade/apply", func(w http.ResponseWriter, r *http.Request) {
		if !FirmwareUpdateSupported() {
			writeCtlErr(w, 400, errors.New("当前环境不支持固件自升级"))
			return
		}
		var req struct {
			Version   string `json:"version"`
			AssetURL  string `json:"assetUrl"`
			SHA256    string `json:"sha256"`
			SHA256URL string `json:"sha256Url"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		version := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(req.Version), "v"), "V")
		assetURL := strings.TrimSpace(req.AssetURL)
		shaURL := strings.TrimSpace(req.SHA256URL)
		expectedSHA := strings.TrimSpace(req.SHA256)

		if assetURL == "" {
			resp, err := CheckUpdate(r.Context(), PlatformKind())
			if err != nil {
				writeCtlErr(w, 502, err)
				return
			}
			if !resp.HasUpdate {
				writeCtlErr(w, 400, errors.New("当前已是最新版本"))
				return
			}
			if strings.TrimSpace(resp.AssetURL) == "" {
				writeCtlErr(w, 400, errors.New("未找到当前设备的升级包"))
				return
			}
			version = resp.LatestVersion
			assetURL = resp.AssetURL
			shaURL = resp.SHA256URL
		}
		st, err := defaultFirmwareUpdater.startFirmwareDownload(version, assetURL, shaURL, expectedSHA)
		if err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		writeCtlJSON(w, 200, st)
	})

	mux.HandleFunc("POST /ctl/upgrade/upload", func(w http.ResponseWriter, r *http.Request) {
		if !FirmwareUpdateSupported() {
			writeCtlErr(w, 400, errors.New("当前环境不支持固件自升级"))
			return
		}
		if defaultFirmwareUpdater.busy() {
			writeCtlErr(w, 409, errors.New("升级正在进行中"))
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, firmwareMaxArchive)
		if err := r.ParseMultipartForm(firmwareMaxArchive); err != nil {
			writeCtlErr(w, 400, fmt.Errorf("解析上传失败: %w", err))
			return
		}
		file, hdr, err := r.FormFile("file")
		if err != nil {
			writeCtlErr(w, 400, errors.New("缺少升级包文件"))
			return
		}
		defer file.Close()
		if hdr.Size <= 0 || hdr.Size > firmwareMaxArchive {
			writeCtlErr(w, 400, errors.New("升级包大小不合法"))
			return
		}
		expected := strings.ToLower(strings.TrimSpace(r.FormValue("sha256")))
		if len(expected) != 64 {
			writeCtlErr(w, 400, errors.New("请填写升级包的 SHA-256 校验值"))
			return
		}
		if err := os.MkdirAll(firmwareUpdateDir, 0o755); err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		archivePath := filepath.Join(firmwareUpdateDir, fmt.Sprintf("upload-%d.tar.gz", time.Now().UnixNano()))
		out, err := os.OpenFile(archivePath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
		if err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		hasher := sha256.New()
		_, copyErr := io.Copy(io.MultiWriter(out, hasher), file)
		closeErr := out.Close()
		if copyErr != nil {
			_ = os.Remove(archivePath)
			writeCtlErr(w, 400, fmt.Errorf("保存升级包失败: %w", copyErr))
			return
		}
		if closeErr != nil {
			_ = os.Remove(archivePath)
			writeCtlErr(w, 500, closeErr)
			return
		}
		actual := hex.EncodeToString(hasher.Sum(nil))
		if !strings.EqualFold(actual, expected) {
			_ = os.Remove(archivePath)
			writeCtlErr(w, 400, fmt.Errorf("SHA-256 校验失败: 期望 %s，实际 %s", expected, actual))
			return
		}
		version := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(r.FormValue("version")), "v"), "V")
		st, err := defaultFirmwareUpdater.startFirmwareUpload(archivePath, version)
		if err != nil {
			_ = os.Remove(archivePath)
			writeCtlErr(w, 400, err)
			return
		}
		writeCtlJSON(w, 200, st)
	})

	mux.HandleFunc("POST /ctl/ping", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Target string `json:"target"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		target := strings.TrimSpace(req.Target)
		if net.ParseIP(target) == nil {
			writeCtlErr(w, 400, errors.New("target must be an IP address"))
			return
		}
		if pingBinary() == "" {
			writeCtlErr(w, 500, errors.New("诊断失败：容器内未找到 ping 命令，请更新客户端镜像"))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		loss, avg, err := icmpPing(ctx, target)
		if err != nil {
			writeCtlErr(w, 502, fmt.Errorf("诊断失败：%w", err))
			return
		}
		writeCtlJSON(w, 200, map[string]any{"loss": loss, "avgRtt": avg})
	})

	mux.HandleFunc("POST /ctl/probe", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			NID    string `json:"nid"`
			Target string `json:"target"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		res, err := d.Probe(strings.TrimSpace(req.NID), strings.TrimSpace(req.Target))
		if err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		writeCtlJSON(w, 200, res)
	})

	// Poke sends a few UDP datagrams through the tunnel to force WireGuard to
	// re-handshake with a sleeping peer and refresh NAT mappings.
	mux.HandleFunc("POST /ctl/poke", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Target string `json:"target"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if err := d.Poke(strings.TrimSpace(req.Target)); err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		w.WriteHeader(204)
	})

	mux.HandleFunc("POST /ctl/diagnostics/upload", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Nid        string `json:"nid"`
			Reason     string `json:"reason"`
			Platform   string `json:"platform"`
			OSVersion  string `json:"osVersion"`
			AppVersion string `json:"appVersion"`
		}
		if r.Body != nil {
			_ = json.NewDecoder(r.Body).Decode(&req)
		}
		res, err := d.UploadDiagnostics(r.Context(), req.Nid, req.Reason, req.Platform, req.OSVersion, req.AppVersion)
		if err != nil {
			writeCtlErr(w, 502, err)
			return
		}
		writeCtlJSON(w, 200, res)
	})

	mux.HandleFunc("GET /ctl/logs", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="snet-diagnostic.log"`)
		_, _ = io.WriteString(w, d.logText(2000))
	})

	mux.HandleFunc("POST /ctl/leave", func(w http.ResponseWriter, r *http.Request) {
		var req CtlReq
		if r.Body != nil {
			_ = json.NewDecoder(r.Body).Decode(&req)
		}
		if err := d.Leave(req.Nid); err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		w.WriteHeader(204)
	})

	mux.HandleFunc("POST /ctl/rejoin", func(w http.ResponseWriter, r *http.Request) {
		var req CtlReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if err := d.Rejoin(req.Nid); err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		w.WriteHeader(204)
	})

	mux.HandleFunc("POST /ctl/remove", func(w http.ResponseWriter, r *http.Request) {
		var req CtlReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if err := d.Remove(req.Nid); err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		w.WriteHeader(204)
	})

	mux.HandleFunc("POST /ctl/rename", func(w http.ResponseWriter, r *http.Request) {
		var req CtlReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if err := d.UpdateSettings(req.Nid, req.Name, "", nil); err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		w.WriteHeader(204)
	})

	mux.HandleFunc("POST /ctl/rename-node-device", func(w http.ResponseWriter, r *http.Request) {
		var req CtlReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if err := d.RenameNetworkDevice(req.Nid, req.NodeID, req.Name); err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		w.WriteHeader(204)
	})

	mux.HandleFunc("POST /ctl/set-node-ip", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Nid    string `json:"nid"`
			NodeID string `json:"nodeId"`
			IP     string `json:"ip"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if err := d.SetNodeIP(req.Nid, req.NodeID, req.IP); err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		w.WriteHeader(204)
	})

	// Set a peer node's role (owner-only). The transfer-ownership UI and the
	// member role selector both go through this endpoint.
	mux.HandleFunc("POST /ctl/role", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Nid    string `json:"nid"`
			NodeID string `json:"nodeId"`
			Role   string `json:"role"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if err := d.SetNodeRole(req.Nid, req.NodeID, req.Role); err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("GET /ctl/ingress", func(w http.ResponseWriter, r *http.Request) {
		includeDisabled := r.URL.Query().Get("all") == "1" || r.URL.Query().Get("includeDisabled") == "1"
		routes, err := d.IngressRoutesContext(r.Context(), r.URL.Query().Get("nid"), includeDisabled)
		if err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		writeCtlJSON(w, 200, routes)
	})

	mux.HandleFunc("POST /ctl/ingress", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Nid           string   `json:"nid"`
			TargetKind    string   `json:"targetKind"`
			TargetNodeID  string   `json:"targetNodeId"`
			TargetIP      string   `json:"targetIp"`
			Name          string   `json:"name"`
			Domain        string   `json:"domain"`
			Scheme        string   `json:"scheme"`
			Port          int      `json:"port"`
			AuthMode      string   `json:"authMode"`
			AuthUser      string   `json:"authUser"`
			AuthPassword  string   `json:"authPassword"`
			AuthPin       string   `json:"authPin"`
			AllowIPs      []string `json:"allowIps"`
			AllowMethods  []string `json:"allowMethods"`
			DenyPaths     []string `json:"denyPaths"`
			AllowedUsers  []string `json:"allowedUsers"`
			AllowedGroups []string `json:"allowedGroups"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		route, err := d.CreateIngress(req.Nid, protocol.CreateIngressReq{
			TargetKind: req.TargetKind, TargetNodeID: req.TargetNodeID, TargetIP: req.TargetIP,
			Name: req.Name, Domain: req.Domain, Scheme: req.Scheme, Port: req.Port,
			AuthMode: req.AuthMode, AuthUser: req.AuthUser, AuthPassword: req.AuthPassword, AuthPin: req.AuthPin, AllowIPs: req.AllowIPs, AllowMethods: req.AllowMethods, DenyPaths: req.DenyPaths, AllowedUsers: req.AllowedUsers, AllowedGroups: req.AllowedGroups,
		})
		if err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		writeCtlJSON(w, 201, route)
	})

	mux.HandleFunc("PATCH /ctl/ingress", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Nid           string   `json:"nid"`
			RouteID       string   `json:"routeId"`
			TargetKind    string   `json:"targetKind"`
			TargetNodeID  string   `json:"targetNodeId"`
			TargetIP      string   `json:"targetIp"`
			Name          string   `json:"name"`
			Domain        string   `json:"domain"`
			Scheme        string   `json:"scheme"`
			Port          int      `json:"port"`
			Enabled       *bool    `json:"enabled"`
			AuthMode      string   `json:"authMode"`
			AuthUser      string   `json:"authUser"`
			AuthPassword  string   `json:"authPassword"`
			AuthPin       string   `json:"authPin"`
			AllowIPs      []string `json:"allowIps"`
			AllowMethods  []string `json:"allowMethods"`
			DenyPaths     []string `json:"denyPaths"`
			AllowedUsers  []string `json:"allowedUsers"`
			AllowedGroups []string `json:"allowedGroups"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		route, err := d.UpdateIngress(req.Nid, req.RouteID, protocol.UpdateIngressReq{
			TargetKind: req.TargetKind, TargetNodeID: req.TargetNodeID, TargetIP: req.TargetIP,
			Name: req.Name, Domain: req.Domain, Scheme: req.Scheme, Port: req.Port, Enabled: req.Enabled,
			AuthMode: req.AuthMode, AuthUser: req.AuthUser, AuthPassword: req.AuthPassword, AuthPin: req.AuthPin, AllowIPs: req.AllowIPs, AllowMethods: req.AllowMethods, DenyPaths: req.DenyPaths, AllowedUsers: req.AllowedUsers, AllowedGroups: req.AllowedGroups,
		})
		if err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		writeCtlJSON(w, 200, route)
	})

	mux.HandleFunc("GET /ctl/acl", func(w http.ResponseWriter, r *http.Request) {
		state, err := d.ACLState(r.Context(), r.URL.Query().Get("nid"))
		if err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		writeCtlJSON(w, 200, state)
	})

	mux.HandleFunc("POST /ctl/acl/mode", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Nid  string `json:"nid"`
			Mode string `json:"mode"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if err := d.SetACLMode(r.Context(), body.Nid, body.Mode); err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("POST /ctl/acl/groups", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Nid         string `json:"nid"`
			Name        string `json:"name"`
			Description string `json:"description"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		g, err := d.CreateACLGroup(r.Context(), body.Nid, protocol.CreateACLGroupReq{Name: body.Name, Description: body.Description})
		if err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		writeCtlJSON(w, 201, g)
	})

	mux.HandleFunc("PATCH /ctl/acl/groups", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Nid         string  `json:"nid"`
			GroupID     string  `json:"groupId"`
			Name        *string `json:"name,omitempty"`
			Description *string `json:"description,omitempty"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		g, err := d.UpdateACLGroup(r.Context(), body.Nid, body.GroupID, protocol.UpdateACLGroupReq{Name: body.Name, Description: body.Description})
		if err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		writeCtlJSON(w, 200, g)
	})

	mux.HandleFunc("PUT /ctl/acl/groups/members", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Nid     string   `json:"nid"`
			GroupID string   `json:"groupId"`
			NodeIDs []string `json:"nodeIds"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if err := d.SetACLGroupMembers(r.Context(), body.Nid, body.GroupID, body.NodeIDs); err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		w.WriteHeader(204)
	})

	mux.HandleFunc("DELETE /ctl/acl/groups", func(w http.ResponseWriter, r *http.Request) {
		if err := d.DeleteACLGroup(r.Context(), r.URL.Query().Get("nid"), r.URL.Query().Get("gid")); err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("PUT /ctl/acl/node-groups", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Nid      string   `json:"nid"`
			NodeID   string   `json:"nodeId"`
			GroupIDs []string `json:"groupIds"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if err := d.SetNodeGroups(r.Context(), body.Nid, body.NodeID, body.GroupIDs); err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("POST /ctl/acl/policies", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Nid string `json:"nid"`
			protocol.CreateACLPolicyReq
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		p, err := d.CreateACLPolicy(r.Context(), body.Nid, body.CreateACLPolicyReq)
		if err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		writeCtlJSON(w, 201, p)
	})

	mux.HandleFunc("PATCH /ctl/acl/policies", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Nid      string `json:"nid"`
			PolicyID string `json:"policyId"`
			Enabled  *bool  `json:"enabled"`
			protocol.UpdateACLPolicyReq
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		req := body.UpdateACLPolicyReq
		if body.Enabled != nil {
			req.Enabled = body.Enabled
		}
		p, err := d.UpdateACLPolicy(r.Context(), body.Nid, body.PolicyID, req)
		if err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		writeCtlJSON(w, 200, p)
	})

	mux.HandleFunc("DELETE /ctl/acl/policies", func(w http.ResponseWriter, r *http.Request) {
		if err := d.DeleteACLPolicy(r.Context(), r.URL.Query().Get("nid"), r.URL.Query().Get("pid")); err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("DELETE /ctl/ingress", func(w http.ResponseWriter, r *http.Request) {
		if err := d.DeleteIngress(r.URL.Query().Get("nid"), r.URL.Query().Get("routeId")); err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("PUT /ctl/ingress-consent", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Nid     string `json:"nid"`
			RouteID string `json:"routeId"`
			Allow   bool   `json:"allow"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if err := d.SetIngressMappingConsent(req.Nid, req.RouteID, req.Allow); err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("PUT /ctl/ingress-allow", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Nid   string `json:"nid"`
			Allow bool   `json:"allow"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if err := d.SetIngressAllowed(req.Nid, req.Allow); err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("PUT /ctl/route-ingress", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Nid   string `json:"nid"`
			CIDR  string `json:"cidr"`
			Allow bool   `json:"allow"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if err := d.SetRouteIngressAllowed(req.Nid, req.CIDR, req.Allow); err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("POST /ctl/rename-device", func(w http.ResponseWriter, r *http.Request) {
		var req CtlReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if err := d.SetDeviceName(req.Name); err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		w.WriteHeader(204)
	})

	// Automatic NAT mapping is a device-wide setting, so it has its own
	// endpoint instead of overloading the per-network settings API.
	mux.HandleFunc("POST /ctl/nat", func(w http.ResponseWriter, r *http.Request) {
		var req CtlReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if req.Enabled == nil {
			writeCtlErr(w, 400, errors.New("缺少 enabled"))
			return
		}
		if err := d.SetNATMapping(*req.Enabled); err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		w.WriteHeader(204)
	})

	mux.HandleFunc("GET /ctl/default-server", func(w http.ResponseWriter, r *http.Request) {
		writeCtlJSON(w, 200, map[string]string{"server": d.DefaultServerURL()})
	})

	mux.HandleFunc("POST /ctl/default-server", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Server string `json:"server"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if err := d.SetDefaultServerURL(req.Server); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		w.WriteHeader(204)
	})

	mux.HandleFunc("GET /ctl/language", func(w http.ResponseWriter, r *http.Request) {
		writeCtlJSON(w, 200, map[string]string{"language": d.Language()})
	})

	mux.HandleFunc("POST /ctl/language", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Language string `json:"language"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if err := d.SetLanguage(req.Language); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		w.WriteHeader(204)
	})

	mux.HandleFunc("POST /ctl/legal/accept", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Version  string `json:"version"`
			Platform string `json:"platform"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if err := d.AcceptLegal(req.Version, req.Platform); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		w.WriteHeader(204)
	})

	mux.HandleFunc("GET /ctl/server-ip", func(w http.ResponseWriter, r *http.Request) {
		writeCtlJSON(w, 200, map[string]string{"ip": d.DefaultServerIP()})
	})

	mux.HandleFunc("POST /ctl/server-ip", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			IP string `json:"ip"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if err := d.SetDefaultServerIP(req.IP); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		w.WriteHeader(204)
	})

	// Relay switches are device-wide: allowRelay makes this device a relay
	// gateway for the networks it belongs to, useRelay controls whether it
	// honours the network's delegated routes.
	mux.HandleFunc("POST /ctl/route-enabled", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Nid     string `json:"nid"`
			CIDR    string `json:"cidr"`
			Enabled bool   `json:"enabled"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if err := d.SetRouteEnabled(req.Nid, req.CIDR, req.Enabled); err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		w.WriteHeader(204)
	})

	mux.HandleFunc("POST /ctl/lan-nat", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Nid     string `json:"nid"`
			Enabled bool   `json:"enabled"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if err := d.SetLANNAT(req.Nid, req.Enabled); err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		w.WriteHeader(204)
	})

	mux.HandleFunc("POST /ctl/relay", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			AllowRelay bool `json:"allowRelay"`
			UseRelay   bool `json:"useRelay"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if err := d.SetRelayOptions(req.AllowRelay, req.UseRelay); err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		w.WriteHeader(204)
	})

	mux.HandleFunc("POST /ctl/settings", func(w http.ResponseWriter, r *http.Request) {
		var req CtlReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		var tags []string
		if req.Tags != nil {
			tags = *req.Tags
		}
		settingsOpts := []shareOpt{ShareOpt(req.Description, tags, req.Visibility)}
		if req.DNSLabel != "" {
			settingsOpts = append(settingsOpts, DNSLabelOpt(req.DNSLabel))
		}
		if req.DNSEnabled != nil {
			settingsOpts = append(settingsOpts, DNSEnabledOpt(*req.DNSEnabled))
		}
		if err := d.UpdateSettings(req.Nid, req.Name, req.Subnet, req.ApprovalRequired, settingsOpts...); err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		w.WriteHeader(204)
	})

	mux.HandleFunc("POST /ctl/hub", func(w http.ResponseWriter, r *http.Request) {
		var req CtlReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if req.Enabled == nil {
			writeCtlErr(w, 400, errors.New("缺少 enabled"))
			return
		}
		if err := d.SetOfficialHub(req.Nid, *req.Enabled); err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		w.WriteHeader(204)
	})

	mux.HandleFunc("POST /ctl/approve", func(w http.ResponseWriter, r *http.Request) {
		var req CtlReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if err := d.ApprovePending(req.Nid, req.PendingID); err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		w.WriteHeader(204)
	})

	mux.HandleFunc("POST /ctl/deny", func(w http.ResponseWriter, r *http.Request) {
		var req CtlReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if err := d.DenyPending(req.Nid, req.PendingID); err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		w.WriteHeader(204)
	})

	mux.HandleFunc("POST /ctl/cancel-pending", func(w http.ResponseWriter, r *http.Request) {
		var req CtlReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if err := d.CancelPending(req.PendingID); err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		w.WriteHeader(204)
	})

	mux.HandleFunc("POST /ctl/delete", func(w http.ResponseWriter, r *http.Request) {
		var req CtlReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if err := d.DeleteNetwork(req.Nid); err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		w.WriteHeader(204)
	})

	mux.HandleFunc("POST /ctl/kick", func(w http.ResponseWriter, r *http.Request) {
		var req CtlReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if err := d.Kick(req.Nid, req.NodeID); err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		w.WriteHeader(204)
	})

	mux.HandleFunc("POST /ctl/reset-code", func(w http.ResponseWriter, r *http.Request) {
		var req CtlReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		code, err := d.ResetCode(req.Nid)
		if err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		writeCtlJSON(w, 200, map[string]string{"pairingCode": code})
	})

	// Delegated relay routes. The network owner assigns a CIDR to a node; the
	// route stays pending until that node confirms it can act as the gateway.
	mux.HandleFunc("POST /ctl/routes", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Nid    string           `json:"nid"`
			Routes []protocol.Route `json:"routes"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if err := d.SetRoutes(req.Nid, req.Routes); err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		w.WriteHeader(204)
	})

	// Quick-access services: <label>.<dnsDomain> -> targetIp[:port].
	mux.HandleFunc("GET /ctl/services", func(w http.ResponseWriter, r *http.Request) {
		nid := r.URL.Query().Get("nid")
		services, err := d.ServicesContext(r.Context(), nid)
		if err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		writeCtlJSON(w, 200, services)
	})

	mux.HandleFunc("PUT /ctl/services", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Nid      string           `json:"nid"`
			Services []NetworkService `json:"services"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		services, err := d.SetServices(req.Nid, req.Services)
		if err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		writeCtlJSON(w, 200, services)
	})

	mux.HandleFunc("POST /ctl/services/probe", func(w http.ResponseWriter, r *http.Request) {
		rc := http.NewResponseController(w)
		_ = rc.SetReadDeadline(time.Time{})
		_ = rc.SetWriteDeadline(time.Time{})
		var req struct {
			Targets []ServiceProbeTarget `json:"targets"`
			Force   bool                 `json:"force"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if len(req.Targets) > serviceProbeMaxTargets {
			writeCtlErr(w, 400, fmt.Errorf("一次最多探测 %d 个快捷服务目标", serviceProbeMaxTargets))
			return
		}
		results := d.ProbeServices(r.Context(), req.Targets, req.Force)
		writeCtlJSON(w, 200, map[string]any{"results": results})
	})

	mux.HandleFunc("GET /ctl/file-transfers/config", func(w http.ResponseWriter, r *http.Request) {
		writeCtlJSON(w, 200, d.FileTransferConfig())
	})

	mux.HandleFunc("POST /ctl/file-transfers/config", func(w http.ResponseWriter, r *http.Request) {
		var req CtlReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		cfg, err := d.SetFileTransferDir(req.Dir)
		if err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		writeCtlJSON(w, 200, cfg)
	})

	mux.HandleFunc("POST /ctl/file-transfers/open-dir", func(w http.ResponseWriter, r *http.Request) {
		var req CtlReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if err := d.OpenFileTransferDir(req.Nid, req.TransferID); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		w.WriteHeader(204)
	})

	mux.HandleFunc("GET /ctl/file-transfers", func(w http.ResponseWriter, r *http.Request) {
		nid := strings.TrimSpace(r.URL.Query().Get("nid"))
		resp, err := d.ListFileTransfers(nid)
		if err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		writeCtlJSON(w, 200, resp)
	})

	mux.HandleFunc("GET /ctl/file-transfers/state", func(w http.ResponseWriter, r *http.Request) {
		nid := strings.TrimSpace(r.URL.Query().Get("nid"))
		id := strings.TrimSpace(r.URL.Query().Get("id"))
		resp, err := d.GetFileTransfer(nid, id)
		if err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		writeCtlJSON(w, 200, resp)
	})

	mux.HandleFunc("POST /ctl/file-transfers/stage", func(w http.ResponseWriter, r *http.Request) {
		// Browser uploads can take much longer than the ctl server's default
		// 10s read deadline, but the request body and staged total are capped.
		rc := http.NewResponseController(w)
		_ = rc.SetReadDeadline(time.Time{})
		_ = rc.SetWriteDeadline(time.Time{})
		limits := d.fileTransferLimits()
		maxBody := limits.MaxTotalBytes
		if maxBody <= math.MaxInt64-(4<<20) {
			maxBody += 4 << 20 // multipart framing/header allowance
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxBody)
		mr, err := r.MultipartReader()
		if err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		paths := make([]string, 0, 4)
		cleanup := func() {
			dirs := d.fileTransfers.takeStagedDirs(paths)
			removeFileTransferDirs(dirs)
		}
		fail := func(code int, err error) {
			cleanup()
			writeCtlErr(w, code, err)
		}
		var total int64
		for {
			part, err := mr.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				fail(400, err)
				return
			}
			if part.FileName() == "" {
				_ = part.Close()
				continue
			}
			if len(paths) >= protocol.FileTransferMaxFiles {
				_ = part.Close()
				fail(400, fmt.Errorf("一次最多发送 %d 个文件", protocol.FileTransferMaxFiles))
				return
			}
			path, n, err := d.StageFileTransferFile(part, part.FileName())
			_ = part.Close()
			if err != nil {
				fail(400, err)
				return
			}
			paths = append(paths, path)
			total += n
			if total > limits.MaxTotalBytes {
				fail(http.StatusRequestEntityTooLarge, fmt.Errorf("本次传输总大小超过上限（%s）", formatFileTransferBytes(limits.MaxTotalBytes)))
				return
			}
		}
		if len(paths) == 0 {
			fail(400, errors.New("没有收到文件"))
			return
		}
		writeCtlJSON(w, 200, map[string]any{"paths": paths})
	})

	mux.HandleFunc("POST /ctl/file-transfers/offer", func(w http.ResponseWriter, r *http.Request) {
		// macOS desktop staging and hashing large files can take longer than
		// the ctl server's default 10s deadline.
		rc := http.NewResponseController(w)
		_ = rc.SetReadDeadline(time.Time{})
		_ = rc.SetWriteDeadline(time.Time{})
		var req CtlReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		resp, err := d.OfferFileTransfer(req.Nid, req.TargetNodeID, req.Paths, req.SessionID)
		if err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		writeCtlJSON(w, 200, resp)
	})

	mux.HandleFunc("POST /ctl/file-transfers/delete", func(w http.ResponseWriter, r *http.Request) {
		var req CtlReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if err := d.DeleteFileTransfer(req.Nid, req.TransferID); err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		w.WriteHeader(204)
	})

	mux.HandleFunc("POST /ctl/file-transfers/clear", func(w http.ResponseWriter, r *http.Request) {
		var req CtlReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		cleared, err := d.ClearFileTransfers(req.Nid)
		if err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		writeCtlJSON(w, 200, map[string]int{"cleared": cleared})
	})

	mux.HandleFunc("POST /ctl/file-transfers/accept", func(w http.ResponseWriter, r *http.Request) {
		var req CtlReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		resp, err := d.AcceptFileTransfer(req.Nid, req.TransferID)
		if err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		writeCtlJSON(w, 200, resp)
	})

	mux.HandleFunc("POST /ctl/file-transfers/decline", func(w http.ResponseWriter, r *http.Request) {
		var req CtlReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if err := d.DeclineFileTransfer(req.Nid, req.TransferID); err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		w.WriteHeader(204)
	})

	mux.HandleFunc("POST /ctl/file-transfers/cancel", func(w http.ResponseWriter, r *http.Request) {
		var req CtlReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if err := d.CancelFileTransfer(req.Nid, req.TransferID); err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		w.WriteHeader(204)
	})

	mux.HandleFunc("POST /ctl/file-transfers/retry", func(w http.ResponseWriter, r *http.Request) {
		var req CtlReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		resp, err := d.RetryFileTransfer(req.Nid, req.TransferID)
		if err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		writeCtlJSON(w, 200, resp)
	})

	mux.HandleFunc("POST /ctl/file-transfers/send", func(w http.ResponseWriter, r *http.Request) {
		var req CtlReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		resp, err := d.StartFileTransfer(req.Nid, req.TransferID)
		if err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		writeCtlJSON(w, 200, resp)
	})

	mux.HandleFunc("POST /ctl/file-transfers/session/heartbeat", func(w http.ResponseWriter, r *http.Request) {
		var req CtlReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if err := d.TouchFileTransferSession(req.Nid, req.TransferID); err != nil {
			writeCtlErr(w, 404, err)
			return
		}
		w.WriteHeader(204)
	})

	mux.HandleFunc("POST /ctl/file-transfers/session/close", func(w http.ResponseWriter, r *http.Request) {
		var req CtlReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if err := d.CloseFileTransferSession(req.Nid, req.TransferID); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		w.WriteHeader(204)
	})

	mux.HandleFunc("GET /ctl/screen-share", func(w http.ResponseWriter, r *http.Request) {
		nid := r.URL.Query().Get("nid")
		state, err := d.ScreenShareState(nid)
		if err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		writeCtlJSON(w, 200, state)
	})

	mux.HandleFunc("POST /ctl/screen-share/start", func(w http.ResponseWriter, r *http.Request) {
		var req CtlReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		resp, err := d.StartScreenShare(req.Nid, req.RequireApproval)
		if err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		writeCtlJSON(w, 200, resp)
	})

	mux.HandleFunc("POST /ctl/screen-share/stop", func(w http.ResponseWriter, r *http.Request) {
		var req CtlReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if err := d.StopScreenShare(req.Nid); err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		w.WriteHeader(204)
	})

	mux.HandleFunc("POST /ctl/screen-share/heartbeat", func(w http.ResponseWriter, r *http.Request) {
		var req CtlReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if err := d.HeartbeatScreenShare(req.Nid); err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		w.WriteHeader(204)
	})

	mux.HandleFunc("GET /ctl/screen-share/ice", func(w http.ResponseWriter, r *http.Request) {
		resp, err := d.ScreenShareICE(r.URL.Query().Get("nid"))
		if err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		writeCtlJSON(w, 200, resp)
	})

	mux.HandleFunc("GET /ctl/screen-share/requests", func(w http.ResponseWriter, r *http.Request) {
		nid := strings.TrimSpace(r.URL.Query().Get("nid"))
		resp, err := d.ScreenShareRequests(nid)
		if err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		writeCtlJSON(w, 200, resp)
	})

	mux.HandleFunc("POST /ctl/screen-share/requests", func(w http.ResponseWriter, r *http.Request) {
		var req CtlReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		resp, err := d.CreateScreenShareRequest(req.Nid, req.TargetNodeID)
		if err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		writeCtlJSON(w, 200, resp)
	})

	mux.HandleFunc("POST /ctl/screen-share/requests/approve", func(w http.ResponseWriter, r *http.Request) {
		var req CtlReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		resp, err := d.ApproveScreenShareRequest(req.Nid, req.RequestID)
		if err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		writeCtlJSON(w, 200, resp)
	})

	mux.HandleFunc("POST /ctl/screen-share/requests/deny", func(w http.ResponseWriter, r *http.Request) {
		var req CtlReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if err := d.DenyScreenShareRequest(req.Nid, req.RequestID); err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		w.WriteHeader(204)
	})

	mux.HandleFunc("POST /ctl/screen-share/requests/cancel", func(w http.ResponseWriter, r *http.Request) {
		var req CtlReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if err := d.CancelScreenShareRequest(req.Nid, req.RequestID); err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		w.WriteHeader(204)
	})

	mux.HandleFunc("POST /ctl/screen-share/join", func(w http.ResponseWriter, r *http.Request) {
		var req CtlReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		resp, err := d.JoinScreenShare(req.Nid)
		if err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		writeCtlJSON(w, 200, resp)
	})

	mux.HandleFunc("POST /ctl/screen-share/approve-viewer", func(w http.ResponseWriter, r *http.Request) {
		var req CtlReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if err := d.ApproveScreenShareViewer(req.Nid, req.NodeID); err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		w.WriteHeader(204)
	})

	mux.HandleFunc("POST /ctl/screen-share/deny-viewer", func(w http.ResponseWriter, r *http.Request) {
		var req CtlReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if err := d.DenyScreenShareViewer(req.Nid, req.NodeID); err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		w.WriteHeader(204)
	})

	mux.HandleFunc("POST /ctl/screen-share/leave", func(w http.ResponseWriter, r *http.Request) {
		var req CtlReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if err := d.LeaveScreenShare(req.Nid, req.NodeID); err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		w.WriteHeader(204)
	})

	mux.HandleFunc("POST /ctl/screen-share/signal", func(w http.ResponseWriter, r *http.Request) {
		var req CtlReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if err := d.ScreenShareSignal(req.Nid, protocol.ScreenShareSignalReq{To: req.To, Kind: req.Kind, Payload: req.Payload}); err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		w.WriteHeader(204)
	})

	mux.HandleFunc("GET /ctl/screen-share/events", func(w http.ResponseWriter, r *http.Request) {
		nid := r.URL.Query().Get("nid")
		var after int64
		if raw := strings.TrimSpace(r.URL.Query().Get("after")); raw != "" {
			v, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || v < 0 {
				writeCtlErr(w, 400, errors.New("invalid after"))
				return
			}
			after = v
		}
		wait := 6
		if raw := strings.TrimSpace(r.URL.Query().Get("wait")); raw != "" {
			if v, err := strconv.Atoi(raw); err == nil && v > 0 {
				wait = v
			}
		}
		events, err := d.ScreenShareEventsContext(r.Context(), nid, after, wait)
		if err != nil {
			// Client disconnect/cancel is normal for long polling.
			if r.Context().Err() == nil {
				writeCtlErr(w, 500, err)
			}
			return
		}
		if events == nil {
			events = []protocol.ScreenShareEvent{}
		}
		writeCtlJSON(w, 200, events)
	})

	mux.HandleFunc("GET /ctl/gateways", func(w http.ResponseWriter, r *http.Request) {
		nid := r.URL.Query().Get("nid")
		gateways, err := d.Gateways(nid)
		if err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		writeCtlJSON(w, 200, gateways)
	})

	mux.HandleFunc("POST /ctl/wireguard-config", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Nid           string `json:"nid"`
			GatewayNodeID string `json:"gatewayNodeID"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		cfg, nodeID, err := d.WireGuardConfig(req.Nid, req.GatewayNodeID)
		if err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		writeCtlJSON(w, 200, map[string]string{"nodeId": nodeID, "config": cfg})
	})

	mux.HandleFunc("GET /ctl/wireguard-exports", func(w http.ResponseWriter, r *http.Request) {
		nid := r.URL.Query().Get("nid")
		writeCtlJSON(w, 200, d.WireGuardExports(nid))
	})

	mux.HandleFunc("GET /ctl/netinfo", func(w http.ResponseWriter, r *http.Request) {
		nid := r.URL.Query().Get("nid")
		info, err := d.InfoContextFresh(r.Context(), nid, r.URL.Query().Get("fresh") == "1")
		if err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		writeCtlJSON(w, 200, info)
	})

	mux.HandleFunc("GET /ctl/audit", func(w http.ResponseWriter, r *http.Request) {
		nid := r.URL.Query().Get("nid")
		q := url.Values{}
		for _, key := range []string{"limit", "before", "action", "actor", "result"} {
			if v := r.URL.Query().Get(key); v != "" {
				q.Set(key, v)
			}
		}
		entries, err := d.AuditLog(r.Context(), nid, q)
		if err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		writeCtlJSON(w, 200, entries)
	})

	mux.HandleFunc("GET /ctl/audit/export", func(w http.ResponseWriter, r *http.Request) {
		nid := r.URL.Query().Get("nid")
		format := r.URL.Query().Get("format")
		if format == "" {
			format = "jsonl"
		}
		q := url.Values{}
		for _, key := range []string{"before", "action", "actor", "result"} {
			if v := r.URL.Query().Get(key); v != "" {
				q.Set(key, v)
			}
		}
		body, ct, err := d.ExportAudit(r.Context(), nid, format, q)
		if err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		if ct == "" {
			if format == "csv" {
				ct = "text/csv; charset=utf-8"
			} else {
				ct = "application/x-ndjson; charset=utf-8"
			}
		}
		w.Header().Set("Content-Type", ct)
		w.Header().Set("Content-Disposition", `attachment; filename="snet-audit-`+nid+`.`+format+`"`)
		_, _ = w.Write([]byte(body))
	})

	mux.HandleFunc("GET /ctl/peers", func(w http.ResponseWriter, r *http.Request) {
		nid := r.URL.Query().Get("nid")
		peers, err := d.PeersContextFresh(r.Context(), nid, r.URL.Query().Get("fresh") == "1")
		if err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		writeCtlJSON(w, 200, peers)
	})

	// Legacy UI/diagnostic endpoint. It uses the global default server only for
	// display and never participates in network routing.
	mux.HandleFunc("GET /ctl/local-subnets", func(w http.ResponseWriter, r *http.Request) {
		subnets := d.DetectLocalSubnets()
		writeCtlJSON(w, 200, map[string]any{"subnets": subnets})
	})

	mux.HandleFunc("POST /ctl/device-id", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			DeviceID string `json:"deviceId"`
		}
		if r.Body != nil {
			_ = json.NewDecoder(r.Body).Decode(&req)
		}
		if req.DeviceID != "" {
			if err := d.SetDeviceID(req.DeviceID); err != nil {
				writeCtlErr(w, 500, err)
				return
			}
		}
		d.mu.Lock()
		id := d.cfg.DeviceID
		d.mu.Unlock()
		writeCtlJSON(w, 200, map[string]string{"deviceId": id})
	})

	mux.HandleFunc("POST /ctl/claim", func(w http.ResponseWriter, r *http.Request) {
		var req CtlReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if err := d.Claim(req.Nid); err != nil {
			writeCtlErr(w, 500, err)
			return
		}
		w.WriteHeader(204)
	})

	mux.HandleFunc("POST /ctl/shutdown", func(w http.ResponseWriter, r *http.Request) {
		// Gracefully stop the daemon: close all tunnels in memory (config on
		// disk keeps Active=true so a later start restores them), then let the
		// caller terminate the process. A foreground daemon exits with code 0
		// so launchd (KeepAlive SuccessfulExit=false) does not restart the job;
		// a Windows service stops the HTTP server so SCM records a clean
		// SERVICE_STOPPED and does not trigger crash-recovery restarts.
		d.Close()
		w.WriteHeader(204)
		go func() {
			time.Sleep(shutdownGraceDelay)
			onShutdown(srv)
		}()
	})

	// ── Auth endpoints ──────────────────────────────────────────────
	mux.HandleFunc("POST /ctl/auth/login", auth.handleLogin)
	mux.HandleFunc("POST /ctl/auth/logout", auth.handleLogout)
	mux.HandleFunc("GET /ctl/auth/check", auth.handleCheck)
	mux.HandleFunc("POST /ctl/auth/password", auth.handlePassword)

	srv = &http.Server{
		Addr:           addr,
		Handler:        ctlAuthMux,
		ReadTimeout:    readTimeout,
		WriteTimeout:   writeTimeout,
		IdleTimeout:    idleTimeout,
		MaxHeaderBytes: 1 << 20, // 1MB
	}
	return srv.ListenAndServe()
}

// newCtlAuthHandler gates all /ctl/* requests (except /ctl/auth/*) with the
// shared ctl token. Requests arriving through the Docker web proxy also need a
// valid web session, because nginx injects the ctl token for the browser.
func newCtlAuthHandler(next http.Handler, ctlToken string, auth *authManager) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/ctl/auth/") {
			next.ServeHTTP(w, r)
			return
		}
		got := r.Header.Get("X-Ctl-Token")
		if subtle.ConstantTimeCompare([]byte(got), []byte(ctlToken)) != 1 {
			writeCtlErr(w, http.StatusUnauthorized, errors.New("missing or invalid ctl token"))
			return
		}
		if r.Header.Get("X-Snet-Web") == "1" && (auth == nil || !auth.authorized(r)) {
			// The upgrade result stays readable without a web session so the
			// console can report the outcome after snetd restarts (web
			// sessions live in memory and are lost with the process).
			if !(r.Method == http.MethodGet && r.URL.Path == "/ctl/upgrade/result") {
				writeCtlErr(w, http.StatusUnauthorized, errors.New("web login required"))
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// authManager handles web console authentication with bcrypt passwords
// and in-memory session tokens.
type authManager struct {
	d        *Daemon
	mu       sync.Mutex
	sessions map[string]time.Time // token -> expiry
}

// authorized reports whether the request carries a valid web session. A daemon
// with no web password configured is still in first-run setup, so web access
// remains open until the operator sets a password.
func (a *authManager) authorized(r *http.Request) bool {
	if a == nil || a.d == nil || a.d.cfg == nil {
		return false
	}
	a.d.mu.RLock()
	hasPassword := a.d.cfg.WebPasswordHash != ""
	a.d.mu.RUnlock()
	if !hasPassword {
		return true
	}
	token := extractToken(r)
	if token == "" {
		return false
	}
	a.mu.Lock()
	expiry, ok := a.sessions[token]
	a.mu.Unlock()
	return ok && time.Now().Before(expiry)
}

func (a *authManager) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Password string `json:"password"`
		Remember bool   `json:"remember"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeCtlErr(w, 400, err)
		return
	}
	a.d.mu.Lock()
	hash := a.d.cfg.WebPasswordHash
	a.d.mu.Unlock()
	if hash == "" {
		writeCtlErr(w, 400, errors.New("未设置密码"))
		return
	}
	if err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(req.Password)); err != nil {
		writeCtlErr(w, 401, errors.New("密码错误"))
		return
	}
	token, err := generateToken(32)
	if err != nil {
		writeCtlErr(w, 500, err)
		return
	}
	a.mu.Lock()
	if a.sessions == nil {
		a.sessions = make(map[string]time.Time)
	}
	expiry := time.Now().Add(24 * time.Hour)
	if req.Remember {
		expiry = time.Now().Add(30 * 24 * time.Hour)
	}
	a.sessions[token] = expiry
	a.mu.Unlock()
	writeCtlJSON(w, 200, map[string]string{"token": token})
}

func (a *authManager) handleLogout(w http.ResponseWriter, r *http.Request) {
	token := extractToken(r)
	if token != "" {
		a.mu.Lock()
		delete(a.sessions, token)
		a.mu.Unlock()
	}
	w.WriteHeader(204)
}

func (a *authManager) handleCheck(w http.ResponseWriter, r *http.Request) {
	a.d.mu.Lock()
	hasPassword := a.d.cfg.WebPasswordHash != ""
	a.d.mu.Unlock()
	if !hasPassword {
		writeCtlJSON(w, 200, map[string]any{"hasPassword": false, "authenticated": true})
		return
	}
	token := extractToken(r)
	a.mu.Lock()
	expiry, ok := a.sessions[token]
	a.mu.Unlock()
	authenticated := ok && time.Now().Before(expiry)
	writeCtlJSON(w, 200, map[string]any{"hasPassword": true, "authenticated": authenticated})
}

func (a *authManager) handlePassword(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Current string `json:"current"`
		New     string `json:"new"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeCtlErr(w, 400, err)
		return
	}
	if len(req.New) < 8 {
		writeCtlErr(w, 400, errors.New("密码至少需要8个字符"))
		return
	}
	a.d.mu.Lock()
	hasPassword := a.d.cfg.WebPasswordHash != ""
	a.d.mu.Unlock()

	if hasPassword {
		if !a.authorized(r) {
			writeCtlErr(w, 401, errors.New("未登录"))
			return
		}
		a.d.mu.Lock()
		if err := bcrypt.CompareHashAndPassword([]byte(a.d.cfg.WebPasswordHash), []byte(req.Current)); err != nil {
			a.d.mu.Unlock()
			writeCtlErr(w, 401, errors.New("当前密码错误"))
			return
		}
		a.d.mu.Unlock()
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(req.New), bcrypt.DefaultCost)
	if err != nil {
		writeCtlErr(w, 500, err)
		return
	}
	a.d.mu.Lock()
	a.d.cfg.WebPasswordHash = string(hash)
	a.d.mu.Unlock()
	if err := a.d.SaveConfig(); err != nil {
		writeCtlErr(w, 500, err)
		return
	}
	if hasPassword {
		token := extractToken(r)
		a.mu.Lock()
		a.sessions = map[string]time.Time{token: a.sessions[token]}
		a.mu.Unlock()
	}
	w.WriteHeader(204)
}

func extractToken(r *http.Request) string {
	auth := r.Header.Get("Authorization")
	if strings.HasPrefix(auth, "Bearer ") {
		return strings.TrimPrefix(auth, "Bearer ")
	}
	return ""
}

func generateToken(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func writeCtlJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeCtlErr(w http.ResponseWriter, status int, err error) {
	writeCtlJSON(w, status, map[string]string{"error": err.Error()})
}

// joinErrorDetails turns server and transport failures into stable,
// user-facing join messages. Keeping the mapping here means every UI adapter
// (web, desktop, Android) receives the same text and HTTP status.
func joinErrorDetails(err error, server string) (int, string) {
	var se *httpStatusErr
	if errors.As(err, &se) {
		switch se.code {
		case http.StatusNotFound:
			return http.StatusNotFound, "网络不存在或已被删除"
		case http.StatusUnauthorized, http.StatusForbidden:
			// The web adapter treats local 401 as an expired console session;
			// use 403 for a bad invite code so joining cannot log the user out.
			return http.StatusForbidden, "配对码不正确或已过期"
		case http.StatusConflict:
			return http.StatusConflict, "该设备已在网络内，请勿重复加入"
		case http.StatusTooManyRequests:
			return http.StatusTooManyRequests, "请求太频繁，请稍后再试"
		}
	}
	if isTimeoutError(err) {
		return http.StatusGatewayTimeout, fmt.Sprintf("服务端 %s 不可达，请检查网络或服务器状态", server)
	}
	if strings.Contains(err.Error(), "已加入") {
		return http.StatusConflict, "该设备已在网络内，请勿重复加入"
	}
	return http.StatusInternalServerError, fmt.Sprintf("加入失败：%v", err)
}

func isTimeoutError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}
