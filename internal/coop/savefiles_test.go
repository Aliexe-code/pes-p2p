package coop

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Real PES 2013 save folder (Ali, 2026-12-30): ML01.bin + OPTION.bin.
func TestSaveFilesRealPESNames(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"ML01.bin", "OPTION.bin", "ML02.bin", "FL01.bin", "EDIT.bin", "ml03.BIN", "option.BIN", "OTHER.bin", "ML01.txt", "notes.txt"} {
		os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o600)
	}
	names, err := SaveFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(names, ",")
	for _, want := range []string{"ML01.bin", "OPTION.bin", "ML02.bin", "FL01.bin", "EDIT.bin", "ml03.BIN", "option.BIN"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("SaveFiles %v missing %s", names, want)
		}
	}
	for _, bad := range []string{"OTHER.bin", "ML01.txt", "notes.txt"} {
		if strings.Contains(joined, bad) {
			t.Fatalf("SaveFiles %v should not include %s", names, bad)
		}
	}
	if !IsCareerSave("ML01.bin") || !IsCareerSave("fl01.bin") || IsCareerSave("OPTION.bin") {
		t.Fatal("career classification wrong")
	}
	if !IsOptionFile("OPTION.bin") || !IsOptionFile("edit.bin") || IsOptionFile("ML01.bin") {
		t.Fatal("option classification wrong")
	}
	// Setup validation: real folder must not warn.
	if warnings, err := ValidateSetup(Config{Player: "Ali", SaveDir: dir}); err != nil || len(warnings) != 0 {
		t.Fatalf("real save folder warnings=%v err=%v", warnings, err)
	}
	// Inspect kinds.
	infos, err := InspectSaves(dir, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]string{}
	for _, i := range infos {
		kinds[i.Name] = i.Kind
	}
	if kinds["ML01.bin"] != "master-league" || kinds["OPTION.bin"] != "option-file" {
		t.Fatalf("kinds %v", kinds)
	}
	// Doctor sees ML career + OPTION.
	cfg := Config{Player: "Ali", SaveDir: dir, SyncDir: dir}
	for _, c := range Doctor(cfg) {
		if (c.Name == "master-league-save" || c.Name == "option-file") && !c.OK {
			t.Fatalf("doctor %s not ok: %+v", c.Name, c)
		}
	}
	// Backup includes them.
	dest, _, err := Backup(dir, t.TempDir(), "test", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"ML01.bin", "OPTION.bin"} {
		if _, err := os.Stat(filepath.Join(dest, n)); err != nil {
			t.Fatalf("backup missing %s: %v", n, err)
		}
	}
}
