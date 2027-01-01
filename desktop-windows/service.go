package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

const (
	ctlAddr           = "127.0.0.1:19432"
	daemonServiceName = "SNetDaemon"
)

type SnetService struct {
	shutdownOnce sync.Once

	startMu  sync.Mutex
	stateMu  sync.Mutex
	starting bool
	startErr string
}

type desktopDaemonStatus struct {
	Running  bool   `json:"running"`
	Starting bool   `json:"starting"`
	Error    string `json:"error,omitempty"`
}

func (s *SnetService) StartDaemon() error { return s.ensureDaemon() }

func (s *SnetService) setStartState(starting bool, errMsg string) {
	s.stateMu.Lock()
	s.starting = starting
	s.startErr = errMsg
	s.stateMu.Unlock()
}

func (s *SnetService) desktopStatus() desktopDaemonStatus {
	s.stateMu.Lock()
	starting, errMsg := s.starting, s.startErr
	s.stateMu.Unlock()
	return desktopDaemonStatus{Running: ctlPortOpen(), Starting: starting, Error: errMsg}
}

// configDir is shared by the GUI and the elevated daemon. ProgramData is
// machine-wide, so the daemon keeps its config/token across users and app
// upgrades instead of writing into an administrator's per-user AppData.
func configDir() string {
	if p := strings.TrimSpace(os.Getenv("ProgramData")); p != "" {
		return filepath.Join(p, "SNET")
	}
	return `C:\ProgramData\SNET`
}

func ctlTokenPath() string { return filepath.Join(configDir(), "ctl-token") }

func (s *SnetService) ShutdownDaemon() {
	s.shutdownOnce.Do(func() {
		log.Printf("snetd: shutting down")
		if token, err := readCtlToken(); err == nil {
			req, reqErr := http.NewRequest(http.MethodPost, "http://"+ctlAddr+"/ctl/shutdown", nil)
			if reqErr == nil {
				req.Header.Set("X-Ctl-Token", token)
				client := &http.Client{Timeout: 2 * time.Second}
				if resp, doErr := client.Do(req); doErr == nil {
					_ = resp.Body.Close()
				}
			}
		}
		log.Printf("snetd: shutdown cleanup complete")
	})
}

func (s *SnetService) ensureDaemon() error {
	s.startMu.Lock()
	defer s.startMu.Unlock()

	if ctlPortOpen() {
		s.setStartState(false, "")
		return nil
	}

	s.setStartState(true, "")
	fail := func(err error) error {
		s.setStartState(false, err.Error())
		return err
	}

	if err := startDaemonService(); err != nil {
		return fail(err)
	}
	if err := waitForCtl(30 * time.Second); err != nil {
		return fail(fmt.Errorf("SNetDaemon 服务已启动，但控制端口未就绪: %w", err))
	}
	s.setStartState(false, "")
	return nil
}

// startDaemonService asks the SCM to start SNetDaemon. The installer grants
// authenticated users SERVICE_START, so this path needs no UAC prompt.
func startDaemonService() error {
	scm, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return fmt.Errorf("打开服务管理器失败: %w", err)
	}
	defer windows.CloseServiceHandle(scm)

	name, err := windows.UTF16PtrFromString(daemonServiceName)
	if err != nil {
		return err
	}
	h, err := windows.OpenService(scm, name, windows.SERVICE_START|windows.SERVICE_QUERY_STATUS)
	if err != nil {
		if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
			return errors.New("后台服务未安装，请运行 Snet 安装包")
		}
		return fmt.Errorf("打开后台服务失败: %w", err)
	}
	s := &mgr.Service{Name: daemonServiceName, Handle: h}
	defer s.Close()

	st, err := s.Query()
	if err != nil {
		return fmt.Errorf("查询后台服务状态失败: %w", err)
	}
	for st.State == svc.StopPending {
		time.Sleep(200 * time.Millisecond)
		st, err = s.Query()
		if err != nil {
			return fmt.Errorf("等待后台服务停止失败: %w", err)
		}
	}
	if st.State == svc.Stopped {
		if err := s.Start(); err != nil && !errors.Is(err, windows.ERROR_SERVICE_ALREADY_RUNNING) {
			return fmt.Errorf("启动后台服务失败: %w", err)
		}
	}
	return nil
}

