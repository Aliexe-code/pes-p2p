package coop

// Save-file intelligence: read-only inspection of ML*.bin/FL*.bin
// careers and OPTION.bin/EDIT.bin option files.
// Research-safe by design: we read headers, sizes, dates, hashes and
// byte-level differences, and we scan for *candidate* funds values.
// We never write to a save, never guess-edit offsets, and never
// claim a candidate offset is the real funds field until it is
// proven against real saves from both players (see
// .scratch/save-intelligence/spec.md).

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const headerBytes = 32

// SaveInfo describes one career file without interpreting it.
type SaveInfo struct {
	Name       string        `json:"name"`
	Kind       string        `json:"kind"` // master-league | option-file
	Size       int64         `json:"size"`
	ModTime    time.Time     `json:"modified"`
	Age        time.Duration `json:"age_ns"`
	Hash       string        `json:"hash"`        // full SHA-256 hex
	HeaderHex  string        `json:"header_hex"`  // first bytes, hex
	HeaderText string        `json:"header_text"` // printable rendering, '.' otherwise
	Warnings   []string      `json:"warnings,omitempty"`
}

func saveKind(name string) string {
	if IsOptionFile(name) {
		return "option-file"
	}
	return "master-league"
}

// InspectSaves reads metadata for every career file in dir, in
// parallel (bounded). Read-only; friendly errors.
func InspectSaves(dir string, now time.Time) ([]SaveInfo, error) {
	names, err := SaveFiles(dir)
	if err != nil {
		return nil, fmt.Errorf("could not open the save folder %s. Fix: check the folder exists (Documents\\KONAMI\\Pro Evolution Soccer 2013\\save) and re-run setup if it moved (%w)", dir, err)
	}
	infos := make([]SaveInfo, len(names))
	errs := make([]error, len(names))
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for i, name := range names {
		wg.Add(1)
		go func(i int, name string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			infos[i], errs[i] = inspectSave(filepath.Join(dir, name), name, now)
		}(i, name)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			return nil, fmt.Errorf("could not read save file %s. Fix: close PES 2013 if it is saving, wait for syncing to finish, then try again (%w)", names[i], err)
		}
	}
	return infos, nil
}

func inspectSave(path, name string, now time.Time) (SaveInfo, error) {
	info, err := os.Stat(path)
	if err != nil {
		return SaveInfo{}, err
	}
	hash, err := HashFile(path)
	if err != nil {
		return SaveInfo{}, err
	}
	head := make([]byte, headerBytes)
	f, err := os.Open(path)
	if err != nil {
		return SaveInfo{}, err
	}
	n, _ := io.ReadFull(f, head)
	f.Close()
	head = head[:n]
	si := SaveInfo{
		Name: name, Kind: saveKind(name), Size: info.Size(),
		ModTime: info.ModTime().UTC(), Age: now.Sub(info.ModTime()),
		Hash: hash, HeaderHex: hex.EncodeToString(head),
		HeaderText: printable(head),
	}
	if si.Age < 0 {
		si.Age = 0
		si.Warnings = append(si.Warnings, "this file is dated in the future; check the PC clock or wait for syncing to finish")
	}
	if info.Size() == 0 {
		si.Warnings = append(si.Warnings, "this save file is empty, so the career did not save properly. Fix: load the career in PES 2013 and save once, or restore the newest backup")
	}
	return si, nil
}

func printable(b []byte) string {
	var sb strings.Builder
	for _, c := range b {
		if c >= 0x20 && c < 0x7f {
			sb.WriteByte(c)
		} else {
			sb.WriteByte('.')
		}
	}
	return sb.String()
}

// ByteRange is a run of differing bytes, [Start, End).
type ByteRange struct {
	Start int64 `json:"start"`
	End   int64 `json:"end"`
}

func (r ByteRange) Length() int64 { return r.End - r.Start }

// SaveDiff compares two save files byte by byte. Ranges are merged
// and capped in count so a totally different save stays readable;
// ChangedBytes always counts every differing byte.
type SaveDiff struct {
	LeftSize     int64       `json:"left_size"`
	RightSize    int64       `json:"right_size"`
	Same         bool        `json:"same"`
	ChangedBytes int64       `json:"changed_bytes"`
	Ranges       []ByteRange `json:"ranges"`
	Truncated    bool        `json:"ranges_truncated,omitempty"`
}

