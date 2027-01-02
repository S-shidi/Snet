package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"

	"github.com/pkg/sftp"
)

var errSFTPTargetExists = errors.New("目标已存在")

type SSHFileEntry struct {
	Name      string `json:"name"`
	Path      string `json:"path"`
	IsDir     bool   `json:"isDir"`
	IsSymlink bool   `json:"isSymlink"`
	Size      int64  `json:"size"`
	ModTime   int64  `json:"modTime"`
}

type SSHFileList struct {
	Path    string         `json:"path"`
	Parent  string         `json:"parent"`
	Home    string         `json:"home"`
	Entries []SSHFileEntry `json:"entries"`
}

func (s *sshSession) sftpClientFor() (*sftp.Client, error) {
	s.mu.Lock()
	client := s.client
	closed := s.closed
	s.mu.Unlock()
	if closed || client == nil {
		return nil, errors.New("SSH 会话未连接或已关闭")
	}
	s.sftpMu.Lock()
	defer s.sftpMu.Unlock()
	if s.sftp != nil && s.sftpOn == client {
		return s.sftp, nil
	}
	if s.sftp != nil {
		_ = s.sftp.Close()
		s.sftp = nil
		s.sftpOn = nil
	}
	sc, err := sftp.NewClient(client)
	if err != nil {
		return nil, fmt.Errorf("启动 SFTP 子系统失败：%w", err)
	}
	s.sftp = sc
	s.sftpOn = client
	return sc, nil
}

func isAlphaByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func isWindowsDrivePath(p string) bool {
	return len(p) >= 2 && isAlphaByte(p[0]) && p[1] == ':'
}

func isSFTPRootPath(p string) bool {
	trimmed := strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(p), "\\", "/"), "/")
	if trimmed == "" || trimmed == "/" {
		return true
	}
	if len(trimmed) == 2 && isAlphaByte(trimmed[0]) && trimmed[1] == ':' {
		return true
	}
	if len(trimmed) == 3 && trimmed[0] == '/' && isAlphaByte(trimmed[1]) && trimmed[2] == ':' {
		return true
	}
	return false
}

func cleanSFTPPath(p string) string {
	p = strings.ReplaceAll(strings.TrimSpace(p), "\\", "/")
	if p == "" {
		return "/"
	}
	clean := path.Clean(p)
	if clean == "." {
		clean = "/"
	}
	if len(clean) == 2 && isAlphaByte(clean[0]) && clean[1] == ':' {
		clean += "/"
	}
	if len(clean) == 3 && clean[0] == '/' && isAlphaByte(clean[1]) && clean[2] == ':' {
		clean += "/"
	}
	return clean
}

func normalizeSFTPPath(raw, base, home string) string {
	raw = strings.TrimSpace(raw)
	home = cleanSFTPPath(home)
	if raw == "" || raw == "~" {
		return home
	}
	if strings.HasPrefix(raw, "~/") {
		raw = strings.TrimRight(home, "/") + "/" + raw[2:]
	}
	raw = strings.ReplaceAll(raw, "\\", "/")
	if !strings.HasPrefix(raw, "/") && !isWindowsDrivePath(raw) {
		base = cleanSFTPPath(base)
		if !strings.HasSuffix(base, "/") {
			base += "/"
		}
		raw = base + raw
	}
	return cleanSFTPPath(raw)
}

func sftpParentPath(p string) string {
	if isSFTPRootPath(p) {
		return ""
	}
	trimmed := strings.TrimRight(strings.ReplaceAll(p, "\\", "/"), "/")
	parent := path.Dir(trimmed)
	if parent == "." || parent == trimmed {
		return ""
	}
	// path.Dir drops the trailing slash on drive roots; restore it for
	// consistent navigation on Windows OpenSSH targets.
	if len(parent) == 2 && isAlphaByte(parent[0]) && parent[1] == ':' {
		parent += "/"
	}
	if len(parent) == 3 && parent[0] == '/' && isAlphaByte(parent[1]) && parent[2] == ':' {
		parent += "/"
	}
	return parent
}

func sftpJoin(dir, name string) string {
	if strings.HasSuffix(dir, "/") {
		return dir + name
	}
	return dir + "/" + name
}

