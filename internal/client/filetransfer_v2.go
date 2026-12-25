package client

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/S-shidi/snet/shared/protocol"
)

var errFileTransferV2Terminal = errors.New("file transfer is already terminal")

type fileTransferV2FileState struct {
	Index    int   `json:"index"`
	Size     int64 `json:"size"`
	Received int64 `json:"received"`
	Complete bool  `json:"complete"`
}

type fileTransferV2State struct {
	TransferID string                    `json:"transferId"`
	Status     string                    `json:"status"`
	Files      []fileTransferV2FileState `json:"files"`
	TotalBytes int64                     `json:"totalBytes"`
	BytesDone  int64                     `json:"bytesDone"`
}

func fileTransferV2PartPath(tmpDir string, index int) string {
	return filepath.Join(tmpDir, fmt.Sprintf("%d.part", index))
}

func fileTransferRequestToken(req *http.Request) string {
	if token := strings.TrimSpace(req.Header.Get("X-File-Transfer-Token")); token != "" {
		return token
	}
	auth := strings.TrimSpace(req.Header.Get("Authorization"))
	if strings.HasPrefix(strings.ToLower(auth), "bearer ") {
		return strings.TrimSpace(auth[len("bearer "):])
	}
	return ""
}

func fileTransferTokenMatches(got, want string) bool {
	if got == "" || want == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}

func writeFileTransferResponse(conn net.Conn, status int, contentType string, body []byte) {
	if contentType == "" {
		contentType = "text/plain; charset=utf-8"
	}
	_, _ = fmt.Fprintf(conn, "HTTP/1.1 %d %s\r\nContent-Type: %s\r\nContent-Length: %d\r\nConnection: close\r\n\r\n",
		status, http.StatusText(status), contentType, len(body))
	_, _ = conn.Write(body)
}

func writeFileTransferJSON(conn net.Conn, status int, v any) {
	body, err := json.Marshal(v)
	if err != nil {
		writeFileTransferHTTP(conn, http.StatusInternalServerError, "encode failed")
		return
	}
	writeFileTransferResponse(conn, status, "application/json", body)
}

// fileTransferV2ReceivedLocked reads the part sizes for the given files. The
// caller normally holds it.uploadMu so concurrent truncation is serialized.
func fileTransferV2Received(tmpDir string, files []protocol.FileTransferFile) ([]int64, int64, error) {
	offsets := make([]int64, len(files))
	if tmpDir == "" {
		return offsets, 0, nil
	}
	var total int64
	for i, f := range files {
		st, err := os.Stat(fileTransferV2PartPath(tmpDir, i))
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, 0, err
		}
		if !st.Mode().IsRegular() {
			return nil, 0, fmt.Errorf("临时文件 %d 不是普通文件", i)
		}
		n := st.Size()
		if n < 0 {
			n = 0
		}
		if n > f.Size {
			n = f.Size
		}
		offsets[i] = n
		total += n
	}
	return offsets, total, nil
}

func (d *Daemon) fileTransferV2Attach(it *fileTransferItem, conn net.Conn) func() {
	d.fileTransfers.mu.Lock()
	old := it.conn
	it.conn = conn
	d.fileTransfers.mu.Unlock()
	if old != nil && old != conn {
		_ = old.Close()
	}
	it.uploadMu.Lock()
	return func() {
		it.uploadMu.Unlock()
		d.fileTransfers.mu.Lock()
		if it.conn == conn {
			it.conn = nil
		}
		d.fileTransfers.mu.Unlock()
	}
}

// handleFileTransferConnV2 serves authenticated resumable state/upload
// requests. Connection drops never fail the transfer; only permanent errors,
// cancellation/expiry or the retry window do.
func (d *Daemon) handleFileTransferConnV2(ctx context.Context, snap networkAPISnapshot, it *fileTransferItem, conn net.Conn, token string, offer protocol.FileTransfer) (keepListening bool) {
	defer func() { _ = conn.Close() }()
	idle := newFileTransferIdleConn(conn, 0)
	_ = conn.SetDeadline(time.Now().Add(fileTransferHandshakeTimeout))
	req, _, err := d.newFileTransferRequestReader(idle)
	if err != nil {
		log.Printf("file-transfer v2 handshake failed %s network=%s: %v", it.id, it.nid, err)
		return true
	}
	idle.SetIdleTimeout(fileTransferIdleTimeout)
	if req.URL.Query().Get("transfer") != it.id {
		writeFileTransferHTTP(idle, http.StatusBadRequest, "transfer mismatch")
		return true
	}
	if !fileTransferTokenMatches(fileTransferRequestToken(req), token) {
		writeFileTransferHTTP(idle, http.StatusUnauthorized, "invalid token")
		return true
	}
	if req.Method == http.MethodGet && req.URL.Path == "/state" {
		return d.handleFileTransferV2State(ctx, snap, it, idle, offer)
	}
	if req.Method == http.MethodPost && req.URL.Path == "/upload" {
		return d.handleFileTransferV2Upload(ctx, snap, it, idle, req, offer)
	}
	writeFileTransferHTTP(idle, http.StatusNotFound, "not found")
	return true
}

