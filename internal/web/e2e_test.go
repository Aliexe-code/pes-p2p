package web

import (
	"encoding/json"
	"pescoop/internal/coop"
	"strings"
	"testing"
)

// E2E through the GUI API: setup -> take turn -> backup -> sync -> finish.
func TestGUIEndToEndSession(t *testing.T) {
	s, _ := setup(t)
	if rec := post(t, s, "/api/lock", `{}`, true); rec.Code != 200 {
		t.Fatal(rec.Body.String())
	}
	if rec := post(t, s, "/api/backup", `{"label":"e2e"}`, true); rec.Code != 200 {
		t.Fatal(rec.Body.String())
	}
	var st Status
	json.Unmarshal(get(t, s, "/api/status").Body.Bytes(), &st)
	if st.Turn != "mine" || st.Version == "" {
		t.Fatalf("status: %+v", st)
	}
	if rec := post(t, s, "/api/unlock", `{}`, true); rec.Code != 200 ||
		!strings.Contains(rec.Body.String(), "friend can play") {
		t.Fatal(rec.Body.String())
	}
}

// E2E session automation: Start pulls+locks, Finish pushes+unlocks.
func TestGUISessionStartFinish(t *testing.T) {
	s, cfg := setup(t)
	rec := post(t, s, "/api/session/start", `{}`, true)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "Session started") ||
		!strings.Contains(rec.Body.String(), "checklist") {
		t.Fatal(rec.Body.String())
	}
	var st Status
	json.Unmarshal(get(t, s, "/api/status").Body.Bytes(), &st)
	if st.Turn != "mine" || !strings.Contains(st.Session, "session is running") {
		t.Fatalf("status: %+v", st)
	}
	rec = post(t, s, "/api/session/finish", `{}`, true)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "Session finished") {
		t.Fatal(rec.Body.String())
	}
	if _, ok, err := coop.ReadLock(cfg.SyncDir); err != nil || ok {
		t.Fatalf("lock after finish ok=%v err=%v", ok, err)
	}
	json.Unmarshal(get(t, s, "/api/status").Body.Bytes(), &st)
	if st.Turn != "free" {
		t.Fatalf("turn after finish: %+v", st)
	}
	// Finish again: friendly refusal, not a crash.
	if rec := post(t, s, "/api/session/finish", `{}`, true); rec.Code != 409 ||
		!strings.Contains(rec.Body.String(), "Start session") {
		t.Fatal(rec.Body.String())
	}
}
