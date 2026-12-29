package web

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func TestDashboardRejectsReboundHost(t *testing.T) {
	s := New(filepath.Join(t.TempDir(), "config.json"))
	req := httptest.NewRequest("GET", "http://evil.example/", nil)
	req.Host = "evil.example"
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("rebound host got %d, want 403", rec.Code)
	}
	if rec.Header().Get("X-Frame-Options") == "" {
		t.Fatal("missing X-Frame-Options")
	}
}

func TestPostRejectsForeignOrigin(t *testing.T) {
	s := New(filepath.Join(t.TempDir(), "config.json"))
	req := httptest.NewRequest("POST", "http://127.0.0.1/api/backup", nil)
	req.Header.Set("X-Pescoop-Token", s.token)
	req.Header.Set("Origin", "http://evil.example")
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("foreign origin got %d, want 403", rec.Code)
	}
}
