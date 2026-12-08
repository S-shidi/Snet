package client

import (
	"archive/tar"
	"compress/gzip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTestOverlay(t *testing.T, entries []struct {
	name string
	data string
	mode int64
	link string
}) string {
	t.Helper()
	dir := t.TempDir()
	archive := filepath.Join(dir, "overlay.tar.gz")
	f, err := os.Create(archive)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		hdr := &tar.Header{Name: e.name, Mode: e.mode, Size: int64(len(e.data)), Typeflag: tar.TypeReg}
		if e.link != "" {
			hdr.Typeflag = tar.TypeSymlink
			hdr.Linkname = e.link
			hdr.Size = 0
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if e.link == "" {
			if _, err := tw.Write([]byte(e.data)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return archive
}

func validOverlayEntries() []struct {
	name string
	data string
	mode int64
	link string
} {
	manifest := `{"schema":1,"version":"1.3.9","target":"wankecloud-s805","arch":"armv7","kind":"overlay-procd"}`
	return []struct {
		name string
		data string
		mode int64
		link string
	}{
		{"manifest.json", manifest, 0o644, ""},
		{"usr/bin/snetd", "#!/bin/sh\necho 1.3.9\n", 0o755, ""},
		{"usr/bin/snetctl", "#!/bin/sh\necho 1.3.9\n", 0o755, ""},
		{"www/snet/app.js", "app", 0o644, ""},
		{"www/snet/index.html", "html", 0o644, ""},
		{"www/snet/styles.css", "css", 0o644, ""},
	}
}

func TestExtractFirmwareOverlay(t *testing.T) {
	archive := writeTestOverlay(t, validOverlayEntries())
	stage := t.TempDir()

	m, err := extractFirmwareOverlay(archive, stage)
	if err != nil {
		t.Fatalf("extractFirmwareOverlay failed: %v", err)
	}
	if m.Version != "1.3.9" || m.Target != "wankecloud-s805" || m.Kind != "overlay-procd" {
		t.Fatalf("unexpected manifest: %+v", m)
	}
	st, err := os.Stat(filepath.Join(stage, "usr/bin/snetd"))
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o755 {
		t.Fatalf("snetd mode = %o, want 755", st.Mode().Perm())
	}
}

func TestExtractFirmwareOverlayRejectsTraversal(t *testing.T) {
	entries := validOverlayEntries()
	entries = append(entries, struct {
		name string
		data string
		mode int64
		link string
	}{"../evil", "x", 0o644, ""})
	archive := writeTestOverlay(t, entries)
	if _, err := extractFirmwareOverlay(archive, t.TempDir()); err == nil {
		t.Fatal("expected path traversal to be rejected")
	}
}

func TestExtractFirmwareOverlayRejectsSymlink(t *testing.T) {
	entries := validOverlayEntries()
	entries = append(entries, struct {
		name string
		data string
		mode int64
		link string
	}{"www/snet/app.js", "", 0o777, "/etc/passwd"})
	archive := writeTestOverlay(t, entries)
	if _, err := extractFirmwareOverlay(archive, t.TempDir()); err == nil {
		t.Fatal("expected symlink to be rejected")
	}
}

func TestExtractFirmwareOverlayRequiresManifest(t *testing.T) {
	entries := validOverlayEntries()[1:]
	archive := writeTestOverlay(t, entries)
	if _, err := extractFirmwareOverlay(archive, t.TempDir()); err == nil {
		t.Fatal("expected missing manifest to be rejected")
	}
}

func TestFirmwarePathAllowed(t *testing.T) {
	allowed := []string{
		"manifest.json",
		"usr/bin/snetd",
		"usr/bin/snetctl",
		"www/snet/app.js",
		"www/snet/index.html",
		"www/snet/styles.css",
		"www/snet/snet-logo.svg",
	}
	for _, p := range allowed {
		if !firmwarePathAllowed(p) {
			t.Errorf("expected %q to be allowed", p)
		}
	}
	denied := []string{
		"../etc/passwd",
		"/etc/passwd",
		"usr/bin/other",
		"www/snet/other.js",
		"manifest.json/x",
	}
	for _, p := range denied {
		if firmwarePathAllowed(p) {
			t.Errorf("expected %q to be denied", p)
		}
	}
}

func TestSafeVersion(t *testing.T) {
	if got := safeVersion("1.3.9-test2"); got != "1.3.9-test2" {
		t.Fatalf("safeVersion = %q", got)
	}
	if got := safeVersion("../bad version"); strings.ContainsAny(got, "/ ") {
		t.Fatalf("safeVersion kept unsafe characters: %q", got)
	}
}

func TestExtractFirmwareOverlayWithDirectoryEntries(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "overlay.tar.gz")
	f, err := os.Create(archive)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	dirs := []string{"usr/", "usr/bin/", "www/", "www/snet/"}
	for _, d := range dirs {
		if err := tw.WriteHeader(&tar.Header{Name: d, Mode: 0o755, Typeflag: tar.TypeDir}); err != nil {
			t.Fatal(err)
		}
	}
	for _, e := range validOverlayEntries() {
		if err := tw.WriteHeader(&tar.Header{Name: e.name, Mode: e.mode, Size: int64(len(e.data)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(e.data)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	if _, err := extractFirmwareOverlay(archive, t.TempDir()); err != nil {
		t.Fatalf("directory entries must be accepted: %v", err)
	}
}

func TestIsBusyUpgradeState(t *testing.T) {
	busy := []string{"downloading", "verifying", "installing", "restarting"}
	for _, s := range busy {
		if !isBusyUpgradeState(s) {
			t.Errorf("expected %q to be busy", s)
		}
	}
	idle := []string{"", "idle", "ready", "success", "error"}
	for _, s := range idle {
		if isBusyUpgradeState(s) {
			t.Errorf("expected %q not to be busy", s)
		}
	}
}
