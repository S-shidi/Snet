package client

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/S-shidi/snet/shared/protocol"
)

type selfFileEntry struct {
	Name    string `json:"name"`
	IsDir   bool   `json:"isDir"`
	Size    int64  `json:"size"`
	ModTime int64  `json:"modTime"`
}

type selfFileList struct {
	Root    string          `json:"root"`
	Path    string          `json:"path"`
	Entries []selfFileEntry `json:"entries"`
}

func (d *Daemon) selfFilesRoot() (string, error) {
	root := d.fileTransferBaseDir()
	d.mu.RLock()
	custom := strings.TrimSpace(d.cfg.FileTransferDir)
	d.mu.RUnlock()
	if custom != "" {
		root = custom
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(abs, 0o755); err != nil {
		return "", fmt.Errorf("共享目录不可用：%w", err)
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("共享目录不可用：%w", err)
	}
	st, err := os.Stat(real)
	if err != nil || !st.IsDir() {
		return "", errors.New("共享路径不是文件夹")
	}
	return real, nil
}

func selfFilesWithin(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil || filepath.IsAbs(rel) {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)))
}

func selfFilesCleanRel(rel string) (string, error) {
	rel = strings.TrimSpace(rel)
	if rel == "" || rel == "." || rel == "/" {
		return "", nil
	}
	if strings.ContainsRune(rel, 0) {
		return "", errors.New("路径包含非法字符")
	}
	rel = strings.ReplaceAll(rel, "\\", "/")
	cleaned := filepath.Clean(filepath.FromSlash(rel))
	if filepath.IsAbs(cleaned) || cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(os.PathSeparator)) {
		return "", errors.New("路径超出共享目录")
	}
	if cleaned == "." {
		return "", nil
	}
	return cleaned, nil
}

// selfFilesResolveExisting resolves an existing path and guarantees that
// symlinks cannot escape the shared root.
func selfFilesResolveExisting(root, rel string) (relSlash, full string, info os.FileInfo, err error) {
	cleaned, err := selfFilesCleanRel(rel)
	if err != nil {
		return "", "", nil, err
	}
	cand := filepath.Join(root, cleaned)
	if !selfFilesWithin(root, cand) {
		return "", "", nil, errors.New("路径超出共享目录")
	}
	resolved, err := filepath.EvalSymlinks(cand)
	if err != nil {
		if os.IsNotExist(err) {
			return "", "", nil, errors.New("文件或目录不存在")
		}
		return "", "", nil, err
	}
	if !selfFilesWithin(root, resolved) {
		return "", "", nil, errors.New("路径超出共享目录")
	}
	info, err = os.Stat(resolved)
	if err != nil {
		return "", "", nil, err
	}
	return filepath.ToSlash(cleaned), resolved, info, nil
}