func validateSFTPName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\\x00") {
		return "", errors.New("名称无效：不能为空且不能包含路径分隔符")
	}
	return name, nil
}

func (d *Daemon) sftpSessionClient(sessionID string) (*sshSession, *sftp.Client, error) {
	if d.sshSessions == nil {
		return nil, nil, errors.New("SSH 会话管理器未初始化")
	}
	s := d.sshSessions.get(strings.TrimSpace(sessionID))
	if s == nil {
		return nil, nil, errors.New("SSH 会话不存在")
	}
	client, err := s.sftpClientFor()
	if err != nil {
		return nil, nil, err
	}
	return s, client, nil
}

func (d *Daemon) sshHomeDir(client *sftp.Client) string {
	if client == nil {
		return "/"
	}
	home, err := client.Getwd()
	if err != nil || strings.TrimSpace(home) == "" {
		return "/"
	}
	return cleanSFTPPath(home)
}

func (d *Daemon) sftpResolve(client *sftp.Client, raw string) (string, string, error) {
	home := d.sshHomeDir(client)
	return normalizeSFTPPath(raw, home, home), home, nil
}

func (d *Daemon) SFTPList(sessionID, rawPath string) (SSHFileList, error) {
	_, client, err := d.sftpSessionClient(sessionID)
	if err != nil {
		return SSHFileList{}, err
	}
	resolved, home, err := d.sftpResolve(client, rawPath)
	if err != nil {
		return SSHFileList{}, err
	}
	info, err := client.Stat(resolved)
	if err != nil {
		return SSHFileList{}, fmt.Errorf("读取远程目录失败：%w", err)
	}
	if !info.IsDir() {
		return SSHFileList{}, errors.New("目标不是目录")
	}
	dirEntries, err := client.ReadDir(resolved)
	if err != nil {
		return SSHFileList{}, fmt.Errorf("读取远程目录失败：%w", err)
	}
	entries := make([]SSHFileEntry, 0, len(dirEntries))
	for _, fi := range dirEntries {
		name := fi.Name()
		if name == "." || name == ".." {
			continue
		}
		isSymlink := fi.Mode()&os.ModeSymlink != 0
		isDir := fi.IsDir()
		entryInfo := fi
		if isSymlink {
			if lst, lerr := client.Lstat(sftpJoin(resolved, name)); lerr == nil {
				entryInfo = lst
				isSymlink = entryInfo.Mode()&os.ModeSymlink != 0
				isDir = entryInfo.IsDir()
			}
		}
		entries = append(entries, SSHFileEntry{
			Name:      name,
			Path:      sftpJoin(resolved, name),
			IsDir:     isDir,
			IsSymlink: isSymlink,
			Size:      entryInfo.Size(),
			ModTime:   entryInfo.ModTime().Unix(),
		})
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsDir != entries[j].IsDir {
			return entries[i].IsDir
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})
	return SSHFileList{
		Path:    resolved,
		Parent:  sftpParentPath(resolved),
		Home:    home,
		Entries: entries,
	}, nil
}

func (d *Daemon) SFTPMkdir(sessionID, rawDir, name string) error {
	_, client, err := d.sftpSessionClient(sessionID)
	if err != nil {
		return err
	}
	cleanName, err := validateSFTPName(name)
	if err != nil {
		return err
	}
	dir, _, err := d.sftpResolve(client, rawDir)
	if err != nil {
		return err
	}
	info, err := client.Stat(dir)
	if err != nil {
		return fmt.Errorf("目标目录不存在：%w", err)
	}
	if !info.IsDir() {
		return errors.New("目标不是目录")
	}
	if err := client.Mkdir(sftpJoin(dir, cleanName)); err != nil {
		return fmt.Errorf("新建文件夹失败：%w", err)
	}
	return nil
}

