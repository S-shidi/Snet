package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	ctlAddr          = "127.0.0.1:19432"
	sandboxConfigDir = "/usr/local/etc/snet"
	daemonLabel      = "com.snet.daemon"
	daemonPlist      = "/Library/LaunchDaemons/com.snet.daemon.plist"
)

type SnetService struct {
	shutdownOnce sync.Once
}

func (s *SnetService) StartDaemon() error { return s.ensureDaemon() }

func binaryVersion(path string) (string, error) {
	out, err := exec.Command(path, "-version").CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("%s: %w (%s)", path, err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

// upgradeDaemonIfNeeded replaces /usr/local/bin/snetd when the App bundle
// carries a different build. Overwriting the .app does not update the
// LaunchDaemon binary, so this keeps the running daemon in sync with the UI.
func (s *SnetService) upgradeDaemonIfNeeded() error {
	appBinary, err := findDaemonBinary()
	if err != nil {
		return err
	}
	appVersion, err := binaryVersion(appBinary)
	if err != nil {
		return fmt.Errorf("读取应用内 snetd 版本失败: %w", err)
	}
	systemBinary := "/usr/local/bin/snetd"
	systemVersion, systemErr := binaryVersion(systemBinary)
	if systemErr == nil && systemVersion == appVersion {
		return nil
	}
	log.Printf("[Snet] daemon version mismatch app=%q system=%q", appVersion, systemVersion)
	scriptPath, appBundle, err := installPaths()
	if err != nil {
		return err
	}
	if err := installDaemon(scriptPath, appBundle); err != nil {
		return err
	}
	log.Printf("[Snet] upgraded daemon binary from App bundle")
	return nil
}

func installDaemon(scriptPath, appBundle string) error {
	home, _ := os.UserHomeDir()
	script := fmt.Sprintf(`set installScript to %s
set appBundle to %s
set userHome to %s
do shell script "sh " & quoted form of installScript & " " & quoted form of appBundle & " " & quoted form of userHome with administrator privileges`,
		appleScriptQuote(scriptPath), appleScriptQuote(appBundle), appleScriptQuote(home))
	out, err := exec.Command("osascript", "-e", script).CombinedOutput()
	if err != nil {
		return fmt.Errorf("安装系统服务失败: %v %s", err, strings.TrimSpace(string(out)))
	}
	expected := ""
	if appBinary, findErr := findDaemonBinary(); findErr == nil {
		if v, verr := binaryVersion(appBinary); verr == nil {
			expected = v
		}
	}
	if err := waitForCtlVersion(20*time.Second, expected); err != nil {
		return fmt.Errorf("系统服务安装后未就绪: %w", err)
	}
	return nil
}

func (s *SnetService) reinstallDaemon() error {
	scriptPath, appBundle, err := installPaths()
	if err != nil {
		return err
	}
	return installDaemon(scriptPath, appBundle)
}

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
		_ = exec.Command("launchctl", "kill", "SIGTERM", "system/"+daemonLabel).Run()
		_ = exec.Command("pkill", "-f", "/usr/local/bin/snetd").Run()
		_ = exec.Command("pkill", "-f", "/usr/local/snet/bin/snetd").Run()
		_ = exec.Command("pkill", "-x", "snetd").Run()
		log.Printf("snetd: shutdown cleanup complete")
	})
}

func (s *SnetService) ensureDaemon() error {
	appBinary, err := findDaemonBinary()
	if err != nil {
		return err
	}
	appVersion, err := binaryVersion(appBinary)
	if err != nil {
		return fmt.Errorf("读取应用内 snetd 版本失败: %w", err)
	}

	if _, err := os.Stat(daemonPlist); err == nil {
		// An older Tauri/legacy install can leave KeepAlive/RunAtLoad or a
		// different ProgramArguments behind. With KeepAlive set, a daemon that
		// exits (for example because another snetd still owns the ctl port)
		// is restarted forever. Rewrite the plist before trusting the job.
		if daemonPlistNeedsRepair() {
			log.Printf("[Snet] repairing legacy LaunchDaemon plist")
			return s.reinstallDaemon()
		}
		if err := s.upgradeDaemonIfNeeded(); err != nil {
			return err
		}
		if ctlStatusMatches(appVersion) {
			return nil
		}
		if err := exec.Command("launchctl", "kickstart", "-k", "system/"+daemonLabel).Run(); err != nil {
			_ = exec.Command("launchctl", "load", "-w", daemonPlist).Run()
		}
		if err := waitForCtlVersion(10*time.Second, appVersion); err != nil {
			// The port may be held by an older snetd from a different path or
			// label. Run the installer once to terminate it and rewrite the job.
			log.Printf("[Snet] daemon not ready after kickstart: %v", err)
			return s.reinstallDaemon()
		}
		return nil
	}

	return s.reinstallDaemon()
}

func findDaemonBinary() (string, error) {
	appBundle, err := appBundlePath()
	if err != nil {
		return "", errors.New("应用包损坏，缺少 snetd 核心")
	}
	resource := filepath.Join(appBundle, "Contents", "Resources", "snetd")
	st, err := os.Stat(resource)
	if err != nil || st.IsDir() || st.Mode()&0o111 == 0 {
		return "", errors.New("应用包损坏，缺少 snetd 核心")
	}
	return resource, nil
}

func installPaths() (script, appBundle string, err error) {
	appBundle, err = appBundlePath()
	if err != nil {
		return "", "", errors.New("应用包损坏，缺少安装脚本")
	}
	script = filepath.Join(appBundle, "Contents", "Resources", "install-daemon.sh")
	st, statErr := os.Stat(script)
	if statErr != nil || st.IsDir() || st.Mode()&0o111 == 0 {
		return "", "", errors.New("应用包损坏，缺少安装脚本")
	}
	return script, appBundle, nil
}

