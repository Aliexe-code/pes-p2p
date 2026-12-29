# 01 Start/Finish session automation
Status: resolved
Blocked by: none
Acceptance:
- [x] Start: lock check, backup-first pull, hash conflict guard, lock, checklist
- [x] Finish: backup, push, verify, baseline, unlock, summary
- [x] GUI big buttons + CLI start/finish, friendly errors
- [x] TDD unit + two-player integration + GUI e2e, concurrency bounded
- [x] make ci + GOOS=windows go vet green, VERSION untouched

## Answer
StartSession/FinishSession in internal/coop/session.go (ctx-first),
GUI hero Start/Finish + /api/session/*, CLI start/finish.
Baseline hashes in pescoop.session.json guard conflicts; backup
before overwrite; atomic temp+rename parallel copies, hash verify.
Concurrency: bounded pools (4) hashing/copying/backup, context
cancellation end to end (ManifestForContext/BackupContext/
ctxReader), leak test, race green. Benchmarks (2x1MiB saves):
Start ~5-8ms, Finish ~9.3ms, Manifest ~1.3ms, Copy ~2-3ms.
Waivers: real Windows/Rubylight test + repo push still waiting.
