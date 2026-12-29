package web

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode"
)

func TestEditAndResetSetup(t *testing.T) {
	s, cfg := setup(t)
	newSave := t.TempDir()
	os.WriteFile(filepath.Join(newSave, "FL01.bin"), []byte("career"), 0o600)
	body, _ := json.Marshal(map[string]string{
		"player": "Ali", "save_dir": newSave, "sync_dir": cfg.SyncDir})
	rec := post(t, s, "/api/setup/update", string(body), true)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "backup") {
		t.Fatalf("update: %d %s", rec.Code, rec.Body.String())
	}
	var st Status
	json.Unmarshal(get(t, s, "/api/status").Body.Bytes(), &st)
	if st.SaveDir != newSave {
		t.Fatalf("status save dir: %+v", st)
	}
	// Wrong path is refused and setup is unchanged.
	body, _ = json.Marshal(map[string]string{
		"player": "Ali", "save_dir": filepath.Join(newSave, "wrong"), "sync_dir": cfg.SyncDir})
	if rec := post(t, s, "/api/setup/update", string(body), true); rec.Code != 400 ||
		!strings.Contains(rec.Body.String(), "Fix:") {
		t.Fatalf("wrong path: %d %s", rec.Code, rec.Body.String())
	}
	// Reset needs explicit confirmation.
	if rec := post(t, s, "/api/setup/reset", `{}`, true); rec.Code != 400 {
		t.Fatalf("reset without confirm: %d %s", rec.Code, rec.Body.String())
	}
	if rec := post(t, s, "/api/setup/reset", `{"confirm":true}`, true); rec.Code != 200 {
		t.Fatalf("reset: %d %s", rec.Code, rec.Body.String())
	}
	json.Unmarshal(get(t, s, "/api/status").Body.Bytes(), &st)
	if st.Configured {
		t.Fatalf("after reset should need setup again: %+v", st)
	}
}

func TestFrontendHasNoEmojiOrIcons(t *testing.T) {
	for _, r := range indexHTML {
		if r > 0x2500 && !unicode.Is(unicode.Latin, r) {
			t.Fatalf("frontend contains icon/emoji rune %q (U+%04X)", r, r)
		}
	}
	for _, want := range []string{"Edit setup", "Reset setup"} {
		if !strings.Contains(indexHTML, want) {
			t.Fatalf("frontend missing %q", want)
		}
	}
}
