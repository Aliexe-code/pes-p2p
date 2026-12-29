package coop

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeSave(t *testing.T, dir string) {
	t.Helper()
	for name, data := range map[string]string{"FL01.bin": "career", "EDIT.bin": "edit", "OTHER.txt": "x"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestConfigRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	cfg := Config{Player: "Ali", SaveDir: dir, SyncDir: dir}
	if err := SaveConfig(path, cfg); err != nil {
		t.Fatal(err)
	}
	got, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.Player != cfg.Player || got.SaveDir != cfg.SaveDir || got.ID == "" {
		t.Fatalf("got %+v want %+v with generated ID", got, cfg)
	}
	again, _ := LoadConfig(path)
	if again.ID != got.ID {
		t.Fatal("install ID not stable across loads")
	}
}

func TestLockLifecycleAndConflict(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 30, 1, 0, 0, 0, time.UTC)
	lk, err := AcquireLock(dir, "Ali", now, false)
	if err != nil {
		t.Fatal(err)
	}
	if lk.Owner != "Ali" || !lk.AcquiredAt.Equal(now) {
		t.Fatalf("bad lock %+v", lk)
	}
	if _, err := AcquireLock(dir, "Friend", now.Add(time.Hour), false); err == nil {
		t.Fatal("expected conflict")
	}
	// Owner re-lock refreshes.
	if _, err := AcquireLock(dir, "Ali", now.Add(2*time.Hour), false); err != nil {
		t.Fatal(err)
	}
	if err := ReleaseLock(dir, "Friend", false); err == nil {
		t.Fatal("non-owner unlock should fail")
	}
	if err := ReleaseLock(dir, "Ali", false); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := ReadLock(dir); err != nil || ok {
		t.Fatalf("lock should be gone ok=%v err=%v", ok, err)
	}
}

func TestStaleLockDetectionAndTakeover(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 30, 1, 0, 0, 0, time.UTC)
	if _, err := AcquireLock(dir, "Ali", now, false); err != nil {
		t.Fatal(err)
	}
	lk, ok, err := ReadLock(dir)
	if err != nil || !ok {
		t.Fatal(err, ok)
	}
	if !lk.Stale(now.Add(StaleAfter + time.Minute)) {
		t.Fatal("expected stale")
	}
	if lk.Stale(now.Add(time.Hour)) {
		t.Fatal("fresh lock reported stale")
	}
	got, err := AcquireLock(dir, "Friend", now.Add(StaleAfter+time.Minute), false)
	if err != nil {
		t.Fatal(err)
	}
	if got.Owner != "Friend" {
		t.Fatalf("takeover failed %+v", got)
	}
}

func TestBackupCopiesOnlySaveFilesWithManifest(t *testing.T) {
	dir := t.TempDir()
	writeSave(t, dir)
	now := time.Date(2026, 12, 30, 1, 2, 3, 0, time.UTC)
	dest, manifest, err := Backup(dir, filepath.Join(dir, "backups"), "before-derby", now)
	if err != nil {
		t.Fatal(err)
	}
	if len(manifest.Files) != 2 {
		t.Fatalf("manifest files = %d", len(manifest.Files))
	}
	for _, name := range []string{"FL01.bin", "EDIT.bin", "manifest.json"} {
		if _, err := os.Stat(filepath.Join(dest, name)); err != nil {
			t.Fatal(name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dest, "OTHER.txt")); !os.IsNotExist(err) {
		t.Fatal("OTHER.txt should not be backed up")
	}
}

func TestHashAndCompare(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	writeSave(t, a)
	writeSave(t, b)
	diffs, err := CompareDirs(a, b)
	if err != nil {
		t.Fatal(err)
	}
	if len(diffs) != 0 {
		t.Fatalf("identical dirs diff: %+v", diffs)
	}
	if err := os.WriteFile(filepath.Join(b, "FL01.bin"), []byte("changed"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(b, "EDIT.bin")); err != nil {
		t.Fatal(err)
	}
	diffs, err = CompareDirs(a, b)
	if err != nil {
		t.Fatal(err)
	}
	if len(diffs) != 2 {
		t.Fatalf("want 2 diffs got %+v", diffs)
	}
}

func TestDoctorReportsMissingSave(t *testing.T) {
	dir := t.TempDir()
	checks := Doctor(Config{Player: "Ali", SaveDir: dir, SyncDir: dir})
	found := false
	for _, c := range checks {
		if c.Name == "master-league-save" && !c.OK {
			found = true
		}
	}
	if !found {
		t.Fatalf("doctor should flag missing FL save: %+v", checks)
	}
	writeSave(t, dir)
	for _, c := range Doctor(Config{Player: "Ali", SaveDir: dir, SyncDir: dir}) {
		if c.Name == "master-league-save" && !c.OK {
			t.Fatal("save present but doctor failed")
		}
	}
}

func TestDoctorNetplayStack(t *testing.T) {
	dir := t.TempDir()
	writeSave(t, dir)
	checks := Doctor(Config{Player: "Ali", SaveDir: dir, SyncDir: dir})
	byName := map[string]Check{}
	for _, c := range checks {
		byName[c.Name] = c
		for _, banned := range []string{"parsec", "rubylight", "nightjar", "sunshine", "moonlight", "tailscale"} {
			if c.Name == banned {
				t.Fatalf("streaming tool %s must not be recommended; netplay is direct P2P", banned)
			}
		}
	}
	for _, name := range []string{"vigembus", "xinput", "pes2013"} {
		c, ok := byName[name]
		if !ok {
			t.Fatalf("doctor missing %s check: %+v", name, checks)
		}
		if c.Detail == "" {
			t.Fatalf("%s check needs friendly guidance", name)
		}
	}
	for _, want := range []string{"ViGEmBus", "other player", "Fix if missing"} {
		if got := byName["vigembus"].Detail; !strings.Contains(got, want) {
			t.Fatalf("vigembus detail %q missing %q", got, want)
		}
	}
}
