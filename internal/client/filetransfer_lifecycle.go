package client

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/S-shidi/snet/shared/protocol"
)

const (
	defaultFileTransferMaxFileBytes  int64 = 20 << 30
	defaultFileTransferMaxTotalBytes int64 = 50 << 30
	defaultFileTransferMinFreeBytes  int64 = 512 << 20

	fileTransferHandshakeTimeout   = 15 * time.Second
	fileTransferIdleTimeout        = 90 * time.Second
	fileTransferHeartbeatInterval  = 30 * time.Second
	fileTransferRemotePollInterval = 2 * time.Second
	fileTransferStagingTTL         = 2 * time.Hour
	fileTransferTerminalItemTTL    = 24 * time.Hour
	fileTransferMaxTerminalItems   = 200
	fileTransferMaintenancePeriod  = time.Minute
	fileTransferResiduePeriod      = 10 * time.Minute
	fileTransferMaxActive          = 8
	fileTransferMaxListenerConns   = 8
	fileTransferMaxHeaderBytes     = 16 << 10
)

var (
	// Automatic reconnect window and attempt cap for v2 transfers.
	fileTransferRetryWindow      = 10 * time.Minute
	fileTransferRetryMaxAttempts = 64
	// fileTransferListen is overridable in tests to inject connection faults.
	fileTransferListen = func(network, address string) (net.Listener, error) {
		return net.Listen(network, address)
	}
	// Backoff schedule for automatic reconnects after a transient failure.
	fileTransferRetryDelays = []time.Duration{
		1 * time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second,
		15 * time.Second, 30 * time.Second,
	}
)

type fileTransferLimits struct {
	MaxFileBytes  int64
	MaxTotalBytes int64
	MinFreeBytes  int64
}

type fileTransferStagedEntry struct {
	dir       string
	createdAt time.Time
}

func effectiveFileTransferLimit(value, fallback int64) int64 {
	if value > 0 {
		return value
	}
	return fallback
}

func (d *Daemon) fileTransferLimits() fileTransferLimits {
	d.mu.RLock()
	maxFile := d.cfg.FileTransferMaxFileBytes
	maxTotal := d.cfg.FileTransferMaxTotalBytes
	minFree := d.cfg.FileTransferMinFreeBytes
	d.mu.RUnlock()
	maxFile = effectiveFileTransferLimit(maxFile, defaultFileTransferMaxFileBytes)
	maxTotal = effectiveFileTransferLimit(maxTotal, defaultFileTransferMaxTotalBytes)
	minFree = effectiveFileTransferLimit(minFree, defaultFileTransferMinFreeBytes)
	return fileTransferLimits{MaxFileBytes: maxFile, MaxTotalBytes: maxTotal, MinFreeBytes: minFree}
}

func formatFileTransferBytes(n int64) string {
	if n < 0 {
		n = 0
	}
	const unit = int64(1024)
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div := unit
	exp := 0
	for n/div >= unit && exp < 4 {
		div *= unit
		exp++
	}
	units := []string{"KiB", "MiB", "GiB", "TiB", "PiB"}
	value := float64(n) / float64(div)
	if value >= 10 {
		return fmt.Sprintf("%.0f %s", value, units[exp])
	}
	return fmt.Sprintf("%.1f %s", value, units[exp])
}

func normalizeStagedPath(path string) string {
	p := strings.TrimSpace(path)
	if p == "" {
		return ""
	}
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	return filepath.Clean(p)
}

func removeFileTransferDirs(dirs []string) {
	for _, dir := range dirs {
		dir = strings.TrimSpace(dir)
		if dir == "" || dir == string(filepath.Separator) {
			continue
		}
		if err := os.RemoveAll(dir); err != nil {
			log.Printf("file-transfer cleanup remove %s: %v", filepath.Base(dir), err)
		}
	}
}

func (m *fileTransferManager) registerStaged(path, dir string) {
	key := normalizeStagedPath(path)
	if key == "" || dir == "" {
		return
	}
	m.mu.Lock()
	if m.staged == nil {
		m.staged = make(map[string]fileTransferStagedEntry)
	}
	m.staged[key] = fileTransferStagedEntry{dir: dir, createdAt: time.Now()}
	m.mu.Unlock()
}

