package coop

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Integration: two players, one shared folder, full session cycle.
func TestTwoPlayerSessionCycle(t *testing.T) {
	save, sync := t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(save, "FL01.bin"), []byte("week1"), 0o600)
	now := time.Date(2026, 12, 30, 20, 0, 0, 0, time.UTC)
	if _, err := AcquireLock(sync, "Ali", now, false); err != nil {
		t.Fatal(err)
	}
	if _, err := AcquireLock(sync, "Friend", now, false); err == nil ||
		!strings.Contains(err.Error(), "Fix:") {
		t.Fatalf("conflict must explain fix: %v", err)
	}
	if _, _, err := Backup(save, filepath.Join(sync, "backups"), "before derby!", now); err != nil {
		t.Fatal(err)
	}
	if err := ReleaseLock(sync, "Friend", false); err == nil {
		t.Fatal("non-owner release must fail")
	}
	if err := ReleaseLock(sync, "Ali", false); err != nil {
		t.Fatal(err)
	}
	if _, err := AcquireLock(sync, "Friend", now, false); err != nil {
		t.Fatal(err)
	}
	// Stale takeover after 6h.
	if _, err := AcquireLock(sync, "Ali", now.Add(7*time.Hour), false); err != nil {
		t.Fatalf("stale takeover: %v", err)
	}
}

func TestEdgeCasesFriendlyErrors(t *testing.T) {
	dir := t.TempDir()
	if _, _, err := Backup(dir, dir, "", time.Now()); err == nil ||
		!strings.Contains(err.Error(), "Fix:") {
		t.Fatalf("empty backup: %v", err)
	}
	os.WriteFile(filepath.Join(dir, "pescoop.lock.json"), []byte("{broken"), 0o600)
	if _, _, err := ReadLock(dir); err == nil || !strings.Contains(err.Error(), "Fix:") {
		t.Fatalf("corrupt lock: %v", err)
	}
	if _, err := LoadConfig(filepath.Join(dir, "nope.json")); err == nil ||
		!strings.Contains(err.Error(), "Fix:") {
		t.Fatalf("missing config: %v", err)
	}
}

// Concurrency determinism: many files hashed/copied in parallel,
// result must be complete and identical every run (race detector on).
func TestParallelManifestAndBackup(t *testing.T) {
	save := t.TempDir()
	for i := 0; i < 40; i++ {
		os.WriteFile(filepath.Join(save, fmt.Sprintf("FL%02d.bin", i)),
			[]byte(strings.Repeat("x", 1000+i)), 0o600)
	}
	m1, err := ManifestFor(save, time.Now())
	if err != nil || len(m1.Files) != 40 {
		t.Fatalf("manifest: %v %d", err, len(m1.Files))
	}
	dest, m2, err := Backup(save, t.TempDir(), "many", time.Now())
	if err != nil || len(m2.Files) != 40 {
		t.Fatalf("backup: %v", err)
	}
	diffs, err := CompareDirs(save, dest)
	if err != nil || len(diffs) != 0 {
		t.Fatalf("compare backup: %v %v", diffs, err)
	}
}
