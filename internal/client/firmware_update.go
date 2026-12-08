package client

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/S-shidi/snet/shared/buildinfo"
)

const (
	firmwareUpdateDir   = "/etc/snet/update"
	firmwareBackupRoot  = "/etc/snet/backup"
	firmwareResultPath  = firmwareUpdateDir + "/result.json"
	firmwareLogPath     = "/var/log/snet-update.log"
	firmwareStageSubdir = "stage"
	firmwareArchiveName = "overlay.tar.gz"
	firmwareScriptName  = "apply.sh"
	firmwareMaxArchive  = 64 << 20
	firmwareMaxFile     = 32 << 20
	firmwareDiskNeed    = 64 << 20
)

var firmwareRequiredFiles = []string{
	"usr/bin/snetd",
	"usr/bin/snetctl",
	"www/snet/app.js",
	"www/snet/index.html",
	"www/snet/styles.css",
}

var firmwareWebFiles = []string{
	"www/snet/app.js",
	"www/snet/index.html",
	"www/snet/styles.css",
	"www/snet/snet-logo.svg",
}

type firmwareManifest struct {
	Schema  int      `json:"schema"`
	Version string   `json:"version"`
	Target  string   `json:"target"`
	Arch    string   `json:"arch"`
	Kind    string   `json:"kind"`
	Files   []string `json:"files"`
	Keep    []string `json:"keep"`
	Restart string   `json:"restart"`
}

// FirmwareUpdateState is both the live progress payload returned by
// /ctl/upgrade/progress and the persisted result read after snetd restarts.
type FirmwareUpdateState struct {
	State           string `json:"state"`
	Version         string `json:"version,omitempty"`
	PreviousVersion string `json:"previousVersion,omitempty"`
	Downloaded      int64  `json:"downloaded"`
	Total           int64  `json:"total"`
	Percent         int    `json:"percent"`
	Message         string `json:"message,omitempty"`
	Error           string `json:"error,omitempty"`
	UpdatedAt       string `json:"updatedAt,omitempty"`
	AgeSeconds      int64  `json:"ageSeconds,omitempty"`
	Stale           bool   `json:"stale,omitempty"`
	ApplyRunning    bool   `json:"applyRunning,omitempty"`
}

const firmwareStaleAfter = 5 * time.Minute

type firmwareUpdateManager struct {
	mu     sync.Mutex
	state  FirmwareUpdateState
	opID   uint64
	cancel context.CancelFunc
}

var defaultFirmwareUpdater = &firmwareUpdateManager{}

var errFirmwareCanceled = errors.New("升级任务已取消")

func isBusyUpgradeState(state string) bool {
	switch state {
	case "downloading", "verifying", "installing", "restarting":
		return true
	default:
		return false
	}
}

func (m *firmwareUpdateManager) status() FirmwareUpdateState {
	m.reapStale()
	m.mu.Lock()
	st := m.state
	m.mu.Unlock()
	if st.State != "" {
		if isBusyUpgradeState(st.State) {
			if t, err := time.Parse(time.RFC3339, st.UpdatedAt); err == nil {
				st.AgeSeconds = int64(time.Since(t).Seconds())
				st.Stale = st.AgeSeconds > int64((10 * time.Minute).Seconds())
			}
			if st.Stale {
				st.ApplyRunning = firmwareApplyRunning()
			}
		}
		return st
	}
	if res, err := readFirmwareUpdateResult(); err == nil && res != nil && firmwareResultFresh(res, 30*time.Minute) {
		return *res
	}
	return FirmwareUpdateState{State: "idle"}
}

