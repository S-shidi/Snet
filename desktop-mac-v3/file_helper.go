package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	macFileHelperSubdir     = "Library/Application Support/Snet"
	macFileHelperSocketName = "file-helper.sock"
	helperMaxStageFiles     = 64
	helperStaleTempMaxAge   = 2 * time.Hour
)

var fileTransferSaveMu sync.Mutex

type helperPeerListener struct {
	*net.UnixListener
	allowUID uint32
}

func (l *helperPeerListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.UnixListener.AcceptUnix()
		if err != nil {
			return nil, err
		}
		uid, err := helperPeerUID(conn)
		if err == nil && (uid == 0 || uid == l.allowUID) {
			return conn, nil
		}
		_ = conn.Close()
	}
}

func startFileHelper() (func(), error) {
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return nil, errors.New("无法确定用户主目录")
	}
	dir := filepath.Join(home, macFileHelperSubdir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("创建文件助手目录失败：%w", err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return nil, fmt.Errorf("设置文件助手目录权限失败：%w", err)
	}
	st, err := os.Lstat(dir)
	if err != nil || !st.IsDir() {
		return nil, errors.New("文件助手目录不可用")
	}
	if sys, ok := st.Sys().(*syscall.Stat_t); !ok || int(sys.Uid) != os.Getuid() {
		return nil, errors.New("文件助手目录所有者异常")
	}
	sock := filepath.Join(dir, macFileHelperSocketName)
	if old, err := os.Lstat(sock); err == nil {
		if old.Mode()&os.ModeSocket == 0 {
			return nil, errors.New("文件助手 socket 路径被占用")
		}
		_ = os.Remove(sock)
	}
	ln, err := net.Listen("unix", sock)
	if err != nil {
		return nil, err
	}
	unixLn, ok := ln.(*net.UnixListener)
	if !ok {
		_ = ln.Close()
		return nil, errors.New("无法创建 Unix socket 监听")
	}
	if err := os.Chmod(sock, 0o600); err != nil {
		_ = ln.Close()
		_ = os.Remove(sock)
		return nil, err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /stage", handleHelperStage)
	mux.HandleFunc("POST /save", handleHelperSave)
	mux.HandleFunc("POST /ensure-dir", handleHelperEnsureDir)
	mux.HandleFunc("POST /open-dir", handleHelperOpenDir)
	mux.HandleFunc("POST /free-space", handleHelperFreeSpace)
	srv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
	secureLn := &helperPeerListener{UnixListener: unixLn, allowUID: uint32(os.Getuid())}
	go func() { _ = srv.Serve(secureLn) }()
	cleanup := func() {
		_ = srv.Close()
		_ = ln.Close()
		_ = os.Remove(sock)
	}
	return cleanup, nil
}

func helperWriteError(w http.ResponseWriter, status int, err error) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, err.Error())
}

