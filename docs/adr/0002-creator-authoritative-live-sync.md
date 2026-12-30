# ADR-0002 Creator-authoritative live sync

Status: accepted 2026-12-30 (grill pivot after first real test:
connected, inputs flowing, but two different matches, players
cannot see each other).

## Why connected was not same match
Each PC runs its own PES simulation. Input packets only help if
ALL hold: (1) P2 virtual pad actually assigned to same team in
game (side select; Master League may skip it - unproven blocker),
(2) both matches start same frame from identical state,
(3) inputs applied on same game frame both PCs (lockstep delay
actually applied - previously computed for display, never applied;
remote injected on arrival, local physical pad immediate),
(4) PES deterministic given identical inputs (AI/RNG/frame pacing
unknown). Any one failing = two different matches. There is no
"sync every millisecond" state stream to copy: PES exposes no
state API, and writing memory state without known addresses/
structures would corrupt the game.

## Decision
Creator is authoritative for match epoch. Sync start: creator
schedules start T+3s, retransmitted, joiner acks, both dashboards
count down, both confirm kick-off at GO, engine Align() resets
frame numbering both PCs at zero. Remote inputs held DelayFrames
(from ping+jitter, live) before virtual-pad injection; missing
frames repeat last pad and count as align repeats. State
checkpoints (hash of score/clock/ball when memscan addresses are
known, input-chain until then) exchange live: match / DESYNC.
Read-only memscan finds live addresses by snapshot-diff; never
writes game memory in this slice.

## Honest limits
Local physical pad still acts immediately in own game; true
lockstep needs both players routed through delayed virtual pads
with physical pads unassigned in PES (next ticket, needs side
select proof). Clock skew residual after RTT/2 correction.
Determinism unproven until Exhibition side-select test + state
checkpoints match for a full half. If PES is non-deterministic,
only memory state sync (creator writes joiner state) can force
one match - that needs addresses + structures from memscan first.