func (m *firmwareUpdateManager) setFor(op uint64, st FirmwareUpdateState) {
	if st.UpdatedAt == "" {
		st.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.opID != op {
		return
	}
	m.state = st
}

func (m *firmwareUpdateManager) busy() bool {
	m.reapStale()
	m.mu.Lock()
	defer m.mu.Unlock()
	return isBusyUpgradeState(m.state.State)
}

// begin atomically claims the updater and records the initial state.
func (m *firmwareUpdateManager) begin(st FirmwareUpdateState) (FirmwareUpdateState, uint64, bool) {
	if st.UpdatedAt == "" {
		st.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if isBusyUpgradeState(m.state.State) {
		return m.state, 0, false
	}
	m.opID++
	m.state = st
	return st, m.opID, true
}

func (m *firmwareUpdateManager) currentOp(op uint64) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.opID == op
}

func (m *firmwareUpdateManager) failFor(op uint64, err error) {
	st := FirmwareUpdateState{
		State:     "error",
		Message:   "升级失败",
		Error:     err.Error(),
		UpdatedAt: time.Now().UTC().Format(time.RFC3339),
	}
	m.mu.Lock()
	if m.opID != op {
		m.mu.Unlock()
		return
	}
	m.state = st
	m.mu.Unlock()
	_ = writeFirmwareUpdateResult(st)
}

// reapStale turns a long-running upgrade with no progress into an error so the
// operator can retry. A running apply script is always left alone.
func (m *firmwareUpdateManager) reapStale() {
	m.mu.Lock()
	st := m.state
	if !isBusyUpgradeState(st.State) || st.UpdatedAt == "" {
		m.mu.Unlock()
		return
	}
	t, err := time.Parse(time.RFC3339, st.UpdatedAt)
	if err != nil || time.Since(t) < firmwareStaleAfter {
		m.mu.Unlock()
		return
	}
	if firmwareApplyRunning() {
		m.mu.Unlock()
		return
	}
	m.opID++
	cancel := m.cancel
	m.cancel = nil
	st = FirmwareUpdateState{
		State:     "error",
		Message:   "升级任务超时",
		Error:     "升级任务长时间无进展，请重试或重置",
		UpdatedAt: time.Now().UTC().Format(time.RFC3339),
	}
	m.state = st
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	_ = writeFirmwareUpdateResult(st)
}

// reset invalidates any in-flight operation and clears temporary files so a
// new upload can start. The caller must ensure no apply script is running.
func (m *firmwareUpdateManager) reset() FirmwareUpdateState {
	m.mu.Lock()
	m.opID++
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
	_ = os.Remove(firmwareResultPath)
	st := FirmwareUpdateState{
		State:     "idle",
		Message:   "已重置升级状态",
		UpdatedAt: time.Now().UTC().Format(time.RFC3339),
	}
	m.state = st
	cleanupFirmwareUpdateDir("")
	m.mu.Unlock()
	return st
}

// startFirmwareDownload resolves an overlay URL, downloads it with SHA-256
// verification and hands it to the installer.
func (m *firmwareUpdateManager) startFirmwareDownload(version, assetURL, sha256URL, expectedSHA string) (FirmwareUpdateState, error) {
	if !FirmwareUpdateSupported() {
		return FirmwareUpdateState{}, errors.New("当前环境不支持固件自升级")
	}
	version = strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(version), "v"), "V")
	assetURL = strings.TrimSpace(assetURL)
	if assetURL == "" {
		return FirmwareUpdateState{}, errors.New("升级包地址为空")
	}
	st := FirmwareUpdateState{
		State:   "downloading",
		Version: version,
		Message: "正在下载升级包…",
	}
	cur, op, ok := m.begin(st)
	if !ok {
		return cur, nil
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
		m.mu.Lock()
		if m.opID != op {
			m.mu.Unlock()
			cancel()
			return
		}
		m.cancel = cancel
		m.mu.Unlock()
		defer func() {
			m.mu.Lock()
			if m.opID == op {
				m.cancel = nil
			}
			m.mu.Unlock()
			cancel()
		}()

		if !m.currentOp(op) {
			return
		}
		cleanupFirmwareUpdateDir("")
		if !m.currentOp(op) {
			return
		}
		if err := os.MkdirAll(firmwareUpdateDir, 0o755); err != nil {
			m.failFor(op, err)
			return
		}
		if err := checkDiskSpace(firmwareUpdateDir, firmwareDiskNeed); err != nil {
			m.failFor(op, err)
			return
		}

		archivePath := filepath.Join(firmwareUpdateDir, firmwareArchiveName)
		wantSHA := strings.TrimSpace(expectedSHA)
		if wantSHA == "" && strings.TrimSpace(sha256URL) != "" {
			sha, err := FetchExpectedSHA256(ctx, sha256URL, filepath.Base(assetURL))
			if err != nil {
				m.failFor(op, fmt.Errorf("获取校验值失败: %w", err))
				return
			}
			wantSHA = sha
		}

		progress := func(dl, total int64) {
			m.mu.Lock()
			defer m.mu.Unlock()
			if m.opID != op {
				return
			}
			m.state.Downloaded = dl
			m.state.Total = total
			if total > 0 {
				m.state.Percent = int(dl * 100 / total)
				if m.state.Percent > 100 {
					m.state.Percent = 100
				}
			}
			m.state.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		}

		var downloadErr error
		for attempt := 1; attempt <= 3; attempt++ {
			if attempt > 1 {
				m.mu.Lock()
				if m.opID != op {
					m.mu.Unlock()
					return
				}
				m.state.Message = fmt.Sprintf("下载中断，正在重试 (%d/3)…", attempt)
				m.state.Downloaded = 0
				m.state.Total = 0
				m.state.Percent = 0
				m.state.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
				m.mu.Unlock()
				select {
				case <-ctx.Done():
					downloadErr = ctx.Err()
				case <-time.After(time.Duration(attempt-1) * 3 * time.Second):
				}
				if downloadErr != nil {
					break
				}
			}
			_, downloadErr = DownloadAndVerifyAsset(ctx, assetURL, wantSHA, archivePath, progress)
			if downloadErr == nil {
				break
			}
			// A completed download with a wrong hash will not improve on retry.
			if strings.Contains(downloadErr.Error(), "SHA-256 校验失败") {
				break
			}
		}
		if downloadErr != nil {
			m.failFor(op, downloadErr)
			return
		}
		if !m.currentOp(op) {
			return
		}

		m.setFor(op, FirmwareUpdateState{
			State:   "verifying",
			Version: version,
			Percent: 100,
			Message: "正在校验升级包…",
		})
		if err := installFirmwareOverlay(archivePath, version, m, op); err != nil {
			m.failFor(op, err)
		}
	}()

	return st, nil
}

