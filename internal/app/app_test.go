package app

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCLIEndToEnd(t *testing.T) {
	save := t.TempDir()
	for name, data := range map[string]string{"FL01.bin": "career", "EDIT.bin": "edit"} {
		if err := os.WriteFile(filepath.Join(save, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cfg := filepath.Join(t.TempDir(), "config.json")
	run := func(args ...string) string {
		t.Helper()
		var out bytes.Buffer
		full := append([]string{"--config", cfg}, args...)
		if err := Run(full, &out); err != nil {
			t.Fatalf("%v: %v (%s)", args, err, out.String())
		}
		return out.String()
	}
	if s := run("init", "--save-dir", save, "--player", "Ali"); !strings.Contains(s, "Ali") {
		t.Fatal(s)
	}
	if s := run("status"); !strings.Contains(s, "unlocked") || !strings.Contains(s, "FL01.bin") {
		t.Fatal(s)
	}
	run("lock")
	if s := run("status"); !strings.Contains(s, "locked by Ali") {
		t.Fatal(s)
	}
	if s := run("backup", "--label", "start"); !strings.Contains(s, "backup:") {
		t.Fatal(s)
	}
	if s := run("sync-check", "--against", save); !strings.Contains(s, "in sync") {
		t.Fatal(s)
	}
	if s := run("doctor"); !strings.Contains(s, "master-league-save") {
		t.Fatal(s)
	}
	run("unlock")
	if s := run("status"); !strings.Contains(s, "unlocked") {
		t.Fatal(s)
	}
}

func TestCLIUnknownCommand(t *testing.T) {
	var out bytes.Buffer
	if err := Run([]string{"nope"}, &out); err == nil {
		t.Fatal("expected error")
	}
}

func TestBareCommandOpensGUI(t *testing.T) {
	old := guiStarter
	defer func() { guiStarter = old }()
	called := false
	guiStarter = func(string, int, bool, io.Writer) error { called = true; return nil }
	var out bytes.Buffer
	if err := Run(nil, &out); err != nil || !called {
		t.Fatalf("bare should open GUI: err=%v called=%v", err, called)
	}
}

func TestCLISessionStartFinish(t *testing.T) {
	save, shared := t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(shared, "FL01.bin"), []byte("career"), 0o600)
	cfg := filepath.Join(t.TempDir(), "config.json")
	var out bytes.Buffer
	run := func(args ...string) string {
		out.Reset()
		if err := Run(append([]string{"--config", cfg}, args...), &out); err != nil {
			t.Fatalf("%v: %v (%s)", args, err, out.String())
		}
		return out.String()
	}
	run("init", "--save-dir", save, "--player", "Ali", "--sync-dir", shared)
	if s := run("start"); !strings.Contains(s, "Session started") || !strings.Contains(s, "✔") {
		t.Fatal(s)
	}
	if s := run("finish"); !strings.Contains(s, "Session finished") {
		t.Fatal(s)
	}
}