func (m *fileTransferManager) takeStagedDirs(paths []string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var dirs []string
	for _, path := range paths {
		key := normalizeStagedPath(path)
		if key == "" {
			continue
		}
		entry, ok := m.staged[key]
		if !ok {
			continue
		}
		delete(m.staged, key)
		if entry.dir != "" {
			dirs = append(dirs, entry.dir)
		}
	}
	return dirs
}

func (m *fileTransferManager) activeProtectedPaths() map[string]bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[string]bool)
	for _, it := range m.items {
		if it == nil {
			continue
		}
		if it.tmpDir != "" {
			out[normalizeStagedPath(it.tmpDir)] = true
		}
		for _, dir := range it.stagedDirs {
			out[normalizeStagedPath(dir)] = true
		}
	}
	return out
}

func (m *fileTransferManager) activeCountLocked(outgoing bool) int {
	count := 0
	for _, it := range m.items {
		if it == nil || it.outgoing != outgoing || isTerminalFileTransfer(it.status) {
			continue
		}
		if it.status == protocol.FileTransferAccepted || it.status == protocol.FileTransferTransferring || it.status == protocol.FileTransferPending {
			count++
		}
	}
	return count
}

func (m *fileTransferManager) activeIncomingCountLocked() int {
	count := 0
	for _, it := range m.items {
		if it == nil || it.outgoing || isTerminalFileTransfer(it.status) {
			continue
		}
		if it.status == protocol.FileTransferAccepted || it.status == protocol.FileTransferTransferring {
			count++
		}
	}
	return count
}

func (d *Daemon) checkActiveFileTransferLimit(id string) error {
	d.fileTransfers.mu.Lock()
	defer d.fileTransfers.mu.Unlock()
	if cur := d.fileTransfers.items[id]; cur != nil && isTerminalFileTransfer(cur.status) {
		delete(d.fileTransfers.items, id)
	}
	if d.fileTransfers.activeIncomingCountLocked() >= fileTransferMaxActive {
		return fmt.Errorf("同时进行的文件传输过多（最多 %d 个）", fileTransferMaxActive)
	}
	return nil
}

func (d *Daemon) validateFileTransferReceive(tr protocol.FileTransfer, saveDir string) error {
	limits := d.fileTransferLimits()
	if tr.TotalBytes < 0 || tr.TotalBytes > limits.MaxTotalBytes {
		return fmt.Errorf("传输大小超过本地上限（%s）", formatFileTransferBytes(limits.MaxTotalBytes))
	}
	var total int64
	for _, f := range tr.Files {
		if f.Size < 0 || f.Size > limits.MaxFileBytes {
			return fmt.Errorf("文件 %s 超过单文件大小上限（%s）", f.Name, formatFileTransferBytes(limits.MaxFileBytes))
		}
		if f.Size > limits.MaxTotalBytes-total {
			return fmt.Errorf("传输大小超过本地上限（%s）", formatFileTransferBytes(limits.MaxTotalBytes))
		}
		total += f.Size
	}
	if total != tr.TotalBytes {
		return errors.New("文件列表总大小不一致")
	}
	return d.checkFileTransferDiskSpace(saveDir, tr.TotalBytes, limits.MinFreeBytes)
}

func (d *Daemon) checkFileTransferDiskSpace(dir string, need, reserve int64) error {
	if need < 0 || reserve < 0 || need > math.MaxInt64-reserve {
		return errors.New("传输大小超出磁盘可用空间计算范围")
	}
	free, err := freeDiskBytes(dir)
	if err != nil {
		if handled, hfree, herr := d.fileTransferFreeBytesViaDesktop(dir); handled {
			free, err = hfree, herr
		}
	}
	if err != nil {
		return fmt.Errorf("无法检查保存目录剩余空间：%w", err)
	}
	required := need + reserve
	if free < required {
		return fmt.Errorf("保存目录磁盘空间不足：剩余 %s，需要 %s（含预留 %s）",
			formatFileTransferBytes(free), formatFileTransferBytes(required), formatFileTransferBytes(reserve))
	}
	return nil
}

