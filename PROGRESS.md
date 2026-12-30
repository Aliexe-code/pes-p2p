# PROGRESS

## 2026-12-30

- DLL pivot v0.2.9: dinput8 proxy built PE32 (clang i686,
  system DLL imports only), bridge protocol + installer TDD,
  GUI DLL card. Next proof on Ali PC: game launches, log +
  dashboard frame counting; then input substitution ticket.

- Live sync pivot v0.2.8: creator Sync start epoch+ack, applied
  delay queue, Align at GO, state checkpoints, memscan read-only.
  Root causes: delay never applied, no sync epoch, ML side select
  missing/P2 assignment unproven, determinism unknown.

- NAT both-directions 0 packets (TDD): diagnosis port remap
  27513->54637 + passive creator + connected-socket source-port
  filtering. UPnP/NAT-PMP auto mapping, two-STUN NAT class,
  punch-code simultaneous open, port spray, relay mode
  (`pescoop relay`, PESR- codes), exact diagnostics. VERSION 0.2.7.

- Guest join NetworkError (TDD): create/join async 202 +
  netplay_pending/netplay_error in status, netplay off the
  mutation lock, panic recovery + logs (server stays alive),
  frontend 10s fetch timeout + status retry, exact errors
  (code/step/target/packets/hellos/cause/fix), no generic
  NetworkError. VERSION 0.2.6.

- Urgent real-save fix (TDD): ML*.bin/OPTION.bin recognised
  everywhere via IsCareerSave/IsOptionFile (FL/EDIT variants
  kept); join NAT diagnostics (hellos/packets/waiting/target,
  firewall/swap-creator/port-forward hints) + early hello burst;
  ViGEmBus message corrected (driver not in pescoop zip, install
  1.22.0 separately). VERSION 0.2.5.

- Setup fix/reset (Ali entered wrong /save path, TDD): dashboard
  Setup card Edit setup/Reset setup with confirm, CLI setup/edit/
  reset --yes, config backup before edit/reset, install ID kept,
  save-path validation with no-save-files warning. Frontend icons
  and emojis removed, plain text. VERSION 0.2.4.

- CI failure diagnosis: hosted quality job fails govulncheck
  because setup-go installs Go from go.mod (1.26.0) and that
  stdlib has 24 known vulnerabilities fixed by 1.26.12;
  reproduced locally with GOTOOLCHAIN=go1.26.0 (fail) vs
  go1.26.12 (clean). Local runs used go1.27.5, which hid it.
  Fix: go.mod go 1.26.12, VERSION 0.2.3 for a fresh release
  tag. All other hosted steps reproduced green locally
  (gofmt/vet/windows-vet/race tests/windows test-compile/
  staticcheck linux+windows/goreleaser check+snapshot build);
  hosted windows-test and release status remain Ali-confirmed
  (check-runs unreadable from the connector).

- Adversarial review round (3 parallel reviewers + TDD fixes):
  web DNS-rebinding/origin/mutation-race, lock identity+atomicity,
  session acquire-before-pull/verify-before-rename/deletion
  tombstones, backup collisions, symlink/bounded reads, jitter
  frame loss + far-future poison, forged pong RTT, controller
  reconnect seq reset + neutral retry. Fuzz packet/room-code.
  Release dry-run: goreleaser config validated, Windows zip +
  sha256 built locally (goreleaser binary download timed out).
  docs/two-pc-test.md added. VERSION 0.2.2.

- Controller injection slice (ticket netplay/02, TDD):
  internal/controller — PadState mapping/deadzone/XUSB report,
  ViGEmBus IOCTL protocol payloads (exact-byte tests), 60Hz
  engine (poll->send neutral-on-disconnect, bounded newest-wins
  remote drain, >500ms silence neutral-once + resume, close
  neutral+unplug, context cancel, degrade-per-half friendly
  status), Windows XInput reading (xinput1_4/1_3/9_1_0, System32
  absolute paths, scan before virtual pad exists) and virtual
  Xbox 360 pad via direct DeviceIoControl (no ViGEmClient.dll),
  GUI room + CLI netplay bridge, `controller status|test`
  probe/mirror. Benchmarks mapping/engine. VERSION 0.2.1.
  CI fixes: staticcheck clean, Windows rename-replace MoveFileEx
  (os.Rename cannot replace on Windows), GoReleaser repo pes-p2p.
  Honest limit: untested on real Windows/PES; installer bundling
  ViGEmBus still open; determinism spike next (ticket 03).

