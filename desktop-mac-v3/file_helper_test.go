package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHelperSanitizeName(t *testing.T) {
	cases := map[string]string{
		"../../etc/passwd": "passwd",
		"..\\..\\evil.txt": "evil.txt",
		"  report.  ":      "report",
		"CON.txt":          "_CON.txt",
		"a\x00b\nc.txt":    "a_b_c.txt",
		"文件🙂.txt":          "文件🙂.txt",
	}
	for in, want := range cases {
		if got := helperSanitizeName(in); got != want {
			t.Errorf("helperSanitizeName(%q) = %q, want %q", in, got, want)
		}
	}
	long := strings.Repeat("文件", 100) + ".txt"
	got := helperSanitizeName(long)
	if len(got) > 255 || !strings.HasSuffix(got, ".txt") {
		t.Fatalf("long sanitized name len=%d suffix=%q", len(got), filepath.Ext(got))
	}
}

func TestHelperUniqueDestination(t *testing.T) {
	dir := t.TempDir()
	existing := filepath.Join(dir, "photo.jpg")
	if err := os.WriteFile(existing, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	reserved := map[string]bool{}
	got := helperUniqueDestination(dir, "photo.jpg", reserved)
	if got == existing || filepath.Base(got) != "photo (1).jpg" {
		t.Fatalf("unique destination = %q", got)
	}
}

func TestHelperCleanupStaleTemp(t *testing.T) {
	dir := t.TempDir()
	oldDir := filepath.Join(dir, ".snet-ft-old")
	newDir := filepath.Join(dir, ".snet-ft-new")
	otherDir := filepath.Join(dir, "keep")
	for _, p := range []string{oldDir, newDir, otherDir} {
		if err := os.MkdirAll(p, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().Add(-3 * time.Hour)
	if err := os.Chtimes(oldDir, old, old); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(otherDir, old, old); err != nil {
		t.Fatal(err)
	}
	helperCleanupStaleTemp(dir)
	if _, err := os.Stat(oldDir); !os.IsNotExist(err) {
		t.Fatalf("old temp dir survived: %v", err)
	}
	for _, p := range []string{newDir, otherDir} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("temp dir %s removed unexpectedly: %v", p, err)
		}
	}
}