func handleHelperStage(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Paths []string `json:"paths"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 2<<20)).Decode(&req); err != nil {
		helperWriteError(w, http.StatusBadRequest, fmt.Errorf("请求格式错误：%w", err))
		return
	}
	if len(req.Paths) == 0 {
		helperWriteError(w, http.StatusBadRequest, errors.New("没有选择文件"))
		return
	}
	if len(req.Paths) > helperMaxStageFiles {
		helperWriteError(w, http.StatusBadRequest, fmt.Errorf("一次最多发送 %d 个文件", helperMaxStageFiles))
		return
	}
	for _, rawPath := range req.Paths {
		clean := strings.TrimSpace(rawPath)
		if clean == "" || !filepath.IsAbs(clean) {
			helperWriteError(w, http.StatusBadRequest, errors.New("只能暂存绝对路径的普通文件"))
			return
		}
		info, err := os.Stat(clean)
		if err != nil || !info.Mode().IsRegular() {
			helperWriteError(w, http.StatusBadRequest, fmt.Errorf("只能发送普通文件：%s", filepath.Base(clean)))
			return
		}
	}
	token, err := readCtlToken()
	if err != nil {
		helperWriteError(w, http.StatusServiceUnavailable, errors.New("snetd ctl-token 未生成"))
		return
	}
	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	go func() {
		var writeErr error
		for _, path := range req.Paths {
			clean := strings.TrimSpace(path)
			if clean == "" {
				continue
			}
			f, err := os.Open(clean)
			if err != nil {
				writeErr = fmt.Errorf("无法读取文件 %s：%w", filepath.Base(clean), err)
				break
			}
			part, err := mw.CreateFormFile("files", filepath.Base(clean))
			if err != nil {
				_ = f.Close()
				writeErr = err
				break
			}
			_, err = io.CopyBuffer(part, f, make([]byte, 128*1024))
			_ = f.Close()
			if err != nil {
				writeErr = fmt.Errorf("读取文件 %s 失败：%w", filepath.Base(clean), err)
				break
			}
		}
		if writeErr == nil {
			writeErr = mw.Close()
		}
		if writeErr != nil {
			_ = pw.CloseWithError(writeErr)
			return
		}
		_ = pw.Close()
	}()

	outReq, err := http.NewRequestWithContext(r.Context(), http.MethodPost, "http://127.0.0.1:19432/ctl/file-transfers/stage", pr)
	if err != nil {
		_ = pr.Close()
		helperWriteError(w, http.StatusInternalServerError, err)
		return
	}
	outReq.Header.Set("Content-Type", mw.FormDataContentType())
	outReq.Header.Set("X-Ctl-Token", token)
	client := &http.Client{Transport: &http.Transport{Proxy: nil}}
	resp, err := client.Do(outReq)
	if err != nil {
		_ = pr.Close()
		helperWriteError(w, http.StatusBadGateway, err)
		return
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(body))
		if msg == "" {
			msg = resp.Status
		}
		var apiErr struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(body, &apiErr) == nil && strings.TrimSpace(apiErr.Error) != "" {
			msg = apiErr.Error
		}
		helperWriteError(w, http.StatusBadGateway, errors.New(msg))
		return
	}
	var staged struct {
		Paths []string `json:"paths"`
	}
	if err := json.Unmarshal(body, &staged); err != nil {
		helperWriteError(w, http.StatusBadGateway, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"paths": staged.Paths})
}

func handleHelperEnsureDir(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Dir string `json:"dir"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		helperWriteError(w, http.StatusBadRequest, err)
		return
	}
	dir := strings.TrimSpace(req.Dir)
	if dir == "" || !filepath.IsAbs(dir) {
		helperWriteError(w, http.StatusBadRequest, errors.New("保存目录必须是绝对路径"))
		return
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		helperWriteError(w, http.StatusBadRequest, err)
		return
	}
	if st, err := os.Stat(abs); err == nil && !st.IsDir() {
		helperWriteError(w, http.StatusBadRequest, fmt.Errorf("保存目录不是文件夹：%s", abs))
		return
	}
	if err := os.MkdirAll(abs, 0o755); err != nil {
		helperWriteError(w, http.StatusBadRequest, fmt.Errorf("无法创建保存目录：%w", err))
		return
	}
	f, err := os.CreateTemp(abs, ".snet-write-*")
	if err != nil {
		helperWriteError(w, http.StatusBadRequest, fmt.Errorf("保存目录不可写：%w", err))
		return
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	w.WriteHeader(http.StatusNoContent)
}

var helperReservedWinNames = map[string]bool{
	"CON": true, "PRN": true, "AUX": true, "NUL": true,
	"CONIN$": true, "CONOUT$": true, "CLOCK$": true,
	"COM1": true, "COM2": true, "COM3": true, "COM4": true, "COM5": true,
	"COM6": true, "COM7": true, "COM8": true, "COM9": true,
	"LPT1": true, "LPT2": true, "LPT3": true, "LPT4": true, "LPT5": true,
	"LPT6": true, "LPT7": true, "LPT8": true, "LPT9": true,
}

func helperReservedWinName(name string) bool {
	stem := name
	if i := strings.IndexByte(stem, '.'); i >= 0 {
		stem = stem[:i]
	}
	return helperReservedWinNames[strings.ToUpper(strings.TrimSpace(stem))]
}

func helperTruncateUTF8(s string, max int) string {
	if max <= 0 {
		return ""
	}
	if len(s) <= max {
		return s
	}
	var b strings.Builder
	b.Grow(max)
	for _, r := range s {
		n := len(string(r))
		if b.Len()+n > max {
			break
		}
		b.WriteRune(r)
	}
	return b.String()
}

func helperSanitizeName(name string) string {
	name = strings.ReplaceAll(name, "\\", "/")
	name = filepath.Base(name)
	name = strings.ToValidUTF8(name, "_")
	var b strings.Builder
	for _, r := range name {
		if r == 0 || r < 0x20 || r == 0x7f {
			b.WriteByte('_')
			continue
		}
		b.WriteRune(r)
	}
	name = strings.TrimSpace(b.String())
	name = strings.TrimRight(name, ". ")
	if name == "" || name == "." || name == ".." {
		name = "file"
	}
	if helperReservedWinName(name) {
		name = "_" + name
	}
	if len(name) > 255 {
		ext := ""
		if i := strings.LastIndexByte(name, '.'); i > 0 {
			ext = name[i:]
		}
		if len(ext) > 32 {
			ext = ""
		}
		base := strings.TrimSuffix(name, ext)
		base = strings.TrimRight(helperTruncateUTF8(base, 255-len(ext)), ". ")
		if base == "" {
			base = "file"
		}
		name = base + ext
		if helperReservedWinName(name) {
			name = "_" + name
			if len(name) > 255 {
				name = helperTruncateUTF8(name, 255)
			}
		}
	}
	return name
}

