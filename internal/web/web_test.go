package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"pescoop/internal/coop"
)

func setup(t *testing.T) (*Server, coop.Config) {
	t.Helper()
	save := t.TempDir()
	sync := t.TempDir()
	os.WriteFile(filepath.Join(save, "FL01.bin"), []byte("career"), 0o600)
	os.WriteFile(filepath.Join(save, "EDIT.bin"), []byte("edit"), 0o600)
	cfg := coop.Config{Player: "Ali", SaveDir: save, SyncDir: sync}
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	if err := coop.SaveConfig(cfgPath, cfg); err != nil {
		t.Fatal(err)
	}
	s := New(cfgPath)
	s.now = func() time.Time { return time.Date(2026, 12, 30, 1, 0, 0, 0, time.UTC) }
	return s, cfg
}

func get(t *testing.T, s *Server, path string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "http://127.0.0.1"+path, nil)
	s.Handler().ServeHTTP(rec, req)
	return rec
}

func post(t *testing.T, s *Server, path, body string, token bool) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("POST", "http://127.0.0.1"+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if token {
		req.Header.Set("X-Pescoop-Token", s.token)
	}
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	return rec
}

func TestDashboardServed(t *testing.T) {
	s, _ := setup(t)
	rec := get(t, s, "/")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "Master League") {
		t.Fatalf("dashboard: %d %s", rec.Code, rec.Body.String()[:200])
	}
	if !strings.Contains(rec.Body.String(), s.token) {
		t.Fatal("token not embedded")
	}
}

func TestStatusFreeThenMineThenTheirs(t *testing.T) {
	s, cfg := setup(t)
	var st Status
	json.Unmarshal(get(t, s, "/api/status").Body.Bytes(), &st)
	if !st.Configured || st.Turn != "free" || len(st.Files) != 2 {
		t.Fatalf("free status: %+v", st)
	}
	if rec := post(t, s, "/api/lock", `{}`, true); rec.Code != 200 {
		t.Fatalf("lock: %d %s", rec.Code, rec.Body.String())
	}
	json.Unmarshal(get(t, s, "/api/status").Body.Bytes(), &st)
	if st.Turn != "mine" {
		t.Fatalf("mine: %+v", st)
	}
	coop.AcquireLock(cfg.SyncDir, "Friend", s.now(), true)
	json.Unmarshal(get(t, s, "/api/status").Body.Bytes(), &st)
	if st.Turn != "theirs" || st.LockOwner != "Friend" {
		t.Fatalf("theirs: %+v", st)
	}
	if rec := post(t, s, "/api/lock", `{}`, true); rec.Code != 409 {
		t.Fatalf("lock while theirs should 409, got %d", rec.Code)
	}
}

func TestPostNeedsToken(t *testing.T) {
	s, _ := setup(t)
	if rec := post(t, s, "/api/lock", `{}`, false); rec.Code != 403 {
		t.Fatalf("no token: %d", rec.Code)
	}
}

func TestBackupAndSyncCheck(t *testing.T) {
	s, cfg := setup(t)
	rec := post(t, s, "/api/backup", `{"label":"before-derby"}`, true)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "before-derby") {
		t.Fatalf("backup: %d %s", rec.Code, rec.Body.String())
	}
	other := cfg.SyncDir
	os.WriteFile(filepath.Join(other, "FL01.bin"), []byte("career"), 0o600)
	os.WriteFile(filepath.Join(other, "EDIT.bin"), []byte("edit"), 0o600)
	body, _ := json.Marshal(map[string]string{"against": other})
	if rec := post(t, s, "/api/sync-check", string(body), true); rec.Code != 200 ||
		!strings.Contains(rec.Body.String(), `"in_sync":true`) {
		t.Fatalf("sync ok: %d %s", rec.Code, rec.Body.String())
	}
	os.WriteFile(filepath.Join(other, "FL01.bin"), []byte("different"), 0o600)
	if rec := post(t, s, "/api/sync-check", string(body), true); !strings.Contains(rec.Body.String(), `"in_sync":false`) {
		t.Fatalf("sync diff: %s", rec.Body.String())
	}
}

func TestFirstRunSetup(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	s := New(cfgPath)
	var st Status
	json.Unmarshal(get(t, s, "/api/status").Body.Bytes(), &st)
	if st.Configured {
		t.Fatal("should be unconfigured")
	}
	save := t.TempDir()
	body, _ := json.Marshal(map[string]string{"player": "Friend", "save_dir": save, "sync_dir": save})
	if rec := post(t, s, "/api/init", string(body), true); rec.Code != 200 {
		t.Fatalf("init: %d %s", rec.Code, rec.Body.String())
	}
	json.Unmarshal(get(t, s, "/api/status").Body.Bytes(), &st)
	if !st.Configured || st.Player != "Friend" {
		t.Fatalf("after init: %+v", st)
	}
}

func TestUnlock(t *testing.T) {
	s, _ := setup(t)
	post(t, s, "/api/lock", `{}`, true)
	if rec := post(t, s, "/api/unlock", `{}`, true); rec.Code != 200 {
		t.Fatalf("unlock: %d", rec.Code)
	}
	var st Status
	json.Unmarshal(get(t, s, "/api/status").Body.Bytes(), &st)
	if st.Turn != "free" {
		t.Fatalf("after unlock: %+v", st)
	}
}

var _ = http.MethodGet
