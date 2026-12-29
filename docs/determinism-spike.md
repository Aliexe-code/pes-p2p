# Determinism spike: does PES 2013 stay in sync?

The whole design stands on this. Lockstep sends only inputs; both
games must produce identical matches from identical inputs.

## Setup (both PCs)
1. Same PES 2013 version + patch, same settings (resolution can
   differ; gameplay settings, difficulty, match length identical).
2. Same career save: Start session pulls it; verify hashes match
   in pescoop GUI career card on both PCs.
3. Create/join room, confirm Connected + ping in GUI.
4. Both load the Master League, same fixture, same team P1/P2,
   same formation/tactics, kick off on a counted signal.

## Test ladder (record everything)
1. **Idle test**: kick off, nobody touches pads, 2 minutes.
   Compare score/clock/positions by screenshot at 1:00, 2:00.
2. **Scripted inputs**: replay a recorded input file (Recorder
   JSONL) on both PCs instead of live pads. Compare checkpoints.
3. **Live co-op friendly**: 10 minutes real play. Note first
   visible divergence time, if any (score, ball position, fouls).
4. **Full match** if 3 passes.

## Pass / fail
- Pass: identical score/events, checkpoint chains equal.
  Proceed: injection polish, NAT traversal, installer.
- Fail: capture divergence time + both recordings + saves.
  Re-grill: state-sync RE, periodic resync points (half-time),
  or scope cut. Do not build more netplay on a failed spike.

## Known desync risks
AI randomness with unshared seed, frame-rate differences (cap
both to 60fps, vsync on), different patch data, settings drift,
cutscene/menu timing differences. Menus are NOT synced in v1:
both players navigate to kickoff manually, inputs sync in match.
