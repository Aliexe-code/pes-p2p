// Package coop holds the PES 2013 co-op career companion core:
// config, the turn lock, dated backups, save hashing/comparison,
// and environment checks. It never touches the running game.
package coop

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

// StaleAfter is how long a turn lock may sit before another player
// may take it over. A normal session is far shorter; this only
// rescues a forgotten lock.
const StaleAfter = 6 * time.Hour

const lockFile = "pescoop.lock.json"

// Config is one player's local setup. SaveDir is the PES 2013 save
// folder (Documents\KONAMI\Pro Evolution Soccer 2013\save on Windows).
// SyncDir is the shared/synced folder both players see (Syncthing,
// Drive, ...); the lock and backups live there. It defaults to SaveDir
// for single-folder setups.
type Config struct {
	Player string `json:"player"`
	// ID is this install's unique lock identity. Display names can
	// collide (both friends called "Ali"); the lock must not.
	ID      string `json:"id,omitempty"`
	SaveDir string `json:"save_dir"`
	SyncDir string `json:"sync_dir"`
}

// DefaultConfigPath returns the per-user config location.
func DefaultConfigPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "pescoop", "config.json"), nil
}

func SaveConfig(path string, cfg Config) error {
	if cfg.ID == "" {
		b := make([]byte, 8)
		if _, err := rand.Read(b); err == nil {
			cfg.ID = hex.EncodeToString(b)
		}
	}
	if cfg.SyncDir == "" {
		cfg.SyncDir = cfg.SaveDir
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(path, append(data, '\n'))
}

// writeFileAtomic writes via a unique temp file in the same dir
// (O_EXCL, never follows a planted symlink), fsyncs, then renames.
func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".pescoop-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return renameReplace(tmpName, path)
}

// readFileBounded reads at most limit bytes; shared-folder files
// are friend/sync-controlled and must not OOM the app.
func readFileBounded(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("file %s is larger than %d bytes. Fix: it is damaged or not a pescoop file; delete it and set up again", filepath.Base(path), limit)
	}
	return data, nil
}

func LoadConfig(path string) (Config, error) {
	data, err := readFileBounded(path, 1<<20)
	if err != nil {
		return Config{}, fmt.Errorf("not set up yet. Fix: open the dashboard (double-click pescoop) and fill the setup form, or run `pescoop init` (%w)", err)
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Config{}, fmt.Errorf("your config file is damaged. Fix: delete it and run setup again (%w)", err)
	}
	if cfg.SyncDir == "" {
		cfg.SyncDir = cfg.SaveDir
	}
	if cfg.ID == "" {
		// Legacy config: derive a stable per-PC identity so the
		// lock still distinguishes two installs with the same name.
		host, _ := os.Hostname()
		sum := sha256.Sum256([]byte(host + "|" + cfg.Player + "|" + cfg.SaveDir))
		cfg.ID = "legacy-" + hex.EncodeToString(sum[:8])
	}
	return cfg, nil
}

// LockID is the identity compared for lock ownership.
func (c Config) LockID() string {
	if c.ID != "" {
		return c.ID
	}
	return c.Player
}

// Lock is the turn lock: who is playing the shared career right now.
type Lock struct {
	Owner      string    `json:"owner"`
	OwnerID    string    `json:"owner_id,omitempty"`
	Host       string    `json:"host"`
	AcquiredAt time.Time `json:"acquired_at"`
}

func (l Lock) Stale(now time.Time) bool { return now.Sub(l.AcquiredAt) > StaleAfter }

func ReadLock(syncDir string) (Lock, bool, error) {
	data, err := readFileBounded(filepath.Join(syncDir, lockFile), 1<<20)
	if os.IsNotExist(err) {
		return Lock{}, false, nil
	}
	if err != nil {
		return Lock{}, false, err
	}
	var lk Lock
	if err := json.Unmarshal(data, &lk); err != nil {
		return Lock{}, false, fmt.Errorf("the turn-lock file is damaged. Fix: make sure sync finished, then delete pescoop.lock.json in the shared folder and take the turn again (%w)", err)
	}
	return lk, true, nil
}

// lockIdentity is what ownership compares: unique install ID when
// present, display name only for legacy locks/configs.
func (l Lock) identity() string {
	if l.OwnerID != "" {
		return l.OwnerID
	}
	return l.Owner
}