func (d *Daemon) handleFileTransferV2State(ctx context.Context, snap networkAPISnapshot, it *fileTransferItem, conn net.Conn, offer protocol.FileTransfer) bool {
	release := d.fileTransferV2Attach(it, conn)
	defer release()
	if ctx.Err() != nil {
		return false
	}
	d.fileTransfers.mu.Lock()
	if isTerminalFileTransfer(it.status) {
		d.fileTransfers.mu.Unlock()
		return false
	}
	tmpDir := it.tmpDir
	now := time.Now()
	it.lastActivity = now
	it.lastDataAt = now
	status := it.status
	d.fileTransfers.mu.Unlock()

	offsets, total, err := fileTransferV2Received(tmpDir, offer.Files)
	if err != nil {
		d.failFileTransfer(snap, it, "无法读取临时文件状态", err.Error())
		writeFileTransferHTTP(conn, http.StatusInternalServerError, "state unavailable")
		return false
	}
	d.fileTransfers.mu.Lock()
	if !isTerminalFileTransfer(it.status) {
		it.bytesDone = total
	}
	d.fileTransfers.mu.Unlock()
	state := fileTransferV2State{
		TransferID: it.id,
		Status:     status,
		Files:      make([]fileTransferV2FileState, len(offer.Files)),
		TotalBytes: offer.TotalBytes,
		BytesDone:  total,
	}
	for i, f := range offer.Files {
		state.Files[i] = fileTransferV2FileState{
			Index:    i,
			Size:     f.Size,
			Received: offsets[i],
			Complete: offsets[i] == f.Size,
		}
	}
	writeFileTransferJSON(conn, http.StatusOK, state)
	return true
}

func (d *Daemon) ensureFileTransferV2Receiving(snap networkAPISnapshot, it *fileTransferItem, offer protocol.FileTransfer) (tmpDir string, useDesktop bool, failReason string, statusCode int, err error) {
	d.fileTransfers.mu.Lock()
	if isTerminalFileTransfer(it.status) {
		d.fileTransfers.mu.Unlock()
		return "", false, "", 0, errFileTransferV2Terminal
	}
	if it.recvPrepared && it.tmpDir != "" {
		tmpDir = it.tmpDir
		useDesktop = it.useDesktop
		d.fileTransfers.mu.Unlock()
		return tmpDir, useDesktop, "", 0, nil
	}
	saveDir := strings.TrimSpace(it.saveDir)
	d.fileTransfers.mu.Unlock()
	if saveDir == "" {
		saveDir = d.fileTransferBaseDir()
	}
	useDesktop = false
	if derr := d.prepareDirectFileTransferSaveDir(saveDir); derr != nil {
		if herr := d.prepareFileTransferDirViaDesktop(saveDir); herr == nil {
			useDesktop = true
		} else {
			return "", false, "无法创建保存目录", http.StatusInternalServerError, derr
		}
	}
	if verr := d.validateFileTransferReceive(offer, saveDir); verr != nil {
		code := http.StatusBadRequest
		if strings.Contains(verr.Error(), "磁盘空间") || strings.Contains(verr.Error(), "剩余空间") || strings.Contains(verr.Error(), "空间") {
			code = http.StatusInsufficientStorage
		}
		return "", false, "接收空间不足或超过大小上限", code, verr
	}
	if useDesktop {
		root := d.fileTransferStagingRoot()
		if merr := os.MkdirAll(root, 0o700); merr != nil {
			return "", false, "无法创建临时文件", http.StatusInternalServerError, merr
		}
		tmpDir, err = os.MkdirTemp(root, "recv-")
	} else {
		tmpDir, err = os.MkdirTemp(saveDir, ".snet-ft-")
	}
	if err != nil {
		return "", false, "无法创建临时文件", http.StatusInternalServerError, err
	}
	for i := range offer.Files {
		part, perr := os.OpenFile(fileTransferV2PartPath(tmpDir, i), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if perr != nil {
			_ = os.RemoveAll(tmpDir)
			return "", false, "无法创建临时文件", http.StatusInternalServerError, perr
		}
		_ = part.Close()
	}
	now := time.Now()
	d.fileTransfers.mu.Lock()
	if isTerminalFileTransfer(it.status) {
		d.fileTransfers.mu.Unlock()
		_ = os.RemoveAll(tmpDir)
		return "", false, "", 0, errFileTransferV2Terminal
	}
	it.tmpDir = tmpDir
	it.recvPrepared = true
	it.useDesktop = useDesktop
	it.saveDir = saveDir
	it.status = protocol.FileTransferTransferring
	it.bytesDone = 0
	it.currentFile = ""
	it.errMsg = ""
	it.terminalAt = time.Time{}
	it.lastActivity = now
	it.lastDataAt = now
	d.fileTransfers.mu.Unlock()
	log.Printf("file-transfer receive start %s network=%s sender=%s files=%d bytes=%d saveDirBase=%s protocol=2", it.id, it.nid, it.peerNodeID, len(offer.Files), offer.TotalBytes, filepath.Base(saveDir))
	if _, uerr := snap.api.UpdateFileTransferStatus(it.nid, snap.token, it.id, protocol.FileTransferUpdateReq{Status: protocol.FileTransferTransferring}); uerr != nil {
		log.Printf("file-transfer receive status %s network=%s: %v", it.id, it.nid, uerr)
	}
	return tmpDir, useDesktop, "", 0, nil
}

func fileTransferWriteFailureReason(err error) (string, int) {
	if errors.Is(err, syscall.ENOSPC) || strings.Contains(strings.ToLower(err.Error()), "no space") {
		return "接收端磁盘空间不足", http.StatusInsufficientStorage
	}
	if errors.Is(err, syscall.EROFS) || errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.EPERM) {
		return "接收端写入权限不足", http.StatusInternalServerError
	}
	return "写入文件失败", http.StatusInternalServerError
}

