package coop

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeSaveAt(t *testing.T, dir, name string, data []byte, mod time.Time) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, mod, mod); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestInspectSavesHeadersSizesDatesHashes(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	writeSaveAt(t, dir, "FL01.bin", []byte("PES2013ML\x00\x01\x02payload"), now.Add(-2*time.Hour))
	writeSaveAt(t, dir, "EDIT.bin", []byte("EDITDATA"), now.Add(-30*time.Minute))
	writeSaveAt(t, dir, "ignore.txt", []byte("x"), now)
	infos, err := InspectSaves(dir, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(infos) != 2 {
		t.Fatalf("want 2 saves, got %+v", infos)
	}
	// Sorted by name: EDIT.bin first.
	if infos[0].Name != "EDIT.bin" || infos[0].Kind != "option-file" {
		t.Fatalf("edit info wrong: %+v", infos[0])
	}
	fl := infos[1]
	if fl.Kind != "master-league" || fl.Size != 19 || len(fl.Hash) != 64 {
		t.Fatalf("fl info wrong: %+v", fl)
	}
	if !strings.HasPrefix(fl.HeaderHex, "50455332303133") { // PES2013
		t.Fatalf("header hex wrong: %s", fl.HeaderHex)
	}
	if !strings.Contains(fl.HeaderText, "PES2013ML") {
		t.Fatalf("header text wrong: %q", fl.HeaderText)
	}
	if fl.Age != 2*time.Hour {
		t.Fatalf("age wrong: %v", fl.Age)
	}
}

func TestInspectSavesFriendlyErrorsAndWarnings(t *testing.T) {
	now := time.Now()
	if _, err := InspectSaves(filepath.Join(t.TempDir(), "nope"), now); err == nil ||
		!strings.Contains(err.Error(), "Fix:") {
		t.Fatalf("missing dir must give friendly fix, got %v", err)
	}
	dir := t.TempDir()
	writeSaveAt(t, dir, "FL01.bin", nil, now)
	infos, err := InspectSaves(dir, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(infos) != 1 || len(infos[0].Warnings) == 0 ||
		!strings.Contains(infos[0].Warnings[0], "empty") {
		t.Fatalf("empty save must warn, got %+v", infos)
	}
}

func TestDiffSavesByteRanges(t *testing.T) {
	dir := t.TempDir()
	a := writeSaveAt(t, dir, "a.bin", []byte("0123456789ABCDEF"), time.Now())
	b := writeSaveAt(t, dir, "b.bin", []byte("012X456Y89ABCDE"), time.Now()) // shorter + 2 changes
	d, err := DiffSaves(a, b)
	if err != nil {
		t.Fatal(err)
	}
	if d.Same || d.ChangedBytes != 3 { // 2 substituted + 1 missing tail byte
		t.Fatalf("diff wrong: %+v", d)
	}
	if len(d.Ranges) != 3 || d.Ranges[0].Start != 3 || d.Ranges[1].Start != 7 || d.Ranges[2].Start != 15 {
		t.Fatalf("ranges wrong: %+v", d.Ranges)
	}
	same, err := DiffSaves(a, a)
	if err != nil || !same.Same || same.ChangedBytes != 0 {
		t.Fatalf("identical diff wrong: %+v %v", same, err)
	}
	if _, err := DiffSaves(a, filepath.Join(dir, "missing.bin")); err == nil ||
		!strings.Contains(err.Error(), "Fix:") {
		t.Fatalf("missing file friendly error, got %v", err)
	}
}

func TestDiffSavesLargeParallelChunks(t *testing.T) {
	dir := t.TempDir()
	data := make([]byte, 300_000)
	other := append([]byte{}, data...)
	other[0] = 1
	other[150_000] = 2
	other[299_999] = 3
	a := writeSaveAt(t, dir, "a.bin", data, time.Now())
	b := writeSaveAt(t, dir, "b.bin", other, time.Now())
	d, err := DiffSaves(a, b)
	if err != nil {
		t.Fatal(err)
	}
	if d.ChangedBytes != 3 || len(d.Ranges) != 3 {
		t.Fatalf("large diff wrong: %+v", d)
	}
}

func TestScanFundsCandidatesExperimental(t *testing.T) {
	dir := t.TempDir()
	// 50,000,000 little-endian at offset 8, plus noise.
	data := []byte{0, 0, 0, 0, 0, 0, 0, 0, 0x80, 0xF0, 0xFA, 0x02, 1, 2, 3, 4}
	p := writeSaveAt(t, dir, "FL01.bin", data, time.Now())
	cands, err := ScanFundsCandidates(p, 1_000_000, 500_000_000, 10)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, c := range cands {
		if c.Offset == 8 && c.Value == 50_000_000 && c.Endian == "little" {
			found = true
		}
		if c.Value < 1_000_000 || c.Value > 500_000_000 {
			t.Fatalf("candidate out of range: %+v", c)
		}
	}
	if !found {
		t.Fatalf("funds candidate not found: %+v", cands)
	}
	if _, err := ScanFundsCandidates(p, 10, 5, 10); err == nil || !strings.Contains(err.Error(), "Fix:") {
		t.Fatalf("bad range friendly error, got %v", err)
	}
}

func TestCareerSummaryBackupAndSyncFreshness(t *testing.T) {
	saveDir, syncDir := t.TempDir(), t.TempDir()
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	data := []byte("career-data")
	writeSaveAt(t, saveDir, "FL01.bin", data, now.Add(-time.Hour))
	writeSaveAt(t, syncDir, "FL01.bin", data, now.Add(-time.Hour))
	cfg := Config{Player: "Ali", SaveDir: saveDir, SyncDir: syncDir}
	sum, err := CareerSummaryFor(cfg, now)
	if err != nil {
		t.Fatal(err)
	}
	if sum.SyncState != "in-sync" || len(sum.Saves) != 1 {
		t.Fatalf("summary wrong: %+v", sum)
	}
	if sum.LastBackup != nil {
		t.Fatalf("no backup expected: %+v", sum.LastBackup)
	}
	if _, _, err := Backup(saveDir, filepath.Join(syncDir, "backups"), "test", now.Add(-30*time.Minute)); err != nil {
		t.Fatal(err)
	}
	// Local save moves ahead of shared copy.
	writeSaveAt(t, saveDir, "FL01.bin", []byte("career-data-v2"), now.Add(-5*time.Minute))
	sum, err = CareerSummaryFor(cfg, now)
	if err != nil {
		t.Fatal(err)
	}
	if sum.SyncState != "local-newer" {
		t.Fatalf("want local-newer, got %+v", sum)
	}
	if sum.LastBackup == nil || sum.LastBackup.Age != 30*time.Minute {
		t.Fatalf("last backup wrong: %+v", sum.LastBackup)
	}
	if !strings.Contains(sum.SyncMessage, "wait") && !strings.Contains(sum.SyncMessage, "sync") {
		t.Fatalf("sync message not helpful: %q", sum.SyncMessage)
	}
}
