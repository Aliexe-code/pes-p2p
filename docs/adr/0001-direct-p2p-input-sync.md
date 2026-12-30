# ADR-0001: Direct P2P input sync, no streaming

Date: 2026-12-30. Status: accepted (Ali, grill-with-docs).

## Decision
pescoop connects both PES 2013 instances directly: UDP peer-to-peer,
room code, timestamped controller frames, jitter buffer,
delay-based lockstep, checkpoint-hash desync detection. The
friend's inputs are fed to PES as a virtual Xbox 360 pad
(ViGEmBus, installed separately; not in the pescoop zip). Career save sync + turn lock
unchanged. No streaming, no third-party app, no voice in v1.

## Alternatives rejected
- Streaming (Parsec/Rubylight+Nightjar/Sunshine+Moonlight): Ali
  rejected host/guest screen model explicitly.
- Rollback netcode (GGPO-style): needs deterministic sim plus
  save/load/advance-without-render; a closed 2013 game exposes
  none of that. Delay lockstep is the only input-sync design
  available from outside the game.
- Memory/state sync, patching dead online protocol: deepest RE,
  months, fragile. Only if determinism spike fails.

## Consequences
- Works only if PES 2013 is deterministic for identical inputs
  from identical save/settings. UNPROVEN until two-PC spike
  (docs/determinism-spike.md). If it desyncs, v1 detects and
  restarts; then we re-grill state-sync vs scope cut.
- Input delay = ~half RTT + jitter, in frames (2–12). Cross-city
  ping decides feel; same-team co-op tolerates more than versus.
- NAT: STUN same-socket public-endpoint discovery + simultaneous
  hello hole punching (landed 2026-12-30, docs/low-latency.md);
  local fallback + UDP 27513 forward for symmetric NAT/CGNAT.
  Relay remains future work, not v1.
- ViGEmBus is retired upstream (final 1.22.0, signed, works on
  Win10/11); bundling it is a known, accepted risk with a
  documented fallback search if Windows breaks it.
