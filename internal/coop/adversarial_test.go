package coop

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSameDisplayNameDifferentInstallsCannotShareLock(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	if _, err := AcquireLockAs(dir, "Ali", "install-a", now, false); err != nil {
		t.Fatal(err)
	}
	if _, err := AcquireLockAs(dir, "Ali", "install-b", now, false); err == nil {
		t.Fatal("same display name bypassed lock")
	}
	if err := ReleaseLockAs(dir, "Ali", "install-b", false); err == nil {
		t.Fatal("same display name released other's lock")
	}
}

func TestSaveFilesSkipsSymlinks(t *testing.T) {
	dir := t.TempDir()
	secret := filepath.Join(dir, "secret.txt")
	os.WriteFile(secret, []byte("secret"), 0o600)
	if err := os.Symlink(secret, filepath.Join(dir, "EDIT.bin")); err != nil {
		t.Skip(err)
	}
	os.WriteFile(filepath.Join(dir, "FL01.bin"), []byte("save"), 0o600)
	names, err := SaveFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(names) != 1 || names[0] != "FL01.bin" {
		t.Fatalf("names=%v, symlink must be skipped", names)
	}
}

func TestSessionPullPropagatesDeletionsAndVerifies(t *testing.T) {
	root := t.TempDir()
	ali := Config{Player: "Ali", ID: "a", SaveDir: filepath.Join(root, "ali"), SyncDir: filepath.Join(root, "shared")}
	friend := Config{Player: "Friend", ID: "b", SaveDir: filepath.Join(root, "friend"), SyncDir: ali.SyncDir}
	for _, d := range []string{ali.SaveDir, friend.SaveDir, ali.SyncDir} {
		os.MkdirAll(d, 0o700)
	}
	now := time.Now()
	os.WriteFile(filepath.Join(ali.SaveDir, "FL01.bin"), []byte("v1"), 0o600)
	os.WriteFile(filepath.Join(ali.SaveDir, "FL02.bin"), []byte("extra"), 0o600)
	if _, err := StartSession(context.Background(), ali, now, false); err != nil {
		t.Fatal(err)
	}
	if _, err := FinishSession(context.Background(), ali, now.Add(time.Hour), false); err != nil {
		t.Fatal(err)
	}
	// Friend pulls, deletes FL02 in game, finishes: deletion must reach Ali.
	if _, err := StartSession(context.Background(), friend, now.Add(2*time.Hour), false); err != nil {
		t.Fatal(err)
	}
	os.Remove(filepath.Join(friend.SaveDir, "FL02.bin"))
	if _, err := FinishSession(context.Background(), friend, now.Add(3*time.Hour), false); err != nil {
		t.Fatal(err)
	}
	if _, err := StartSession(context.Background(), ali, now.Add(4*time.Hour), false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(ali.SaveDir, "FL02.bin")); !os.IsNotExist(err) {
		t.Fatal("deleted save resurrected on pull")
	}
}

func TestBackupSameSecondDoesNotOverwrite(t *testing.T) {
	dir, root := t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(dir, "FL01.bin"), []byte("v1"), 0o600)
	now := time.Now()
	d1, _, err := Backup(dir, root, "x", now)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "FL01.bin"), []byte("v2-longer"), 0o600)
	d2, _, err := Backup(dir, root, "x", now)
	if err != nil {
		t.Fatal(err)
	}
	if d1 == d2 {
		t.Fatal("same-second backup overwrote previous")
	}
	b, _ := os.ReadFile(filepath.Join(d1, "FL01.bin"))
	if string(b) != "v1" {
		t.Fatalf("first backup mutated: %q", b)
	}
}

func TestOversizedLockFileRejected(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, lockFile), []byte(strings.Repeat("x", 2<<20)), 0o600)
	if _, _, err := ReadLock(dir); err == nil {
		t.Fatal("oversized lock accepted")
	}
}
