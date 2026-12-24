//go:build darwin

package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const (
	macFileHelperSubdir     = "Library/Application Support/Snet"
	macFileHelperSocketName = "file-helper.sock"
)

type macFileHelperTarget struct {
	sockPath string
	uid      uint32
}

func pathOwnerUID(path string) (uint32, bool) {
	p := strings.TrimSpace(path)
	if p == "" {
		return 0, false
	}
	for {
		if st, err := os.Stat(p); err == nil {
			if sys, ok := st.Sys().(*syscall.Stat_t); ok {
				return sys.Uid, true
			}
			return 0, false
		}
		parent := filepath.Dir(p)
		if parent == p || parent == "" || parent == "." {
			return 0, false
		}
		p = parent
	}
}

func macFileHelperSocketCandidates() []string {
	seen := make(map[string]bool)
	var out []string
	add := func(p string) {
		p = filepath.Clean(strings.TrimSpace(p))
		if p == "" || seen[p] {
			return
		}
		seen[p] = true
		out = append(out, p)
	}
	matches, _ := filepath.Glob("/Users/*/Library/Application Support/Snet/file-helper.sock")
	for _, match := range matches {
		add(match)
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		add(filepath.Join(home, macFileHelperSubdir, macFileHelperSocketName))
	}
	return out
}

func validMacFileHelperSocket(sock string) (uint32, bool) {
	st, err := os.Lstat(sock)
	if err != nil || st.Mode()&os.ModeSocket == 0 || st.Mode().Perm()&0o077 != 0 {
		return 0, false
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	uid := sys.Uid
	dirInfo, err := os.Lstat(filepath.Dir(sock))
	if err != nil || !dirInfo.IsDir() || dirInfo.Mode().Perm()&0o077 != 0 {
		return 0, false
	}
	dirSys, ok := dirInfo.Sys().(*syscall.Stat_t)
	if !ok || dirSys.Uid != uid {
		return 0, false
	}
	return uid, true
}

func findMacFileHelper(targets ...string) *macFileHelperTarget {
	candidates := make([]macFileHelperTarget, 0, 4)
	for _, sock := range macFileHelperSocketCandidates() {
		uid, ok := validMacFileHelperSocket(sock)
		if !ok {
			continue
		}
		candidates = append(candidates, macFileHelperTarget{sockPath: sock, uid: uid})
	}
	if len(candidates) == 0 {
		return nil
	}
	for _, target := range targets {
		uid, ok := pathOwnerUID(target)
		if !ok {
			continue
		}
		for i := range candidates {
			if candidates[i].uid == uid {
				return &candidates[i]
			}
		}
	}
	if len(candidates) == 1 {
		return &candidates[0]
	}
	return nil
}

func pathWithinRoot(root, path string) bool {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return false
	}
	absPath, err := filepath.Abs(path)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(absRoot, absPath)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	return true
}

func validateStagedPathsFromHelper(paths []string, root string) error {
	for _, path := range paths {
		if !pathWithinRoot(root, path) {
			return errors.New("macOS 文件助手返回了越界的暂存路径")
		}
		abs, err := filepath.Abs(path)
		if err != nil {
			return err
		}
		st, err := os.Lstat(abs)
		if err != nil {
			return fmt.Errorf("暂存文件不可用：%w", err)
		}
		if st.Mode()&os.ModeSymlink != 0 || !st.Mode().IsRegular() {
			return errors.New("文件助手返回的暂存项不是普通文件")
		}
	}
	return nil
}

func validateSavedPathsFromHelper(paths []string, saveDir string) error {
	absDir, err := filepath.Abs(saveDir)
	if err != nil {
		return err
	}
	for _, path := range paths {
		abs, err := filepath.Abs(path)
		if err != nil {
			return err
		}
		if filepath.Dir(abs) != absDir {
			return errors.New("macOS 文件助手返回了保存目录之外的路径")
		}
		base := filepath.Base(abs)
		if base == "" || base == "." || base == ".." {
			return errors.New("macOS 文件助手返回了无效文件名")
		}
		st, err := os.Lstat(abs)
		if err != nil {
			return fmt.Errorf("保存文件不可用：%w", err)
		}
		if st.Mode()&os.ModeSymlink != 0 || !st.Mode().IsRegular() {
			return errors.New("文件助手返回的保存路径不是普通文件")
		}
	}
	return nil
}

func macFileHelperClient(sock string, timeout time.Duration) (*http.Client, func()) {
	tr := &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", sock)
		},
	}
	return &http.Client{Transport: tr, Timeout: timeout}, tr.CloseIdleConnections
}

