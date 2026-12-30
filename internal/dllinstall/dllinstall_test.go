package dllinstall

import (
	"os"
	"path/filepath"
	"testing"
)

func gameDir(t *testing.T, existing string) string {
	t.Helper()
	d := t.TempDir()
	if err := os.WriteFile(filepath.Join(d, "pes2013.exe"), []byte("exe"), 0o644); err != nil {
		t.Fatal(err)
	}
	if existing != "" {
		if err := os.WriteFile(filepath.Join(d, "dinput8.dll"), []byte(existing), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return d
}

func TestInstallChainAndRestore(t *testing.T) {
	d := gameDir(t, "patch-dll")
	if err := Install(d, []byte("pescoop-proxy")); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(filepath.Join(d, "dinput8.dll"))
	if string(got) != "pescoop-proxy" {
		t.Fatalf("proxy not installed: %q", got)
	}
	chain, _ := os.ReadFile(filepath.Join(d, ChainName))
	if string(chain) != "patch-dll" {
		t.Fatalf("existing dll not chained: %q", chain)
	}
	st := Check(d)
	if !st.Installed || !st.Chained {
		t.Fatalf("status %+v", st)
	}
	if err := Install(d, []byte("pescoop-proxy")); err != nil {
		t.Fatalf("reinstall not idempotent: %v", err)
	}
	if err := Restore(d); err != nil {
		t.Fatal(err)
	}
	got, _ = os.ReadFile(filepath.Join(d, "dinput8.dll"))
	if string(got) != "patch-dll" {
		t.Fatalf("restore lost patch dll: %q", got)
	}
	if _, err := os.Stat(filepath.Join(d, ChainName)); !os.IsNotExist(err) {
		t.Fatal("chain left behind")
	}
}

func TestInstallFreshAndRestoreRemoves(t *testing.T) {
	d := gameDir(t, "")
	if err := Install(d, []byte("proxy")); err != nil {
		t.Fatal(err)
	}
	if err := Restore(d); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(d, "dinput8.dll")); !os.IsNotExist(err) {
		t.Fatal("proxy left behind")
	}
}

func TestInstallRejectsWrongFolder(t *testing.T) {
	if err := Install(t.TempDir(), []byte("x")); err == nil {
		t.Fatal("accepted folder without pes2013.exe")
	}
	if err := Install(gameDir(t, ""), nil); err == nil {
		t.Fatal("accepted empty dll")
	}
}