func fileTransferAbortStatus(status string) bool {
	switch status {
	case protocol.FileTransferCancelled, protocol.FileTransferDeclined, protocol.FileTransferExpired, protocol.FileTransferFailed:
		return true
	}
	return false
}

// sweepFileTransfers prunes expired grants, old terminal items and abandoned
// staged directories. It returns staged directories that were released and
// can be removed outside the manager lock.
func (m *fileTransferManager) sweepFileTransfers(now time.Time) (dirs []string, removedItems, removedStaged int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for key, grant := range m.grants {
		if grant == nil || !now.Before(grant.expiresAt) {
			delete(m.grants, key)
		}
	}
	referenced := make(map[string]bool)
	for _, it := range m.items {
		if it == nil {
			continue
		}
		for _, dir := range it.stagedDirs {
			referenced[normalizeStagedPath(dir)] = true
		}
	}
	for key, entry := range m.staged {
		if !now.Before(entry.createdAt.Add(fileTransferStagingTTL)) && !referenced[normalizeStagedPath(entry.dir)] {
			delete(m.staged, key)
			if entry.dir != "" {
				dirs = append(dirs, entry.dir)
			}
			removedStaged++
		}
	}
	var terminals []*fileTransferItem
	stalePending := make(map[string]bool)
	for id, it := range m.items {
		if it == nil {
			continue
		}
		if isTerminalFileTransfer(it.status) {
			if it.terminalAt.IsZero() {
				it.terminalAt = now
			}
			terminals = append(terminals, it)
			continue
		}
		// A pending offer older than the server's offer expiry cannot still be
		// accepted; clean local state even if the UI never polled the server.
		if it.status == protocol.FileTransferPending {
			last := it.lastActivity
			if last.IsZero() {
				last = it.createdAt
			}
			if !last.IsZero() && now.Sub(last) > 10*time.Minute {
				stalePending[id] = true
			}
		}
	}
	sort.Slice(terminals, func(i, j int) bool {
		if !terminals[i].terminalAt.Equal(terminals[j].terminalAt) {
			return terminals[i].terminalAt.Before(terminals[j].terminalAt)
		}
		return terminals[i].id < terminals[j].id
	})
	removeID := make(map[string]bool)
	excess := len(terminals) - fileTransferMaxTerminalItems
	for i, it := range terminals {
		expired := !now.Before(it.terminalAt.Add(fileTransferTerminalItemTTL))
		if expired || i < excess {
			removeID[it.id] = true
		}
	}
	for id := range stalePending {
		removeID[id] = true
	}
	for id := range removeID {
		it := m.items[id]
		if it == nil {
			continue
		}
		for _, dir := range it.stagedDirs {
			if dir != "" {
				dirs = append(dirs, dir)
			}
		}
		if it.tmpDir != "" {
			dirs = append(dirs, it.tmpDir)
		}
		delete(m.items, id)
		removedItems++
	}
	return dirs, removedItems, removedStaged
}

