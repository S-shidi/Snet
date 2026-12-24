package snetbind

import (
	"os"
	"sync"
)

// cappedFileWriter keeps the Android diagnostic log bounded across long
// daemon sessions. When the active file reaches max bytes it is rotated to a
// single backup and a fresh file is started.
type cappedFileWriter struct {
	mu   sync.Mutex
	path string
	file *os.File
	size int64
	max  int64
}

func newCappedFileWriter(path string, max int64) (*cappedFileWriter, error) {
	if max <= 0 {
		max = 8 << 20
	}
	w := &cappedFileWriter{path: path, max: max}
	if err := w.openLocked(); err != nil {
		return nil, err
	}
	if w.size >= w.max {
		if err := w.rotateLocked(); err != nil {
			_ = w.file.Close()
			return nil, err
		}
	}
	return w, nil
}

func (w *cappedFileWriter) openLocked() error {
	f, err := os.OpenFile(w.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	w.file = f
	w.size = 0
	if st, err := f.Stat(); err == nil {
		w.size = st.Size()
	}
	return nil
}

func (w *cappedFileWriter) rotateLocked() error {
	if w.file != nil {
		_ = w.file.Close()
		w.file = nil
	}
	backup := w.path + ".1"
	_ = os.Remove(backup)
	if err := os.Rename(w.path, backup); err != nil && !os.IsNotExist(err) {
		// Fall back to truncating in place if rotating is not possible.
		f, oerr := os.OpenFile(w.path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
		if oerr != nil {
			return oerr
		}
		w.file = f
		w.size = 0
		return nil
	}
	return w.openLocked()
}

func (w *cappedFileWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.file == nil {
		if err := w.openLocked(); err != nil {
			return 0, err
		}
	}
	if w.size > 0 && w.size+int64(len(p)) > w.max {
		if err := w.rotateLocked(); err != nil {
			return 0, err
		}
	}
	n, err := w.file.Write(p)
	w.size += int64(n)
	return n, err
}