// startFirmwareUpload installs an already uploaded and SHA-256 verified
// overlay archive.
func (m *firmwareUpdateManager) startFirmwareUpload(archivePath, version string) (FirmwareUpdateState, error) {
	if !FirmwareUpdateSupported() {
		return FirmwareUpdateState{}, errors.New("当前环境不支持固件自升级")
	}
	archivePath = strings.TrimSpace(archivePath)
	if archivePath == "" {
		return FirmwareUpdateState{}, errors.New("升级包为空")
	}
	cleanupFirmwareUpdateDir(archivePath)
	version = strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(version), "v"), "V")
	st := FirmwareUpdateState{
		State:   "verifying",
		Version: version,
		Percent: 100,
		Message: "正在校验升级包…",
	}
	cur, op, ok := m.begin(st)
	if !ok {
		return cur, nil
	}

	go func() {
		if err := installFirmwareOverlay(archivePath, version, m, op); err != nil {
			m.failFor(op, err)
		}
	}()

	return st, nil
}

func installFirmwareOverlay(archivePath, expectedVersion string, m *firmwareUpdateManager, op uint64) error {
	defer os.Remove(archivePath)
	if !m.currentOp(op) {
		return errFirmwareCanceled
	}
	stageDir := filepath.Join(firmwareUpdateDir, firmwareStageSubdir)
	if err := os.RemoveAll(stageDir); err != nil {
		return fmt.Errorf("清理升级暂存目录失败: %w", err)
	}
	if err := os.MkdirAll(stageDir, 0o755); err != nil {
		return fmt.Errorf("创建升级暂存目录失败: %w", err)
	}

	manifest, err := extractFirmwareOverlay(archivePath, stageDir)
	if err != nil {
		return err
	}
	if expectedVersion != "" && manifest.Version != expectedVersion {
		return fmt.Errorf("升级包版本不匹配: 包内 %s，期望 %s", manifest.Version, expectedVersion)
	}
	if want := TargetKind(); want != "" && manifest.Target != "" && manifest.Target != want {
		return fmt.Errorf("升级包目标不匹配: 包内 %s，设备 %s", manifest.Target, want)
	}
	if manifest.Kind != "" && manifest.Kind != UpdateKindOverlayProcd {
		return fmt.Errorf("不支持的升级包类型: %s", manifest.Kind)
	}
	for _, f := range firmwareRequiredFiles {
		if _, err := os.Stat(filepath.Join(stageDir, f)); err != nil {
			return fmt.Errorf("升级包缺少文件: %s", f)
		}
	}
	if err := smokeTestFirmwareBinary(stageDir, manifest.Version); err != nil {
		return err
	}

	oldVersion := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(buildinfo.Version), "v"), "V")
	if !m.currentOp(op) {
		return errFirmwareCanceled
	}
	pruneFirmwareBackups(1)
	backupDir, err := backupFirmwareFiles(oldVersion)
	if err != nil {
		return fmt.Errorf("备份当前版本失败: %w", err)
	}

	if !m.currentOp(op) {
		return errFirmwareCanceled
	}
	m.setFor(op, FirmwareUpdateState{
		State:           "installing",
		Version:         manifest.Version,
		PreviousVersion: oldVersion,
		Percent:         100,
		Message:         "正在安装更新…",
	})

	scriptPath, err := writeFirmwareApplyScript(stageDir, backupDir, manifest.Version, oldVersion)
	if err != nil {
		return err
	}
	if !m.currentOp(op) {
		return errFirmwareCanceled
	}
	if err := startDetachedScript(scriptPath, firmwareLogPath); err != nil {
		return fmt.Errorf("启动安装脚本失败: %w", err)
	}

	m.setFor(op, FirmwareUpdateState{
		State:           "restarting",
		Version:         manifest.Version,
		PreviousVersion: oldVersion,
		Percent:         100,
		Message:         "正在重启服务…",
	})
	return nil
}

