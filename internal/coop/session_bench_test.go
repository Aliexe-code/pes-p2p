package coop

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestSessionContextCancellationNoLeak(t *testing.T) {
	shared, save := t.TempDir(), t.TempDir()
	big := strings.Repeat("x", 1<<20)
	writeFile(t, shared, "FL01.bin", big)
	writeFile(t, shared, "EDIT.bin", big)
	cfg := Config{Player: "Ali", SaveDir: save, SyncDir: shared}
	before := runtime.NumGoroutine()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := StartSession(ctx, cfg, sessNow, false); err == nil {
		t.Fatal("cancelled start should fail")
	}
	if _, ok, _ := ReadLock(shared); ok {
		t.Fatal("cancelled start must not take the lock")
	}
	deadline := time.Now().Add(2 * time.Second)
	for runtime.NumGoroutine() > before+2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if n := runtime.NumGoroutine(); n > before+2 {
		t.Fatalf("goroutine leak: before=%d after=%d", before, n)
	}
}

func benchSetup(b *testing.B) (Config, string) {
	b.Helper()
	shared, save := b.TempDir(), b.TempDir()
	big := strings.Repeat("x", 1<<20) // 1 MiB per save file
	for _, dir := range []string{shared} {
		for _, name := range []string{"FL01.bin", "EDIT.bin"} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(big), 0o600); err != nil {
				b.Fatal(err)
			}
		}
	}
	return Config{Player: "Ali", SaveDir: save, SyncDir: shared}, shared
}

func BenchmarkStartSession(b *testing.B) {
	cfg, _ := benchSetup(b)
	ctx := context.Background()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		ReleaseLock(cfg.SyncDir, cfg.Player, true)
		os.RemoveAll(filepath.Join(cfg.SyncDir, "backups"))
		b.StartTimer()
		if _, err := StartSession(ctx, cfg, sessNow, false); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkFinishSession(b *testing.B) {
	cfg, _ := benchSetup(b)
	ctx := context.Background()
	if _, err := StartSession(ctx, cfg, sessNow, false); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		AcquireLock(cfg.SyncDir, cfg.Player, sessNow, true)
		os.RemoveAll(filepath.Join(cfg.SyncDir, "backups"))
		b.StartTimer()
		if _, err := FinishSession(ctx, cfg, sessNow.Add(time.Hour), false); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkManifestFor(b *testing.B) {
	cfg, _ := benchSetup(b)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := ManifestFor(cfg.SyncDir, sessNow); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkCopySaves(b *testing.B) {
	cfg, _ := benchSetup(b)
	m, err := ManifestFor(cfg.SyncDir, sessNow)
	if err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := copySaves(context.Background(), cfg.SyncDir, cfg.SaveDir, m.Files); err != nil {
			b.Fatal(err)
		}
	}
}