func (d *Daemon) handleFileTransferV2Upload(ctx context.Context, snap networkAPISnapshot, it *fileTransferItem, conn net.Conn, req *http.Request, offer protocol.FileTransfer) bool {
	release := d.fileTransferV2Attach(it, conn)
	defer release()
	if ctx.Err() != nil {
		return false
	}
	files := offer.Files
	idx, err := strconv.Atoi(strings.TrimSpace(req.URL.Query().Get("file")))
	if err != nil || idx < 0 || idx >= len(files) {
		writeFileTransferHTTP(conn, http.StatusBadRequest, "invalid file index")
		return true
	}
	f := files[idx]
	offsetRaw := strings.TrimSpace(req.URL.Query().Get("offset"))
	var offset int64
	if offsetRaw != "" {
		offset, err = strconv.ParseInt(offsetRaw, 10, 64)
		if err != nil || offset < 0 || offset > f.Size {
			writeFileTransferHTTP(conn, http.StatusBadRequest, "invalid offset")
			return true
		}
	}
	remaining := f.Size - offset
	if req.ContentLength < 0 || req.ContentLength != remaining {
		writeFileTransferHTTP(conn, http.StatusBadRequest, "content length mismatch")
		return true
	}
	tmpDir, useDesktop, failReason, code, err := d.ensureFileTransferV2Receiving(snap, it, offer)
	if err != nil {
		if !errors.Is(err, errFileTransferV2Terminal) {
			d.failFileTransfer(snap, it, failReason, err.Error())
			writeFileTransferHTTP(conn, code, failReason)
		}
		return false
	}
	partPath := fileTransferV2PartPath(tmpDir, idx)
	out, err := os.OpenFile(partPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		reason, code := fileTransferWriteFailureReason(err)
		d.failFileTransfer(snap, it, reason, err.Error())
		writeFileTransferHTTP(conn, code, reason)
		return false
	}
	st, err := out.Stat()
	if err != nil {
		_ = out.Close()
		d.failFileTransfer(snap, it, "写入文件失败", err.Error())
		writeFileTransferHTTP(conn, http.StatusInternalServerError, "write failed")
		return false
	}
	existing := st.Size()
	if existing < offset {
		_ = out.Close()
		if existing == 0 && offset > 0 {
			_ = os.Remove(partPath)
		}
		writeFileTransferHTTP(conn, http.StatusConflict, "offset beyond received data")
		return true
	}
	if existing > offset {
		if terr := out.Truncate(offset); terr != nil {
			_ = out.Close()
			reason, code := fileTransferWriteFailureReason(terr)
			d.failFileTransfer(snap, it, reason, terr.Error())
			writeFileTransferHTTP(conn, code, reason)
			return false
		}
	}
	if _, serr := out.Seek(offset, io.SeekStart); serr != nil {
		_ = out.Close()
		d.failFileTransfer(snap, it, "写入文件失败", serr.Error())
		writeFileTransferHTTP(conn, http.StatusInternalServerError, "seek failed")
		return false
	}
	_, total, err := fileTransferV2Received(tmpDir, files)
	if err != nil {
		_ = out.Close()
		d.failFileTransfer(snap, it, "无法读取临时文件状态", err.Error())
		writeFileTransferHTTP(conn, http.StatusInternalServerError, "state unavailable")
		return false
	}
	now := time.Now()
	d.fileTransfers.mu.Lock()
	if isTerminalFileTransfer(it.status) {
		d.fileTransfers.mu.Unlock()
		_ = out.Close()
		return false
	}
	it.currentFile = f.Name
	it.bytesDone = total
	it.lastActivity = now
	d.fileTransfers.mu.Unlock()
	log.Printf("file-transfer receive resume %s network=%s file=%d offset=%d length=%d", it.id, it.nid, idx, offset, remaining)

	written := int64(0)
	var readErr error
	buf := make([]byte, 128*1024)
	for written < remaining {
		n, rerr := req.Body.Read(buf)
		if n > 0 {
			if _, werr := out.Write(buf[:n]); werr != nil {
				reason, code := fileTransferWriteFailureReason(werr)
				_ = out.Close()
				if ctx.Err() != nil {
					return false
				}
				d.failFileTransfer(snap, it, reason, werr.Error())
				writeFileTransferHTTP(conn, code, reason)
				return false
			}
			written += int64(n)
			d.fileTransfers.mu.Lock()
			it.bytesDone += int64(n)
			it.lastActivity = time.Now()
			it.lastDataAt = time.Now()
			d.fileTransfers.mu.Unlock()
		}
		if rerr != nil {
			if !errors.Is(rerr, io.EOF) {
				readErr = rerr
			}
			break
		}
	}
	closeErr := out.Close()
	if ctx.Err() != nil {
		return false
	}
	if closeErr != nil {
		reason, code := fileTransferWriteFailureReason(closeErr)
		d.failFileTransfer(snap, it, reason, closeErr.Error())
		writeFileTransferHTTP(conn, code, reason)
		return false
	}
	if written != remaining || readErr != nil {
		// Keep the partial part file and listener alive: the sender will query
		// /state and resume from the exact persisted offset.
		d.fileTransfers.mu.Lock()
		it.lastActivity = time.Now()
		d.fileTransfers.mu.Unlock()
		why := "connection closed"
		if readErr != nil {
			why = readErr.Error()
		}
		log.Printf("file-transfer receive interrupted %s network=%s file=%d offset=%d written=%d remaining=%d: %s",
			it.id, it.nid, idx, offset, written, remaining-written, why)
		return true
	}
	log.Printf("file-transfer receive file complete %s network=%s file=%d bytes=%d", it.id, it.nid, idx, f.Size)

	offsets, _, serr := fileTransferV2Received(tmpDir, files)
	if serr != nil {
		d.failFileTransfer(snap, it, "无法读取临时文件状态", serr.Error())
		writeFileTransferHTTP(conn, http.StatusInternalServerError, "state unavailable")
		return false
	}
	allComplete := true
	for i, item := range files {
		if offsets[i] != item.Size {
			allComplete = false
			break
		}
	}
	if !allComplete {
		writeFileTransferResponse(conn, http.StatusOK, "application/json", []byte(`{"status":"ok"}`))
		return true
	}
	failReason, ferr := d.finalizeFileTransferV2(snap, it, offer, tmpDir, useDesktop)
	if ferr != nil {
		if errors.Is(ferr, errFileTransferV2Terminal) {
			return false
		}
		if failReason == "" {
			failReason = "无法保存文件"
		}
		d.failFileTransfer(snap, it, failReason, ferr.Error())
		writeFileTransferHTTP(conn, http.StatusUnprocessableEntity, failReason)
		return false
	}
	_ = os.RemoveAll(tmpDir)
	writeFileTransferResponse(conn, http.StatusOK, "application/json", []byte(`{"status":"completed"}`))
	return false
}

