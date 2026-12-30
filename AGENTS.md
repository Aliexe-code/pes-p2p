# AGENTS.md — pescoop

PES 2013 co-op Master League companion. Go, stdlib only, single
static binary. Direct P2P netplay: pescoop itself connects both
games (UDP input sync, room code, lockstep). NO streaming, no
third-party app (Ali, grill-with-docs 2026-12-30; CONTEXT.md,
docs/adr/0001). Career: save sync + turn lock. Virtual pad via
ViGEmBus installed separately (not in the pescoop zip). Never modifies the save format.

## Workflow (Matt Pocock skills)

grill-with-docs -> to-spec -> to-tickets -> implement (TDD) -> code-review.

- TDD: red-green-refactor, one test at a pre-agreed seam, behavior
  through public functions only. Seams: `internal/coop` (core) and
  `internal/app.Run` (CLI surface).
- Tickets are tracer-bullet vertical slices with blocking edges;
  quiz before publishing. Local markdown under `.scratch/` until a
  GitHub repo exists.
- Code review: two axes, Standards and Spec, before merging.
- `PROGRESS.md` is the dated log, newest first. Update it as work lands.

## Bounded contexts

- **Core** (`internal/coop`): config, lock, backup, hashing, doctor,
  read-only save intelligence (inspect/diff/funds candidates).
  Pure file logic, no CLI concerns, time injected for testability.
- **Netplay** (`internal/netplay`): UDP P2P packets, jitter buffer,
  lockstep delay, room codes, recorder/checkpoints. Bounded
  goroutines (recv + ping), context cancellation.
- **Controller** (`internal/controller`): PadState mapping,
  ViGEmBus wire protocol, 60Hz engine state machine (pure, tested
  anywhere); Windows XInput reading + virtual-pad injection via
  stdlib syscall only. Neutral-on-disconnect/silence/close always.
- **Surface** (`internal/app`, `internal/web`, `cmd/pescoop`): CLI +
  embedded GUI dashboard. Presentation only; behavior lives in Core.
  GUI binds 127.0.0.1 only, POSTs need the per-run token.

## Rules

- Go first: performance, memory, single binary for Windows.
- No new dependencies without a ticket that justifies them.
- Never write outside the save/sync/config dirs the user configured.
- `--force` lock overrides exist for agreed rescues only; error
  messages must say so.
- Before reporting: `make ci` and `GOOS=windows go vet ./...` green.
- Commits under Ali Mohammed's identity, no co-author trailers.
