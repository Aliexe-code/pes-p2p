package coop

import (
	"os"
	"path/filepath"
	"testing"
)

// The temp-file + rename pattern must replace an existing
// destination on every OS (Windows os.Rename cannot).
func TestRenameReplaceOverwritesExisting(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "FL01.bin")
	src := dst + ".pescoop-tmp"
	if err := os.WriteFile(dst, []byte("old career"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src, []byte("new career"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := renameReplace(src, dst); err != nil {
		t.Fatalf("renameReplace over existing file: %v", err)
	}
	got, err := os.ReadFile(dst)
	if err != nil || string(got) != "new career" {
		t.Fatalf("dst = %q, err %v", got, err)
	}
	if _, err := os.Stat(src); !os.IsNotExist(err) {
		t.Fatalf("src should be gone, stat err %v", err)
	}
	// And into a fresh destination.
	src2 := filepath.Join(dir, "tmp2")
	os.WriteFile(src2, []byte("x"), 0o600)
	if err := renameReplace(src2, filepath.Join(dir, "fresh.bin")); err != nil {
		t.Fatalf("renameReplace to fresh dst: %v", err)
	}
}