func (l Lock) IsOwner(id string) bool { return l.identity() == id }

// AcquireLock takes the turn (legacy identity = player name).
func AcquireLock(syncDir, player string, now time.Time, force bool) (Lock, error) {
	return AcquireLockAs(syncDir, player, player, now, force)
}

// AcquireLockAs takes the turn for install id. Fresh acquisition is
// atomic: the lock file is created with O_CREATE|O_EXCL via link,
// so two concurrent starters cannot both win. Takeover (stale or
// agreed force) renames over, then verifies the file on disk is
// really ours before reporting success.
func AcquireLockAs(syncDir, player, id string, now time.Time, force bool) (Lock, error) {
	cur, ok, err := ReadLock(syncDir)
	if err != nil {
		return Lock{}, err
	}
	if ok && !cur.IsOwner(id) && !cur.Stale(now) && !force {
		return Lock{}, fmt.Errorf("%s is playing the career since %s. Fix: wait for them to finish their turn (auto-expires after %s), or ask them to release it; --force only if they agreed",
			cur.Owner, cur.AcquiredAt.Format("15:04, 2 Jan"), StaleAfter)
	}
	host, _ := os.Hostname()
	lk := Lock{Owner: player, OwnerID: id, Host: host, AcquiredAt: now.UTC()}
	data, err := json.MarshalIndent(lk, "", "  ")
	if err != nil {
		return Lock{}, err
	}
	if err := os.MkdirAll(syncDir, 0o700); err != nil {
		return Lock{}, err
	}
	lockPath := filepath.Join(syncDir, lockFile)
	if !ok {
		// Atomic claim: link fails if another starter won the race.
		tmp, err := os.CreateTemp(syncDir, ".lock-*.tmp")
		if err != nil {
			return Lock{}, err
		}
		tmpName := tmp.Name()
		defer os.Remove(tmpName)
		if _, err := tmp.Write(append(data, '\n')); err != nil {
			tmp.Close()
			return Lock{}, err
		}
		if err := tmp.Sync(); err != nil {
			tmp.Close()
			return Lock{}, err
		}
		tmp.Close()
		if err := os.Link(tmpName, lockPath); err != nil {
			if os.IsExist(err) {
				return Lock{}, fmt.Errorf("your friend just took the turn a moment ago. Fix: wait for them to finish, then Start session")
			}
			// Filesystem without hard links (some sync folders):
			// fall through to rename+verify below.
		} else {
			return lk, nil
		}
	}
	if err := writeFileAtomic(lockPath, append(data, '\n')); err != nil {
		return Lock{}, err
	}
	got, held, err := ReadLock(syncDir)
	if err != nil || !held || !got.IsOwner(id) || !got.AcquiredAt.Equal(lk.AcquiredAt) {
		return Lock{}, fmt.Errorf("the turn was taken by your friend at the same moment. Fix: wait for them to finish, then Start session")
	}
	return lk, nil
}

func ReleaseLock(syncDir, player string, force bool) error {
	return ReleaseLockAs(syncDir, player, player, force)
}

// ReleaseLockAs releases only our own lock. It renames the lock to
// a unique trash name first and verifies ownership of what it
// actually grabbed, so a lock force-taken in between is restored,
// never deleted.
func ReleaseLockAs(syncDir, player, id string, force bool) error {
	lockPath := filepath.Join(syncDir, lockFile)
	cur, ok, err := ReadLock(syncDir)
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	if !cur.IsOwner(id) && !force {
		return fmt.Errorf("the turn belongs to %s, not you (%s). Fix: ask %s to finish their turn; --force only if they agreed", cur.Owner, player, cur.Owner)
	}
	trash := filepath.Join(syncDir, fmt.Sprintf(".lock-trash-%d", time.Now().UnixNano()))
	if err := os.Rename(lockPath, trash); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	grabbed, held, err := readLockFile(trash)
	if err == nil && held && !grabbed.IsOwner(id) && !force {
		// We grabbed a newer lock: put it back.
		_ = os.Link(trash, lockPath)
		os.Remove(trash)
		return fmt.Errorf("the turn now belongs to %s, not you (%s). Fix: ask %s to finish their turn", grabbed.Owner, player, grabbed.Owner)
	}
	return os.Remove(trash)
}