// finalizeFileTransferV2 verifies every part file and atomically publishes
// the complete set into the save directory before marking the transfer done.
func (d *Daemon) finalizeFileTransferV2(snap networkAPISnapshot, it *fileTransferItem, offer protocol.FileTransfer, tmpDir string, useDesktop bool) (fixupReason string, err error) {
	files := offer.Files
	tmpPaths := make([]string, len(files))
	for i, f := range files {
		p := fileTransferV2PartPath(tmpDir, i)
		st, serr := os.Stat(p)
		if serr != nil || !st.Mode().IsRegular() {
			if serr == nil {
				serr = errors.New("not a regular file")
			}
			return "文件大小校验失败", fmt.Errorf("文件 %s 大小校验失败：%w", f.Name, serr)
		}
		if st.Size() != f.Size {
			return "文件大小校验失败", fmt.Errorf("文件 %s 大小不符：期望 %d，实际 %d", f.Name, f.Size, st.Size())
		}
		if f.SHA256 != "" {
			got, herr := sha256File(p)
			if herr != nil {
				return "文件校验失败", fmt.Errorf("文件 %s 读取校验失败：%w", f.Name, herr)
			}
			if !strings.EqualFold(got, f.SHA256) {
				return "文件校验失败", fmt.Errorf("文件 %s 校验失败", f.Name)
			}
		}
		tmpPaths[i] = p
	}
	d.fileTransfers.mu.Lock()
	if isTerminalFileTransfer(it.status) {
		d.fileTransfers.mu.Unlock()
		return "", errFileTransferV2Terminal
	}
	saveDir := strings.TrimSpace(it.saveDir)
	if saveDir == "" {
		d.fileTransfers.mu.Unlock()
		saveDir = d.fileTransferBaseDir()
		d.fileTransfers.mu.Lock()
		if isTerminalFileTransfer(it.status) {
			d.fileTransfers.mu.Unlock()
			return "", errFileTransferV2Terminal
		}
	}
	destPaths := make([]string, 0, len(files))
	var saveErr error
	if useDesktop {
		names := make([]string, len(files))
		for i, f := range files {
			names[i] = f.Name
		}
		saved, serr := d.saveReceivedFilesViaDesktop(saveDir, names, tmpPaths)
		if serr != nil {
			saveErr = serr
		} else {
			destPaths = append(destPaths, saved...)
		}
	} else {
		reserved := map[string]bool{}
		moved := make([]string, 0, len(files))
		for i, f := range files {
			dest := uniqueDestination(saveDir, f.Name, reserved)
			if rerr := os.Rename(tmpPaths[i], dest); rerr != nil {
				for _, p := range moved {
					_ = os.Remove(p)
				}
				saveErr = rerr
				break
			}
			moved = append(moved, dest)
			destPaths = append(destPaths, dest)
		}
	}
	if saveErr != nil {
		d.fileTransfers.mu.Unlock()
		return "无法保存文件", saveErr
	}
	now := time.Now()
	it.status = protocol.FileTransferCompleted
	it.destPaths = destPaths
	it.currentFile = ""
	it.errMsg = ""
	it.bytesDone = offer.TotalBytes
	it.terminalAt = now
	it.tmpDir = ""
	it.recvPrepared = false
	it.retrying = false
	it.retryInMs = 0
	sessionID := it.sessionID
	if sessionID == "" {
		sessionID = it.id
	}
	d.fileTransfers.touchGrantLocked(it.nid, it.peerNodeID, sessionID, now)
	d.fileTransfers.mu.Unlock()
	log.Printf("file-transfer receive completed %s network=%s sender=%s files=%d bytes=%d protocol=2", it.id, it.nid, it.peerNodeID, len(files), offer.TotalBytes)
	if _, uerr := snap.api.UpdateFileTransferStatus(it.nid, snap.token, it.id, protocol.FileTransferUpdateReq{Status: protocol.FileTransferCompleted}); uerr != nil {
		log.Printf("file-transfer receive completed status %s network=%s: %v", it.id, it.nid, uerr)
	}
	return "", nil
}

// ---- Sender v2 ----

func fileTransferV2StateURL(target, transferID string) string {
	return fmt.Sprintf("http://%s/state?transfer=%s", target, url.QueryEscape(transferID))
}

func fileTransferV2UploadURL(target, transferID string, index int, offset int64) string {
	return fmt.Sprintf("http://%s/upload?transfer=%s&file=%d&offset=%d",
		target, url.QueryEscape(transferID), index, offset)
}

