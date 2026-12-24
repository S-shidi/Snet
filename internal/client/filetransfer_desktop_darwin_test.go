//go:build darwin

package client

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPathWithinRootAndHelperPathValidation(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if !pathWithinRoot(root, filepath.Join(root, "a", "b.txt")) {
		t.Fatal("child path should be within root")
	}
	if pathWithinRoot(root, outside) || pathWithinRoot(root, filepath.Join(root, "..", "other")) {
		t.Fatal("outside path accepted")
	}
	staged := filepath.Join(root, "stage-1", "file.bin")
	if err := os.MkdirAll(filepath.Dir(staged), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(staged, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := validateStagedPathsFromHelper([]string{staged}, root); err != nil {
		t.Fatalf("valid staged path rejected: %v", err)
	}
	bad := filepath.Join(outside, "evil.bin")
	if err := os.WriteFile(bad, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := validateStagedPathsFromHelper([]string{bad}, root); err == nil {
		t.Fatal("outside staged path accepted")
	}
	link := filepath.Join(root, "stage-1", "link.bin")
	if err := os.Symlink(bad, link); err != nil {
		t.Fatal(err)
	}
	if err := validateStagedPathsFromHelper([]string{link}, root); err == nil {
		t.Fatal("symlink staged path accepted")
	}

	saveDir := t.TempDir()
	saved := filepath.Join(saveDir, "ok.txt")
	if err := os.WriteFile(saved, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := validateSavedPathsFromHelper([]string{saved}, saveDir); err != nil {
		t.Fatalf("valid saved path rejected: %v", err)
	}
	if err := validateSavedPathsFromHelper([]string{bad}, saveDir); err == nil {
		t.Fatal("outside saved path accepted")
	}
}