func (d *Daemon) stageFileTransferPathsForSend(paths []string) ([]string, error) {
	if len(paths) == 0 {
		return paths, nil
	}
	root := d.fileTransferStagingRoot()
	allStaged := true
	for _, p := range paths {
		if !pathWithinRoot(root, p) {
			allStaged = false
			break
		}
	}
	if allStaged {
		return paths, nil
	}
	needsHelper := false
	for _, p := range paths {
		f, err := os.Open(p)
		if err != nil {
			if os.IsPermission(err) {
				needsHelper = true
				break
			}
			continue
		}
		_ = f.Close()
	}
	if !needsHelper {
		return paths, nil
	}
	helper := findMacFileHelper(paths...)
	if helper == nil {
		return paths, nil
	}
	body, _ := json.Marshal(map[string]any{"paths": paths})
	client, closeIdle := macFileHelperClient(helper.sockPath, 0)
	defer closeIdle()
	req, err := http.NewRequest(http.MethodPost, "http://snet-file-helper/stage", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("无法连接 macOS 文件助手：%w", err)
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, errors.New(stringOrDefault(strings.TrimSpace(string(respBody)), "macOS 文件助手暂存失败"))
	}
	var out struct {
		Paths []string `json:"paths"`
	}
	if err := json.Unmarshal(respBody, &out); err != nil {
		return nil, err
	}
	if len(out.Paths) != len(paths) {
		return nil, errors.New("macOS 文件助手返回的暂存文件数量不一致")
	}
	if err := validateStagedPathsFromHelper(out.Paths, root); err != nil {
		return nil, err
	}
	return out.Paths, nil
}

func (d *Daemon) prepareFileTransferDirViaDesktop(dir string) error {
	helper := findMacFileHelper(dir)
	if helper == nil {
		return errors.New("desktop file helper unavailable")
	}
	body, _ := json.Marshal(map[string]string{"dir": dir})
	client, closeIdle := macFileHelperClient(helper.sockPath, 15*time.Second)
	defer closeIdle()
	req, err := http.NewRequest(http.MethodPost, "http://snet-file-helper/ensure-dir", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return errors.New(stringOrDefault(strings.TrimSpace(string(msg)), "无法通过 macOS 文件助手创建保存目录"))
	}
	return nil
}

func (d *Daemon) saveReceivedFilesViaDesktop(saveDir string, names, tmpPaths []string) ([]string, error) {
	if len(names) != len(tmpPaths) {
		return nil, errors.New("文件列表不一致")
	}
	helper := findMacFileHelper(saveDir)
	if helper == nil {
		return nil, errors.New("macOS 文件助手不可用")
	}
	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	go func() {
		var writeErr error
		defer func() {
			if writeErr != nil {
				_ = pw.CloseWithError(writeErr)
				return
			}
			_ = pw.Close()
		}()
		for i, name := range names {
			part, err := mw.CreateFormFile("files", name)
			if err != nil {
				writeErr = err
				return
			}
			f, err := os.Open(tmpPaths[i])
			if err != nil {
				writeErr = err
				return
			}
			_, err = io.CopyBuffer(part, f, make([]byte, 128*1024))
			_ = f.Close()
			if err != nil {
				writeErr = err
				return
			}
		}
		writeErr = mw.Close()
	}()
	client, closeIdle := macFileHelperClient(helper.sockPath, 0)
	defer closeIdle()
	endpoint := "http://snet-file-helper/save?dir=" + url.QueryEscape(saveDir)
	req, err := http.NewRequest(http.MethodPost, endpoint, pr)
	if err != nil {
		_ = pr.Close()
		return nil, err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := client.Do(req)
	if err != nil {
		_ = pr.Close()
		return nil, err
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, errors.New(stringOrDefault(strings.TrimSpace(string(respBody)), "macOS 文件助手保存失败"))
	}
	var out struct {
		Paths []string `json:"paths"`
	}
	if err := json.Unmarshal(respBody, &out); err != nil {
		return nil, err
	}
	if len(out.Paths) != len(names) {
		return nil, errors.New("macOS 文件助手返回的保存路径数量不一致")
	}
	if err := validateSavedPathsFromHelper(out.Paths, saveDir); err != nil {
		return nil, err
	}
	return out.Paths, nil
}

func (d *Daemon) openFileTransferDirViaDesktop(dir string) (bool, error) {
	helper := findMacFileHelper(dir)
	if helper == nil {
		return false, nil
	}
	body, _ := json.Marshal(map[string]string{"dir": dir})
	client, closeIdle := macFileHelperClient(helper.sockPath, 15*time.Second)
	defer closeIdle()
	req, err := http.NewRequest(http.MethodPost, "http://snet-file-helper/open-dir", bytes.NewReader(body))
	if err != nil {
		return true, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return true, err
	}
	defer resp.Body.Close()
	msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return true, errors.New(stringOrDefault(strings.TrimSpace(string(msg)), "无法打开文件夹"))
	}
	return true, nil
}

func (d *Daemon) fileTransferFreeBytesViaDesktop(dir string) (bool, int64, error) {
	helper := findMacFileHelper(dir)
	if helper == nil {
		return false, 0, nil
	}
	body, _ := json.Marshal(map[string]string{"dir": dir})
	client, closeIdle := macFileHelperClient(helper.sockPath, 15*time.Second)
	defer closeIdle()
	req, err := http.NewRequest(http.MethodPost, "http://snet-file-helper/free-space", bytes.NewReader(body))
	if err != nil {
		return true, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return true, 0, err
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return true, 0, errors.New(stringOrDefault(strings.TrimSpace(string(respBody)), "无法检查 macOS 保存目录剩余空间"))
	}
	var out struct {
		FreeBytes int64 `json:"freeBytes"`
	}
	if err := json.Unmarshal(respBody, &out); err != nil {
		return true, 0, err
	}
	return true, out.FreeBytes, nil
}

func stringOrDefault(value, fallback string) string {
	if value != "" {
		return value
	}
	return fallback
}