func (d *Daemon) fileTransferV2HTTP(ctx context.Context, target string, dialer *net.Dialer, method, rawURL, token string, body io.Reader, contentLength int64) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, rawURL, body)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("X-File-Transfer-Token", token)
	if body != nil {
		req.Header.Set("Content-Type", "application/octet-stream")
		req.ContentLength = contentLength
	}
	transport := &http.Transport{
		Proxy:             nil,
		DisableKeepAlives: true,
		ForceAttemptHTTP2: false,
		DialContext: func(dialCtx context.Context, _, _ string) (net.Conn, error) {
			conn, derr := dialer.DialContext(dialCtx, "tcp4", target)
			if derr != nil {
				return nil, derr
			}
			return newFileTransferIdleConn(conn, fileTransferIdleTimeout), nil
		},
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	payload, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	return resp.StatusCode, payload, nil
}

func (d *Daemon) fileTransferV2QueryState(ctx context.Context, target string, dialer *net.Dialer, token, transferID string) (*fileTransferV2State, error) {
	status, body, err := d.fileTransferV2HTTP(ctx, target, dialer, http.MethodGet, fileTransferV2StateURL(target, transferID), token, nil, 0)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("state HTTP %d: %s", status, strings.TrimSpace(string(body)))
	}
	var state fileTransferV2State
	if err := json.Unmarshal(body, &state); err != nil {
		return nil, fmt.Errorf("invalid receiver state: %w", err)
	}
	return &state, nil
}

type fileTransferV2TrackingReader struct {
	r      io.Reader
	onRead func(int64)
	n      int64
	err    error
}

func (r *fileTransferV2TrackingReader) Read(p []byte) (int, error) {
	n, err := r.r.Read(p)
	if n > 0 {
		r.n += int64(n)
		if r.onRead != nil {
			r.onRead(int64(n))
		}
	}
	if err != nil && !errors.Is(err, io.EOF) {
		r.err = err
	}
	return n, err
}

func fileTransferV2TransientStatus(status int) bool {
	switch status {
	case http.StatusRequestTimeout, http.StatusConflict, http.StatusTooEarly, http.StatusTooManyRequests:
		return true
	}
	return false
}

func fileTransferV2PermanentStatus(status int) bool {
	switch status {
	case http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusRequestEntityTooLarge,
		http.StatusUnsupportedMediaType, http.StatusUnprocessableEntity, http.StatusInsufficientStorage:
		return true
	}
	return status >= 500 && !fileTransferV2TransientStatus(status)
}

func fileTransferV2FailureReason(status int) string {
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden:
		return "接收端鉴权失败"
	case http.StatusUnprocessableEntity:
		return "文件校验失败"
	case http.StatusInsufficientStorage:
		return "接收端磁盘空间不足"
	case http.StatusRequestEntityTooLarge:
		return "文件超过接收端大小上限"
	default:
		return fmt.Sprintf("接收端拒绝了文件数据（HTTP %d）", status)
	}
}

func fileTransferV2ResponseError(status int, body []byte) error {
	msg := strings.TrimSpace(string(body))
	if msg == "" {
		msg = http.StatusText(status)
	}
	return fmt.Errorf("接收端返回 %d：%s", status, msg)
}

func fileTransferValidateSendSource(path string, f protocol.FileTransferFile, mtime time.Time) error {
	st, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("无法读取本地文件 %s：%w", f.Name, err)
	}
	if !st.Mode().IsRegular() {
		return fmt.Errorf("只能发送普通文件：%s", f.Name)
	}
	if st.Size() != f.Size {
		return fmt.Errorf("文件 %s 大小已变化（期望 %d，实际 %d）", f.Name, f.Size, st.Size())
	}
	if !mtime.IsZero() && !st.ModTime().Equal(mtime) {
		return fmt.Errorf("文件 %s 已被修改，请重新选择文件发送", f.Name)
	}
	return nil
}

func fileTransferV2RetryDelay(attempt int, now time.Time) time.Duration {
	if len(fileTransferRetryDelays) == 0 {
		return time.Second
	}
	idx := attempt
	if idx < 0 {
		idx = 0
	}
	if idx >= len(fileTransferRetryDelays) {
		idx = len(fileTransferRetryDelays) - 1
	}
	delay := fileTransferRetryDelays[idx]
	if delay <= 0 {
		return 0
	}
	// ±20% jitter spreads reconnects across peers without changing the cap.
	jitter := time.Duration(now.UnixNano()%401-200) * delay / 1000
	delay += jitter
	if delay < 50*time.Millisecond {
		delay = 50 * time.Millisecond
	}
	return delay
}

// prepareFileTransferV2Retry updates local retry diagnostics and sleeps for
// the backoff delay. It returns waited=false when canceled or exhausted.
func (d *Daemon) prepareFileTransferV2Retry(ctx context.Context, it *fileTransferItem, transferID, networkID, receiverID, fileName string, confirmedBytes, resumeOffset int64, failureSince *time.Time, failures *int, cause error) (waited bool, exhausted bool) {
	now := time.Now()
	if failureSince.IsZero() {
		*failureSince = now
	}
	if now.Sub(*failureSince) >= fileTransferRetryWindow || *failures >= fileTransferRetryMaxAttempts {
		return false, true
	}
	delay := fileTransferV2RetryDelay(*failures, now)
	*failures++
	d.fileTransfers.mu.Lock()
	if isTerminalFileTransfer(it.status) {
		d.fileTransfers.mu.Unlock()
		return false, false
	}
	it.status = protocol.FileTransferTransferring
	it.retrying = true
	it.retryCount++
	it.retryInMs = delay.Milliseconds()
	it.bytesDone = confirmedBytes
	it.resumeOffset = resumeOffset
	it.lastActivity = now
	d.fileTransfers.mu.Unlock()
	log.Printf("file-transfer send retry %s network=%s receiver=%s file=%s attempt=%d resumeOffset=%d delay=%s cause=%v",
		transferID, networkID, receiverID, fileName, *failures, resumeOffset, delay, cause)
	if delay <= 0 {
		return true, false
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false, false
	case <-timer.C:
		return true, false
	}
}