func fileTransferPathProtected(path string, protected map[string]bool) bool {
	if len(protected) == 0 {
		return false
	}
	clean := normalizeStagedPath(path)
	if protected[clean] {
		return true
	}
	for p := range protected {
		if p == "" {
			continue
		}
		if strings.HasPrefix(clean, p+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

func (d *Daemon) cleanupFileTransferResidue(now time.Time) int {
	protected := d.fileTransfers.activeProtectedPaths()
	cutoff := now.Add(-fileTransferStagingTTL)
	removed := 0
	cleanup := func(root string, prefixes ...string) {
		entries, err := os.ReadDir(root)
		if err != nil {
			return
		}
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			name := entry.Name()
			matched := false
			for _, prefix := range prefixes {
				if strings.HasPrefix(name, prefix) {
					matched = true
					break
				}
			}
			if !matched {
				continue
			}
			full := filepath.Join(root, name)
			if fileTransferPathProtected(full, protected) {
				continue
			}
			info, err := entry.Info()
			if err != nil || !info.ModTime().Before(cutoff) {
				continue
			}
			if err := os.RemoveAll(full); err == nil {
				removed++
			}
		}
	}
	cleanup(d.fileTransferStagingRoot(), "stage-", "recv-")
	cleanup(d.fileTransferBaseDir(), ".snet-ft-")
	if removed > 0 {
		log.Printf("file-transfer cleanup: removed %d stale temp directories", removed)
	}
	return removed
}

func (d *Daemon) fileTransferMaintenanceLoop() {
	now := time.Now()
	_, _, _ = d.fileTransfers.sweepFileTransfers(now)
	d.cleanupFileTransferResidue(now)
	lastResidue := now
	ticker := time.NewTicker(fileTransferMaintenancePeriod)
	defer ticker.Stop()
	for {
		select {
		case <-d.ctx.Done():
			return
		case now := <-ticker.C:
			dirs, items, staged := d.fileTransfers.sweepFileTransfers(now)
			if len(dirs) > 0 {
				removeFileTransferDirs(dirs)
			}
			if items > 0 || staged > 0 {
				log.Printf("file-transfer sweep: pruned %d terminal transfer(s), %d abandoned staged file(s)", items, staged)
			}
			if now.Sub(lastResidue) >= fileTransferResiduePeriod {
				d.cleanupFileTransferResidue(now)
				lastResidue = now
			}
		}
	}
}

func (d *Daemon) fileTransferLeaseLoop(ctx context.Context, snap networkAPISnapshot, it *fileTransferItem, tr protocol.FileTransfer) {
	ticker := time.NewTicker(fileTransferHeartbeatInterval)
	defer ticker.Stop()
	failLogged := false
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			d.fileTransfers.mu.Lock()
			status := it.status
			if status == protocol.FileTransferTransferring {
				it.lastActivity = time.Now()
			}
			d.fileTransfers.mu.Unlock()
			if status != protocol.FileTransferTransferring {
				return
			}
			if _, err := snap.api.UpdateFileTransferStatus(tr.NetworkID, snap.token, tr.ID, protocol.FileTransferUpdateReq{Status: protocol.FileTransferTransferring}); err != nil {
				if !failLogged {
					log.Printf("file-transfer lease refresh %s network=%s: %v", tr.ID, tr.NetworkID, err)
					failLogged = true
				}
				continue
			}
			failLogged = false
		}
	}
}

// fileTransferIdleConn applies a per-operation idle deadline so a stalled
// transfer fails after fileTransferIdleTimeout without imposing a hard cap on
// total transfer duration.
type fileTransferIdleConn struct {
	net.Conn
	mu      sync.RWMutex
	timeout time.Duration
}

func newFileTransferIdleConn(conn net.Conn, timeout time.Duration) *fileTransferIdleConn {
	return &fileTransferIdleConn{Conn: conn, timeout: timeout}
}

func (c *fileTransferIdleConn) SetIdleTimeout(timeout time.Duration) {
	c.mu.Lock()
	c.timeout = timeout
	c.mu.Unlock()
}

func (c *fileTransferIdleConn) idleTimeout() time.Duration {
	c.mu.RLock()
	timeout := c.timeout
	c.mu.RUnlock()
	return timeout
}

func (c *fileTransferIdleConn) Read(p []byte) (int, error) {
	if timeout := c.idleTimeout(); timeout > 0 {
		_ = c.Conn.SetReadDeadline(time.Now().Add(timeout))
	}
	return c.Conn.Read(p)
}

func (c *fileTransferIdleConn) Write(p []byte) (int, error) {
	if timeout := c.idleTimeout(); timeout > 0 {
		_ = c.Conn.SetWriteDeadline(time.Now().Add(timeout))
	}
	return c.Conn.Write(p)
}

var errFileTransferHeaderTooLarge = errors.New("file transfer request headers too large")

type fileTransferHeaderLimitConn struct {
	net.Conn
	mu        sync.Mutex
	remaining int64
	limited   bool
}

func (c *fileTransferHeaderLimitConn) Read(p []byte) (int, error) {
	c.mu.Lock()
	limited := c.limited
	remaining := c.remaining
	c.mu.Unlock()
	if !limited {
		return c.Conn.Read(p)
	}
	if remaining <= 0 {
		return 0, errFileTransferHeaderTooLarge
	}
	if int64(len(p)) > remaining {
		p = p[:remaining]
	}
	n, err := c.Conn.Read(p)
	c.mu.Lock()
	c.remaining -= int64(n)
	c.mu.Unlock()
	return n, err
}

