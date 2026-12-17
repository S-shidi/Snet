package client

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLogTextReadsDaemonLogAndStartupLog(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.json")
	if err := os.WriteFile(filepath.Join(dir, "daemon.log"), []byte("daemon line 1\ndaemon line 2\ndaemon line 3\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Snet-startup.log"), []byte("gui startup line\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	d := NewDaemonAt(&Config{}, configPath)
	got := d.logText(2)
	for _, want := range []string{"daemon.log", "daemon line 2", "daemon line 3", "Snet-startup.log", "gui startup line"} {
		if !strings.Contains(got, want) {
			t.Fatalf("logText missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "daemon line 1") {
		t.Fatalf("tail limit not applied:\n%s", got)
	}
}

func TestLogTextExplicitPathAndRingFallback(t *testing.T) {
	dir := t.TempDir()
	explicit := filepath.Join(dir, "service.log")
	if err := os.WriteFile(explicit, []byte("explicit service line\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	d := NewDaemonAt(&Config{}, filepath.Join(dir, "config.json"))
	d.SetLogFilePath(explicit)
	if got := d.logText(10); !strings.Contains(got, "explicit service line") {
		t.Fatalf("explicit log missing: %q", got)
	}
	// No readable files -> ring fallback.
	d2 := NewDaemonAt(&Config{}, filepath.Join(t.TempDir(), "config.json"))
	old := LogTail(1)
	_, _ = LogWriter().Write([]byte("ring fallback line\n"))
	if got := d2.logText(10); !strings.Contains(got, "ring fallback line") {
		t.Fatalf("ring fallback missing: %q (old=%q)", got, old)
	}
}