func extractFirmwareOverlay(archivePath, stageDir string) (*firmwareManifest, error) {
	f, err := os.Open(archivePath)
	if err != nil {
		return nil, fmt.Errorf("打开升级包失败: %w", err)
	}
	defer f.Close()

	gz, err := gzip.NewReader(f)
	if err != nil {
		return nil, fmt.Errorf("升级包不是有效的 gzip: %w", err)
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	var manifest *firmwareManifest
	var total int64
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("读取升级包失败: %w", err)
		}
		name := strings.TrimPrefix(strings.ReplaceAll(hdr.Name, "\\", "/"), "./")
		// Tar directory entries usually carry a trailing slash ("usr/bin/").
		// Normalize before the whitelist check; path.Clean alone would leave
		// the slash and reject a legitimate directory entry.
		name = strings.TrimSuffix(name, "/")
		if name == "" || name == "." {
			continue
		}
		if !firmwarePathAllowed(name) {
			return nil, fmt.Errorf("升级包包含不允许的路径: %s", name)
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(filepath.Join(stageDir, name), 0o755); err != nil {
				return nil, err
			}
			continue
		case tar.TypeReg, tar.TypeRegA:
		default:
			return nil, fmt.Errorf("升级包包含不支持的条目: %s", name)
		}
		if hdr.Size < 0 || hdr.Size > firmwareMaxFile {
			return nil, fmt.Errorf("升级包文件过大: %s", name)
		}
		total += hdr.Size
		if total > firmwareMaxArchive {
			return nil, errors.New("升级包解压后体积超过限制")
		}

		dst := filepath.Join(stageDir, name)
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return nil, err
		}
		mode := os.FileMode(0o644)
		if strings.HasPrefix(name, "usr/bin/") {
			mode = 0o755
		}
		out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
		if err != nil {
			return nil, err
		}
		if _, err := io.CopyN(out, tr, hdr.Size); err != nil {
			_ = out.Close()
			return nil, fmt.Errorf("写入升级包文件失败: %w", err)
		}
		if err := out.Close(); err != nil {
			return nil, err
		}
		if name == "manifest.json" {
			data, err := os.ReadFile(dst)
			if err != nil {
				return nil, err
			}
			var m firmwareManifest
			if err := json.Unmarshal(data, &m); err != nil {
				return nil, fmt.Errorf("manifest.json 解析失败: %w", err)
			}
			manifest = &m
		}
	}
	if manifest == nil {
		return nil, errors.New("升级包缺少 manifest.json")
	}
	if strings.TrimSpace(manifest.Version) == "" {
		return nil, errors.New("manifest.json 缺少 version")
	}
	return manifest, nil
}