func readLockFile(path string) (Lock, bool, error) {
	data, err := readFileBounded(path, 1<<20)
	if os.IsNotExist(err) {
		return Lock{}, false, nil
	}
	if err != nil {
		return Lock{}, false, err
	}
	var lk Lock
	if err := json.Unmarshal(data, &lk); err != nil {
		return Lock{}, false, err
	}
	return lk, true, nil
}

// IsCareerSave reports whether name is a Master League career file.
// Real PES 2013 folders use ML01.bin (Ali's PC, 2026-12-30); some
// patches/versions use FL*.bin. Both are careers.
func IsCareerSave(name string) bool {
	upper := strings.ToUpper(name)
	return strings.HasSuffix(upper, ".BIN") &&
		(strings.HasPrefix(upper, "ML") || strings.HasPrefix(upper, "FL"))
}

// IsOptionFile reports whether name is the PES option file:
// OPTION.bin on stock PES 2013, EDIT.bin on some patches.
func IsOptionFile(name string) bool {
	upper := strings.ToUpper(name)
	return upper == "OPTION.BIN" || upper == "EDIT.BIN"
}

// IsSaveFile reports whether name is any file pescoop manages.
func IsSaveFile(name string) bool { return IsCareerSave(name) || IsOptionFile(name) }

// SaveFiles lists the career files we manage: ML*.bin / FL*.bin
// (Master League) and OPTION.bin / EDIT.bin (option file).
// Everything else is left alone.
func SaveFiles(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		info, err := e.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue // symlinks/devices/fifos are never career saves
		}
		name := e.Name()
		if IsSaveFile(name) {
			names = append(names, name)
		}
	}
	if len(names) > 64 {
		return nil, fmt.Errorf("too many save files (%d) in %s. Fix: a real PES save folder has a handful; remove stray ML*.bin/FL*.bin files", len(names), dir)
	}
	sort.Strings(names)
	return names, nil
}

func HashFile(path string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("%s is not a regular file. Fix: remove the link/device from the save folder", filepath.Base(path))
	}
	if info.Size() > 512<<20 {
		return "", fmt.Errorf("%s is implausibly large for a PES save. Fix: check the save folder in setup", filepath.Base(path))
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Manifest records hashes of a set of save files at a point in time.
type Manifest struct {
	CreatedAt time.Time         `json:"created_at"`
	Files     map[string]string `json:"files"` // name -> sha256 hex
}

func ManifestFor(dir string, now time.Time) (Manifest, error) {
	return ManifestForContext(context.Background(), dir, now)
}

// ManifestForContext hashes save files with a bounded worker pool
// (4) and honours cancellation; workers always exit, no leaks.
func ManifestForContext(ctx context.Context, dir string, now time.Time) (Manifest, error) {
	names, err := SaveFiles(dir)
	if err != nil {
		return Manifest{}, err
	}
	m := Manifest{CreatedAt: now.UTC(), Files: map[string]string{}}
	// Hash files in parallel (bounded): saves are few but large-ish,
	// and status/sync-check sit on the user's critical path.
	type result struct {
		name, sum string
		err       error
	}
	results := make(chan result, len(names))
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for _, name := range names {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				results <- result{name, "", ctx.Err()}
				return
			}
			sum, err := HashFile(filepath.Join(dir, name))
			results <- result{name, sum, err}
		}(name)
	}
	wg.Wait()
	close(results)
	for r := range results {
		if r.err != nil {
			return Manifest{}, fmt.Errorf("could not read save file %s. Fix: close PES 2013 if it is saving, then try again (%w)", r.name, r.err)
		}
		m.Files[r.name] = r.sum
	}
	return m, nil
}

// Backup copies the save files into backupRoot/<timestamp>[-label]/
// with a manifest.json, and returns the destination.
func Backup(saveDir, backupRoot, label string, now time.Time) (string, Manifest, error) {
	return BackupContext(context.Background(), saveDir, backupRoot, label, now)
}

