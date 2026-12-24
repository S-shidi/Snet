package client

import (
	"bufio"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/S-shidi/snet/shared/protocol"
)

func TestFileTransferSizeLimitsAndStageCleanup(t *testing.T) {
	d, _ := newTestDaemon(t)
	d.cfg.FileTransferMaxFileBytes = 10
	d.cfg.FileTransferMaxTotalBytes = 15
	d.cfg.FileTransferMinFreeBytes = 1

	dir := t.TempDir()
	small := filepath.Join(dir, "small.bin")
	large := filepath.Join(dir, "large.bin")
	if err := os.WriteFile(small, make([]byte, 8), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(large, make([]byte, 11), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.buildFileTransferFiles([]string{large}); err == nil || !strings.Contains(err.Error(), "单文件") {
		t.Fatalf("large file error = %v", err)
	}
	if _, _, err := d.buildFileTransferFiles([]string{small, small}); err == nil || !strings.Contains(err.Error(), "总大小") {
		t.Fatalf("total size error = %v", err)
	}

	stagePath, n, err := d.StageFileTransferFile(strings.NewReader("12345678"), "ok.bin")
	if err != nil || n != 8 {
		t.Fatalf("stage ok: n=%d err=%v", n, err)
	}
	dirs := d.fileTransfers.takeStagedDirs([]string{stagePath})
	if len(dirs) != 1 {
		t.Fatalf("staged dirs = %v", dirs)
	}
	removeFileTransferDirs(dirs)
	if _, err := os.Stat(stagePath); !os.IsNotExist(err) {
		t.Fatalf("staged path still exists: %v", err)
	}
	if _, _, err := d.StageFileTransferFile(strings.NewReader("12345678901"), "big.bin"); err == nil || !strings.Contains(err.Error(), "单文件") {
		t.Fatalf("oversized stage error = %v", err)
	}
	if entries, err := os.ReadDir(d.fileTransferStagingRoot()); err == nil && len(entries) != 0 {
		t.Fatalf("oversized stage left residue: %v", entries)
	}

	tr := protocol.FileTransfer{
		Files:      []protocol.FileTransferFile{{Name: "a.bin", Size: 8}},
		TotalBytes: 8,
	}
	if err := d.validateFileTransferReceive(tr, dir); err != nil {
		t.Fatalf("valid receive rejected: %v", err)
	}
	tr.TotalBytes = 17
	if err := d.validateFileTransferReceive(tr, dir); err == nil {
		t.Fatal("oversized receive accepted")
	}
	d.cfg.FileTransferMaxFileBytes = 1024
	d.cfg.FileTransferMaxTotalBytes = 1024
	d.cfg.FileTransferMinFreeBytes = math.MaxInt64 - 1024
	tr = protocol.FileTransfer{
		Files:      []protocol.FileTransferFile{{Name: "a.bin", Size: 8}},
		TotalBytes: 8,
	}
	if err := d.validateFileTransferReceive(tr, dir); err == nil || !strings.Contains(err.Error(), "磁盘空间不足") {
		t.Fatalf("disk reserve error = %v", err)
	}
}

func TestFileTransferSweepAndResidueCleanup(t *testing.T) {
	d, cfgPath := newTestDaemon(t)
	_ = cfgPath
	now := time.Now()
	stageRoot := d.fileTransferStagingRoot()
	baseDir := d.fileTransferBaseDir()
	if err := os.MkdirAll(stageRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(baseDir, 0o755); err != nil {
		t.Fatal(err)
	}
	mkOld := func(path string) string {
		t.Helper()
		if err := os.MkdirAll(path, 0o700); err != nil {
			t.Fatal(err)
		}
		old := now.Add(-4 * time.Hour)
		if err := os.Chtimes(path, old, old); err != nil {
			t.Fatal(err)
		}
		return path
	}
	stageOld := mkOld(filepath.Join(stageRoot, "stage-old"))
	recvActive := mkOld(filepath.Join(stageRoot, "recv-active"))
	recvOld := mkOld(filepath.Join(stageRoot, "recv-old"))
	baseOld := mkOld(filepath.Join(baseDir, ".snet-ft-old"))

	m := d.fileTransfers
	active := m.ensure("active", "nid", false)
	oldTerminal := m.ensure("old", "nid", true)
	m.mu.Lock()
	active.status = protocol.FileTransferTransferring
	active.tmpDir = recvActive
	oldTerminal.status = protocol.FileTransferCompleted
	oldTerminal.terminalAt = now.Add(-48 * time.Hour)
	oldTerminal.createdAt = now.Add(-49 * time.Hour)
	oldStaged := filepath.Join(stageRoot, "stage-item-old")
	oldTerminal.stagedDirs = []string{oldStaged}
	abandoned := filepath.Join(stageRoot, "stage-abandoned")
	m.staged["/tmp/staged-path"] = fileTransferStagedEntry{dir: abandoned, createdAt: now.Add(-3 * time.Hour)}
	m.touchGrantLocked("nid", "peer", "session", now.Add(-3*time.Minute))
	m.mu.Unlock()
	if err := os.MkdirAll(oldStaged, 0o700); err != nil {
		t.Fatal(err)
	}

	dirs, removedItems, removedStaged := m.sweepFileTransfers(now)
	removeFileTransferDirs(dirs)
	if removedItems != 1 || removedStaged != 1 {
		t.Fatalf("sweep removedItems=%d removedStaged=%d dirs=%v", removedItems, removedStaged, dirs)
	}
	if m.get("old") != nil || m.get("active") == nil {
		t.Fatalf("sweep items wrong: old=%v active=%v", m.get("old"), m.get("active"))
	}
	m.mu.Lock()
	_, grantExists := m.grants[fileTransferGrantKey("nid", "peer", "session")]
	m.mu.Unlock()
	if grantExists {
		t.Fatal("expired grant survived sweep")
	}
	if _, err := os.Stat(oldStaged); !os.IsNotExist(err) {
		t.Fatalf("terminal staged dir survived sweep: %v", err)
	}
	if _, err := os.Stat(abandoned); !os.IsNotExist(err) {
		t.Fatalf("abandoned staged dir survived sweep: %v", err)
	}

	d.cleanupFileTransferResidue(now)
	for _, p := range []string{stageOld, recvOld, baseOld} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("stale residue %s survived cleanup: %v", p, err)
		}
	}
	if _, err := os.Stat(recvActive); err != nil {
		t.Fatalf("active temp dir was removed: %v", err)
	}
}

func TestFileTransferIdleAndHeaderLimits(t *testing.T) {
	c1, c2 := net.Pipe()
	defer c1.Close()
	defer c2.Close()
	idle := newFileTransferIdleConn(c1, 60*time.Millisecond)
	start := time.Now()
	buf := make([]byte, 1)
	if _, err := idle.Read(buf); err == nil {
		t.Fatal("expected idle timeout error")
	} else if !isFileTransferTimeoutError(err) || fileTransferCopyFailureReason(err) != "传输空闲超时" {
		t.Fatalf("idle error = %v reason=%q", err, fileTransferCopyFailureReason(err))
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("idle timeout took too long: %s", time.Since(start))
	}

	h1, h2 := net.Pipe()
	defer h1.Close()
	defer h2.Close()
	go func() {
		_, _ = io.WriteString(h2, strings.Repeat("A", fileTransferMaxHeaderBytes+1024))
		_ = h2.Close()
	}()
	hc := &fileTransferHeaderLimitConn{Conn: h1, remaining: fileTransferMaxHeaderBytes, limited: true}
	_, err := http.ReadRequest(bufio.NewReaderSize(hc, 4096))
	if err == nil {
		t.Fatal("oversized request headers accepted")
	}
}

func TestFileTransferRemoteCancelClosesActiveReceive(t *testing.T) {
	fake := &fakeFileTransferServer{}
	srv := httptest.NewServer(fake.handler(map[string]string{"stok": "send", "rtok": "recv"}))
	defer srv.Close()
	sender, recv, recvDir := newFileTransferTestDaemons(t, fake, srv.URL)
	src := filepath.Join(t.TempDir(), "big.bin")
	payload := strings.Repeat("x", 256*1024)
	if err := os.WriteFile(src, []byte(payload), 0o600); err != nil {
		t.Fatal(err)
	}
	offer, err := sender.OfferFileTransfer("nid", "recv", []string{src})
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := recv.AcceptFileTransfer("nid", offer.ID)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.DialTimeout("tcp4", fmt.Sprintf("127.0.0.1:%d", accepted.Port), 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	header := fmt.Sprintf("POST /upload?transfer=%s HTTP/1.1\r\nHost: 127.0.0.1\r\nX-File-Transfer-Token: %s\r\nContent-Length: %d\r\n\r\n", offer.ID, accepted.Token, len(payload))
	if _, err := io.WriteString(conn, header); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(conn, payload[:4096]); err != nil {
		t.Fatal(err)
	}
	// Wait until the receiver entered the transfer state.
	deadline := time.Now().Add(3 * time.Second)
	for {
		if it := recv.fileTransfers.get(offer.ID); it != nil {
			recv.fileTransfers.mu.Lock()
			st := it.status
			recv.fileTransfers.mu.Unlock()
			if st == protocol.FileTransferTransferring {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("receiver did not enter transferring state")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := sender.CancelFileTransfer("nid", offer.ID); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	tmp := make([]byte, 1)
	if _, err := conn.Read(tmp); err == nil {
		t.Fatal("active receiver connection stayed open after remote cancel")
	}
	deadline = time.Now().Add(5 * time.Second)
	for {
		it := recv.fileTransfers.get(offer.ID)
		recv.fileTransfers.mu.Lock()
		st := ""
		if it != nil {
			st = it.status
		}
		recv.fileTransfers.mu.Unlock()
		if st == protocol.FileTransferCancelled {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("receiver status = %q, want cancelled", st)
		}
		time.Sleep(50 * time.Millisecond)
	}
	deadline = time.Now().Add(3 * time.Second)
	for {
		entries, err := os.ReadDir(recvDir)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("cancelled receive left files: %v", entries)
		}
		time.Sleep(30 * time.Millisecond)
	}
}

func TestFileTransferStartupReconcileStale(t *testing.T) {
	fake := &fakeMultiFileTransferServer{transfers: make(map[string]*protocol.FileTransfer)}
	fake.transfers["ft_stale_accepted"] = &protocol.FileTransfer{
		ID: "ft_stale_accepted", NetworkID: "nid", SenderNodeID: "send", ReceiverNodeID: "recv",
		Status: protocol.FileTransferAccepted, CreatedAt: 1, UpdatedAt: 1,
	}
	fake.transfers["ft_stale_pending"] = &protocol.FileTransfer{
		ID: "ft_stale_pending", NetworkID: "nid", SenderNodeID: "send", ReceiverNodeID: "recv",
		Status: protocol.FileTransferPending, CreatedAt: 2, UpdatedAt: 2,
	}
	fake.order = []string{"ft_stale_accepted", "ft_stale_pending"}
	srv := httptest.NewServer(fake.handler(map[string]string{"stok": "send", "rtok": "recv"}))
	defer srv.Close()
	sender, _ := newTestDaemon(t)
	if sender.cfg.Networks == nil {
		sender.cfg.Networks = make(map[string]*NetworkCfg)
	}
	sender.cfg.Networks["nid"] = &NetworkCfg{NodeID: "send", Token: "stok", IP: "127.0.0.1", SnetServURL: srv.URL}
	sender.reconcileStaleFileTransfers("nid")
	fake.mu.Lock()
	accepted := fake.transfers["ft_stale_accepted"].Status
	pending := fake.transfers["ft_stale_pending"].Status
	fake.mu.Unlock()
	if accepted != protocol.FileTransferFailed {
		t.Fatalf("stale accepted status = %q, want failed", accepted)
	}
	if pending != protocol.FileTransferCancelled {
		t.Fatalf("stale pending status = %q, want cancelled", pending)
	}
}