func (d *Daemon) runFileTransferSendV2(ctx context.Context, cancel context.CancelFunc, snap networkAPISnapshot, tr protocol.FileTransfer, it *fileTransferItem, paths []string, files []protocol.FileTransferFile) {
	defer cancel()
	log.Printf("file-transfer send protocol=2 %s network=%s receiver=%s files=%d", tr.ID, tr.NetworkID, tr.ReceiverNodeID, len(files))
	cleanupStaged := func() {
		d.fileTransfers.mu.Lock()
		dirs := append([]string(nil), it.stagedDirs...)
		it.stagedDirs = nil
		d.fileTransfers.mu.Unlock()
		removeFileTransferDirs(dirs)
	}
	fail := func(reason string, err error, retryable bool) {
		if ctx.Err() != nil && !retryable {
			return
		}
		msg := reason
		if err != nil {
			if reason != "" {
				msg = fmt.Sprintf("%s：%v", reason, err)
			} else {
				msg = err.Error()
			}
		}
		serverReason := reason
		if reason == "发送文件失败" {
			serverReason = fileTransferSendFailureReason(reason, err)
		}
		d.fileTransfers.mu.Lock()
		if isTerminalFileTransfer(it.status) {
			d.fileTransfers.mu.Unlock()
			return
		}
		it.status = protocol.FileTransferFailed
		it.errMsg = msg
		it.cancel = nil
		it.terminalAt = time.Now()
		it.retrying = false
		it.retryInMs = 0
		it.retryable = retryable
		var dirs []string
		if !retryable {
			dirs = append([]string(nil), it.stagedDirs...)
			it.stagedDirs = nil
		}
		retryCount := it.retryCount
		d.fileTransfers.mu.Unlock()
		if !retryable {
			removeFileTransferDirs(dirs)
		}
		log.Printf("file-transfer send failed %s network=%s receiver=%s retryable=%v retries=%d: %s (%v)", tr.ID, tr.NetworkID, tr.ReceiverNodeID, retryable, retryCount, reason, err)
		_, _ = snap.api.UpdateFileTransferStatus(tr.NetworkID, snap.token, tr.ID, protocol.FileTransferUpdateReq{Status: protocol.FileTransferFailed, Reason: serverReason})
	}
	ip, err := d.resolvePeerIP(ctx, tr.NetworkID, tr.ReceiverNodeID)
	if err != nil {
		fail("无法到达接收设备", err, false)
		return
	}
	if len(paths) != len(files) || len(paths) == 0 {
		fail("本地文件列表不一致", errors.New("file count mismatch"), false)
		return
	}
	d.fileTransfers.mu.Lock()
	mtimes := append([]time.Time(nil), it.localMtimes...)
	d.fileTransfers.mu.Unlock()
	if len(mtimes) != len(paths) {
		mtimes = make([]time.Time, len(paths))
		for i, p := range paths {
			if st, serr := os.Stat(p); serr == nil {
				mtimes[i] = st.ModTime()
			}
		}
	}
	target := net.JoinHostPort(ip, fmt.Sprint(tr.Port))
	dialer := &net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}

	checkRemoteEnd := func() (completed bool, aborted bool) {
		st, rerr := d.fileTransferRemoteStatus(snap, tr)
		if rerr != nil || st == nil {
			return false, false
		}
		if st.Status == protocol.FileTransferCompleted {
			d.fileTransfers.mu.Lock()
			if !isTerminalFileTransfer(it.status) {
				it.status = protocol.FileTransferCompleted
				it.bytesDone = tr.TotalBytes
				it.currentFile = ""
				it.errMsg = ""
				it.retrying = false
				it.retryInMs = 0
				it.retryable = false
				it.resumeOffset = tr.TotalBytes
				it.cancel = nil
				it.terminalAt = time.Now()
			}
			d.fileTransfers.mu.Unlock()
			cleanupStaged()
			log.Printf("file-transfer send observed remote completion %s network=%s receiver=%s", tr.ID, tr.NetworkID, tr.ReceiverNodeID)
			return true, false
		}
		if fileTransferAbortStatus(st.Status) {
			d.fileTransfers.mu.Lock()
			if !isTerminalFileTransfer(it.status) {
				it.status = st.Status
				it.errMsg = st.Reason
				it.retrying = false
				it.retryInMs = 0
				it.retryable = false
				it.cancel = nil
				it.terminalAt = time.Now()
			}
			dirs := append([]string(nil), it.stagedDirs...)
			it.stagedDirs = nil
			d.fileTransfers.mu.Unlock()
			removeFileTransferDirs(dirs)
			log.Printf("file-transfer send aborted remotely %s network=%s receiver=%s status=%s reason=%s", tr.ID, tr.NetworkID, tr.ReceiverNodeID, st.Status, st.Reason)
			return false, true
		}
		return false, false
	}

	// Surface a receiver/server abort promptly even while an upload is
	// stalled. Completed is handled in the retry loop so the sender can adopt
	// the result when the final response was lost.
	go func() {
		ticker := time.NewTicker(fileTransferRemotePollInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				st, rerr := d.fileTransferRemoteStatus(snap, tr)
				if rerr != nil || st == nil || !fileTransferAbortStatus(st.Status) {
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
					it.retryable = false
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

	failureSince := time.Time{}
	failures := 0
	var lastErr error
	lastSeenTotal := int64(0)
	hadRetry := false
	var baseBefore int64
	for i, f := range files {
		if ctx.Err() != nil {
			return
		}
		if verr := fileTransferValidateSendSource(paths[i], f, mtimes[i]); verr != nil {
			fail("读取本地文件失败", verr, false)
			return
		}
		d.fileTransfers.mu.Lock()
		it.currentFile = f.Name
		d.fileTransfers.mu.Unlock()
		fileDone := false
		for !fileDone {
			if ctx.Err() != nil {
				return
			}
			state, serr := d.fileTransferV2QueryState(ctx, target, dialer, tr.Token, tr.ID)
			if serr != nil {
				if ctx.Err() != nil {
					return
				}
				if done, aborted := checkRemoteEnd(); done || aborted {
					return
				}
				lastErr = serr
				confirmed := lastSeenTotal
				if confirmed < baseBefore {
					confirmed = baseBefore
				}
				waited, exhausted := d.prepareFileTransferV2Retry(ctx, it, tr.ID, tr.NetworkID, tr.ReceiverNodeID, f.Name, confirmed, confirmed-baseBefore, &failureSince, &failures, serr)
				if ctx.Err() != nil {
					return
				}
				if exhausted {
					d.fileTransfers.mu.Lock()
					rc := it.retryCount
					d.fileTransfers.mu.Unlock()
					fail("自动重试超时", fmt.Errorf("已自动重连 %d 次仍无法连接接收端：%v", rc, lastErr), true)
					return
				}
				if !waited {
					return
				}
				hadRetry = true
				continue
			}
			if i >= len(state.Files) {
				fail("接收端状态异常", errors.New("missing file state"), false)
				return
			}
			fs := state.Files[i]
			if fs.Index != i || fs.Received < 0 || fs.Received > f.Size || fs.Size != f.Size {
				fail("接收端状态异常", fmt.Errorf("invalid file %d state: received=%d size=%d", i, fs.Received, fs.Size), false)
				return
			}
			recv := fs.Received
			progressTotal := baseBefore + recv
			if progressTotal > lastSeenTotal {
				lastSeenTotal = progressTotal
				failureSince = time.Time{}
				failures = 0
			}
			now := time.Now()
			d.fileTransfers.mu.Lock()
			if isTerminalFileTransfer(it.status) {
				d.fileTransfers.mu.Unlock()
				return
			}
			it.status = protocol.FileTransferTransferring
			it.currentFile = f.Name
			it.bytesDone = progressTotal
			it.resumeOffset = recv
			it.retrying = false
			it.retryInMs = 0
			it.lastActivity = now
			if hadRetry && recv > 0 {
				it.resumedFrom = recv
			}
			d.fileTransfers.mu.Unlock()
			// A completed file (including a zero-byte file) still sends a
			// zero-length upload when the state says it is complete. That
			// lets the receiver verify/finalize an all-empty or already
			// fully-received transfer instead of waiting forever.
			if verr := fileTransferValidateSendSource(paths[i], f, mtimes[i]); verr != nil {
				fail("读取本地文件失败", verr, false)
				return
			}
			src, oerr := os.Open(paths[i])
			if oerr != nil {
				fail("读取本地文件失败", oerr, false)
				return
			}
			if _, serr := src.Seek(recv, io.SeekStart); serr != nil {
				_ = src.Close()
				fail("读取本地文件失败", serr, false)
				return
			}
			tracker := &fileTransferV2TrackingReader{
				r: io.LimitReader(src, f.Size-recv),
				onRead: func(n int64) {
					d.fileTransfers.mu.Lock()
					it.bytesDone += n
					it.lastActivity = time.Now()
					d.fileTransfers.mu.Unlock()
				},
			}
			uploadURL := fileTransferV2UploadURL(target, tr.ID, i, recv)
			log.Printf("file-transfer send upload %s network=%s receiver=%s file=%d offset=%d remaining=%d", tr.ID, tr.NetworkID, tr.ReceiverNodeID, i, recv, f.Size-recv)
			var uploadBody io.Reader = tracker
			if f.Size-recv == 0 {
				// Use a nil body so the client sends Content-Length: 0
				// instead of chunked encoding for finalize probes.
				uploadBody = nil
			}
			status, body, doErr := d.fileTransferV2HTTP(ctx, target, dialer, http.MethodPost, uploadURL, tr.Token, uploadBody, f.Size-recv)
			localErr := tracker.err
			_ = src.Close()
			if ctx.Err() != nil {
				return
			}
			if doErr != nil {
				if localErr != nil {
					fail("读取本地文件失败", localErr, false)
					return
				}
				if verr := fileTransferValidateSendSource(paths[i], f, mtimes[i]); verr != nil {
					fail("源文件已变化", verr, false)
					return
				}
				if done, aborted := checkRemoteEnd(); done || aborted {
					return
				}
				lastErr = doErr
				log.Printf("file-transfer send interrupted %s network=%s receiver=%s file=%d offset=%d sent=%d remaining=%d: %v",
					tr.ID, tr.NetworkID, tr.ReceiverNodeID, i, recv, tracker.n, f.Size-recv-tracker.n, doErr)
				waited, exhausted := d.prepareFileTransferV2Retry(ctx, it, tr.ID, tr.NetworkID, tr.ReceiverNodeID, f.Name, progressTotal, recv, &failureSince, &failures, doErr)
				if ctx.Err() != nil {
					return
				}
				if exhausted {
					d.fileTransfers.mu.Lock()
					rc := it.retryCount
					d.fileTransfers.mu.Unlock()
					fail("自动重试超时", fmt.Errorf("已自动重连 %d 次仍无法完成传输：%v", rc, lastErr), true)
					return
				}
				if !waited {
					return
				}
				hadRetry = true
				continue
			}
			if status == http.StatusOK {
				confirmed := baseBefore + f.Size
				d.fileTransfers.mu.Lock()
				if !isTerminalFileTransfer(it.status) {
					it.status = protocol.FileTransferTransferring
					it.bytesDone = confirmed
					it.resumeOffset = f.Size
					it.retrying = false
					it.retryInMs = 0
					it.lastActivity = time.Now()
				}
				d.fileTransfers.mu.Unlock()
				lastSeenTotal = confirmed
				failureSince = time.Time{}
				failures = 0
				fileDone = true
				break
			}
			if status == http.StatusConflict {
				lastErr = fileTransferV2ResponseError(status, body)
				waited, exhausted := d.prepareFileTransferV2Retry(ctx, it, tr.ID, tr.NetworkID, tr.ReceiverNodeID, f.Name, progressTotal, recv, &failureSince, &failures, lastErr)
				if ctx.Err() != nil {
					return
				}
				if exhausted {
					d.fileTransfers.mu.Lock()
					rc := it.retryCount
					d.fileTransfers.mu.Unlock()
					fail("自动重试超时", fmt.Errorf("已自动重连 %d 次仍无法对齐续传偏移：%v", rc, lastErr), true)
					return
				}
				if !waited {
					return
				}
				hadRetry = true
				continue
			}
			if fileTransferV2TransientStatus(status) {
				lastErr = fileTransferV2ResponseError(status, body)
				waited, exhausted := d.prepareFileTransferV2Retry(ctx, it, tr.ID, tr.NetworkID, tr.ReceiverNodeID, f.Name, progressTotal, recv, &failureSince, &failures, lastErr)
				if ctx.Err() != nil {
					return
				}
				if exhausted {
					d.fileTransfers.mu.Lock()
					rc := it.retryCount
					d.fileTransfers.mu.Unlock()
					fail("自动重试超时", fmt.Errorf("已自动重连 %d 次仍无法恢复：%v", rc, lastErr), true)
					return
				}
				if !waited {
					return
				}
				hadRetry = true
				continue
			}
			// Permanent receiver response. Give the remote status a chance to
			// surface a more specific receiver-side failure reason.
			if done, aborted := checkRemoteEnd(); done || aborted {
				return
			}
			fail(fileTransferV2FailureReason(status), fileTransferV2ResponseError(status, body), false)
			return
		}
		baseBefore += f.Size
	}
	if ctx.Err() != nil {
		return
	}
	d.fileTransfers.mu.Lock()
	if !isTerminalFileTransfer(it.status) {
		it.status = protocol.FileTransferCompleted
		it.bytesDone = tr.TotalBytes
		it.currentFile = ""
		it.cancel = nil
		it.terminalAt = time.Now()
		it.errMsg = ""
		it.retrying = false
		it.retryInMs = 0
		it.retryable = false
	}
	d.fileTransfers.mu.Unlock()
	cleanupStaged()
	log.Printf("file-transfer send completed %s network=%s receiver=%s bytes=%d protocol=2", tr.ID, tr.NetworkID, tr.ReceiverNodeID, tr.TotalBytes)
	_, _ = snap.api.UpdateFileTransferStatus(tr.NetworkID, snap.token, tr.ID, protocol.FileTransferUpdateReq{Status: protocol.FileTransferCompleted})
}

// RetryFileTransfer requests acceptance again for a failed outgoing transfer
// whose staged/source files are still valid. It reuses the same transfer ID
// and local staging so a manual retry does not re-hash large files.
func (d *Daemon) RetryFileTransfer(nid, id string) (protocol.FileTransfer, error) {
	snap, err := d.networkAPISnapshotContext(nil, nid)
	if err != nil {
		return protocol.FileTransfer{}, err
	}
	id = strings.TrimSpace(id)
	it := d.fileTransfers.get(id)
	if it == nil || !it.outgoing || it.nid != nid {
		return protocol.FileTransfer{}, errors.New("本地发送记录已失效，请重新选择文件发送")
	}
	d.fileTransfers.mu.Lock()
	status := it.status
	paths := append([]string(nil), it.localPaths...)
	files := append([]protocol.FileTransferFile(nil), it.files...)
	mtimes := append([]time.Time(nil), it.localMtimes...)
	d.fileTransfers.mu.Unlock()
	if status != protocol.FileTransferFailed {
		return protocol.FileTransfer{}, fmt.Errorf("文件传输状态为 %s，无法重试", status)
	}
	if len(paths) == 0 || len(paths) != len(files) {
		return protocol.FileTransfer{}, errors.New("本地源文件已失效，请重新选择文件发送")
	}
	for i, f := range files {
		var mtime time.Time
		if i < len(mtimes) {
			mtime = mtimes[i]
		}
		if verr := fileTransferValidateSendSource(paths[i], f, mtime); verr != nil {
			return protocol.FileTransfer{}, fmt.Errorf("源文件已变化，请重新选择文件发送：%w", verr)
		}
	}
	tr, err := snap.api.RetryFileTransfer(nid, snap.token, id)
	if err != nil {
		return protocol.FileTransfer{}, describeFileTransferServerError(err)
	}
	now := time.Now()
	d.fileTransfers.mu.Lock()
	if it.status == protocol.FileTransferFailed {
		it.status = tr.Status
		it.errMsg = ""
		it.retrying = false
		it.retryCount = 0
		it.retryInMs = 0
		it.resumeOffset = 0
		it.resumedFrom = 0
		it.retryable = false
		it.cancel = nil
		it.terminalAt = time.Time{}
		it.lastActivity = now
	}
	d.fileTransfers.mu.Unlock()
	d.fileTransfers.applyLocal(&tr)
	log.Printf("file-transfer retry %s network=%s receiver=%s status=%s", id, nid, tr.ReceiverNodeID, tr.Status)
	return tr, nil
}
