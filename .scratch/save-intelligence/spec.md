# Save-file intelligence — spec

Research-safe, read-only understanding of FL*.bin / EDIT.bin.
We never write to a save and never guess-edit offsets.

## Seams
- Core `internal/coop`: InspectSaves, DiffSaves,
  ScanFundsCandidates (experimental), CareerSummaryFor.
- Surfaces: CLI `inspect`/`diff-saves`/`funds-scan`, GUI career card.

## Rules
- Headers/sizes/dates/hashes are facts; funds candidates are
  hypotheses. A candidate becomes knowledge only when diffing
  saves before/after a known funds change isolates the same
  offset repeatedly, on real saves from both players.
- Friendly errors: problem + fix everywhere.
- Concurrency bounded (4 workers), deterministic ordering.

## Out of scope
- Editing funds/players, decrypting/obfuscation reversal,
  touching the running game. Needs its own ticket + real saves.