func ctlPortOpen() bool {
	conn, err := net.DialTimeout("tcp", ctlAddr, 300*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

func waitForCtl(timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if ctlPortOpen() {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return errors.New("127.0.0.1:19432 未就绪")
}

// setRelayOptions updates the daemon-wide relay switches used by the tray
// menu. It is deliberately a small ctl call so the tray and web UI share the
// same source of truth.
func setRelayOptions(allowRelay, useRelay bool) error {
	token, err := readCtlToken()
	if err != nil {
		return err
	}
	body := fmt.Sprintf(`{"allowRelay":%t,"useRelay":%t}`, allowRelay, useRelay)
	req, err := http.NewRequest(http.MethodPost, "http://"+ctlAddr+"/ctl/relay", strings.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Ctl-Token", token)
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("设置中继选项失败: HTTP %d", resp.StatusCode)
	}
	return nil
}

func setRouteEnabled(nid, key string, enabled bool) error {
	token, err := readCtlToken()
	if err != nil {
		return err
	}
	body := fmt.Sprintf(`{"nid":%q,"cidr":%q,"enabled":%t}`, nid, key, enabled)
	req, err := http.NewRequest(http.MethodPost, "http://"+ctlAddr+"/ctl/route-enabled", strings.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Ctl-Token", token)
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("设置路由开关失败: HTTP %d", resp.StatusCode)
	}
	return nil
}

func readCtlToken() (string, error) {
	b, err := os.ReadFile(ctlTokenPath())
	if err != nil {
		return "", err
	}
	if s := strings.TrimSpace(string(b)); s != "" {
		return s, nil
	}
	return "", errors.New("ctl-token is empty")
}

type ctlProxy struct {
	service *SnetService
	next    http.Handler
	proxy   *httputil.ReverseProxy
}

func newCtlProxy(service *SnetService, next http.Handler) http.Handler {
	target, _ := url.Parse("http://" + ctlAddr)
	p := httputil.NewSingleHostReverseProxy(target)
	p.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
		http.Error(w, "snetd 未就绪: "+err.Error(), http.StatusBadGateway)
	}
	p.ModifyResponse = func(resp *http.Response) error {
		if resp.StatusCode == http.StatusUnauthorized {
			_ = resp.Body.Close()
			return errors.New("snetd rejected ctl-token")
		}
		return nil
	}
	return &ctlProxy{service: service, next: next, proxy: p}
}

func (p *ctlProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/desktop/status" {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(p.service.desktopStatus())
		return
	}
	if r.URL.Path == "/desktop/start" {
		if err := p.service.StartDaemon(); err != nil {
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.URL.Path == "/desktop/upgrade" && r.Method == http.MethodPost {
		var req struct {
			Version   string   `json:"version"`
			AssetURL  string   `json:"assetUrl"`
			AssetURLs []string `json:"assetUrls"`
			SHA256    string   `json:"sha256"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		assetURLs := req.AssetURLs
		if len(assetURLs) == 0 && strings.TrimSpace(req.AssetURL) != "" {
			assetURLs = []string{req.AssetURL}
		}
		st, err := p.service.StartUpgrade(req.Version, assetURLs, req.SHA256)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(st)
		return
	}
	if r.URL.Path == "/desktop/file-transfer/pick-files" && r.Method == http.MethodPost {
		paths, err := pickFilesWithNativeDialog(r.Context())
		if err != nil {
			http.Error(w, "选择文件失败: "+err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(map[string]any{"paths": paths})
		return
	}
	if r.URL.Path == "/desktop/file-transfer/pick-dir" && r.Method == http.MethodPost {
		dir, err := pickDirectoryWithNativeDialog(r.Context())
		if err != nil {
			http.Error(w, "选择保存目录失败: "+err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(map[string]string{"dir": dir})
		return
	}
	if r.URL.Path == "/desktop/open-url" && r.Method == http.MethodPost {
		var req struct {
			URL string `json:"url"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		u, err := url.Parse(strings.TrimSpace(req.URL))
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			http.Error(w, "invalid url", http.StatusBadRequest)
			return
		}
		urlPtr, err := windows.UTF16PtrFromString(u.String())
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if err := windows.ShellExecute(0, nil, urlPtr, nil, nil, windows.SW_SHOWNORMAL); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.URL.Path == "/desktop/ssh/open" && r.Method == http.MethodPost {
		var req struct {
			NID    string `json:"nid"`
			NodeID string `json:"nodeId"`
			Name   string `json:"name"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "请求格式错误", http.StatusBadRequest)
			return
		}
		if err := p.service.OpenSSHWindow(req.NID, req.NodeID, req.Name); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.URL.Path == "/desktop/screen-share/open" && r.Method == http.MethodPost {
		var req struct {
			NID    string `json:"nid"`
			NodeID string `json:"nodeId"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "请求格式错误", http.StatusBadRequest)
			return
		}
		if err := p.service.OpenScreenShareWindow(req.NID, req.NodeID); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.URL.Path == "/desktop/screen-share/close" && r.Method == http.MethodPost {
		p.service.CloseScreenShareWindow()
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.URL.Path == "/desktop/screen-share/fullscreen" {
		if r.Method == http.MethodGet {
			fullscreen, err := p.service.ScreenShareFullscreen()
			if err != nil {
				http.Error(w, err.Error(), http.StatusConflict)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]bool{"fullscreen": fullscreen})
			return
		}
		if r.Method == http.MethodPost {
			var req struct {
				Enabled *bool `json:"enabled"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, "请求格式错误", http.StatusBadRequest)
				return
			}
			fullscreen, err := p.service.SetScreenShareFullscreen(req.Enabled)
			if err != nil {
				http.Error(w, err.Error(), http.StatusConflict)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]bool{"fullscreen": fullscreen})
			return
		}
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.URL.Path == "/desktop/upgrade-status" {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(p.service.UpgradeStatus())
		return
	}
	if r.URL.Path == "/desktop/save-log" && r.Method == http.MethodPost {
		var req struct {
			Text string `json:"text"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if req.Text == "" {
			http.Error(w, "日志内容为空", http.StatusBadRequest)
			return
		}
		path, err := saveDiagnosticLog(req.Text)
		if err != nil {
			http.Error(w, "保存日志失败: "+err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"path": path})
		return
	}
	if !strings.HasPrefix(r.URL.Path, "/ctl/") {
		p.next.ServeHTTP(w, r)
		return
	}
	token, err := readCtlToken()
	if err != nil {
		http.Error(w, "snetd ctl-token 未生成", http.StatusServiceUnavailable)
		return
	}
	r.Header.Set("X-Ctl-Token", token)
	r.Header.Del("X-Snet-Web")
	p.proxy.ServeHTTP(w, r)
}

// saveDiagnosticLog writes the exported log to the user's Downloads folder so
// the UI can tell the user exactly where it landed.
func saveDiagnosticLog(text string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(home, "Downloads")
	if st, statErr := os.Stat(dir); statErr != nil || !st.IsDir() {
		dir = os.TempDir()
	}
	name := "snet-diagnostic-" + time.Now().Format("20060102-150405") + ".log"
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		return "", err
	}
	return path, nil
}
