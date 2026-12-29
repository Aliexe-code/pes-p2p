# 01 Save intelligence slice
Status: resolved

Acceptance:
- [x] Parser: FL*.bin/EDIT.bin kind, size, mtime/age, SHA-256,
      header hex + printable text, empty/future-date warnings
- [x] Diff two saves: merged byte ranges, changed count,
      parallel chunks, truncated-range guard
- [x] Funds candidate scan documented EXPERIMENTAL, read-only
- [x] GUI career card: save age/size/hash, last backup,
      sync freshness with plain-language advice
- [x] CLI inspect/diff-saves/funds-scan, friendly errors
- [x] TDD, race tests, make ci, Windows vet

## Answer
Landed in internal/coop/saveinfo.go + CLI/GUI wiring. Waiver:
no real PES save available here; header/funds semantics verify
against Ali+friend real FL*.bin after the friendly-match test.
