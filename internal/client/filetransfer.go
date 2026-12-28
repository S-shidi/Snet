package client

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/S-shidi/snet/shared/protocol"
)

type fileTransferItem struct {
	id              string
	nid             string
	outgoing        bool
	peerNodeID      string
	sessionID       string
	protocolVersion int
	localPaths      []string
	localMtimes     []time.Time
	files           []protocol.FileTransferFile
	total           int64
	bytesDone       int64
	currentFile     string
	saveDir         string
	destPaths       []string
	status          string
	errMsg          string
	used            bool
	cancel          context.CancelFunc
	listener        net.Listener
	conn            net.Conn
	createdAt       time.Time
	terminalAt      time.Time
	lastActivity    time.Time
	lastDataAt      time.Time
	stagedDirs      []string
	tmpDir          string
	recvPrepared    bool
	useDesktop      bool
	uploadMu        sync.Mutex

	// Local-only retry/resume state, surfaced to the UI through applyLocal.
	retrying     bool
	retryCount   int
	retryInMs    int64
	resumeOffset int64
	resumedFrom  int64
	retryable    bool
}

type fileTransferGrant struct {
	nid       string
	senderID  string
	sessionID string
	expiresAt time.Time
}

type fileTransferManager struct {
	mu     sync.Mutex
	items  map[string]*fileTransferItem
	grants map[string]*fileTransferGrant
	staged map[string]fileTransferStagedEntry
}

const fileTransferSessionGrantTTL = 2 * time.Minute

func newFileTransferManager() *fileTransferManager {
	return &fileTransferManager{
		items:  make(map[string]*fileTransferItem),
		grants: make(map[string]*fileTransferGrant),
		staged: make(map[string]fileTransferStagedEntry),
	}
}

func fileTransferGrantKey(nid, senderID, sessionID string) string {
	return nid + "|" + senderID + "|" + sessionID
}

func (m *fileTransferManager) touchGrantLocked(nid, senderID, sessionID string, now time.Time) {
	if nid == "" || senderID == "" || sessionID == "" {
		return
	}
	m.grants[fileTransferGrantKey(nid, senderID, sessionID)] = &fileTransferGrant{
		nid: nid, senderID: senderID, sessionID: sessionID,
		expiresAt: now.Add(fileTransferSessionGrantTTL),
	}
}

func (m *fileTransferManager) removeGrantLocked(nid, senderID, sessionID string) {
	if nid == "" || sessionID == "" {
		return
	}
	if senderID != "" {
		delete(m.grants, fileTransferGrantKey(nid, senderID, sessionID))
		return
	}
	prefix := nid + "|"
	suffix := "|" + sessionID
	for key := range m.grants {
		if strings.HasPrefix(key, prefix) && strings.HasSuffix(key, suffix) {
			delete(m.grants, key)
		}
	}
}