func appBundlePath() (string, error) {
	execPath, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.Clean(filepath.Join(filepath.Dir(execPath), "..", "..")), nil
}

type ctlStatusInfo struct {
	Version string `json:"version"`
	Commit  string `json:"commit"`
}

// readCtlStatus asks the daemon for its status with the shared ctl token.
// A listener on 19432 is not enough: an old snetd from a different install
// path can own the port and reject the new token, which previously made the
// app believe the service was ready.
func readCtlStatus() (ctlStatusInfo, bool) {
	token, err := readCtlToken()
	if err != nil {
		return ctlStatusInfo{}, false
	}
	req, err := http.NewRequest(http.MethodGet, "http://"+ctlAddr+"/ctl/status", nil)
	if err != nil {
		return ctlStatusInfo{}, false
	}
	req.Header.Set("X-Ctl-Token", token)
	resp, err := (&http.Client{Timeout: 2 * time.Second}).Do(req)
	if err != nil {
		return ctlStatusInfo{}, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ctlStatusInfo{}, false
	}
	var st ctlStatusInfo
	if err := json.NewDecoder(resp.Body).Decode(&st); err != nil {
		return ctlStatusInfo{}, false
	}
	return st, true
}

func ctlStatusMatches(expected string) bool {
	st, ok := readCtlStatus()
	if !ok {
		return false
	}
	if expected == "" {
		return true
	}
	if st.Version != "" && !strings.Contains(expected, st.Version) {
		return false
	}
	if st.Commit != "" && !strings.Contains(expected, st.Commit) {
		return false
	}
	return true
}

func waitForCtlVersion(timeout time.Duration, expected string) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if ctlStatusMatches(expected) {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return errors.New("127.0.0.1:19432 未就绪或版本不匹配")
}

func daemonPlistNeedsRepair() bool {
	b, err := os.ReadFile(daemonPlist)
	if err != nil {
		return false
	}
	s := string(b)
	return strings.Contains(s, "<key>KeepAlive</key>") ||
		strings.Contains(s, "<key>RunAtLoad</key>") ||
		!strings.Contains(s, "<string>/usr/local/bin/snetd</string>") ||
		!strings.Contains(s, "127.0.0.1:19432")
}

func ctlTokenPath() string { return filepath.Join(sandboxConfigDir, "ctl-token") }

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

// saveDiagnosticLog writes the exported log to the user's Downloads folder so
// the UI can tell the user exactly where it landed. Falls back to Desktop and
// the temp directory when Downloads is unavailable.
func saveDiagnosticLog(text string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(home, "Downloads")
	if st, statErr := os.Stat(dir); statErr != nil || !st.IsDir() {
		if desk := filepath.Join(home, "Desktop"); dirExists(desk) {
			dir = desk
		} else {
			dir = os.TempDir()
		}
	}
	name := "snet-diagnostic-" + time.Now().Format("20060102-150405") + ".log"
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		return "", err
	}
	return path, nil
}

func dirExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.IsDir()
}

func appleScriptQuote(s string) string {
	s = strings.ReplaceAll(s, "\\", "\\\\")
	s = strings.ReplaceAll(s, "\"", "\\\"")
	return "\"" + s + "\""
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
		paths, err := pickFilesWithNativeDialog()
		if err != nil {
			http.Error(w, "选择文件失败: "+err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"paths": paths})
		return
	}
	if r.URL.Path == "/desktop/file-transfer/pick-dir" && r.Method == http.MethodPost {
		dir, err := pickDirectoryWithNativeDialog()
		if err != nil {
			http.Error(w, "选择保存目录失败: "+err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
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
		if err := exec.Command("open", u.String()).Start(); err != nil {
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
	if r.URL.Path == "/desktop/ssh/drag-regions" && r.Method == http.MethodPost {
		var req struct {
			NID    string        `json:"nid"`
			NodeID string        `json:"node"`
			Height float64       `json:"height"`
			Rects  []macDragRect `json:"rects"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "请求格式错误", http.StatusBadRequest)
			return
		}
		if err := p.service.UpdateSSHWindowDragRegions(req.NID, req.NodeID, req.Rects, req.Height); err != nil {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.URL.Path == "/desktop/ssh/titlebar" && r.Method == http.MethodGet {
		nid := r.URL.Query().Get("nid")
		nodeID := r.URL.Query().Get("node")
		centerY, err := p.service.SSHWindowTitlebarCenter(nid, nodeID)
		if err != nil {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]float64{"centerY": centerY})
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

func isUserCanceledDialog(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		msg += " " + strings.ToLower(string(exitErr.Stderr))
	}
	return strings.Contains(msg, "user canceled") || strings.Contains(msg, "user cancelled") || strings.Contains(msg, "(-128)")
}

func pickFilesWithNativeDialog() ([]string, error) {
	script := `set chosen to choose file with multiple selections allowed
set out to ""
repeat with f in chosen
  set out to out & (POSIX path of f) & linefeed
end repeat
return out`
	out, err := exec.Command("osascript", "-e", script).Output()
	if err != nil {
		if isUserCanceledDialog(err) {
			return []string{}, nil
		}
		return nil, err
	}
	paths := make([]string, 0, 4)
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			paths = append(paths, line)
		}
	}
	return paths, nil
}

func pickDirectoryWithNativeDialog() (string, error) {
	script := `POSIX path of (choose folder)`
	out, err := exec.Command("osascript", "-e", script).Output()
	if err != nil {
		if isUserCanceledDialog(err) {
			return "", nil
		}
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}