// selfFilesResolveParent resolves the parent directory of a target path and
// returns a lexical target path under that real parent.
func selfFilesResolveParent(root, rel string) (relSlash, full string, err error) {
	cleaned, err := selfFilesCleanRel(rel)
	if err != nil {
		return "", "", err
	}
	if cleaned == "" {
		return "", root, nil
	}
	if cleaned == "." {
		return "", root, nil
	}
	cand := filepath.Join(root, cleaned)
	if !selfFilesWithin(root, cand) {
		return "", "", errors.New("路径超出共享目录")
	}
	parent := filepath.Dir(cand)
	parentReal, err := filepath.EvalSymlinks(parent)
	if err != nil {
		if os.IsNotExist(err) {
			return "", "", errors.New("目标目录不存在")
		}
		return "", "", err
	}
	if !selfFilesWithin(root, parentReal) {
		return "", "", errors.New("路径超出共享目录")
	}
	base := filepath.Base(cand)
	if base == "" || base == "." || base == ".." || strings.ContainsAny(base, `/\`) {
		return "", "", errors.New("无效的文件名")
	}
	return filepath.ToSlash(cleaned), filepath.Join(parentReal, base), nil
}

func validSelfEntryName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) || strings.ContainsRune(name, 0) {
		return "", errors.New("文件名无效")
	}
	if len(name) > protocol.FileTransferMaxNameBytes {
		return "", errors.New("文件名过长")
	}
	return name, nil
}

func (d *Daemon) SelfFilesList(rel string) (selfFileList, error) {
	root, err := d.selfFilesRoot()
	if err != nil {
		return selfFileList{}, err
	}
	relSlash, full, info, err := selfFilesResolveExisting(root, rel)
	if err != nil {
		return selfFileList{}, err
	}
	if !info.IsDir() {
		return selfFileList{}, errors.New("路径不是文件夹")
	}
	items, err := os.ReadDir(full)
	if err != nil {
		return selfFileList{}, err
	}
	entries := make([]selfFileEntry, 0, len(items))
	for _, item := range items {
		entryPath := filepath.Join(full, item.Name())
		ei, err := os.Stat(entryPath)
		if err != nil {
			continue
		}
		if !selfFilesWithin(root, entryPath) && item.Type()&os.ModeSymlink != 0 {
			continue
		}
		if item.Type()&os.ModeSymlink != 0 {
			resolved, err := filepath.EvalSymlinks(entryPath)
			if err != nil || !selfFilesWithin(root, resolved) {
				continue
			}
		}
		entries = append(entries, selfFileEntry{
			Name:    item.Name(),
			IsDir:   ei.IsDir(),
			Size:    ei.Size(),
			ModTime: ei.ModTime().Unix(),
		})
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsDir != entries[j].IsDir {
			return entries[i].IsDir
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})
	return selfFileList{Root: root, Path: relSlash, Entries: entries}, nil
}

func (d *Daemon) SelfFilesMkdir(rel, name string) error {
	root, err := d.selfFilesRoot()
	if err != nil {
		return err
	}
	_, dirFull, _, err := selfFilesResolveExisting(root, rel)
	if err != nil {
		return err
	}
	st, err := os.Stat(dirFull)
	if err != nil || !st.IsDir() {
		return errors.New("目标目录不存在")
	}
	validName, err := validSelfEntryName(name)
	if err != nil {
		return err
	}
	full := filepath.Join(dirFull, validName)
	if !selfFilesWithin(root, full) {
		return errors.New("路径超出共享目录")
	}
	if _, err := os.Lstat(full); err == nil {
		return errors.New("同名文件或文件夹已存在")
	}
	return os.Mkdir(full, 0o755)
}

func (d *Daemon) SelfFilesRename(rel, name string) error {
	root, err := d.selfFilesRoot()
	if err != nil {
		return err
	}
	relSlash, full, err := selfFilesResolveParent(root, rel)
	if err != nil {
		return err
	}
	if relSlash == "" {
		return errors.New("不能重命名共享根目录")
	}
	if _, err := os.Lstat(full); err != nil {
		return errors.New("文件或目录不存在")
	}
	validName, err := validSelfEntryName(name)
	if err != nil {
		return err
	}
	parent := filepath.Dir(full)
	dest := filepath.Join(parent, validName)
	if dest == full {
		return nil
	}
	if _, err := os.Lstat(dest); err == nil {
		return errors.New("同名文件或文件夹已存在")
	}
	if !selfFilesWithin(root, dest) {
		return errors.New("路径超出共享目录")
	}
	return os.Rename(full, dest)
}

func (d *Daemon) SelfFilesDelete(rel string) error {
	root, err := d.selfFilesRoot()
	if err != nil {
		return err
	}
	relSlash, full, err := selfFilesResolveParent(root, rel)
	if err != nil {
		return err
	}
	if relSlash == "" {
		return errors.New("不能删除共享根目录")
	}
	info, err := os.Lstat(full)
	if err != nil {
		return errors.New("文件或目录不存在")
	}
	if info.IsDir() && info.Mode()&os.ModeSymlink == 0 {
		return os.RemoveAll(full)
	}
	return os.Remove(full)
}

func (d *Daemon) registerSelfFilesCtl(mux *http.ServeMux) {
	mux.HandleFunc("GET /ctl/self-files", func(w http.ResponseWriter, r *http.Request) {
		list, err := d.SelfFilesList(r.URL.Query().Get("path"))
		if err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		writeCtlJSON(w, 200, list)
	})

	mux.HandleFunc("GET /ctl/self-files/download", func(w http.ResponseWriter, r *http.Request) {
		root, err := d.selfFilesRoot()
		if err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		_, full, info, err := selfFilesResolveExisting(root, r.URL.Query().Get("path"))
		if err != nil {
			writeCtlErr(w, 404, err)
			return
		}
		if info.IsDir() {
			writeCtlErr(w, 400, errors.New("不能下载文件夹"))
			return
		}
		f, err := os.Open(full)
		if err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		defer f.Close()
		w.Header().Set("Content-Type", mimeForPath(full))
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": info.Name()}))
		w.Header().Set("Cache-Control", "no-store")
		http.ServeContent(w, r, info.Name(), info.ModTime(), f)
	})

	mux.HandleFunc("POST /ctl/self-files/upload", func(w http.ResponseWriter, r *http.Request) {
		root, err := d.selfFilesRoot()
		if err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		relSlash, dirFull, info, err := selfFilesResolveExisting(root, r.URL.Query().Get("path"))
		if err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if !info.IsDir() {
			writeCtlErr(w, 400, errors.New("目标路径不是文件夹"))
			return
		}
		mr, err := r.MultipartReader()
		if err != nil {
			writeCtlErr(w, 400, errors.New("请使用 multipart/form-data 上传文件"))
			return
		}
		limits := d.fileTransferLimits()
		var total int64
		var uploaded []string
		reserved := map[string]bool{}
		var created []string
		cleanup := func() {
			for _, p := range created {
				_ = os.Remove(p)
			}
		}
		for {
			part, err := mr.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				cleanup()
				writeCtlErr(w, 400, fmt.Errorf("读取上传内容失败：%w", err))
				return
			}
			if part.FileName() == "" {
				_, _ = io.Copy(io.Discard, io.LimitReader(part, 64*1024))
				_ = part.Close()
				continue
			}
			if len(uploaded) >= protocol.FileTransferMaxFiles {
				_ = part.Close()
				cleanup()
				writeCtlErr(w, 400, fmt.Errorf("一次最多上传 %d 个文件", protocol.FileTransferMaxFiles))
				return
			}
			name := protocol.SanitizeFileTransferName(part.FileName())
			if name == "" {
				_ = part.Close()
				continue
			}
			dest := uniqueDestination(dirFull, name, reserved)
			tmp, err := os.CreateTemp(dirFull, ".snet-upload-*")
			if err != nil {
				_ = part.Close()
				cleanup()
				writeCtlErr(w, 500, fmt.Errorf("创建上传文件失败：%w", err))
				return
			}
			tmpName := tmp.Name()
			n, copyErr := io.Copy(tmp, io.LimitReader(part, limits.MaxFileBytes+1))
			closeErr := tmp.Close()
			_ = part.Close()
			if copyErr != nil || closeErr != nil || n > limits.MaxFileBytes {
				_ = os.Remove(tmpName)
				cleanup()
				if n > limits.MaxFileBytes {
					writeCtlErr(w, 413, fmt.Errorf("文件超过单文件大小上限（%s）", formatFileTransferBytes(limits.MaxFileBytes)))
				} else if copyErr != nil {
					writeCtlErr(w, 500, fmt.Errorf("保存上传文件失败：%w", copyErr))
				} else {
					writeCtlErr(w, 500, fmt.Errorf("保存上传文件失败：%w", closeErr))
				}
				return
			}
			if total+n > limits.MaxTotalBytes {
				_ = os.Remove(tmpName)
				cleanup()
				writeCtlErr(w, 413, fmt.Errorf("本次上传总大小超过上限（%s）", formatFileTransferBytes(limits.MaxTotalBytes)))
				return
			}
			if err := os.Rename(tmpName, dest); err != nil {
				_ = os.Remove(tmpName)
				cleanup()
				writeCtlErr(w, 500, fmt.Errorf("保存上传文件失败：%w", err))
				return
			}
			total += n
			uploaded = append(uploaded, filepath.Base(dest))
			created = append(created, dest)
		}
		writeCtlJSON(w, 200, map[string]any{"path": relSlash, "uploaded": uploaded})
	})

	mux.HandleFunc("POST /ctl/self-files/mkdir", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Path string `json:"path"`
			Name string `json:"name"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if err := d.SelfFilesMkdir(req.Path, req.Name); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("POST /ctl/self-files/rename", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Path string `json:"path"`
			Name string `json:"name"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if err := d.SelfFilesRename(req.Path, req.Name); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("POST /ctl/self-files/delete", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Path string `json:"path"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		if err := d.SelfFilesDelete(req.Path); err != nil {
			writeCtlErr(w, 400, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}