const (
	diffChunk  = 64 * 1024
	maxRanges  = 200
	diffWorker = 4
)

// DiffSaves compares two files in parallel chunks. Read-only.
// Typical use: before/after one in-game action, to learn which
// regions of the save that action touches.
func DiffSaves(left, right string) (SaveDiff, error) {
	lf, err := os.Open(left)
	if err != nil {
		return SaveDiff{}, fmt.Errorf("could not open %s. Fix: check the file path exists and syncing finished (%w)", left, err)
	}
	defer lf.Close()
	rf, err := os.Open(right)
	if err != nil {
		return SaveDiff{}, fmt.Errorf("could not open %s. Fix: check the file path exists and syncing finished (%w)", right, err)
	}
	defer rf.Close()
	li, err := lf.Stat()
	if err != nil {
		return SaveDiff{}, err
	}
	ri, err := rf.Stat()
	if err != nil {
		return SaveDiff{}, err
	}
	d := SaveDiff{LeftSize: li.Size(), RightSize: ri.Size()}
	common := min(li.Size(), ri.Size())
	chunks := int((common + diffChunk - 1) / diffChunk)
	perChunk := make([][]ByteRange, chunks)
	changed := make([]int64, chunks)
	sem := make(chan struct{}, diffWorker)
	var wg sync.WaitGroup
	for c := 0; c < chunks; c++ {
		wg.Add(1)
		go func(c int) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			start := int64(c) * diffChunk
			size := min(int64(diffChunk), common-start)
			lb := make([]byte, size)
			rb := make([]byte, size)
			if _, err := lf.ReadAt(lb, start); err != nil && err != io.EOF {
				return
			}
			if _, err := rf.ReadAt(rb, start); err != nil && err != io.EOF {
				return
			}
			if bytes.Equal(lb, rb) {
				return
			}
			var runStart int64 = -1
			for i := int64(0); i < size; i++ {
				if lb[i] != rb[i] {
					changed[c]++
					if runStart < 0 {
						runStart = start + i
					}
				} else if runStart >= 0 {
					perChunk[c] = append(perChunk[c], ByteRange{runStart, start + i})
					runStart = -1
				}
			}
			if runStart >= 0 {
				perChunk[c] = append(perChunk[c], ByteRange{runStart, start + size})
			}
		}(c)
	}
	wg.Wait()
	for c := 0; c < chunks; c++ {
		d.ChangedBytes += changed[c]
		for _, r := range perChunk[c] {
			if n := len(d.Ranges); n > 0 && d.Ranges[n-1].End == r.Start {
				d.Ranges[n-1].End = r.End
			} else if len(d.Ranges) < maxRanges {
				d.Ranges = append(d.Ranges, r)
			} else {
				d.Truncated = true
			}
		}
	}
	if li.Size() != ri.Size() {
		tail := ByteRange{common, max(li.Size(), ri.Size())}
		d.ChangedBytes += tail.Length()
		if n := len(d.Ranges); n > 0 && d.Ranges[n-1].End == tail.Start {
			d.Ranges[n-1].End = tail.End
		} else if len(d.Ranges) < maxRanges {
			d.Ranges = append(d.Ranges, tail)
		} else {
			d.Truncated = true
		}
	}
	d.Same = d.ChangedBytes == 0
	return d, nil
}

// FundsCandidate is one aligned 32-bit value in a plausible money
// range. EXPERIMENTAL: most candidates are coincidence. A candidate
// only becomes knowledge when diffing saves before/after a known
// funds change isolates the same offset repeatedly.
type FundsCandidate struct {
	Offset int64  `json:"offset"`
	Value  uint32 `json:"value"`
	Endian string `json:"endian"` // little | big
}