func (m *fileTransferManager) grantValid(nid, senderID, sessionID string) bool {
	if nid == "" || senderID == "" || sessionID == "" {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	key := fileTransferGrantKey(nid, senderID, sessionID)
	g := m.grants[key]
	if g == nil {
		return false
	}
	if !time.Now().Before(g.expiresAt) {
		delete(m.grants, key)
		return false
	}
	return true
}

func (m *fileTransferManager) get(id string) *fileTransferItem {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.items[id]
}

func (m *fileTransferManager) ensure(id, nid string, outgoing bool) *fileTransferItem {
	m.mu.Lock()
	defer m.mu.Unlock()
	it := m.items[id]
	if it == nil {
		now := time.Now()
		it = &fileTransferItem{id: id, nid: nid, outgoing: outgoing, createdAt: now, lastActivity: now}
		m.items[id] = it
	}
	return it
}

func (m *fileTransferManager) stop(id string) {
	m.mu.Lock()
	it := m.items[id]
	if it == nil {
		m.mu.Unlock()
		return
	}
	cancel := it.cancel
	ln := it.listener
	conn := it.conn
	dirs := append([]string(nil), it.stagedDirs...)
	if it.tmpDir != "" {
		dirs = append(dirs, it.tmpDir)
		it.tmpDir = ""
	}
	it.cancel = nil
	it.listener = nil
	it.conn = nil
	it.stagedDirs = nil
	it.retrying = false
	it.retryInMs = 0
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if ln != nil {
		_ = ln.Close()
	}
	if conn != nil {
		_ = conn.Close()
	}
	removeFileTransferDirs(dirs)
}

func (m *fileTransferManager) closeAll() {
	m.mu.Lock()
	items := make([]*fileTransferItem, 0, len(m.items))
	for _, it := range m.items {
		items = append(items, it)
	}
	var stagedDirs []string
	for _, entry := range m.staged {
		if entry.dir != "" {
			stagedDirs = append(stagedDirs, entry.dir)
		}
	}
	m.staged = make(map[string]fileTransferStagedEntry)
	m.grants = make(map[string]*fileTransferGrant)
	m.mu.Unlock()
	for _, it := range items {
		m.stop(it.id)
	}
	removeFileTransferDirs(stagedDirs)
}

func (m *fileTransferManager) applyLocal(tr *protocol.FileTransfer) {
	if tr == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	it := m.items[tr.ID]
	if it == nil {
		return
	}
	if it.outgoing {
		tr.LocalPaths = append([]string(nil), it.localPaths...)
		tr.Retrying = it.retrying
		tr.RetryCount = it.retryCount
		tr.RetryInMs = it.retryInMs
		tr.ResumeOffset = it.resumeOffset
		tr.ResumedFrom = it.resumedFrom
		tr.Retryable = it.retryable
	} else if it.saveDir != "" {
		tr.SaveDir = it.saveDir
	}
	if len(it.destPaths) > 0 {
		tr.LocalPaths = append([]string(nil), it.destPaths...)
	}
	if it.total > 0 {
		tr.TotalBytes = it.total
	}
	if it.bytesDone > 0 && tr.Status != protocol.FileTransferPending && tr.Status != protocol.FileTransferDeclined && tr.Status != protocol.FileTransferCancelled && tr.Status != protocol.FileTransferExpired {
		tr.BytesDone = it.bytesDone
	}
	if it.currentFile != "" && tr.Status == protocol.FileTransferTransferring {
		tr.CurrentFile = it.currentFile
	}
	if it.status == protocol.FileTransferFailed && it.errMsg != "" && tr.Status == protocol.FileTransferFailed {
		tr.Error = it.errMsg
	}
}

func (d *Daemon) fileTransferBaseDir() string {
	d.mu.RLock()
	custom := strings.TrimSpace(d.cfg.FileTransferDir)
	cp := d.configPath
	d.mu.RUnlock()
	if custom != "" {
		return custom
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		dl := filepath.Join(home, "Downloads")
		if st, err := os.Stat(dl); err == nil && st.IsDir() {
			if f, err := os.CreateTemp(dl, ".snet-write-*"); err == nil {
				name := f.Name()
				_ = f.Close()
				_ = os.Remove(name)
				return dl
			}
		}
	}
	if cp != "" {
		return filepath.Join(filepath.Dir(cp), "downloads")
	}
	if dir, err := os.UserConfigDir(); err == nil && dir != "" {
		return filepath.Join(dir, "virtual-net", "downloads")
	}
	return filepath.Join(os.TempDir(), "snet-downloads")
}

func (d *Daemon) fileTransferStagingRoot() string {
	d.mu.RLock()
	cp := d.configPath
	d.mu.RUnlock()
	base := ""
	if cp != "" {
		base = filepath.Dir(cp)
	} else if dir, err := os.UserConfigDir(); err == nil && dir != "" {
		base = filepath.Join(dir, "virtual-net")
	} else {
		base = os.TempDir()
	}
	return filepath.Join(base, "file-transfer-staging")
}

// FileTransferConfig reports the effective download directory and whether
// this environment can open a completed transfer's folder directly.
type FileTransferConfig struct {
	Dir           string `json:"dir"`
	Custom        bool   `json:"custom"`
	DefaultDir    string `json:"defaultDir"`
	CanOpenDir    bool   `json:"canOpenDir"`
	MaxFileBytes  int64  `json:"maxFileBytes,omitempty"`
	MaxTotalBytes int64  `json:"maxTotalBytes,omitempty"`
	MinFreeBytes  int64  `json:"minFreeBytes,omitempty"`
}

var fileTransferCanOpenDir = defaultFileTransferCanOpenDir
var openFileTransferPath = defaultOpenFileTransferPath

func inContainerEnvironment() bool {
	for _, marker := range []string{"/.dockerenv", "/run/.containerenv"} {
		if _, err := os.Stat(marker); err == nil {
			return true
		}
	}
	if v := strings.ToLower(strings.TrimSpace(os.Getenv("container"))); v != "" && v != "none" {
		return true
	}
	return false
}

func defaultFileTransferCanOpenDir() bool {
	if inContainerEnvironment() {
		return false
	}
	switch runtime.GOOS {
	case "darwin", "windows":
		return true
	case "linux":
		if strings.TrimSpace(os.Getenv("DISPLAY")) == "" && strings.TrimSpace(os.Getenv("WAYLAND_DISPLAY")) == "" {
			return false
		}
		_, err := exec.LookPath("xdg-open")
		return err == nil
	default:
		return false
	}
}

func defaultOpenFileTransferPath(dir string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", dir)
	case "windows":
		cmd = exec.Command("explorer", dir)
	case "linux":
		cmd = exec.Command("xdg-open", dir)
	default:
		return errors.New("当前环境不支持直接打开文件夹，请复制路径")
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	if cmd.Process != nil {
		_ = cmd.Process.Release()
	}
	return nil
}

func (d *Daemon) FileTransferConfig() FileTransferConfig {
	d.mu.RLock()
	custom := strings.TrimSpace(d.cfg.FileTransferDir)
	d.mu.RUnlock()
	def := d.fileTransferBaseDir()
	dir := def
	if custom != "" {
		dir = custom
	}
	limits := d.fileTransferLimits()
	return FileTransferConfig{
		Dir: dir, Custom: custom != "", DefaultDir: def, CanOpenDir: fileTransferCanOpenDir(),
		MaxFileBytes: limits.MaxFileBytes, MaxTotalBytes: limits.MaxTotalBytes, MinFreeBytes: limits.MinFreeBytes,
	}
}

func (d *Daemon) prepareDirectFileTransferSaveDir(dir string) error {
	if st, err := os.Stat(dir); err == nil {
		if !st.IsDir() {
			return fmt.Errorf("保存目录不是文件夹：%s", dir)
		}
	} else if os.IsNotExist(err) {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("无法创建保存目录：%w", err)
		}
	} else {
		return err
	}
	f, err := os.CreateTemp(dir, ".snet-write-*")
	if err != nil {
		return fmt.Errorf("保存目录不可写：%w", err)
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return nil
}

func (d *Daemon) ensureWritableFileTransferDir(dir string) error {
	err := d.prepareDirectFileTransferSaveDir(dir)
	if err == nil {
		return nil
	}
	if herr := d.prepareFileTransferDirViaDesktop(dir); herr == nil {
		return nil
	}
	return err
}

func (d *Daemon) SetFileTransferDir(dir string) (FileTransferConfig, error) {
	dir = strings.TrimSpace(dir)
	if dir != "" {
		if strings.HasPrefix(strings.ToLower(dir), "alias ") || strings.Contains(dir, "\r") || strings.Contains(dir, "\n") {
			return FileTransferConfig{}, errors.New("无效的保存目录路径，请重新选择文件夹")
		}
		if strings.HasPrefix(dir, "~/") {
			if home, err := os.UserHomeDir(); err == nil && home != "" {
				dir = filepath.Join(home, dir[2:])
			}
		}
		abs, err := filepath.Abs(dir)
		if err != nil {
			return FileTransferConfig{}, err
		}
		dir = abs
		if err := d.ensureWritableFileTransferDir(dir); err != nil {
			return FileTransferConfig{}, err
		}
	}
	d.mu.Lock()
	d.cfg.FileTransferDir = dir
	err := d.save()
	d.mu.Unlock()
	if err != nil {
		return FileTransferConfig{}, err
	}
	return d.FileTransferConfig(), nil
}

func sanitizeTransferFileName(name string) string {
	return protocol.SanitizeFileTransferName(name)
}

func uniqueDestination(dir, name string, reserved map[string]bool) string {
	name = sanitizeTransferFileName(name)
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	candidate := filepath.Join(dir, name)
	for i := 1; ; i++ {
		if !reserved[strings.ToLower(candidate)] {
			if _, err := os.Stat(candidate); os.IsNotExist(err) {
				reserved[strings.ToLower(candidate)] = true
				return candidate
			}
		}
		candidate = filepath.Join(dir, fmt.Sprintf("%s (%d)%s", stem, i, ext))
	}
}

func mimeForPath(path string) string {
	ext := strings.ToLower(filepath.Ext(path))
	if ext != "" {
		if m := mime.TypeByExtension(ext); m != "" {
			return m
		}
	}
	return "application/octet-stream"
}

func (d *Daemon) buildFileTransferFiles(paths []string) ([]protocol.FileTransferFile, int64, error) {
	paths = normalizePaths(paths)
	if len(paths) == 0 {
		return nil, 0, errors.New("请至少选择一个文件")
	}
	if len(paths) > protocol.FileTransferMaxFiles {
		return nil, 0, fmt.Errorf("一次最多发送 %d 个文件", protocol.FileTransferMaxFiles)
	}
	limits := d.fileTransferLimits()
	files := make([]protocol.FileTransferFile, 0, len(paths))
	var total int64
	for _, p := range paths {
		st, err := os.Stat(p)
		if err != nil {
			return nil, 0, fmt.Errorf("无法读取文件 %s：%w", filepath.Base(p), err)
		}
		if !st.Mode().IsRegular() {
			return nil, 0, fmt.Errorf("只能发送普通文件：%s", filepath.Base(p))
		}
		if st.Size() > limits.MaxFileBytes {
			return nil, 0, fmt.Errorf("文件 %s 超过单文件大小上限（%s）", st.Name(), formatFileTransferBytes(limits.MaxFileBytes))
		}
		if st.Size() > limits.MaxTotalBytes-total {
			return nil, 0, fmt.Errorf("本次传输总大小超过上限（%s）", formatFileTransferBytes(limits.MaxTotalBytes))
		}
		total += st.Size()
		name := sanitizeTransferFileName(st.Name())
		if len(name) > protocol.FileTransferMaxNameBytes {
			return nil, 0, errors.New("文件名过长")
		}
		digest, err := sha256File(p)
		if err != nil {
			return nil, 0, fmt.Errorf("读取文件 %s 失败：%w", name, err)
		}
		files = append(files, protocol.FileTransferFile{
			Name:   name,
			Size:   st.Size(),
			Mime:   mimeForPath(name),
			SHA256: digest,
		})
	}
	return files, total, nil
}

func sha256File(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	buf := make([]byte, 128*1024)
	if _, err := io.CopyBuffer(h, f, buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func normalizePaths(paths []string) []string {
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if abs, err := filepath.Abs(p); err == nil {
			p = abs
		}
		out = append(out, p)
	}
	return out
}

// StageFileTransferFile stores one browser-uploaded file in a temporary
// staging directory and returns its server-side path. The caller passes the
// returned paths to OfferFileTransfer. Staged files are removed after two hours.
func (d *Daemon) StageFileTransferFile(r io.Reader, filename string) (string, int64, error) {
	name := sanitizeTransferFileName(filename)
	limits := d.fileTransferLimits()
	root := d.fileTransferStagingRoot()
	if err := os.MkdirAll(root, 0o700); err != nil {
		return "", 0, err
	}
	stageDir, err := os.MkdirTemp(root, "stage-")
	if err != nil {
		return "", 0, err
	}
	path := filepath.Join(stageDir, name)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		_ = os.RemoveAll(stageDir)
		return "", 0, err
	}
	readLimit := limits.MaxFileBytes
	if readLimit > 0 && readLimit < int64(^uint64(0)>>1) {
		readLimit++
	}
	n, copyErr := io.Copy(f, io.LimitReader(r, readLimit))
	closeErr := f.Close()
	if copyErr != nil || closeErr != nil {
		_ = os.RemoveAll(stageDir)
		if copyErr != nil {
			return "", 0, copyErr
		}
		return "", 0, closeErr
	}
	if n > limits.MaxFileBytes {
		_ = os.RemoveAll(stageDir)
		return "", 0, fmt.Errorf("文件超过单文件大小上限（%s）", formatFileTransferBytes(limits.MaxFileBytes))
	}
	d.fileTransfers.registerStaged(path, stageDir)
	return path, n, nil
}

// describeFileTransferServerError turns common coordination-server HTTP
// failures into actionable user-facing messages. In particular a 404 means
// the server predates the file-transfer API rather than a missing local file.
func describeFileTransferServerError(err error) error {
	var se *httpStatusErr
	if !errors.As(err, &se) {
		return err
	}
	msg := strings.TrimSpace(se.msg)
	switch se.code {
	case http.StatusNotFound:
		return errors.New("协调服务器不支持文件互传（HTTP 404），请升级协调服务器")
	case http.StatusUnauthorized, http.StatusForbidden:
		if msg != "" {
			return fmt.Errorf("文件传输鉴权失败：%s", msg)
		}
		return errors.New("文件传输鉴权失败，请重新连接网络后重试")
	case http.StatusTooManyRequests:
		if msg != "" {
			return fmt.Errorf("文件传输请求过于频繁：%s", msg)
		}
		return errors.New("文件传输请求过于频繁，请稍后再试")
	case http.StatusConflict:
		if msg != "" {
			return fmt.Errorf("文件传输状态冲突：%s", msg)
		}
	}
	return err
}

func (d *Daemon) OfferFileTransfer(nid, targetNodeID string, paths []string, sessionID ...string) (protocol.FileTransfer, error) {
	snap, err := d.networkAPISnapshotContext(nil, nid)
	if err != nil {
		return protocol.FileTransfer{}, err
	}
	targetNodeID = strings.TrimSpace(targetNodeID)
	if targetNodeID == "" {
		return protocol.FileTransfer{}, errors.New("请选择接收设备")
	}
	sid := ""
	if len(sessionID) > 0 {
		sid = strings.TrimSpace(sessionID[0])
	}
	paths = normalizePaths(paths)
	limits := d.fileTransferLimits()
	if len(paths) > protocol.FileTransferMaxFiles {
		return protocol.FileTransfer{}, fmt.Errorf("一次最多发送 %d 个文件", protocol.FileTransferMaxFiles)
	}
	paths, err = d.stageFileTransferPathsForSend(paths)
	if err != nil {
		return protocol.FileTransfer{}, err
	}
	stagedDirs := d.fileTransfers.takeStagedDirs(paths)
	files, total, err := d.buildFileTransferFiles(paths)
	if err != nil {
		removeFileTransferDirs(stagedDirs)
		return protocol.FileTransfer{}, err
	}
	if total > limits.MaxTotalBytes {
		removeFileTransferDirs(stagedDirs)
		return protocol.FileTransfer{}, fmt.Errorf("本次传输总大小超过上限（%s）", formatFileTransferBytes(limits.MaxTotalBytes))
	}
	tr, err := snap.api.CreateFileTransfer(nid, snap.token, protocol.FileTransferOfferReq{
		TargetNodeID:    targetNodeID,
		Files:           files,
		SessionID:       sid,
		ProtocolVersion: protocol.FileTransferProtocolResume,
	})
	if err != nil {
		removeFileTransferDirs(stagedDirs)
		err = describeFileTransferServerError(err)
		log.Printf("file-transfer offer failed network=%s target=%s files=%d bytes=%d: %v", nid, targetNodeID, len(files), total, err)
		return protocol.FileTransfer{}, err
	}
	log.Printf("file-transfer offer %s network=%s target=%s files=%d bytes=%d session=%s protocol=%d", tr.ID, nid, targetNodeID, len(files), total, sid, tr.ProtocolVersion)
	mtimes := make([]time.Time, len(paths))
	for i, p := range paths {
		if st, serr := os.Stat(p); serr == nil {
			mtimes[i] = st.ModTime()
		}
	}
	it := d.fileTransfers.ensure(tr.ID, nid, true)
	d.fileTransfers.mu.Lock()
	it.outgoing = true
	it.protocolVersion = tr.ProtocolVersion
	it.localPaths = append([]string(nil), paths...)
	it.localMtimes = mtimes
	it.files = append([]protocol.FileTransferFile(nil), tr.Files...)
	it.total = total
	it.status = tr.Status
	it.errMsg = ""
	it.peerNodeID = targetNodeID
	it.sessionID = tr.SessionID
	if it.sessionID == "" {
		it.sessionID = tr.ID
	}
	it.createdAt = time.Now()
	it.terminalAt = time.Time{}
	it.retrying = false
	it.retryCount = 0
	it.retryInMs = 0
	it.resumeOffset = 0
	it.resumedFrom = 0
	it.retryable = false
	it.stagedDirs = append([]string(nil), stagedDirs...)
	d.fileTransfers.mu.Unlock()
	d.fileTransfers.applyLocal(&tr)
	return tr, nil
}

func (d *Daemon) ListFileTransfers(nid string) (protocol.FileTransferListResp, error) {
	snap, err := d.networkAPISnapshotContext(nil, nid)
	if err != nil {
		return protocol.FileTransferListResp{}, err
	}
	resp, err := snap.api.ListFileTransfers(nid, snap.token)
	if err != nil {
		return protocol.FileTransferListResp{}, err
	}
	for i := range resp.Incoming {
		tr := &resp.Incoming[i]
		if tr.Status == protocol.FileTransferPending && tr.SessionID != "" &&
			d.fileTransfers.grantValid(nid, tr.SenderNodeID, tr.SessionID) {
			if accepted, aerr := d.acceptFileTransferSnapshot(snap, *tr); aerr == nil {
				log.Printf("file-transfer session auto-accept %s network=%s sender=%s session=%s", tr.ID, nid, tr.SenderNodeID, tr.SessionID)
				*tr = accepted
			} else {
				log.Printf("file-transfer session auto-accept failed %s network=%s sender=%s session=%s: %v", tr.ID, nid, tr.SenderNodeID, tr.SessionID, aerr)
			}
		}
		if tr.Status == protocol.FileTransferDeclined || tr.Status == protocol.FileTransferCancelled || tr.Status == protocol.FileTransferExpired || tr.Status == protocol.FileTransferFailed {
			d.fileTransfers.stop(tr.ID)
		}
		d.fileTransfers.applyLocal(tr)
	}
	for i := range resp.Outgoing {
		tr := &resp.Outgoing[i]
		stop := tr.Status == protocol.FileTransferDeclined || tr.Status == protocol.FileTransferCancelled || tr.Status == protocol.FileTransferExpired
		if tr.Status == protocol.FileTransferFailed {
			d.fileTransfers.mu.Lock()
			it := d.fileTransfers.items[tr.ID]
			keep := it != nil && it.outgoing && it.retryable
			d.fileTransfers.mu.Unlock()
			stop = !keep
		}
		if stop {
			d.fileTransfers.stop(tr.ID)
		}
		d.fileTransfers.applyLocal(tr)
	}
	return resp, nil
}

// DeleteFileTransfer removes one terminal transfer record from the caller's
// own history. It does not affect the other participant's copy.
func (d *Daemon) DeleteFileTransfer(nid, id string) error {
	snap, err := d.networkAPISnapshotContext(nil, nid)
	if err != nil {
		return err
	}
	if err := snap.api.DeleteFileTransfer(nid, snap.token, id); err != nil {
		return wrapNetGone(err)
	}
	d.fileTransfers.stop(id)
	return nil
}

// ClearFileTransfers removes all terminal transfer records from the caller's
// own history and returns how many were cleared.
func (d *Daemon) ClearFileTransfers(nid string) (int, error) {
	snap, err := d.networkAPISnapshotContext(nil, nid)
	if err != nil {
		return 0, err
	}
	resp, err := snap.api.ClearFileTransfers(nid, snap.token)
	if err != nil {
		return 0, wrapNetGone(err)
	}
	return resp.Cleared, nil
}

func (d *Daemon) GetFileTransfer(nid, id string) (protocol.FileTransferStateResp, error) {
	snap, err := d.networkAPISnapshotContext(nil, nid)
	if err != nil {
		return protocol.FileTransferStateResp{}, err
	}
	resp, err := snap.api.GetFileTransfer(nid, snap.token, strings.TrimSpace(id))
	if err != nil {
		return protocol.FileTransferStateResp{}, err
	}
	if resp.Transfer != nil {
		d.fileTransfers.applyLocal(resp.Transfer)
	}
	return resp, nil
}

// AcceptFileTransfer starts the receiver's temporary listener on the WireGuard
// virtual IP, then tells the coordination server the port and one-time token.
func (d *Daemon) AcceptFileTransfer(nid, id string) (protocol.FileTransfer, error) {
	id = strings.TrimSpace(id)
	snap, err := d.networkAPISnapshotContext(nil, nid)
	if err != nil {
		return protocol.FileTransfer{}, err
	}
	state, err := snap.api.GetFileTransfer(nid, snap.token, id)
	if err != nil {
		return protocol.FileTransfer{}, err
	}
	if state.Transfer == nil {
		return protocol.FileTransfer{}, errors.New("文件传输不存在")
	}
	return d.acceptFileTransferSnapshot(snap, *state.Transfer)
}

func (d *Daemon) acceptFileTransferSnapshot(snap networkAPISnapshot, tr protocol.FileTransfer) (protocol.FileTransfer, error) {
	id := strings.TrimSpace(tr.ID)
	if id == "" {
		return protocol.FileTransfer{}, errors.New("文件传输不存在")
	}
	if snap.nodeID != "" && tr.ReceiverNodeID != snap.nodeID {
		return protocol.FileTransfer{}, errors.New("只有接收方可以接受该文件传输")
	}
	if tr.Status != protocol.FileTransferPending && tr.Status != protocol.FileTransferAccepted {
		return protocol.FileTransfer{}, fmt.Errorf("文件传输状态为 %s，无法接受", tr.Status)
	}

	nid := tr.NetworkID
	d.mu.RLock()
	ip := ""
	if nc := d.cfg.Networks[nid]; nc != nil {
		ip = nc.IP
	}
	d.mu.RUnlock()
	listenIP := strings.TrimSpace(ip)
	if listenIP == "" {
		return protocol.FileTransfer{}, errors.New("网络虚拟 IP 不可用，请先连接网络")
	}
	ln, err := fileTransferListen("tcp4", net.JoinHostPort(listenIP, "0"))
	if err != nil {
		return protocol.FileTransfer{}, fmt.Errorf("无法在虚拟网卡上监听：%w", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		_ = ln.Close()
		return protocol.FileTransfer{}, err
	}
	token := hex.EncodeToString(raw[:])
	saveDir := d.fileTransferBaseDir()
	if err := d.ensureWritableFileTransferDir(saveDir); err != nil {
		_ = ln.Close()
		return protocol.FileTransfer{}, fmt.Errorf("无法创建保存目录：%w", err)
	}

	if err := d.validateFileTransferReceive(tr, saveDir); err != nil {
		_ = ln.Close()
		return protocol.FileTransfer{}, err
	}
	if err := d.checkActiveFileTransferLimit(id); err != nil {
		_ = ln.Close()
		return protocol.FileTransfer{}, err
	}
	log.Printf("file-transfer listen %s network=%s sender=%s ip=%s port=%d", id, nid, tr.SenderNodeID, listenIP, port)
	accepted, err := snap.api.AcceptFileTransfer(nid, snap.token, id, protocol.FileTransferAcceptReq{Port: port, Token: token})
	if err != nil {
		_ = ln.Close()
		log.Printf("file-transfer accept failed %s network=%s sender=%s: %v", id, nid, tr.SenderNodeID, err)
		return protocol.FileTransfer{}, err
	}
	log.Printf("file-transfer accept %s network=%s sender=%s files=%d bytes=%d ip=%s port=%d", id, nid, tr.SenderNodeID, len(tr.Files), tr.TotalBytes, listenIP, port)

	ctx, cancel := context.WithCancel(d.ctx)
	d.fileTransfers.stop(id)
	it := d.fileTransfers.ensure(id, nid, false)
	sessionID := accepted.SessionID
	if sessionID == "" {
		sessionID = id
	}
	version := accepted.ProtocolVersion
	if version < protocol.FileTransferProtocolResume {
		version = protocol.FileTransferProtocolLegacy
	}
	now := time.Now()
	d.fileTransfers.mu.Lock()
	it.outgoing = false
	it.protocolVersion = version
	it.peerNodeID = tr.SenderNodeID
	it.sessionID = sessionID
	it.files = append([]protocol.FileTransferFile(nil), tr.Files...)
	it.total = tr.TotalBytes
	it.bytesDone = 0
	it.currentFile = ""
	it.saveDir = saveDir
	it.destPaths = nil
	it.status = protocol.FileTransferAccepted
	it.errMsg = ""
	it.used = false
	it.cancel = cancel
	it.listener = ln
	it.conn = nil
	it.tmpDir = ""
	it.recvPrepared = false
	it.useDesktop = false
	it.terminalAt = time.Time{}
	it.createdAt = now
	it.lastActivity = now
	it.lastDataAt = now
	it.retryable = false
	it.retrying = false
	d.fileTransfers.mu.Unlock()

	offerForServe := tr
	offerForServe.ProtocolVersion = version
	go d.serveFileTransferListener(ctx, snap, it, ln, token, offerForServe)
	d.fileTransfers.applyLocal(&accepted)
	return accepted, nil
}

// TouchFileTransferSession keeps a receiver-side continuous-send grant alive
// while the receiving UI's completion prompt remains open.
func (d *Daemon) TouchFileTransferSession(nid, id string) error {
	nid = strings.TrimSpace(nid)
	id = strings.TrimSpace(id)
	it := d.fileTransfers.get(id)
	if it == nil || it.outgoing || it.nid != nid {
		return errors.New("文件传输会话不存在")
	}
	d.fileTransfers.mu.Lock()
	status := it.status
	senderID := it.peerNodeID
	sessionID := it.sessionID
	if sessionID == "" {
		sessionID = it.id
	}
	if status == protocol.FileTransferAccepted || status == protocol.FileTransferTransferring || status == protocol.FileTransferCompleted {
		d.fileTransfers.touchGrantLocked(nid, senderID, sessionID, time.Now())
	}
	d.fileTransfers.mu.Unlock()
	return nil
}

// CloseFileTransferSession revokes a continuous-send grant when the receiver
// closes its completion prompt.
func (d *Daemon) CloseFileTransferSession(nid, id string) error {
	nid = strings.TrimSpace(nid)
	id = strings.TrimSpace(id)
	it := d.fileTransfers.get(id)
	if it == nil || it.nid != nid {
		return nil
	}
	d.fileTransfers.mu.Lock()
	sessionID := it.sessionID
	if sessionID == "" {
		sessionID = it.id
	}
	senderID := ""
	if !it.outgoing {
		senderID = it.peerNodeID
	}
	d.fileTransfers.removeGrantLocked(nid, senderID, sessionID)
	d.fileTransfers.mu.Unlock()
	return nil
}

func writeFileTransferHTTP(conn net.Conn, status int, body string) {
	if body == "" {
		body = http.StatusText(status)
	}
	_, _ = fmt.Fprintf(conn, "HTTP/1.1 %d %s\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s",
		status, http.StatusText(status), len(body), body)
}

func (d *Daemon) serveFileTransferListener(ctx context.Context, snap networkAPISnapshot, it *fileTransferItem, ln net.Listener, token string, offer protocol.FileTransfer) {
	serveCtx, stopAccept := context.WithCancel(ctx)
	defer stopAccept()
	defer func() {
		_ = ln.Close()
		d.fileTransfers.mu.Lock()
		if it.listener == ln {
			it.listener = nil
		}
		it.cancel = nil
		d.fileTransfers.mu.Unlock()
	}()
	type acceptResult struct {
		conn net.Conn
		err  error
	}
	acceptCh := make(chan acceptResult)
	go func() {
		for {
			conn, err := ln.Accept()
			select {
			case acceptCh <- acceptResult{conn: conn, err: err}:
			case <-serveCtx.Done():
				if conn != nil {
					_ = conn.Close()
				}
				return
			}
			if err != nil {
				return
			}
		}
	}()
	if tl, ok := ln.(*net.TCPListener); ok {
		_ = tl.SetDeadline(time.Now().Add(protocol.FileTransferTransferTimeout * time.Second))
	}
	ticker := time.NewTicker(fileTransferRemotePollInterval)
	defer ticker.Stop()
	sem := make(chan struct{}, fileTransferMaxListenerConns)
	markRemoteTerminal := func(status, reason string) {
		now := time.Now()
		d.fileTransfers.mu.Lock()
		if !isTerminalFileTransfer(it.status) {
			it.status = status
			it.errMsg = reason
			it.terminalAt = now
		}
		conn := it.conn
		tmpDir := it.tmpDir
		it.tmpDir = ""
		it.recvPrepared = false
		dirs := append([]string(nil), it.stagedDirs...)
		it.stagedDirs = nil
		d.fileTransfers.mu.Unlock()
		if conn != nil {
			_ = conn.Close()
		}
		if tmpDir != "" {
			dirs = append(dirs, tmpDir)
		}
		removeFileTransferDirs(dirs)
		stopAccept()
		_ = ln.Close()
	}
	for {
		select {
		case <-serveCtx.Done():
			return
		case <-ticker.C:
			st, err := d.fileTransferRemoteStatus(snap, offer)
			if err == nil && st != nil {
				d.fileTransfers.mu.Lock()
				if !isTerminalFileTransfer(it.status) {
					it.lastActivity = time.Now()
				}
				d.fileTransfers.mu.Unlock()
			}
			if err == nil && st != nil && isTerminalFileTransfer(st.Status) {
				markRemoteTerminal(st.Status, st.Reason)
				return
			}
			if offer.ProtocolVersion >= protocol.FileTransferProtocolResume {
				d.fileTransfers.mu.Lock()
				status := it.status
				lastData := it.lastDataAt
				d.fileTransfers.mu.Unlock()
				if status == protocol.FileTransferTransferring && !lastData.IsZero() && time.Since(lastData) > fileTransferRetryWindow {
					d.failFileTransfer(snap, it, "等待发送端重连超时", "发送端长时间未重新连接，已中止接收")
					markRemoteTerminal(protocol.FileTransferFailed, "等待发送端重连超时")
					return
				}
			}
		case r := <-acceptCh:
			if r.err != nil {
				return
			}
			select {
			case sem <- struct{}{}:
			default:
				_ = r.conn.Close()
				continue
			}
			conn := r.conn
			go func() {
				defer func() { <-sem }()
				keep := true
				if offer.ProtocolVersion >= protocol.FileTransferProtocolResume {
					keep = d.handleFileTransferConnV2(serveCtx, snap, it, conn, token, offer)
				} else {
					keep = d.handleFileTransferConn(serveCtx, snap, it, conn, token, offer)
				}
				if !keep {
					stopAccept()
					_ = ln.Close()
				}
			}()
		}
	}
}

func isTerminalFileTransfer(status string) bool {
	switch status {
	case protocol.FileTransferCompleted, protocol.FileTransferDeclined, protocol.FileTransferCancelled, protocol.FileTransferExpired, protocol.FileTransferFailed:
		return true
	}
	return false
}

type fileTransferProgressWriter struct {
	w   io.Writer
	m   *fileTransferManager
	it  *fileTransferItem
	n   int64
	err error
}

func (p *fileTransferProgressWriter) Write(b []byte) (int, error) {
	n, err := p.w.Write(b)
	if n > 0 {
		p.n += int64(n)
		p.m.mu.Lock()
		p.it.bytesDone += int64(n)
		p.it.lastActivity = time.Now()
		p.m.mu.Unlock()
	}
	return n, err
}

func (d *Daemon) handleFileTransferConn(ctx context.Context, snap networkAPISnapshot, it *fileTransferItem, conn net.Conn, token string, offer protocol.FileTransfer) (keepListening bool) {
	defer func() { _ = conn.Close() }()
	idle := newFileTransferIdleConn(conn, 0)
	_ = conn.SetDeadline(time.Now().Add(fileTransferHandshakeTimeout))
	req, _, err := d.newFileTransferRequestReader(idle)
	if err != nil {
		log.Printf("file-transfer receive handshake failed %s network=%s: %v", it.id, it.nid, err)
		return true
	}
	idle.SetIdleTimeout(fileTransferIdleTimeout)
	if req.Method != http.MethodPost || req.URL.Path != "/upload" {
		writeFileTransferHTTP(idle, http.StatusNotFound, "not found")
		return true
	}
	if qid := req.URL.Query().Get("transfer"); qid != "" && qid != it.id {
		writeFileTransferHTTP(idle, http.StatusBadRequest, "transfer mismatch")
		return true
	}
	gotToken := strings.TrimSpace(req.Header.Get("X-File-Transfer-Token"))
	if gotToken == "" {
		auth := strings.TrimSpace(req.Header.Get("Authorization"))
		if strings.HasPrefix(strings.ToLower(auth), "bearer ") {
			gotToken = strings.TrimSpace(auth[len("bearer "):])
		}
	}
	if subtle.ConstantTimeCompare([]byte(gotToken), []byte(token)) != 1 {
		writeFileTransferHTTP(idle, http.StatusUnauthorized, "invalid token")
		return true
	}
	d.fileTransfers.mu.Lock()
	if it.used {
		d.fileTransfers.mu.Unlock()
		writeFileTransferHTTP(idle, http.StatusConflict, "token already used")
		return false
	}
	it.used = true
	it.conn = idle
	d.fileTransfers.mu.Unlock()
	defer func() {
		d.fileTransfers.mu.Lock()
		if it.conn == idle {
			it.conn = nil
		}
		d.fileTransfers.mu.Unlock()
	}()

	if req.ContentLength >= 0 && req.ContentLength != offer.TotalBytes {
		d.failFileTransfer(snap, it, "文件总大小与请求不一致", "文件总大小与请求不一致")
		writeFileTransferHTTP(idle, http.StatusBadRequest, "size mismatch")
		return false
	}

	// Refresh metadata from the offer captured at accept time. This is the
	// authoritative list the sender is also using.
	files := offer.Files
	d.fileTransfers.mu.Lock()
	saveDir := it.saveDir
	d.fileTransfers.mu.Unlock()
	if saveDir == "" {
		saveDir = d.fileTransferBaseDir()
	}
	useDesktopHelper := false
	directErr := d.prepareDirectFileTransferSaveDir(saveDir)
	if directErr != nil {
		if helperErr := d.prepareFileTransferDirViaDesktop(saveDir); helperErr == nil {
			useDesktopHelper = true
		} else {
			d.failFileTransfer(snap, it, "无法创建保存目录", directErr.Error())
			writeFileTransferHTTP(idle, http.StatusInternalServerError, "save dir unavailable")
			return false
		}
	}
	if err := d.validateFileTransferReceive(offer, saveDir); err != nil {
		d.failFileTransfer(snap, it, "接收空间不足或超过大小上限", err.Error())
		status := http.StatusBadRequest
		if strings.Contains(err.Error(), "磁盘空间") || strings.Contains(err.Error(), "剩余空间") {
			status = http.StatusInsufficientStorage
		}
		writeFileTransferHTTP(idle, status, err.Error())
		return false
	}
	var tmpDir string
	if useDesktopHelper {
		root := d.fileTransferStagingRoot()
		if merr := os.MkdirAll(root, 0o700); merr != nil {
			d.failFileTransfer(snap, it, "无法创建临时文件", merr.Error())
			writeFileTransferHTTP(idle, http.StatusInternalServerError, "temp dir unavailable")
			return false
		}
		tmpDir, err = os.MkdirTemp(root, "recv-")
	} else {
		tmpDir, err = os.MkdirTemp(saveDir, ".snet-ft-")
	}
	if err != nil {
		d.failFileTransfer(snap, it, "无法创建临时文件", err.Error())
		writeFileTransferHTTP(idle, http.StatusInternalServerError, "temp dir unavailable")
		return false
	}
	defer os.RemoveAll(tmpDir)
	d.fileTransfers.mu.Lock()
	it.tmpDir = tmpDir
	d.fileTransfers.mu.Unlock()
	defer func() {
		d.fileTransfers.mu.Lock()
		if it.tmpDir == tmpDir {
			it.tmpDir = ""
		}
		d.fileTransfers.mu.Unlock()
	}()

	d.fileTransfers.mu.Lock()
	it.status = protocol.FileTransferTransferring
	it.bytesDone = 0
	it.currentFile = ""
	it.terminalAt = time.Time{}
	d.fileTransfers.mu.Unlock()
	log.Printf("file-transfer receive start %s network=%s sender=%s files=%d bytes=%d saveDirBase=%s", it.id, it.nid, it.peerNodeID, len(files), offer.TotalBytes, filepath.Base(saveDir))
	if _, err := snap.api.UpdateFileTransferStatus(it.nid, snap.token, it.id, protocol.FileTransferUpdateReq{Status: protocol.FileTransferTransferring}); err != nil {
		log.Printf("file-transfer receive status %s network=%s: %v", it.id, it.nid, err)
	}
	leaseCtx, leaseCancel := context.WithCancel(ctx)
	defer leaseCancel()
	go d.fileTransferLeaseLoop(leaseCtx, snap, it, offer)

	var copiedTotal int64
	tmpPaths := make([]string, 0, len(files))
	for i, f := range files {
		if ctx.Err() != nil {
			return false
		}
		d.fileTransfers.mu.Lock()
		it.currentFile = f.Name
		d.fileTransfers.mu.Unlock()
		tmpPath := filepath.Join(tmpDir, fmt.Sprintf("%d.part", i))
		out, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			d.failFileTransfer(snap, it, "无法写入临时文件", err.Error())
			writeFileTransferHTTP(idle, http.StatusInternalServerError, "write temp failed")
			return false
		}
		var hasher = sha256.New()
		var sink io.Writer = out
		if f.SHA256 != "" {
			sink = io.MultiWriter(out, hasher)
		}
		progress := &fileTransferProgressWriter{w: sink, m: d.fileTransfers, it: it}
		n, copyErr := io.CopyBuffer(progress, io.LimitReader(req.Body, f.Size), make([]byte, 128*1024))
		closeErr := out.Close()
		if copyErr != nil {
			if ctx.Err() != nil {
				return false
			}
			reason := fileTransferCopyFailureReason(copyErr)
			d.failFileTransfer(snap, it, reason, copyErr.Error())
			writeFileTransferHTTP(idle, http.StatusBadRequest, reason)
			return false
		}
		if closeErr != nil {
			d.failFileTransfer(snap, it, "写入文件失败", closeErr.Error())
			writeFileTransferHTTP(idle, http.StatusInternalServerError, "close failed")
			return false
		}
		if n != f.Size {
			msg := fmt.Sprintf("文件 %s 大小不符：期望 %d，实际 %d", f.Name, f.Size, n)
			d.failFileTransfer(snap, it, "文件大小校验失败", msg)
			writeFileTransferHTTP(idle, http.StatusBadRequest, msg)
			return false
		}
		if f.SHA256 != "" {
			got := hex.EncodeToString(hasher.Sum(nil))
			if !strings.EqualFold(got, f.SHA256) {
				msg := fmt.Sprintf("文件 %s 校验失败", f.Name)
				d.failFileTransfer(snap, it, "文件校验失败", msg)
				writeFileTransferHTTP(idle, http.StatusBadRequest, msg)
				return false
			}
		}
		copiedTotal += n
		tmpPaths = append(tmpPaths, tmpPath)
	}
	if req.ContentLength < 0 {
		// Read one extra byte to reject oversized unknown-length bodies.
		var one [1]byte
		if n, _ := req.Body.Read(one[:]); n > 0 {
			d.failFileTransfer(snap, it, "传输内容超出预期", "unexpected trailing data")
			writeFileTransferHTTP(idle, http.StatusBadRequest, "unexpected trailing data")
			return false
		}
	}
	_ = copiedTotal

	if ctx.Err() != nil {
		return false
	}
	// Serialize destination selection, rename, and cancellation through the
	// manager lock so concurrent incoming transfers cannot overwrite each
	// other and a cancel racing with completion never leaves partial files.
	d.fileTransfers.mu.Lock()
	if ctx.Err() != nil || isTerminalFileTransfer(it.status) {
		d.fileTransfers.mu.Unlock()
		return false
	}
	destPaths := make([]string, 0, len(files))
	if useDesktopHelper {
		names := make([]string, len(files))
		for i, f := range files {
			names[i] = f.Name
		}
		saved, err := d.saveReceivedFilesViaDesktop(saveDir, names, tmpPaths)
		if err != nil {
			d.fileTransfers.mu.Unlock()
			d.failFileTransfer(snap, it, "无法保存文件", err.Error())
			writeFileTransferHTTP(idle, http.StatusInternalServerError, "save failed")
			return false
		}
		destPaths = append(destPaths, saved...)
	} else {
		reserved := map[string]bool{}
		moved := make([]string, 0, len(files))
		for i, f := range files {
			dest := uniqueDestination(saveDir, f.Name, reserved)
			if err := os.Rename(tmpPaths[i], dest); err != nil {
				d.fileTransfers.mu.Unlock()
				for _, p := range moved {
					_ = os.Remove(p)
				}
				d.failFileTransfer(snap, it, "无法保存文件", err.Error())
				writeFileTransferHTTP(idle, http.StatusInternalServerError, "save failed")
				return false
			}
			moved = append(moved, dest)
			destPaths = append(destPaths, dest)
		}
	}
	it.status = protocol.FileTransferCompleted
	it.destPaths = destPaths
	it.currentFile = ""
	it.errMsg = ""
	it.bytesDone = offer.TotalBytes
	it.terminalAt = time.Now()
	sessionID := it.sessionID
	if sessionID == "" {
		sessionID = it.id
	}
	d.fileTransfers.touchGrantLocked(it.nid, it.peerNodeID, sessionID, time.Now())
	d.fileTransfers.mu.Unlock()
	log.Printf("file-transfer receive completed %s network=%s sender=%s files=%d bytes=%d", it.id, it.nid, it.peerNodeID, len(files), offer.TotalBytes)
	_, _ = snap.api.UpdateFileTransferStatus(it.nid, snap.token, it.id, protocol.FileTransferUpdateReq{Status: protocol.FileTransferCompleted})
	writeFileTransferHTTP(idle, http.StatusOK, "ok")
	return false
}

func (d *Daemon) failFileTransfer(snap networkAPISnapshot, it *fileTransferItem, reason, errMsg string) {
	d.fileTransfers.mu.Lock()
	if isTerminalFileTransfer(it.status) {
		d.fileTransfers.mu.Unlock()
		return
	}
	it.status = protocol.FileTransferFailed
	it.errMsg = errMsg
	it.terminalAt = time.Now()
	it.retrying = false
	it.retryInMs = 0
	it.retryable = false
	tmpDir := it.tmpDir
	it.tmpDir = ""
	it.recvPrepared = false
	d.fileTransfers.mu.Unlock()
	if tmpDir != "" {
		removeFileTransferDirs([]string{tmpDir})
	}
	log.Printf("file-transfer receive failed %s network=%s sender=%s: %s (%s)", it.id, it.nid, it.peerNodeID, reason, errMsg)
	_, _ = snap.api.UpdateFileTransferStatus(it.nid, snap.token, it.id, protocol.FileTransferUpdateReq{Status: protocol.FileTransferFailed, Reason: reason})
}

// OpenFileTransferDir opens the saved folder of a transfer that this daemon
// received and completed locally. Callers cannot supply a path: only the
// directory recorded in the local manager entry for (nid, transferId) is used.
func (d *Daemon) OpenFileTransferDir(nid, id string) error {
	nid = strings.TrimSpace(nid)
	id = strings.TrimSpace(id)
	if nid == "" || id == "" {
		return errors.New("缺少网络或传输 ID")
	}
	it := d.fileTransfers.get(id)
	if it == nil || it.outgoing || it.nid != nid {
		return errors.New("只能打开本机已完成接收的文件目录")
	}
	d.fileTransfers.mu.Lock()
	status := it.status
	dir := strings.TrimSpace(it.saveDir)
	destPaths := append([]string(nil), it.destPaths...)
	d.fileTransfers.mu.Unlock()
	if status != protocol.FileTransferCompleted {
		return errors.New("该文件传输尚未接收完成")
	}
	if dir == "" && len(destPaths) > 0 {
		dir = filepath.Dir(destPaths[0])
	}
	if dir == "" {
		return errors.New("没有可打开的保存目录")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	if st, err := os.Stat(abs); err != nil {
		if os.IsNotExist(err) {
			return errors.New("保存目录不存在")
		}
		return err
	} else if !st.IsDir() {
		return errors.New("保存路径不是文件夹")
	}
	if !fileTransferCanOpenDir() {
		return errors.New("当前环境不支持直接打开文件夹，请复制路径")
	}
	if handled, err := d.openFileTransferDirViaDesktop(abs); handled {
		if err != nil {
			return fmt.Errorf("打开文件夹失败：%w", err)
		}
		return nil
	}
	if err := openFileTransferPath(abs); err != nil {
		return fmt.Errorf("打开文件夹失败：%w", err)
	}
	return nil
}

func (d *Daemon) DeclineFileTransfer(nid, id string) error {
	snap, err := d.networkAPISnapshotContext(nil, nid)
	if err != nil {
		return err
	}
	id = strings.TrimSpace(id)
	log.Printf("file-transfer decline %s network=%s", id, nid)
	err = snap.api.DeclineFileTransfer(nid, snap.token, id)
	d.fileTransfers.stop(id)
	return err
}

func (d *Daemon) CancelFileTransfer(nid, id string) error {
	snap, err := d.networkAPISnapshotContext(nil, nid)
	if err != nil {
		return err
	}
	id = strings.TrimSpace(id)
	log.Printf("file-transfer cancel %s network=%s", id, nid)
	err = snap.api.CancelFileTransfer(nid, snap.token, id)
	d.fileTransfers.stop(id)
	if it := d.fileTransfers.get(id); it != nil {
		d.fileTransfers.mu.Lock()
		if it.status == protocol.FileTransferAccepted || it.status == protocol.FileTransferPending || it.status == protocol.FileTransferTransferring {
			it.status = protocol.FileTransferCancelled
			it.errMsg = "已取消"
		}
		if it.terminalAt.IsZero() {
			it.terminalAt = time.Now()
		}
		dirs := append([]string(nil), it.stagedDirs...)
		it.stagedDirs = nil
		d.fileTransfers.mu.Unlock()
		removeFileTransferDirs(dirs)
	}
	return err
}

func (d *Daemon) resolvePeerIP(ctx context.Context, nid, nodeID string) (string, error) {
	peers, err := d.PeersContextFresh(ctx, nid, true)
	if err == nil {
		if peers.Self != nil && peers.Self.ID == nodeID && peers.Self.IP != "" {
			return peers.Self.IP, nil
		}
		for _, p := range peers.Peers {
			if p.ID == nodeID && p.IP != "" {
				return p.IP, nil
			}
		}
	}
	info, ierr := d.InfoContextFresh(ctx, nid, true)
	if ierr == nil {
		for _, n := range info.Nodes {
			if n.ID == nodeID && n.IP != "" {
				return n.IP, nil
			}
		}
	}
	if err != nil {
		return "", fmt.Errorf("无法解析接收设备地址：%w", err)
	}
	return "", errors.New("未找到接收设备的虚拟 IP")
}

// StartFileTransfer begins streaming the offered local files to the receiver's
// temporary WireGuard endpoint. The transfer runs in a goroutine; progress is
// exposed through ListFileTransfers/GetFileTransfer.
func (d *Daemon) StartFileTransfer(nid, id string) (protocol.FileTransfer, error) {
	id = strings.TrimSpace(id)
	snap, err := d.networkAPISnapshotContext(nil, nid)
	if err != nil {
		return protocol.FileTransfer{}, err
	}
	state, err := snap.api.GetFileTransfer(nid, snap.token, id)
	if err != nil {
		return protocol.FileTransfer{}, err
	}
	if state.Transfer == nil {
		return protocol.FileTransfer{}, errors.New("文件传输不存在")
	}
	tr := *state.Transfer
	if tr.NetworkID == "" {
		tr.NetworkID = nid
	}
	if snap.nodeID != "" && tr.SenderNodeID != snap.nodeID {
		return protocol.FileTransfer{}, errors.New("只有发送方可以发送该文件传输")
	}
	if tr.Status != protocol.FileTransferAccepted && tr.Status != protocol.FileTransferTransferring {
		return protocol.FileTransfer{}, fmt.Errorf("文件传输状态为 %s，无法发送", tr.Status)
	}
	if tr.ProtocolVersion < protocol.FileTransferProtocolResume {
		tr.ProtocolVersion = protocol.FileTransferProtocolLegacy
	}
	if tr.Port <= 0 || tr.Token == "" {
		return protocol.FileTransfer{}, errors.New("缺少接收端临时端点信息")
	}
	limits := d.fileTransferLimits()
	if tr.TotalBytes > limits.MaxTotalBytes {
		return protocol.FileTransfer{}, fmt.Errorf("本次传输总大小超过上限（%s）", formatFileTransferBytes(limits.MaxTotalBytes))
	}
	for _, f := range tr.Files {
		if f.Size > limits.MaxFileBytes {
			return protocol.FileTransfer{}, fmt.Errorf("文件 %s 超过单文件大小上限（%s）", f.Name, formatFileTransferBytes(limits.MaxFileBytes))
		}
	}
	it := d.fileTransfers.get(id)
	if it == nil {
		return protocol.FileTransfer{}, errors.New("本地发送记录已失效，请重新选择文件发送")
	}
	d.fileTransfers.mu.Lock()
	if len(it.localPaths) == 0 {
		d.fileTransfers.mu.Unlock()
		return protocol.FileTransfer{}, errors.New("本地发送记录已失效，请重新选择文件发送")
	}
	if it.status == protocol.FileTransferTransferring && it.cancel != nil {
		d.fileTransfers.mu.Unlock()
		d.fileTransfers.applyLocal(&tr)
		return tr, nil
	}
	if d.fileTransfers.activeCountLocked(true) >= fileTransferMaxActive {
		d.fileTransfers.mu.Unlock()
		return protocol.FileTransfer{}, fmt.Errorf("同时进行的文件传输过多（最多 %d 个）", fileTransferMaxActive)
	}
	ctx, cancel := context.WithCancel(d.ctx)
	it.cancel = cancel
	it.protocolVersion = tr.ProtocolVersion
	it.status = protocol.FileTransferTransferring
	it.bytesDone = 0
	it.currentFile = ""
	it.errMsg = ""
	it.terminalAt = time.Time{}
	it.lastActivity = time.Now()
	it.retrying = false
	it.retryCount = 0
	it.retryInMs = 0
	it.resumeOffset = 0
	it.resumedFrom = 0
	it.retryable = false
	paths := append([]string(nil), it.localPaths...)
	files := append([]protocol.FileTransferFile(nil), it.files...)
	if len(files) == 0 {
		files = append([]protocol.FileTransferFile(nil), tr.Files...)
	}
	d.fileTransfers.mu.Unlock()

	if _, err := snap.api.UpdateFileTransferStatus(nid, snap.token, id, protocol.FileTransferUpdateReq{Status: protocol.FileTransferTransferring}); err != nil {
		cancel()
		d.fileTransfers.mu.Lock()
		if it.status == protocol.FileTransferTransferring {
			it.status = tr.Status
		}
		it.cancel = nil
		it.terminalAt = time.Time{}
		d.fileTransfers.mu.Unlock()
		return protocol.FileTransfer{}, err
	}
	d.fileTransfers.applyLocal(&tr)
	tr.Status = protocol.FileTransferTransferring
	log.Printf("file-transfer send start %s network=%s receiver=%s files=%d bytes=%d protocol=%d", tr.ID, nid, tr.ReceiverNodeID, len(files), tr.TotalBytes, tr.ProtocolVersion)
	go d.runFileTransferSend(ctx, cancel, snap, tr, it, paths, files)
	return tr, nil
}

func (d *Daemon) runFileTransferSend(ctx context.Context, cancel context.CancelFunc, snap networkAPISnapshot, tr protocol.FileTransfer, it *fileTransferItem, paths []string, files []protocol.FileTransferFile) {
	if tr.ProtocolVersion >= protocol.FileTransferProtocolResume {
		d.runFileTransferSendV2(ctx, cancel, snap, tr, it, paths, files)
		return
	}
	d.runFileTransferSendV1(ctx, cancel, snap, tr, it, paths, files)
}

func (d *Daemon) runFileTransferSendV1(ctx context.Context, cancel context.CancelFunc, snap networkAPISnapshot, tr protocol.FileTransfer, it *fileTransferItem, paths []string, files []protocol.FileTransferFile) {
	defer cancel()
	cleanupStaged := func() {
		d.fileTransfers.mu.Lock()
		dirs := append([]string(nil), it.stagedDirs...)
		it.stagedDirs = nil
		d.fileTransfers.mu.Unlock()
		removeFileTransferDirs(dirs)
	}
	fail := func(reason string, err error) {
		if ctx.Err() != nil {
			return
		}
		msg := reason
		if err != nil {
			msg = err.Error()
		}
		serverReason := fileTransferSendFailureReason(reason, err)
		d.fileTransfers.mu.Lock()
		if isTerminalFileTransfer(it.status) {
			dirs := append([]string(nil), it.stagedDirs...)
			it.stagedDirs = nil
			d.fileTransfers.mu.Unlock()
			removeFileTransferDirs(dirs)
			return
		}
		it.status = protocol.FileTransferFailed
		it.errMsg = msg
		it.cancel = nil
		it.terminalAt = time.Now()
		dirs := append([]string(nil), it.stagedDirs...)
		it.stagedDirs = nil
		d.fileTransfers.mu.Unlock()
		removeFileTransferDirs(dirs)
		log.Printf("file-transfer send failed %s network=%s receiver=%s: %s (%v)", tr.ID, tr.NetworkID, tr.ReceiverNodeID, reason, err)
		_, _ = snap.api.UpdateFileTransferStatus(tr.NetworkID, snap.token, tr.ID, protocol.FileTransferUpdateReq{Status: protocol.FileTransferFailed, Reason: serverReason})
	}
	ip, err := d.resolvePeerIP(ctx, tr.NetworkID, tr.ReceiverNodeID)
	if err != nil {
		fail("无法到达接收设备", err)
		return
	}
	if len(paths) != len(files) {
		fail("本地文件列表不一致", errors.New("file count mismatch"))
		return
	}
	target := net.JoinHostPort(ip, fmt.Sprint(tr.Port))
	dialer := &net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}

	// Surface a receiver/server abort promptly even if the data connection is
	// stalled. Completed is intentionally not an abort status: the HTTP
	// response carries the final success result.
	go func() {
		ticker := time.NewTicker(fileTransferRemotePollInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				st, err := d.fileTransferRemoteStatus(snap, tr)
				if err != nil || st == nil || !fileTransferAbortStatus(st.Status) {
					continue
				}
				d.fileTransfers.mu.Lock()
				alreadyTerminal := isTerminalFileTransfer(it.status)
				var dirs []string
				if !alreadyTerminal {
					it.status = st.Status
					it.errMsg = st.Reason
					it.terminalAt = time.Now()
					it.cancel = nil
					it.retrying = false
					it.retryInMs = 0
					dirs = append([]string(nil), it.stagedDirs...)
					it.stagedDirs = nil
				}
				d.fileTransfers.mu.Unlock()
				if !alreadyTerminal {
					removeFileTransferDirs(dirs)
					log.Printf("file-transfer send aborted remotely %s network=%s receiver=%s status=%s reason=%s", tr.ID, tr.NetworkID, tr.ReceiverNodeID, st.Status, st.Reason)
				}
				cancel()
				return
			}
		}
	}()
	go d.fileTransferLeaseLoop(ctx, snap, it, tr)

	pr, pw := io.Pipe()
	streamErr := make(chan error, 1)
	go func() {
		err := func() error {
			for i, f := range files {
				d.fileTransfers.mu.Lock()
				it.currentFile = f.Name
				d.fileTransfers.mu.Unlock()
				src, err := os.Open(paths[i])
				if err != nil {
					return err
				}
				st, err := src.Stat()
				if err != nil {
					_ = src.Close()
					return err
				}
				if st.Size() != f.Size {
					_ = src.Close()
					return fmt.Errorf("文件 %s 大小已变化（期望 %d，实际 %d）", f.Name, f.Size, st.Size())
				}
				progress := &fileTransferProgressWriter{w: pw, m: d.fileTransfers, it: it}
				n, copyErr := io.CopyBuffer(progress, src, make([]byte, 128*1024))
				closeErr := src.Close()
				if copyErr != nil {
					return copyErr
				}
				if closeErr != nil {
					return closeErr
				}
				if n != f.Size {
					return fmt.Errorf("文件 %s 大小已变化", f.Name)
				}
			}
			return nil
		}()
		streamErr <- err
		_ = pw.CloseWithError(err)
	}()

	url := fmt.Sprintf("http://%s/upload?transfer=%s", target, tr.ID)
	log.Printf("file-transfer dial %s network=%s receiver=%s target=%s", tr.ID, tr.NetworkID, tr.ReceiverNodeID, target)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, pr)
	if err != nil {
		_ = pr.Close()
		fail("无法创建上传请求", err)
		return
	}
	req.Header.Set("X-File-Transfer-Token", tr.Token)
	req.Header.Set("Content-Type", "application/octet-stream")
	req.ContentLength = tr.TotalBytes
	transport := &http.Transport{
		Proxy:             nil,
		DisableKeepAlives: true,
		ForceAttemptHTTP2: false,
		DialContext: func(dialCtx context.Context, network, addr string) (net.Conn, error) {
			conn, err := dialer.DialContext(dialCtx, "tcp4", target)
			if err != nil {
				return nil, err
			}
			return newFileTransferIdleConn(conn, fileTransferIdleTimeout), nil
		},
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport}
	resp, err := client.Do(req)
	if err != nil {
		_ = pr.Close()
		<-streamErr
		if ctx.Err() != nil {
			return
		}
		fail("发送文件失败", err)
		return
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()
	serr := <-streamErr
	if resp.StatusCode != http.StatusOK {
		if ctx.Err() != nil {
			return
		}
		msg := strings.TrimSpace(string(body))
		fail("接收方拒绝了文件数据", fmt.Errorf("接收端返回 %d：%s", resp.StatusCode, msg))
		return
	}
	if serr != nil {
		if ctx.Err() != nil {
			return
		}
		fail("读取本地文件失败", serr)
		return
	}
	if ctx.Err() != nil {
		return
	}
	log.Printf("file-transfer send completed %s network=%s receiver=%s bytes=%d", tr.ID, tr.NetworkID, tr.ReceiverNodeID, tr.TotalBytes)
	d.fileTransfers.mu.Lock()
	it.status = protocol.FileTransferCompleted
	it.bytesDone = tr.TotalBytes
	it.currentFile = ""
	it.cancel = nil
	it.terminalAt = time.Now()
	it.errMsg = ""
	d.fileTransfers.mu.Unlock()
	cleanupStaged()
	_, _ = snap.api.UpdateFileTransferStatus(tr.NetworkID, snap.token, tr.ID, protocol.FileTransferUpdateReq{Status: protocol.FileTransferCompleted})
}

func fileTransferSendFailureReason(reason string, err error) string {
	if err == nil || reason != "发送文件失败" {
		return reason
	}
	msg := strings.ToLower(err.Error())
	switch {
	case isFileTransferTimeoutError(err):
		return reason + "（连接接收端超时，可能被目标防火墙拦截）"
	case strings.Contains(msg, "connection refused"):
		return reason + "（接收端端口未监听或连接被拒绝）"
	case strings.Contains(msg, "no route to host"), strings.Contains(msg, "network is unreachable"),
		strings.Contains(msg, "host is unreachable"), strings.Contains(msg, "unreachable"):
		return reason + "（目标网络不可达）"
	default:
		return reason
	}
}