- Lowest-latency netplay slice (TDD): STUN same-socket discovery
  (configurable servers, XOR-MAPPED-ADDRESS codec, fake-server
  tests, public room code + local fallback message), hello
  retransmit/reply hole punch + 250ms ping keepalive (fixed
  latent both-sides-reply hello storm), RTT EWMA + RFC 3550
  jitter -> jitter-aware DelayFrames, stats jitter/redundancy,
  DSCP EF build-tagged linux/windows stdlib syscall, buffers
  256K->64K, adaptive redundancy 8->4, docs/low-latency.md.
  Sandbox blocks sendto on unconnected UDP: EPERM fallback
  reopens connected socket on same local address (same NAT
  mapping); primary path is same-socket WriteToUDP.
  VERSION untouched.

- PIVOT: direct P2P netplay, streaming dropped entirely (Ali:
  connection from the application itself, no third party; grill
  yes-to-all locked in CONTEXT.md + ADR-0001). Built prototype:
  internal/netplay UDP codec/redundancy/jitter/lockstep delay/
  room codes/ping/recorder-checkpoints, GUI connect screen,
  CLI netplay, doctor ViGEmBus/XInput/PES. TDD + benchmarks.
  Next: virtual controller injection (ticket 02), determinism
  spike on two PCs (ticket 03). Save/session sync kept.

- Session automation slice: Start/Finish one-click (GUI hero
  buttons + CLI start/finish), baseline-hash conflict guard,
  backup-before-overwrite, atomic parallel pull/push with hash
  verification, checklist + summary. Concurrency: bounded pools
  (4), context cancellation end to end, leak test, race tests,
  hot-path benchmarks. VERSION untouched; still waiting on repo
  push + Rubylight/Nightjar latency test.

- Save-file intelligence slice: read-only FL*.bin/EDIT.bin parser
  (kind/size/age/hash/header/warnings), parallel byte-range diff,
  experimental funds candidate scan, GUI career card (age/size/
  hash, last backup, sync freshness), CLI inspect/diff-saves/
  funds-scan, friendly errors, TDD. Repo push checklist at
  docs/repo-push-checklist.md. Still not pushed: waiting on Ali
  creating Aliexe-code/pes-coop + Rubylight/Nightjar latency test.

- Streaming stack changed: Ali rejected Parsec, targeting
  low-latency Rust open source. Primary now Rubylight (host) +
  Nightjar (guest) over Tailscale; Sunshine+Moonlight fallback.
  Doctor/GUI/README updated, TDD. No VERSION bump.

- Project started. Design agreed: host creates the Master League
  career; friend joins matches via Parsec (Sunshine+Moonlight as the
  open-source alternative) controlling players on the same team;
  career between matches via synced save folder + turn lock; joint
  transfer/tactics decisions when both online.
- Go chosen over Rust: companion is sync/lock/hash work, single
  Windows binary; streaming already solved externally.
- v0.1.0 scaffold, TDD: `pescoop` CLI with `init`, `lock`/`unlock`
  (owner + timestamp, 6h stale takeover), `status`, `backup` (dated
  FL*.bin/EDIT.bin copy + hash manifest), `sync-check` (SHA-256
  compare), `doctor` (save dir + Parsec/Sunshine hints). Stdlib only.
- README (architecture, session flow, safety rules), AGENTS.md
  (Matt Pocock workflow), Makefile `ci`, GitHub Actions workflow.
- Not pushed: no GitHub repo yet. Next: Ali + friend Parsec latency
  test in one friendly match, then create repo and sync setup.

## 2026-12-30 — CI/CD, concurrency, friendly errors (v0.2.0)
- VERSION file + auto-tag release workflow + GoReleaser Windows-only
  exe zip + checksums; CI Ubuntu/Windows, race, staticcheck,
  govulncheck, coverage, Dependabot.
- Bounded parallel hashing/backup/compare/doctor probes.
- Every error says problem + fix. Unit + integration (two-player
  cycle) + GUI e2e tests, edge cases covered, not overengineered.

## 2026-12-30 — GUI dashboard
- Embedded local web UI (stdlib, zero deps): double-click exe opens
  dashboard; setup form first run; giant turn button; backup,
  sync-check, doctor, Parsec hint, session checklist. 127.0.0.1 +
  per-run POST token. Handler TDD tests; screenshot waived here
  (headless Chromium blocked by policy), Ali verifies on Windows.
