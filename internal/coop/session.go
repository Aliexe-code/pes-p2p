package coop

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Session automation: one click instead of lock/backup/sync/unlock
// choreography. The shared folder holds the canonical career copy,
// the turn lock, backups, and pescoop.session.json with the
// last-synced baseline hashes used by the conflict guard.

const sessionFile = "pescoop.session.json"

// SessionState is the shared record of the last synced career.
type SessionState struct {
	Player     string            `json:"player"`
	StartedAt  time.Time         `json:"started_at"`
	FinishedAt *time.Time        `json:"finished_at,omitempty"`
	Baseline   map[string]string `json:"baseline"`          // name -> sha256 at last sync
	Deleted    []string          `json:"deleted,omitempty"` // tombstones: deleted last session
}

// SessionSummary is the plain-language result of start/finish.
type SessionSummary struct {
	Player    string        `json:"player"`
	StartedAt time.Time     `json:"started_at"`
	Duration  time.Duration `json:"duration,omitempty"`
	Pulled    []string      `json:"pulled,omitempty"`
	Pushed    []string      `json:"pushed,omitempty"`
	Backup    string        `json:"backup,omitempty"`
	Hashes    []string      `json:"hashes,omitempty"` // "FL01.bin #abc123…"
	Checklist []string      `json:"checklist"`
	Message   string        `json:"message"`
}

func ReadSessionState(syncDir string) (SessionState, bool, error) {
	data, err := readFileBounded(filepath.Join(syncDir, sessionFile), 1<<20)
	if os.IsNotExist(err) {
		return SessionState{}, false, nil
	}
	if err != nil {
		return SessionState{}, false, err
	}
	var st SessionState
	if err := json.Unmarshal(data, &st); err != nil {
		return SessionState{}, false, fmt.Errorf("the session record in the shared folder is damaged. Fix: make sure syncing finished; if it stays broken, delete pescoop.session.json there and start again (your save files are not touched) (%w)", err)
	}
	return st, true, nil
}

func writeSessionState(syncDir string, st SessionState) error {
	if err := os.MkdirAll(syncDir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(syncDir, sessionFile), append(data, '\n'))
}

func sameDir(a, b string) bool {
	aa, err1 := filepath.Abs(a)
	bb, err2 := filepath.Abs(b)
	if err1 != nil || err2 != nil {
		return false
	}
	if ea, err := filepath.EvalSymlinks(aa); err == nil {
		aa = ea
	}
	if eb, err := filepath.EvalSymlinks(bb); err == nil {
		bb = eb
	}
	return aa == bb
}

func manifestsEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

// manifestsParallel hashes local + shared at once (bounded inside
// ManifestFor); session start/finish sit on the user's path.
func manifestsParallel(ctx context.Context, cfg Config, now time.Time) (local, shared Manifest, err error) {
	type res struct {
		m   Manifest
		err error
	}
	lch, sch := make(chan res, 1), make(chan res, 1)
	go func() { m, e := ManifestForContext(ctx, cfg.SaveDir, now); lch <- res{m, e} }()
	go func() { m, e := ManifestForContext(ctx, cfg.SyncDir, now); sch <- res{m, e} }()
	l, s := <-lch, <-sch
	if l.err != nil {
		return Manifest{}, Manifest{}, fmt.Errorf("could not read your save folder. Fix: check the save folder in setup exists (%w)", l.err)
	}
	if s.err != nil {
		return Manifest{}, Manifest{}, fmt.Errorf("could not read the shared folder. Fix: check the shared folder in setup and that syncing is running (%w)", s.err)
	}
	return l.m, s.m, nil
}

// copySaves copies named save files src->dst in parallel (bounded),
// each hash-verified in a temp file before rename, so a torn or
// mutated source never lands. Save files in dst that are not in
// want are removed afterwards: deletions propagate instead of
// resurrecting. Returns copied names.
func copySaves(ctx context.Context, src, dst string, want map[string]string) ([]string, error) {
	names := make([]string, 0, len(want))
	for n := range want {
		names = append(names, n)
	}
	sort.Strings(names)
	if err := os.MkdirAll(dst, 0o700); err != nil {
		return nil, err
	}
	errs := make(chan error, len(names))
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
				errs <- ctx.Err()
				return
			}
			if err := copyVerified(ctx, filepath.Join(src, name), dst, name, want[name]); err != nil {
				errs <- fmt.Errorf("could not copy %s. Fix: check disk space, close PES 2013 if it is open, and wait for syncing (%w)", name, err)
			}
		}(name)
	}
	wg.Wait()
	close(errs)
	if err := <-errs; err != nil {
		return nil, err
	}
	// Propagate deletions only after every copy verified.
	existing, err := SaveFiles(dst)
	if err != nil {
		return nil, err
	}
	for _, name := range existing {
		if _, ok := want[name]; !ok {
			if err := os.Remove(filepath.Join(dst, name)); err != nil {
				return nil, fmt.Errorf("could not remove deleted save %s. Fix: close PES 2013, then try again (%w)", name, err)
			}
		}
	}
	return names, nil
}