// BackupContext is Backup with cancellation through hashing+copying.
func BackupContext(ctx context.Context, saveDir, backupRoot, label string, now time.Time) (string, Manifest, error) {
	manifest, err := ManifestForContext(ctx, saveDir, now)
	if err != nil {
		return "", Manifest{}, err
	}
	if len(manifest.Files) == 0 {
		return "", Manifest{}, fmt.Errorf("no Master League save found in %s. Fix: create/load the career in PES 2013 and save once, then check the save folder in setup", saveDir)
	}
	name := now.UTC().Format("2006-01-02T150405Z")
	if label != "" {
		name += "-" + sanitize(label)
	}
	if err := os.MkdirAll(backupRoot, 0o700); err != nil {
		return "", Manifest{}, err
	}
	dest := filepath.Join(backupRoot, name)
	for i := 2; ; i++ {
		err := os.Mkdir(dest, 0o700)
		if err == nil {
			break
		}
		if !os.IsExist(err) {
			return "", Manifest{}, err
		}
		if i > 99 {
			return "", Manifest{}, fmt.Errorf("could not create a fresh backup folder. Fix: check the shared folder is writable")
		}
		dest = filepath.Join(backupRoot, fmt.Sprintf("%s-%d", name, i))
	}
	errs := make(chan error, len(manifest.Files))
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for file := range manifest.Files {
		wg.Add(1)
		go func(file string) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				errs <- ctx.Err()
				return
			}
			if err := copyVerified(ctx, filepath.Join(saveDir, file), dest, file, manifest.Files[file]); err != nil {
				errs <- fmt.Errorf("could not copy %s into the backup. Fix: check disk space and that the shared folder is writable (%w)", file, err)
			}
		}(file)
	}
	wg.Wait()
	close(errs)
	if err := <-errs; err != nil {
		return "", Manifest{}, err
	}
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return "", Manifest{}, err
	}
	if err := writeFileAtomic(filepath.Join(dest, "manifest.json"), append(data, '\n')); err != nil {
		return "", Manifest{}, err
	}
	return dest, manifest, nil
}

func sanitize(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			return r
		}
		return '-'
	}, s)
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