func (c *fileTransferHeaderLimitConn) disableLimit() {
	c.mu.Lock()
	c.limited = false
	c.mu.Unlock()
}

func isFileTransferTimeoutError(err error) bool {
	if err == nil {
		return false
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return true
	}
	var se *os.SyscallError
	if errors.As(err, &se) && errors.Is(se.Err, syscall.ETIMEDOUT) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "i/o timeout") || strings.Contains(msg, "deadline exceeded") || strings.Contains(msg, "request canceled")
}

func fileTransferCopyFailureReason(err error) string {
	if isFileTransferTimeoutError(err) {
		return "传输空闲超时"
	}
	if errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) {
		return "传输连接中断"
	}
	return "接收文件失败"
}

func (d *Daemon) newFileTransferRequestReader(conn *fileTransferIdleConn) (*http.Request, *fileTransferHeaderLimitConn, error) {
	hc := &fileTransferHeaderLimitConn{Conn: conn, remaining: fileTransferMaxHeaderBytes, limited: true}
	req, err := http.ReadRequest(bufio.NewReaderSize(hc, 4096))
	if err != nil {
		return nil, hc, err
	}
	hc.disableLimit()
	return req, hc, nil
}

// remoteAbortWatcher mirrors runFileTransferSend's server status monitor and
// is safe to reuse where a caller wants to cancel a local context when the
// peer aborts the transfer.
func (d *Daemon) fileTransferRemoteStatus(snap networkAPISnapshot, tr protocol.FileTransfer) (*protocol.FileTransfer, error) {
	st, err := snap.api.GetFileTransfer(tr.NetworkID, snap.token, tr.ID)
	if err != nil {
		return nil, err
	}
	return st.Transfer, nil
}

// reconcileFileTransfersOnStartup cleans up metadata left in accepted or
// transferring state by a previous daemon process. File contents live only in
// memory/local paths, so after a restart those transfers cannot resume and
// must not keep the peer waiting.
func (d *Daemon) reconcileFileTransfersOnStartup(active []string) {
	for _, nid := range active {
		d.reconcileStaleFileTransfers(nid)
	}
}

func (d *Daemon) reconcileStaleFileTransfers(nid string) {
	snap, err := d.networkAPISnapshotContext(nil, nid)
	if err != nil {
		return
	}
	resp, err := snap.api.ListFileTransfers(nid, snap.token)
	if err != nil {
		return
	}
	for _, tr := range resp.Outgoing {
		if d.fileTransfers.get(tr.ID) != nil {
			continue
		}
		switch tr.Status {
		case protocol.FileTransferPending:
			if err := snap.api.CancelFileTransfer(nid, snap.token, tr.ID); err == nil {
				log.Printf("file-transfer startup reconcile %s network=%s: cancelled stale pending send", tr.ID, nid)
			}
		case protocol.FileTransferAccepted, protocol.FileTransferTransferring:
			if _, err := snap.api.UpdateFileTransferStatus(nid, snap.token, tr.ID, protocol.FileTransferUpdateReq{
				Status: protocol.FileTransferFailed, Reason: "客户端重启，发送端已中断",
			}); err == nil {
				log.Printf("file-transfer startup reconcile %s network=%s: failed stale outgoing transfer (%s)", tr.ID, nid, tr.Status)
			}
		}
	}
	for _, tr := range resp.Incoming {
		if d.fileTransfers.get(tr.ID) != nil {
			continue
		}
		switch tr.Status {
		case protocol.FileTransferAccepted, protocol.FileTransferTransferring:
			if _, err := snap.api.UpdateFileTransferStatus(nid, snap.token, tr.ID, protocol.FileTransferUpdateReq{
				Status: protocol.FileTransferFailed, Reason: "客户端重启，接收端已中断",
			}); err == nil {
				log.Printf("file-transfer startup reconcile %s network=%s: failed stale incoming transfer (%s)", tr.ID, nid, tr.Status)
			}
		}
	}
}