func hashLines(files map[string]string) []string {
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	out := make([]string, 0, len(names))
	for _, n := range names {
		out = append(out, fmt.Sprintf("%s #%s", n, files[n][:12]))
	}
	return out
}

// StartSession: check lock free -> conflict guard -> backup local ->
// pull shared save -> take lock. Force lets the shared copy win a
// conflict (local progress is backed up first either way).
func StartSession(ctx context.Context, cfg Config, now time.Time, force bool) (SessionSummary, error) {
	if err := ctx.Err(); err != nil {
		return SessionSummary{}, fmt.Errorf("start cancelled before anything changed. Fix: press Start session again (%w)", err)
	}
	if lk, ok, err := ReadLock(cfg.SyncDir); err != nil {
		return SessionSummary{}, err
	} else if ok && !lk.IsOwner(cfg.LockID()) && !lk.Stale(now) && !force {
		return SessionSummary{}, fmt.Errorf("%s is playing the career since %s. Fix: wait for them to press Finish session (the turn auto-expires after %s), or ask them to finish; --force only if they agreed",
			lk.Owner, lk.AcquiredAt.Format("15:04, 2 Jan"), StaleAfter)
	}
	local, shared, err := manifestsParallel(ctx, cfg, now)
	if err != nil {
		return SessionSummary{}, err
	}
	if len(local.Files) == 0 && len(shared.Files) == 0 {
		return SessionSummary{}, fmt.Errorf("no Master League save found in your save folder or the shared folder. Fix: the host creates the career in PES 2013, picks the team, saves once, then presses Start session")
	}
	state, hasState, err := ReadSessionState(cfg.SyncDir)
	if err != nil {
		return SessionSummary{}, err
	}
	same := sameDir(cfg.SaveDir, cfg.SyncDir)
	if !same && !force && len(local.Files) > 0 && len(shared.Files) > 0 &&
		!manifestsEqual(local.Files, shared.Files) {
		// Safe pull only if local is exactly the last synced baseline
		// (nothing unsynced to lose). Anything else is a conflict.
		safe := hasState && manifestsEqual(local.Files, state.Baseline)
		if hasState && !safe {
			// Safe if local only differs by files the friend
			// deleted last session (tombstones): pull removes them.
			safe = true
			for name, sum := range local.Files {
				if state.Baseline[name] == sum {
					continue
				}
				deleted := false
				for _, d := range state.Deleted {
					if d == name {
						deleted = true
					}
				}
				if !deleted {
					safe = false
				}
			}
		}
		if !safe {
			return SessionSummary{}, fmt.Errorf("your save and the shared career are different, and yours has progress that was never shared. Fix: if your friend's session is the real career, start again with --force (your save is backed up first); if yours is the real one, ask your friend not to play and finish from your PC first")
		}
	}
	sum := SessionSummary{Player: cfg.Player, StartedAt: now.UTC()}
	// Backup first: pull must never be able to lose local progress.
	if len(local.Files) > 0 {
		dest, _, err := BackupContext(ctx, cfg.SaveDir, filepath.Join(cfg.SyncDir, "backups"), "before-session", now)
		if err != nil {
			return SessionSummary{}, err
		}
		sum.Backup = dest
	}
	// Acquire BEFORE pulling: the loser of a simultaneous start
	// must not have already overwritten their local career.
	if _, err := AcquireLockAs(cfg.SyncDir, cfg.Player, cfg.LockID(), now, force); err != nil {
		return SessionSummary{}, err
	}
	releaseOnFail := func(err error) (SessionSummary, error) {
		_ = ReleaseLockAs(cfg.SyncDir, cfg.Player, cfg.LockID(), false)
		return SessionSummary{}, err
	}
	baseline := shared.Files
	if !same && len(shared.Files) > 0 && !manifestsEqual(local.Files, shared.Files) {
		pulled, err := copySaves(ctx, cfg.SyncDir, cfg.SaveDir, shared.Files)
		if err != nil {
			return releaseOnFail(err)
		}
		sum.Pulled = pulled
	} else if len(shared.Files) == 0 {
		baseline = local.Files // host's fresh career; pushed on finish
	}
	if err := writeSessionState(cfg.SyncDir, SessionState{
		Player: cfg.Player, StartedAt: now.UTC(), Baseline: baseline,
	}); err != nil {
		_ = ReleaseLockAs(cfg.SyncDir, cfg.Player, cfg.LockID(), false)
		return SessionSummary{}, fmt.Errorf("could not record the session in the shared folder. Fix: check the shared folder is writable and syncing (%w)", err)
	}
	sum.Hashes = hashLines(baseline)
	backupStep := "Done: Your previous save backed up before anything was overwritten"
	if sum.Backup == "" {
		backupStep = "Done: No previous local save to back up (first session on this PC)"
	}
	sum.Checklist = []string{
		"Done: Turn is yours — nobody else can take the career",
		"Done: Latest shared career copied to your save folder (hash-verified)",
		backupStep,
		"Next: Open PES 2013 and load the Master League",
		"Next: Match together? Create or join a room in pescoop, then both load the same career in PES 2013",
		"Next: When done: save in-game, close PES, press Finish session",
	}
	if len(sum.Pulled) > 0 {
		sum.Message = fmt.Sprintf("Session started, %s. Pulled %d save file(s) from the shared folder; the career is yours.", cfg.Player, len(sum.Pulled))
	} else {
		sum.Message = fmt.Sprintf("Session started, %s. Your career is already up to date; the turn is yours.", cfg.Player)
	}
	return sum, nil
}

