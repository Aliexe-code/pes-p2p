package coop

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestValidateSetup(t *testing.T) {
	save := t.TempDir()
	// Exists but no PES files: allowed, with a clear hint.
	warnings, err := ValidateSetup(Config{Player: "Ali", SaveDir: save})
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "FL*.bin") {
		t.Fatalf("warnings: %v", warnings)
	}
	os.WriteFile(filepath.Join(save, "EDIT.bin"), []byte("x"), 0o600)
	if warnings, err = ValidateSetup(Config{Player: "Ali", SaveDir: save}); err != nil || len(warnings) != 0 {
		t.Fatalf("with save file: warnings=%v err=%v", warnings, err)
	}
	if _, err := ValidateSetup(Config{Player: "Ali", SaveDir: filepath.Join(save, "nope")}); err == nil ||
		!strings.Contains(err.Error(), "Fix:") {
		t.Fatalf("missing save dir should explain fix: %v", err)
	}
	if _, err := ValidateSetup(Config{SaveDir: save}); err == nil {
		t.Fatal("missing player should fail")
	}
	if _, err := ValidateSetup(Config{Player: "Ali", SaveDir: save, SyncDir: filepath.Join(save, "nope")}); err == nil {
		t.Fatal("missing sync dir should fail")
	}
}

func TestUpdateAndResetConfigKeepBackup(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	oldSave, newSave := t.TempDir(), t.TempDir()
	if err := SaveConfig(path, Config{Player: "Ali", SaveDir: oldSave}); err != nil {
		t.Fatal(err)
	}
	before, _ := LoadConfig(path)
	now := time.Date(2026, 12, 30, 2, 0, 0, 0, time.UTC)
	backup, err := UpdateConfig(path, Config{Player: "Ali", SaveDir: newSave}, now)
	if err != nil {
		t.Fatal(err)
	}
	got, err := LoadConfig(path)
	if err != nil || got.SaveDir != newSave || got.ID != before.ID {
		t.Fatalf("updated: %+v err=%v", got, err)
	}
	if data, err := os.ReadFile(backup); err != nil || !strings.Contains(string(data), oldSave) {
		t.Fatalf("backup %s: %v %s", backup, err, data)
	}
	backup2, err := ResetConfig(path, now.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("config should be gone: %v", err)
	}
	if _, err := os.Stat(backup2); err != nil {
		t.Fatalf("reset backup: %v", err)
	}
	if _, err := ResetConfig(path, now); err == nil || !strings.Contains(err.Error(), "Fix:") {
		t.Fatalf("reset when not set up: %v", err)
	}
}