func firmwarePathAllowed(name string) bool {
	clean := strings.TrimPrefix(path.Clean("/"+name), "/")
	if clean != name {
		return false
	}
	if clean == "manifest.json" {
		return true
	}
	switch clean {
	case "usr", "usr/bin", "www", "www/snet",
		"usr/bin/snetd", "usr/bin/snetctl":
		return true
	}
	for _, f := range firmwareWebFiles {
		if clean == f {
			return true
		}
	}
	return false
}

func smokeTestFirmwareBinary(stageDir, version string) error {
	bin := filepath.Join(stageDir, "usr/bin/snetd")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, "-version").CombinedOutput()
	if err != nil {
		return fmt.Errorf("新版本二进制无法运行: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	fields := strings.Fields(string(out))
	if len(fields) == 0 {
		return errors.New("新版本二进制未输出版本号")
	}
	if version != "" && fields[0] != version {
		return fmt.Errorf("新版本二进制版本不匹配: %s，期望 %s", fields[0], version)
	}
	return nil
}

func backupFirmwareFiles(previousVersion string) (string, error) {
	ts := time.Now().UTC().Format("20060102T150405Z")
	dir := filepath.Join(firmwareBackupRoot, "v"+safeVersion(previousVersion)+"-"+ts)
	tmp := dir + ".partial"
	_ = os.RemoveAll(tmp)
	cleanup := func() { _ = os.RemoveAll(tmp) }
	for _, rel := range append(append([]string{}, firmwareRequiredFiles...), "www/snet/snet-logo.svg") {
		src := "/" + rel
		data, err := os.ReadFile(src)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			cleanup()
			return "", err
		}
		dst := filepath.Join(tmp, rel)
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			cleanup()
			return "", err
		}
		mode := os.FileMode(0o644)
		if strings.HasPrefix(rel, "usr/bin/") {
			mode = 0o755
		}
		if err := os.WriteFile(dst, data, mode); err != nil {
			cleanup()
			return "", err
		}
	}
	if err := os.Rename(tmp, dir); err != nil {
		cleanup()
		return "", err
	}
	return dir, nil
}