func (d *Daemon) SFTPRename(sessionID, rawPath, name string) error {
	_, client, err := d.sftpSessionClient(sessionID)
	if err != nil {
		return err
	}
	cleanName, err := validateSFTPName(name)
	if err != nil {
		return err
	}
	source, home, err := d.sftpResolve(client, rawPath)
	if err != nil {
		return err
	}
	if isSFTPRootPath(source) || strings.TrimRight(source, "/") == strings.TrimRight(home, "/") {
		return errors.New("不能重命名根目录或远程主目录")
	}
	parent := sftpParentPath(source)
	if parent == "" {
		return errors.New("不能重命名根目录")
	}
	target := sftpJoin(parent, cleanName)
	if target == source {
		return nil
	}
	if _, err := client.Lstat(target); err == nil {
		return errSFTPTargetExists
	}
	if err := client.Rename(source, target); err != nil {
		return fmt.Errorf("重命名失败：%w", err)
	}
	return nil
}

func (d *Daemon) SFTPDelete(sessionID, rawPath string, recursive bool) error {
	_, client, err := d.sftpSessionClient(sessionID)
	if err != nil {
		return err
	}
	target, home, err := d.sftpResolve(client, rawPath)
	if err != nil {
		return err
	}
	if isSFTPRootPath(target) || strings.TrimRight(target, "/") == strings.TrimRight(home, "/") {
		return errors.New("不能删除根目录或远程主目录")
	}
	info, err := client.Lstat(target)
	if err != nil {
		return fmt.Errorf("目标不存在：%w", err)
	}
	if info.IsDir() {
		if !recursive {
			children, readErr := client.ReadDir(target)
			if readErr != nil {
				return fmt.Errorf("读取目录失败：%w", readErr)
			}
			if len(children) > 0 {
				return errors.New("目录非空，需要确认递归删除")
			}
			if err := client.RemoveDirectory(target); err != nil {
				return fmt.Errorf("删除目录失败：%w", err)
			}
			return nil
		}
		if err := client.RemoveAll(target); err != nil {
			return fmt.Errorf("递归删除失败：%w", err)
		}
		return nil
	}
	if err := client.Remove(target); err != nil {
		return fmt.Errorf("删除文件失败：%w", err)
	}
	return nil
}

const maxSFTPUploadBytes int64 = 4 << 30

func (d *Daemon) SFTPUpload(ctx context.Context, sessionID, rawDir, name string, overwrite bool, body io.Reader) (int64, error) {
	_, client, err := d.sftpSessionClient(sessionID)
	if err != nil {
		return 0, err
	}
	cleanName, err := validateSFTPName(name)
	if err != nil {
		return 0, err
	}
	dir, _, err := d.sftpResolve(client, rawDir)
	if err != nil {
		return 0, err
	}
	info, err := client.Stat(dir)
	if err != nil {
		return 0, fmt.Errorf("目标目录不存在：%w", err)
	}
	if !info.IsDir() {
		return 0, errors.New("目标不是目录")
	}
	target := sftpJoin(dir, cleanName)
	if _, err := client.Lstat(target); err == nil && !overwrite {
		return 0, errSFTPTargetExists
	}
	tempPath := sftpJoin(dir, fmt.Sprintf(".%s.snet-upload-%s", cleanName, randomShortID()))
	remote, err := client.OpenFile(tempPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		return 0, fmt.Errorf("创建远程临时文件失败：%w", err)
	}
	cleanup := func() {
		_ = remote.Close()
		_ = client.Remove(tempPath)
	}
	buf := make([]byte, 64*1024)
	var written int64
	for {
		if ctx.Err() != nil {
			cleanup()
			return 0, ctx.Err()
		}
		n, readErr := body.Read(buf)
		if n > 0 {
			if written+int64(n) > maxSFTPUploadBytes {
				cleanup()
				return 0, errors.New("上传文件超过 4GB 限制")
			}
			if _, writeErr := remote.Write(buf[:n]); writeErr != nil {
				cleanup()
				return 0, fmt.Errorf("写入远程文件失败：%w", writeErr)
			}
			written += int64(n)
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			cleanup()
			return 0, fmt.Errorf("读取上传数据失败：%w", readErr)
		}
	}
	if err := remote.Close(); err != nil {
		_ = client.Remove(tempPath)
		return 0, fmt.Errorf("保存远程文件失败：%w", err)
	}
	if overwrite {
		if _, statErr := client.Lstat(target); statErr == nil {
			if removeErr := client.Remove(target); removeErr != nil {
				_ = client.Remove(tempPath)
				return 0, fmt.Errorf("覆盖目标文件失败：%w", removeErr)
			}
		}
	}
	if err := client.Rename(tempPath, target); err != nil {
		_ = client.Remove(tempPath)
		return 0, fmt.Errorf("完成上传失败：%w", err)
	}
	return written, nil
}

