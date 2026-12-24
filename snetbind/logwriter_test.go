package snetbind

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCappedFileWriterRotatesAndStaysBounded(t *testing.T) {
	path := filepath.Join(t.TempDir(), "snetd.log")
	w, err := newCappedFileWriter(path, 64)
	if err != nil {
		t.Fatal(err)
	}
	line := strings.Repeat("a", 20) + "\n"
	for i := 0; i < 10; i++ {
		if _, err := w.Write([]byte(line)); err != nil {
			t.Fatal(err)
		}
	}
	active, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if active.Size() > 64 {
		t.Fatalf("active log size = %d, want <= 64", active.Size())
	}
	backup, err := os.Stat(path + ".1")
	if err != nil {
		t.Fatalf("expected rotated backup: %v", err)
	}
	if backup.Size() > 64 {
		t.Fatalf("backup log size = %d, want <= 64", backup.Size())
	}
	// Reopening an oversized file rotates it before new writes.
	if err := os.WriteFile(path, []byte(strings.Repeat("b", 128)), 0o600); err != nil {
		t.Fatal(err)
	}
	w2, err := newCappedFileWriter(path, 64)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w2.Write([]byte("fresh\n")); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "fresh\n" {
		t.Fatalf("reopened log = %q", data)
	}
}