func copyFileContext(ctx context.Context, src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, ctxReader{ctx, in}); err != nil {
		out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// copyVerified copies src into dstDir/name via a unique temp file,
// hashes the temp, and renames only if it matches wantHash: a torn
// or mutated source can never land as the real file.
func copyVerified(ctx context.Context, src, dstDir, name, wantHash string) error {
	tmp, err := os.CreateTemp(dstDir, ".pescoop-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	tmp.Close()
	defer os.Remove(tmpName)
	if err := copyFileContext(ctx, src, tmpName); err != nil {
		return err
	}
	got, err := HashFile(tmpName)
	if err != nil {
		return err
	}
	if wantHash != "" && got != wantHash {
		return fmt.Errorf("%s changed while copying (hash mismatch). Fix: close PES, wait for syncing to finish, then try again", name)
	}
	return renameReplace(tmpName, filepath.Join(dstDir, name))
}

// Diff is one file that differs between two save folders.
type Diff struct {
	Name   string
	Reason string // "different", "missing-left", "missing-right"
}

// CompareDirs hashes save files in both folders and reports differences.
func CompareDirs(left, right string) ([]Diff, error) {
	type res struct {
		m   Manifest
		err error
	}
	lch, rch := make(chan res, 1), make(chan res, 1)
	go func() { m, err := ManifestFor(left, time.Now()); lch <- res{m, err} }()
	go func() { m, err := ManifestFor(right, time.Now()); rch <- res{m, err} }()
	l, r := <-lch, <-rch
	if l.err != nil {
		return nil, l.err
	}
	if r.err != nil {
		return nil, r.err
	}
	lm, rm := l.m, r.m
	var diffs []Diff
	for name, sum := range lm.Files {
		other, ok := rm.Files[name]
		switch {
		case !ok:
			diffs = append(diffs, Diff{name, "missing-right"})
		case other != sum:
			diffs = append(diffs, Diff{name, "different"})
		}
	}
	for name := range rm.Files {
		if _, ok := lm.Files[name]; !ok {
			diffs = append(diffs, Diff{name, "missing-left"})
		}
	}
	sort.Slice(diffs, func(i, j int) bool { return diffs[i].Name < diffs[j].Name })
	return diffs, nil
}

// Check is one doctor result.
type Check struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
}

// Doctor verifies the local setup for direct P2P netplay.
// It only looks; it never installs or runs anything.
func Doctor(cfg Config) []Check {
	var checks []Check
	add := func(name string, ok bool, detail string) {
		checks = append(checks, Check{name, ok, detail})
	}
	if info, err := os.Stat(cfg.SaveDir); err == nil && info.IsDir() {
		add("save-dir", true, cfg.SaveDir)
	} else {
		add("save-dir", false, cfg.SaveDir+" (missing; PES 2013 saves live in Documents\\KONAMI\\Pro Evolution Soccer 2013\\save)")
	}
	names, _ := SaveFiles(cfg.SaveDir)
	fl, edit := false, false
	for _, n := range names {
		if IsCareerSave(n) {
			fl = true
		}
		if IsOptionFile(n) {
			edit = true
		}
	}
	add("master-league-save", fl, "ML*.bin (or FL*.bin) in save dir")
	add("option-file", edit, "OPTION.bin (or EDIT.bin) in save dir")
	if info, err := os.Stat(cfg.SyncDir); err == nil && info.IsDir() {
		add("sync-dir", true, cfg.SyncDir)
	} else {
		add("sync-dir", false, cfg.SyncDir+" (create it and share it with your friend, e.g. Syncthing)")
	}
	if lk, ok, err := ReadLock(cfg.SyncDir); err != nil {
		add("turn-lock", false, "lock file damaged: "+err.Error())
	} else if ok {
		add("turn-lock", true, fmt.Sprintf("held by %s since %s", lk.Owner, lk.AcquiredAt.Format(time.RFC3339)))
	} else {
		add("turn-lock", true, "free")
	}
	// Direct P2P netplay (no streaming, no third party): pescoop
	// itself connects both games. The friend's inputs arrive over
	// UDP and are fed to PES as a virtual Xbox 360 pad, which needs
	// the ViGEmBus driver (installed separately; the pescoop zip
	// does not include it) and XInput.
	type probe struct {
		name, detail string
		bins         []string
		paths        []string
	}
	probes := []probe{
		{"vigembus", "ViGEmBus virtual controller driver: lets pescoop feed your friend's inputs to PES 2013 as the other player (virtual Xbox 360 pad). Fix if missing: install ViGEmBus 1.22.0 separately (the pescoop download is just the exe, it does not include the driver), restart Windows if asked, then restart pescoop",
			nil, []string{`C:\Windows\System32\drivers\ViGEmBus.sys`}},
		{"xinput", "XInput (built into Windows): PES 2013 reads the virtual pad through it. Fix if missing: update Windows; do not delete xinput DLLs from System32",
			nil, []string{`C:\Windows\System32\xinput1_3.dll`, `C:\Windows\System32\xinput1_4.dll`}},
		{"pes2013", "PES 2013 installed, same version and patch as your friend (mismatched patches desync matches and corrupt careers). Fix if missing: install PES 2013 and the agreed patch on both PCs",
			[]string{"pes2013"}, []string{`C:\Program Files (x86)\KONAMI\Pro Evolution Soccer 2013\pes2013.exe`, `C:\Program Files\KONAMI\Pro Evolution Soccer 2013\pes2013.exe`}},
	}
	found := make([]bool, len(probes))
	var wg sync.WaitGroup
	for i, pr := range probes {
		wg.Add(1)
		go func(i int, pr probe) {
			defer wg.Done()
			found[i] = toolPresent(pr.bins, pr.paths)
		}(i, pr)
	}
	wg.Wait()
	for i, pr := range probes {
		add(pr.name, found[i], pr.detail)
	}
	return checks
}

// toolPresent checks PATH names first, then known Windows install
// paths, plus per-user installs under LOCALAPPDATA.
// It only looks; it never runs the tool.
func toolPresent(bins, windowsPaths []string) bool {
	for _, name := range bins {
		if _, err := exec.LookPath(name); err == nil {
			return true
		}
	}
	if runtime.GOOS != "windows" {
		return false
	}
	candidates := append([]string{}, windowsPaths...)
	if local := os.Getenv("LOCALAPPDATA"); local != "" {
		for _, p := range windowsPaths {
			base := filepath.Base(filepath.Dir(p))
			candidates = append(candidates,
				filepath.Join(local, "Programs", base, filepath.Base(p)),
				filepath.Join(local, base, filepath.Base(p)))
		}
	}
	for _, p := range candidates {
		if _, err := os.Stat(p); err == nil {
			return true
		}
	}
	return false
}