func helperUniqueDestination(dir, name string, reserved map[string]bool) string {
	name = helperSanitizeName(name)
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

func handleHelperOpenDir(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Dir string `json:"dir"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		helperWriteError(w, http.StatusBadRequest, err)
		return
	}
	dir := strings.TrimSpace(req.Dir)
	if dir == "" || !filepath.IsAbs(dir) {
		helperWriteError(w, http.StatusBadRequest, errors.New("目录必须是绝对路径"))
		return
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		helperWriteError(w, http.StatusBadRequest, errors.New("保存目录不存在"))
		return
	}
	if err := exec.Command("open", dir).Start(); err != nil {
		helperWriteError(w, http.StatusInternalServerError, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func handleHelperFreeSpace(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Dir string `json:"dir"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		helperWriteError(w, http.StatusBadRequest, err)
		return
	}
	dir := strings.TrimSpace(req.Dir)
	if dir == "" || !filepath.IsAbs(dir) {
		helperWriteError(w, http.StatusBadRequest, errors.New("目录必须是绝对路径"))
		return
	}
	free, err := helperFreeBytes(dir)
	if err != nil {
		helperWriteError(w, http.StatusBadRequest, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"freeBytes": free})
}

func handleHelperSave(w http.ResponseWriter, r *http.Request) {
	dir := strings.TrimSpace(r.URL.Query().Get("dir"))
	if dir == "" || !filepath.IsAbs(dir) {
		helperWriteError(w, http.StatusBadRequest, errors.New("保存目录必须是绝对路径"))
		return
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		helperWriteError(w, http.StatusBadRequest, err)
		return
	}
	if st, err := os.Stat(abs); err == nil && !st.IsDir() {
		helperWriteError(w, http.StatusBadRequest, fmt.Errorf("保存目录不是文件夹：%s", abs))
		return
	}
	if err := os.MkdirAll(abs, 0o755); err != nil {
		helperWriteError(w, http.StatusBadRequest, fmt.Errorf("无法创建保存目录：%w", err))
		return
	}
	fileTransferSaveMu.Lock()
	defer fileTransferSaveMu.Unlock()
	helperCleanupStaleTemp(abs)
	tmpDir, err := os.MkdirTemp(abs, ".snet-ft-")
	if err != nil {
		helperWriteError(w, http.StatusInternalServerError, fmt.Errorf("无法创建临时文件：%w", err))
		return
	}
	defer os.RemoveAll(tmpDir)

	mr, err := r.MultipartReader()
	if err != nil {
		helperWriteError(w, http.StatusBadRequest, err)
		return
	}
	type pendingFile struct {
		name string
		tmp  string
	}
	pending := make([]pendingFile, 0, 8)
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			helperWriteError(w, http.StatusBadRequest, err)
			return
		}
		name := part.FileName()
		if name == "" {
			_ = part.Close()
			continue
		}
		if len(pending) >= helperMaxStageFiles {
			_ = part.Close()
			helperWriteError(w, http.StatusBadRequest, fmt.Errorf("一次最多接收 %d 个文件", helperMaxStageFiles))
			return
		}
		idx := len(pending)
		tmpPath := filepath.Join(tmpDir, strconv.Itoa(idx)+".part")
		out, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			_ = part.Close()
			helperWriteError(w, http.StatusInternalServerError, err)
			return
		}
		_, copyErr := io.CopyBuffer(out, part, make([]byte, 128*1024))
		closeErr := out.Close()
		_ = part.Close()
		if copyErr != nil {
			helperWriteError(w, http.StatusBadRequest, copyErr)
			return
		}
		if closeErr != nil {
			helperWriteError(w, http.StatusInternalServerError, closeErr)
			return
		}
		pending = append(pending, pendingFile{name: name, tmp: tmpPath})
	}
	if len(pending) == 0 {
		helperWriteError(w, http.StatusBadRequest, errors.New("没有收到文件"))
		return
	}
	reserved := map[string]bool{}
	destPaths := make([]string, 0, len(pending))
	moved := make([]string, 0, len(pending))
	for _, p := range pending {
		dest := helperUniqueDestination(abs, p.name, reserved)
		if err := os.Rename(p.tmp, dest); err != nil {
			for _, movedPath := range moved {
				_ = os.Remove(movedPath)
			}
			helperWriteError(w, http.StatusInternalServerError, fmt.Errorf("无法保存文件：%w", err))
			return
		}
		moved = append(moved, dest)
		destPaths = append(destPaths, dest)
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"paths": destPaths, "saveDir": abs})
}

func helperCleanupStaleTemp(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-helperStaleTempMaxAge)
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), ".snet-ft-") {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.ModTime().Before(cutoff) {
			continue
		}
		_ = os.RemoveAll(filepath.Join(dir, entry.Name()))
	}
}