func writeFirmwareApplyScript(stageDir, backupDir, newVersion, oldVersion string) (string, error) {
	scriptPath := filepath.Join(firmwareUpdateDir, firmwareScriptName)
	script := fmt.Sprintf(`#!/bin/sh
set -eu
NEW_VERSION='%s'
OLD_VERSION='%s'
STAGE='%s'
BACKUP='%s'
RESULT='%s'
LOG='%s'

log() { echo "$(date '+%%Y-%%m-%%d %%H:%%M:%%S') $*" >> "$LOG"; }

write_result() {
	state="$1"; err="${2:-}"
	err=$(printf '%%s' "$err" | tr -d '\n\r"')
	printf '{"state":"%%s","version":"%%s","previousVersion":"%%s","error":"%%s","updatedAt":"%%s"}\n' \
		"$state" "$NEW_VERSION" "$OLD_VERSION" "$err" "$(date -u '+%%Y-%%m-%%dT%%H:%%M:%%SZ')" > "$RESULT"
}

restore() {
	log "restoring $OLD_VERSION"
	/etc/init.d/snetd stop 2>/dev/null || true
	n=0
	while pidof snetd >/dev/null 2>&1 && [ "$n" -lt 20 ]; do sleep 0.5; n=$((n+1)); done
	if pidof snetd >/dev/null 2>&1; then kill -KILL $(pidof snetd) 2>/dev/null || true; fi
	mkdir -p /usr/bin /www/snet
	for f in usr/bin/snetd usr/bin/snetctl www/snet/app.js www/snet/index.html www/snet/styles.css www/snet/snet-logo.svg; do
		if [ -f "$BACKUP/$f" ]; then cp -f "$BACKUP/$f" "/$f"; fi
	done
	sync
	/etc/init.d/snetd start 2>/dev/null || true
	rm -rf "$STAGE" 2>/dev/null || true
}

fail() {
	log "ERROR: $*"
	write_result error "$*"
	restore
	exit 1
}

trap 'log "interrupted"; write_result error "interrupted"; restore; exit 1' INT TERM HUP

sleep 2
log "stopping snetd"
/etc/init.d/snetd stop 2>/dev/null || true
n=0
while pidof snetd >/dev/null 2>&1 && [ "$n" -lt 20 ]; do sleep 0.5; n=$((n+1)); done
if pidof snetd >/dev/null 2>&1; then
	log "snetd still running; sending TERM"
	kill -TERM $(pidof snetd) 2>/dev/null || true
	sleep 2
fi
if pidof snetd >/dev/null 2>&1; then kill -KILL $(pidof snetd) 2>/dev/null || true; fi

log "installing $NEW_VERSION"
for f in usr/bin/snetd usr/bin/snetctl; do
	[ -f "$STAGE/$f" ] || fail "missing $STAGE/$f"
	cp -f "$STAGE/$f" "/$f.new" || fail "copy /$f.new"
	chmod 0755 "/$f.new" || fail "chmod /$f.new"
	sync
	mv -f "/$f.new" "/$f" || fail "replace /$f"
done
for f in www/snet/app.js www/snet/index.html www/snet/styles.css www/snet/snet-logo.svg; do
	[ -f "$STAGE/$f" ] || continue
	mkdir -p /www/snet
	cp -f "$STAGE/$f" "/$f.new" || fail "copy /$f.new"
	chmod 0644 "/$f.new" || fail "chmod /$f.new"
	sync
	mv -f "/$f.new" "/$f" || fail "replace /$f"
done
sync

VER=$(/usr/bin/snetd -version 2>/dev/null | awk '{print $1}') || fail "snetd -version failed"
case "$VER" in
	"$NEW_VERSION") ;;
	*) fail "version mismatch: $VER" ;;
esac

log "starting snetd"
/etc/init.d/snetd start || fail "start snetd"
n=0
while ! pidof snetd >/dev/null 2>&1 && [ "$n" -lt 60 ]; do sleep 0.5; n=$((n+1)); done
if ! pidof snetd >/dev/null 2>&1; then fail "snetd did not start"; fi
PID1=$(ubus call service list '{"name":"snetd"}' 2>/dev/null | sed -n 's/.*"pid": *\([0-9][0-9]*\).*/\1/p' | head -n1)
[ -n "$PID1" ] || PID1=$(pidof snetd | awk '{print $1}')
sleep 4
PID2=$(ubus call service list '{"name":"snetd"}' 2>/dev/null | sed -n 's/.*"pid": *\([0-9][0-9]*\).*/\1/p' | head -n1)
[ -n "$PID2" ] || PID2=$(pidof snetd | awk '{print $1}')
if [ -z "$PID1" ] || [ -z "$PID2" ] || [ "$PID1" != "$PID2" ]; then fail "snetd is not stable"; fi

rm -rf "$STAGE" 2>/dev/null || true
write_result success ""
log "success"
`, shellQuote(newVersion), shellQuote(oldVersion), shellQuote(stageDir), shellQuote(backupDir), shellQuote(firmwareResultPath), shellQuote(firmwareLogPath))
	if err := os.WriteFile(scriptPath, []byte(script), 0o700); err != nil {
		return "", fmt.Errorf("写入安装脚本失败: %w", err)
	}
	return scriptPath, nil
}

