package coop

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ValidateSetup checks a setup before it is saved. A folder that
// exists but holds no PES save files is allowed (career may not be
// created yet) but returns a warning, because it usually means the
// wrong path was entered.
func ValidateSetup(cfg Config) (warnings []string, err error) {
	if strings.TrimSpace(cfg.Player) == "" {
		return nil, fmt.Errorf("your name is empty. Fix: enter the name your friend will see in the turn lock")
	}
	if strings.TrimSpace(cfg.SaveDir) == "" {
		return nil, fmt.Errorf("the PES save folder is empty. Fix: enter Documents\\KONAMI\\Pro Evolution Soccer 2013\\save")
	}
	if info, err := os.Stat(cfg.SaveDir); err != nil || !info.IsDir() {
		return nil, fmt.Errorf("save folder %s does not exist. Fix: check the path, it is usually Documents\\KONAMI\\Pro Evolution Soccer 2013\\save; create the career in PES first if the folder is missing", cfg.SaveDir)
	}
	if cfg.SyncDir != "" && cfg.SyncDir != cfg.SaveDir {
		if info, err := os.Stat(cfg.SyncDir); err != nil || !info.IsDir() {
			return nil, fmt.Errorf("shared folder %s does not exist. Fix: check the path, or leave it empty to use the save folder itself", cfg.SyncDir)
		}
	}
	if !hasSaveFiles(cfg.SaveDir) {
		warnings = append(warnings, "No PES save files (FL*.bin or EDIT.bin) in that folder. "+
			"If you already saved a career, this is probably the wrong folder: it should end with "+
			"Documents\\KONAMI\\Pro Evolution Soccer 2013\\save. You can fix it later with Edit setup.")
	}
	return warnings, nil
}

func hasSaveFiles(dir string) bool {
	for _, pattern := range []string{"FL*.bin", "EDIT.bin"} {
		if matches, _ := filepath.Glob(filepath.Join(dir, pattern)); len(matches) > 0 {
			return true
		}
	}
	return false
}

// backupConfig copies the current config next to itself with a
// timestamped name, so edit/reset can always be undone by hand.
func backupConfig(path string, now time.Time) (string, error) {
	data, err := readFileBounded(path, 1<<20)
	if err != nil {
		return "", err
	}
	backup := fmt.Sprintf("%s.bak-%s", path, now.Format("20060102-150405"))
	for i := 2; ; i++ {
		f, err := os.OpenFile(backup, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if os.IsExist(err) {
			backup = fmt.Sprintf("%s.bak-%s-%d", path, now.Format("20060102-150405"), i)
			continue
		}
		if err != nil {
			return "", err
		}
		if _, err := f.Write(data); err != nil {
			f.Close()
			return "", err
		}
		return backup, f.Close()
	}
}

// UpdateConfig saves an edited setup. The previous config is backed
// up first and the install ID is kept, so a turn lock you hold
// stays yours after fixing a wrong path.
func UpdateConfig(path string, cfg Config, now time.Time) (backup string, err error) {
	if old, err := LoadConfig(path); err == nil && cfg.ID == "" {
		cfg.ID = old.ID
	}
	if _, err := os.Stat(path); err == nil {
		if backup, err = backupConfig(path, now); err != nil {
			return "", fmt.Errorf("could not back up the old setup, nothing was changed. Fix: check the config folder is writable (%w)", err)
		}
	}
	if err := SaveConfig(path, cfg); err != nil {
		return backup, err
	}
	return backup, nil
}

// ResetConfig removes the setup so the setup form shows again.
// The old config is backed up first; saves and the shared folder
// are not touched.
func ResetConfig(path string, now time.Time) (backup string, err error) {
	if _, err := os.Stat(path); err != nil {
		return "", fmt.Errorf("there is no setup to reset. Fix: fill the setup form first")
	}
	backup, err = backupConfig(path, now)
	if err != nil {
		return "", fmt.Errorf("could not back up the old setup, nothing was changed. Fix: check the config folder is writable (%w)", err)
	}
	if err := os.Remove(path); err != nil {
		return backup, fmt.Errorf("could not remove the setup. Fix: close other pescoop windows and try again (%w)", err)
	}
	return backup, nil
}
