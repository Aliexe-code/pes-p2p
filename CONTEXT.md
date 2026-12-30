# CONTEXT — pescoop domain language

Locked by grill-with-docs with Ali, 2026-12-30. Yes to all:

- **Direct P2P, no streaming.** pescoop itself connects both PES
  2013 games. No Parsec/Rubylight/Nightjar/Sunshine/Moonlight, no
  screen sharing, no host/guest stream. Each PC runs its own game.
- **Room code + NAT.** Creator opens a room, gets a `PES-…` code
  (address + UDP port + invite token), friend joins with it.
  STUN on the room socket puts the creator's public endpoint in
  the code and both sides hole-punch (hello retransmit/reply,
  250ms keepalive); local-address fallback + UDP 27513 forward
  for symmetric NAT/CGNAT, relay is future work
  (`docs/low-latency.md`).
- **One career.** A single Master League save, auto save-sync with
  turn lock: only one player advances the career at a time
  (Start/Finish session), backups before overwrite, hash guard.
- **Same team, P1/P2.** Creator is player 1, joiner player 2, both
  controlling the same team. Controller inputs sync per frame
  (delay-based lockstep) so both games apply identical inputs.
- **Desync = detect + restart (v1).** Checkpoint hashes detect
  divergence; v1 answer is restart the match from the same save.
  No rollback (impossible without game state save/load).
- **Only our exe + PES.** Same PES version/patch on both PCs.
  Virtual controller driver (ViGEmBus) ships inside our installer;
  the friend installs nothing else.
- **No voice in v1.** Players use whatever they already use.

## Terms

- **Room**: one P2P connection between two pescoop apps.
- **Frame**: one player's controller state for one 60fps tick.
- **Lockstep delay**: frames your own input waits so the friend's
  input for the same frame has arrived on both PCs.
- **Checkpoint**: hash chain over inputs; mismatch = desync.
- **Turn**: who may advance the shared career right now (lock).
- **Session**: Start (pull career + take turn) → play → Finish
  (push career + release turn).

- **Creator authoritative (ADR-0002).** Creator schedules sync
  start epoch; both confirm at GO; delay applied to inputs;
  state checkpoints prove same match or DESYNC. Connected alone
  is not same match.