func startDetachedScript(scriptPath, logPath string) error {
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer logFile.Close()

	cmd := exec.Command("setsid", "/bin/sh", scriptPath)
	if _, err := exec.LookPath("setsid"); err != nil {
		cmd = exec.Command("/bin/sh", scriptPath)
	}
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

func readFirmwareUpdateResult() (*FirmwareUpdateState, error) {
	data, err := os.ReadFile(firmwareResultPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var st FirmwareUpdateState
	if err := json.Unmarshal(data, &st); err != nil {
		return nil, err
	}
	return &st, nil
}

func writeFirmwareUpdateResult(st FirmwareUpdateState) error {
	if err := os.MkdirAll(firmwareUpdateDir, 0o755); err != nil {
		return err
	}
	data, err := json.Marshal(st)
	if err != nil {
		return err
	}
	tmp := firmwareResultPath + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, firmwareResultPath)
}

func firmwareResultFresh(st *FirmwareUpdateState, d time.Duration) bool {
	if st == nil || st.UpdatedAt == "" {
		return false
	}
	t, err := time.Parse(time.RFC3339, st.UpdatedAt)
	if err != nil {
		return false
	}
	return time.Since(t) <= d
}

// cleanupFirmwareUpdateDir removes stale archives and the extracted stage
// before a new upgrade. The archive being installed is kept.
func cleanupFirmwareUpdateDir(keepArchive string) {
	entries, err := os.ReadDir(firmwareUpdateDir)
	if err != nil {
		return
	}
	for _, e := range entries {
		name := e.Name()
		full := filepath.Join(firmwareUpdateDir, name)
		if e.IsDir() {
			if name == firmwareStageSubdir {
				_ = os.RemoveAll(full)
			}
			continue
		}
		if keepArchive != "" && full == keepArchive {
			continue
		}
		if strings.Contains(name, ".part.") || strings.HasPrefix(name, "upload-") || name == firmwareArchiveName || name == "result.json.tmp" {
			_ = os.Remove(full)
		}
	}
}

// pruneFirmwareBackups keeps only the newest directories created by the
// updater (names start with "v"). Manual bootstrap backups are untouched.
func pruneFirmwareBackups(keep int) {
	entries, err := os.ReadDir(firmwareBackupRoot)
	if err != nil {
		return
	}
	type backup struct {
		path string
		mod  time.Time
	}
	var backups []backup
	for _, e := range entries {
		name := e.Name()
		if strings.HasSuffix(name, ".partial") {
			_ = os.RemoveAll(filepath.Join(firmwareBackupRoot, name))
			continue
		}
		if !e.IsDir() || !strings.HasPrefix(name, "v") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		backups = append(backups, backup{path: filepath.Join(firmwareBackupRoot, name), mod: info.ModTime()})
	}
	sort.Slice(backups, func(i, j int) bool { return backups[i].mod.After(backups[j].mod) })
	for i := keep; i < len(backups); i++ {
		_ = os.RemoveAll(backups[i].path)
	}
}

func safeVersion(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return "unknown"
	}
	var b strings.Builder
	for _, r := range v {
		switch {
		case r >= '0' && r <= '9', r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r == '.', r == '-', r == '+':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	return b.String()
}

func shellQuote(s string) string {
	return strings.ReplaceAll(s, "'", `'\''`)
}