// ScanFundsCandidates lists aligned uint32 values in [minV, maxV].
// Read-only, capped at limit results.
func ScanFundsCandidates(path string, minV, maxV uint32, limit int) ([]FundsCandidate, error) {
	if minV > maxV {
		return nil, fmt.Errorf("the funds range is backwards (%d to %d). Fix: give the smaller amount first, e.g. 1000000 500000000", minV, maxV)
	}
	if limit <= 0 {
		limit = 50
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("could not open %s. Fix: check the file path exists and syncing finished (%w)", path, err)
	}
	var out []FundsCandidate
	for off := 0; off+4 <= len(data) && len(out) < limit; off += 4 {
		le := binary.LittleEndian.Uint32(data[off:])
		if le >= minV && le <= maxV {
			out = append(out, FundsCandidate{int64(off), le, "little"})
			if len(out) >= limit {
				break
			}
		}
		be := binary.BigEndian.Uint32(data[off:])
		if be != le && be >= minV && be <= maxV {
			out = append(out, FundsCandidate{int64(off), be, "big"})
		}
	}
	return out, nil
}

// BackupInfo is the newest backup under <sync>/backups.
type BackupInfo struct {
	Name string        `json:"name"`
	Path string        `json:"path"`
	When time.Time     `json:"when"`
	Age  time.Duration `json:"age_ns"`
}

// CareerSummary is the GUI career card: saves, last backup, and
// whether the shared folder has caught up.
type CareerSummary struct {
	Saves       []SaveInfo  `json:"saves"`
	LastBackup  *BackupInfo `json:"last_backup,omitempty"`
	SyncState   string      `json:"sync_state"` // in-sync | local-newer | shared-newer | unknown
	SyncMessage string      `json:"sync_message"`
}

func CareerSummaryFor(cfg Config, now time.Time) (CareerSummary, error) {
	saves, err := InspectSaves(cfg.SaveDir, now)
	if err != nil {
		return CareerSummary{}, err
	}
	sum := CareerSummary{Saves: saves, SyncState: "unknown",
		SyncMessage: "Could not compare with the shared folder yet. Fix: check the shared folder in setup, then refresh."}
	if b, ok := lastBackup(filepath.Join(cfg.SyncDir, "backups"), now); ok {
		sum.LastBackup = &b
	}
	if cfg.SyncDir == cfg.SaveDir {
		sum.SyncState = "in-sync"
		sum.SyncMessage = "Save folder and shared folder are the same folder, so there is nothing to wait for."
		return sum, nil
	}
	diffs, err := CompareDirs(cfg.SaveDir, cfg.SyncDir)
	if err != nil {
		return sum, nil // summary still useful; message explains
	}
	if len(diffs) == 0 {
		sum.SyncState = "in-sync"
		sum.SyncMessage = "In sync: your career matches the shared folder. Safe to play when it is your turn."
		return sum, nil
	}
	// Which side is newer decides the advice.
	localNew, sharedNew := newestMod(saves), time.Time{}
	if shared, err := InspectSaves(cfg.SyncDir, now); err == nil {
		sharedNew = newestMod(shared)
	}
	if localNew.After(sharedNew) {
		sum.SyncState = "local-newer"
		sum.SyncMessage = "Your save is newer than the shared folder. Fix: wait for syncing to finish before finishing your turn, so your friend gets this career."
	} else {
		sum.SyncState = "shared-newer"
		sum.SyncMessage = "The shared folder has a newer career. Fix: wait for syncing to finish and do not play yet, or you will overwrite your friend's session."
	}
	return sum, nil
}

func newestMod(saves []SaveInfo) time.Time {
	var newest time.Time
	for _, s := range saves {
		if s.ModTime.After(newest) {
			newest = s.ModTime
		}
	}
	return newest
}

func lastBackup(root string, now time.Time) (BackupInfo, bool) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return BackupInfo{}, false
	}
	var best BackupInfo
	found := false
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		when := info.ModTime()
		// Backup names start with the creation timestamp; prefer it
		// over directory mtime, which sync tools may rewrite.
		if len(e.Name()) >= 18 {
			if t, err := time.Parse("2006-01-02T150405Z", e.Name()[:18]); err == nil {
				when = t
			}
		}
		if !found || when.After(best.When) {
			best = BackupInfo{Name: e.Name(), Path: filepath.Join(root, e.Name()),
				When: when.UTC(), Age: now.Sub(when)}
			found = true
		}
	}
	if found && best.Age < 0 {
		best.Age = 0
	}
	return best, found
}

// HumanAge renders a duration the way a friend reads it.
func HumanAge(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%d min ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%d h ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%d d ago", int(d.Hours()/24))
	}
}

// HumanSize renders bytes compactly.
func HumanSize(n int64) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1024*1024:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	default:
		return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
	}
}