func (d *Daemon) SFTPOpenRead(sessionID, rawPath string) (*sftp.File, os.FileInfo, error) {
	_, client, err := d.sftpSessionClient(sessionID)
	if err != nil {
		return nil, nil, err
	}
	if strings.TrimSpace(rawPath) == "" {
		return nil, nil, errors.New("文件路径不能为空")
	}
	target, _, err := d.sftpResolve(client, rawPath)
	if err != nil {
		return nil, nil, err
	}
	info, err := client.Lstat(target)
	if err != nil {
		return nil, nil, fmt.Errorf("目标文件不存在：%w", err)
	}
	if info.IsDir() {
		return nil, nil, errors.New("不能下载目录")
	}
	file, err := client.Open(target)
	if err != nil {
		return nil, nil, fmt.Errorf("打开远程文件失败：%w", err)
	}
	return file, info, nil
}

func sftpContentDisposition(remotePath string) string {
	name := path.Base(strings.ReplaceAll(strings.TrimSpace(remotePath), "\\", "/"))
	if name == "" || name == "." || name == "/" {
		name = "download"
	}
	return fmt.Sprintf("attachment; filename=\"download\"; filename*=UTF-8''%s", url.PathEscape(name))
}

func (d *Daemon) registerSSHSFTPCtl(mux *http.ServeMux) {
	mux.HandleFunc("GET /ctl/ssh/sftp/list", func(w http.ResponseWriter, r *http.Request) {
		list, err := d.SFTPList(r.URL.Query().Get("sessionId"), r.URL.Query().Get("path"))
		if err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		writeCtlJSON(w, 200, list)
	})

	mux.HandleFunc("POST /ctl/ssh/sftp/mkdir", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			SessionID string `json:"sessionId"`
			Path      string `json:"path"`
			Name      string `json:"name"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if err := d.SFTPMkdir(req.SessionID, req.Path, req.Name); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("POST /ctl/ssh/sftp/rename", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			SessionID string `json:"sessionId"`
			Path      string `json:"path"`
			Name      string `json:"name"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if err := d.SFTPRename(req.SessionID, req.Path, req.Name); err != nil {
			if errors.Is(err, errSFTPTargetExists) {
				writeCtlErr(w, http.StatusConflict, err)
				return
			}
			writeCtlErr(w, 400, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("POST /ctl/ssh/sftp/delete", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			SessionID string `json:"sessionId"`
			Path      string `json:"path"`
			Recursive bool   `json:"recursive"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if err := d.SFTPDelete(req.SessionID, req.Path, req.Recursive); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("POST /ctl/ssh/sftp/upload", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		overwrite := q.Get("overwrite") == "1" || strings.EqualFold(q.Get("overwrite"), "true")
		body := http.MaxBytesReader(w, r.Body, maxSFTPUploadBytes)
		written, err := d.SFTPUpload(r.Context(), q.Get("sessionId"), q.Get("dir"), q.Get("name"), overwrite, body)
		if err != nil {
			if errors.Is(err, errSFTPTargetExists) {
				writeCtlErr(w, http.StatusConflict, err)
				return
			}
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				writeCtlErr(w, http.StatusRequestEntityTooLarge, errors.New("上传文件超过 4GB 限制"))
				return
			}
			writeCtlErr(w, 400, err)
			return
		}
		writeCtlJSON(w, 200, map[string]any{"name": q.Get("name"), "size": written})
	})

	mux.HandleFunc("GET /ctl/ssh/sftp/download", func(w http.ResponseWriter, r *http.Request) {
		rawPath := r.URL.Query().Get("path")
		file, info, err := d.SFTPOpenRead(r.URL.Query().Get("sessionId"), rawPath)
		if err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		defer file.Close()
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", sftpContentDisposition(rawPath))
		if info.Size() >= 0 {
			w.Header().Set("Content-Length", strconv.FormatInt(info.Size(), 10))
		}
		_, _ = io.Copy(w, file)
	})
}
