package coop

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var sessNow = time.Date(2026, 12, 30, 2, 0, 0, 0, time.UTC)

func writeFile(t *testing.T, dir, name, data string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}
func readFile(t *testing.T, dir, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// Two players, one shared folder: Ali starts (pulls), plays, finishes
// (pushes); friend starts and must see Ali's career.
func TestSessionTwoPlayerIntegration(t *testing.T) {
	shared := t.TempDir()
	aliSave, friendSave := t.TempDir(), t.TempDir()
	writeFile(t, shared, "FL01.bin", "season-start")
	writeFile(t, shared, "EDIT.bin", "edit")
	ali := Config{Player: "Ali", SaveDir: aliSave, SyncDir: shared}
	friend := Config{Player: "Friend", SaveDir: friendSave, SyncDir: shared}

	sum, err := StartSession(context.Background(), ali, sessNow, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(sum.Pulled) != 2 || readFile(t, aliSave, "FL01.bin") != "season-start" {
		t.Fatalf("pull failed: %+v", sum)
	}
	if lk, ok, _ := ReadLock(shared); !ok || lk.Owner != "Ali" {
		t.Fatal("lock not held by Ali")
	}
	if len(sum.Checklist) == 0 {
		t.Fatal("checklist state missing")
	}
	// Friend cannot start while Ali plays.
	if _, err := StartSession(context.Background(), friend, sessNow.Add(time.Hour), false); err == nil ||
		!strings.Contains(err.Error(), "Ali is playing") {
		t.Fatalf("expected friendly lock error, got %v", err)
	}
	// Ali plays a match, saves in-game, finishes.
	writeFile(t, aliSave, "FL01.bin", "won-the-derby")
	fin, err := FinishSession(context.Background(), ali, sessNow.Add(90*time.Minute), false)
	if err != nil {
		t.Fatal(err)
	}
	if fin.Duration != 90*time.Minute || len(fin.Pushed) != 2 || fin.Backup == "" {
		t.Fatalf("bad finish summary %+v", fin)
	}
	if readFile(t, shared, "FL01.bin") != "won-the-derby" {
		t.Fatal("push failed")
	}
	if _, ok, _ := ReadLock(shared); ok {
		t.Fatal("lock not released")
	}
	// Friend starts and pulls Ali's progress.
	if _, err := StartSession(context.Background(), friend, sessNow.Add(2*time.Hour), false); err != nil {
		t.Fatal(err)
	}
	if readFile(t, friendSave, "FL01.bin") != "won-the-derby" {
		t.Fatal("friend did not get latest career")
	}
}

func TestSessionConflictGuards(t *testing.T) {
	shared, save := t.TempDir(), t.TempDir()
	writeFile(t, shared, "FL01.bin", "shared-v1")
	writeFile(t, save, "FL01.bin", "local-different")
	cfg := Config{Player: "Ali", SaveDir: save, SyncDir: shared}
	// No baseline, both sides differ: refuse, explain, do not overwrite.
	if _, err := StartSession(context.Background(), cfg, sessNow, false); err == nil ||
		!strings.Contains(err.Error(), "Fix:") {
		t.Fatalf("expected conflict refusal, got %v", err)
	}
	if readFile(t, save, "FL01.bin") != "local-different" {
		t.Fatal("local overwritten despite conflict")
	}
	// Force: shared wins, but local was backed up first.
	sum, err := StartSession(context.Background(), cfg, sessNow, true)
	if err != nil {
		t.Fatal(err)
	}
	if readFile(t, save, "FL01.bin") != "shared-v1" || sum.Backup == "" {
		t.Fatalf("force pull/backup failed %+v", sum)
	}
	if got := readFile(t, sum.Backup, "FL01.bin"); got != "local-different" {
		t.Fatalf("backup lost local progress: %q", got)
	}
	// Shared changes behind our back mid-session: finish must refuse
	// and keep the lock.
	writeFile(t, save, "FL01.bin", "my-session")
	writeFile(t, shared, "FL01.bin", "sneaky-change")
	if _, err := FinishSession(context.Background(), cfg, sessNow.Add(time.Hour), false); err == nil ||
		!strings.Contains(err.Error(), "Fix:") {
		t.Fatalf("expected finish conflict, got %v", err)
	}
	if lk, ok, _ := ReadLock(shared); !ok || lk.Owner != "Ali" {
		t.Fatal("lock must stay held on refused finish")
	}
	if _, err := FinishSession(context.Background(), cfg, sessNow.Add(time.Hour), true); err != nil {
		t.Fatal(err)
	}
	if readFile(t, shared, "FL01.bin") != "my-session" {
		t.Fatal("force finish did not push")
	}
}

func TestSessionEdgeCases(t *testing.T) {
	shared, save := t.TempDir(), t.TempDir()
	cfg := Config{Player: "Ali", SaveDir: save, SyncDir: shared}
	// Finish without starting.
	if _, err := FinishSession(context.Background(), cfg, sessNow, false); err == nil ||
		!strings.Contains(err.Error(), "Start session") {
		t.Fatalf("expected start-first error, got %v", err)
	}
	// Start with no career anywhere: friendly, no lock taken.
	if _, err := StartSession(context.Background(), cfg, sessNow, false); err == nil ||
		!strings.Contains(err.Error(), "Master League") {
		t.Fatalf("expected no-career error, got %v", err)
	}
	if _, ok, _ := ReadLock(shared); ok {
		t.Fatal("lock taken despite failed start")
	}
	// Same folder for save+shared still works end to end.
	writeSave(t, save)
	same := Config{Player: "Ali", SaveDir: save, SyncDir: save}
	if _, err := StartSession(context.Background(), same, sessNow, false); err != nil {
		t.Fatal(err)
	}
	writeFile(t, save, "FL01.bin", "played")
	fin, err := FinishSession(context.Background(), same, sessNow.Add(30*time.Minute), false)
	if err != nil || len(fin.Pushed) != 0 {
		t.Fatalf("same-dir finish: %+v %v", fin, err)
	}
	// Local-only career (host created it): start adopts, finish pushes.
	shared2, save2 := t.TempDir(), t.TempDir()
	writeSave(t, save2)
	host := Config{Player: "Ali", SaveDir: save2, SyncDir: shared2}
	if _, err := StartSession(context.Background(), host, sessNow, false); err != nil {
		t.Fatal(err)
	}
	if _, err := FinishSession(context.Background(), host, sessNow.Add(time.Hour), false); err != nil {
		t.Fatal(err)
	}
	if readFile(t, shared2, "FL01.bin") != "career" {
		t.Fatal("host career not pushed to shared")
	}
}