// FinishSession: backup -> conflict guard -> push to shared ->
// record baseline -> release lock -> summary. On any refusal the
// lock stays held so nobody else starts from a half-synced career.
func FinishSession(ctx context.Context, cfg Config, now time.Time, force bool) (SessionSummary, error) {
	if err := ctx.Err(); err != nil {
		return SessionSummary{}, fmt.Errorf("finish cancelled; your turn is still held. Fix: press Finish session again (%w)", err)
	}
	lk, ok, err := ReadLock(cfg.SyncDir)
	if err != nil {
		return SessionSummary{}, err
	}
	if !ok {
		return SessionSummary{}, fmt.Errorf("no session is running. Fix: press Start session before you play, then Finish session when you are done")
	}
	if !lk.IsOwner(cfg.LockID()) && !force {
		return SessionSummary{}, fmt.Errorf("%s holds the turn, not you (%s). Fix: ask %s to press Finish session on their PC; --force only if they agreed", lk.Owner, cfg.Player, lk.Owner)
	}
	local, shared, err := manifestsParallel(ctx, cfg, now)
	if err != nil {
		return SessionSummary{}, err
	}
	if len(local.Files) == 0 {
		return SessionSummary{}, fmt.Errorf("no Master League save in your save folder to share. Fix: save the career in PES 2013 first, then Finish session again (your turn is still held)")
	}
	state, hasState, err := ReadSessionState(cfg.SyncDir)
	if err != nil {
		return SessionSummary{}, err
	}
	same := sameDir(cfg.SaveDir, cfg.SyncDir)
	if !same && !force && hasState && len(shared.Files) > 0 &&
		!manifestsEqual(shared.Files, state.Baseline) &&
		!manifestsEqual(shared.Files, local.Files) {
		return SessionSummary{}, fmt.Errorf("the shared career changed while you were playing (sync conflict). Fix: do not overwrite blindly — compare with your friend whose session is real; --force pushes yours (theirs stays in backups/sync history). Your turn is still held")
	}
	sum := SessionSummary{Player: cfg.Player, StartedAt: lk.AcquiredAt, Duration: now.Sub(lk.AcquiredAt)}
	dest, _, err := BackupContext(ctx, cfg.SaveDir, filepath.Join(cfg.SyncDir, "backups"), "after-session", now)
	if err != nil {
		return SessionSummary{}, err
	}
	sum.Backup = dest
	if !same {
		pushed, err := copySaves(ctx, cfg.SaveDir, cfg.SyncDir, local.Files)
		if err != nil {
			return SessionSummary{}, err
		}
		sum.Pushed = pushed
	}
	fin := now.UTC()
	var deleted []string
	for name := range state.Baseline {
		if _, ok := local.Files[name]; !ok {
			deleted = append(deleted, name)
		}
	}
	sort.Strings(deleted)
	if err := writeSessionState(cfg.SyncDir, SessionState{
		Player: cfg.Player, StartedAt: lk.AcquiredAt, FinishedAt: &fin, Baseline: local.Files, Deleted: deleted,
	}); err != nil {
		return SessionSummary{}, fmt.Errorf("career copied but the session record could not be saved. Fix: check the shared folder is writable, then Finish session again (%w)", err)
	}
	if err := ReleaseLockAs(cfg.SyncDir, cfg.Player, cfg.LockID(), force); err != nil {
		return SessionSummary{}, err
	}
	sum.Hashes = hashLines(local.Files)
	sum.Checklist = []string{
		"Done: Career backed up",
		"Done: Latest save copied to the shared folder (hash-verified)",
		"Done: Turn released — your friend can Start session now",
		"Next: Wait for Syncthing/Drive to finish syncing before your friend plays",
	}
	sum.Message = fmt.Sprintf("Session finished, %s (%s). %s Your friend can play now.",
		cfg.Player, sum.Duration.Round(time.Minute), strings.Join(sum.Hashes, ", "))
	return sum, nil
}
