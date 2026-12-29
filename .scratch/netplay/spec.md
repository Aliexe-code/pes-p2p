# Spec: Direct P2P netplay (pivot from streaming)

Source: Ali grill-with-docs 2026-12-30, yes to all. See
CONTEXT.md + docs/adr/0001-direct-p2p-input-sync.md.

## Requirements
1. Room code create/join, direct UDP P2P, NAT-friendly fixed port.
2. One shared career: auto save sync + turn lock (existing).
3. Same team P1/P2, per-frame input sync, delay lockstep.
4. Desync detect via checkpoint hashes; v1 restart match.
5. Only pescoop.exe + PES 2013 same patch; ViGEmBus in installer.
6. No voice v1. Friendly problem+fix errors everywhere.
7. Go concurrency bounded, context cancel, TDD, benchmarks.

## Seams
- internal/netplay (packet/jitter/peer/recorder) public API.
- internal/web GUI connect screen; internal/app CLI netplay.
- internal/coop unchanged except doctor/checklist wording.

## Out of scope v1
Rollback, memory sync, hole punching/relay, voice, versus mode,
more than 2 players, anti-cheat concerns (private friend match).
