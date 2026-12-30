# Changelog

## 0.2.9 - 2026-12-30
- DLL in game folder pivot (ADR-0003): 32-bit dinput8 proxy
  (dll/, embedded in exe) chains existing patch DLL or SysWOW64,
  wraps input devices, counts polls/frames, hashes captured
  state, reports to pescoop over loopback UDP 27515. Observe
  only, no memory writes. `pescoop dll install|restore|status`,
  GUI Game DLL card with live connected/frame status.

## 0.2.8 - 2026-12-30
- Live sync pivot (ADR-0002): connected inputs were two different
  matches. Creator-authoritative Sync start countdown both PCs,
  lockstep delay now actually applied before virtual-pad injection
  (was display-only), frame Align at GO, live state checkpoint
  exchange (match/DESYNC), read-only `pescoop memscan`
  snapshot/find/narrow to find score/clock/ball addresses.
  GUI same-match checklist incl. Exhibition side-select proof.

## 0.2.7 - 2026-12-30
- NAT 0-packets fix: creator listening 27513 with STUN public
  port 54637 proved NAT remapping; creator waited passively
  behind its NAT filter and joiner's connected socket dropped
  replies from a different source port. Now: UPnP + NAT-PMP
  automatic router mapping (concurrent), two-STUN exact NAT
  classification, punch code simultaneous open, predicted-port
  hello spray, unconnected socket accepting any source port from
  friend IP, exact NAT/mapping/firewall diagnostics.
- Relay fallback in same exe: `pescoop relay` UDP forwarder,
  PESR- room codes, GUI relay field + punch paste. For
  CGNAT/symmetric both sides. See docs/nat-relay.md.

## 0.2.6 - 2026-12-30
- Guest join NetworkError fixed: create/join are async (202 at
  once, progress via status), so STUN/NAT/ViGEmBus setup can no
  longer hang or wedge the dashboard fetch; netplay no longer
  holds the mutation lock. Handler/setup panics are recovered
  and logged, server stays alive. Frontend fetch has a 10s
  timeout, status retry, and exact errors everywhere: code,
  failed step, target, packets/hellos, likely cause, exact fix.
  No generic browser NetworkError is shown anymore.

## 0.2.5 - 2026-12-30
- Real PES 2013 save names fixed: ML*.bin careers and OPTION.bin
  option file are now recognised everywhere (setup validation,
  inspect, backup, session sync, doctor, GUI), alongside the
  FL*.bin/EDIT.bin patch variants. Ali's ML01.bin + OPTION.bin
  folder no longer reads as "no ML career".
- Join diagnostics: waiting time, hellos sent, packets received,
  target address, and concrete fixes (firewall both PCs, swap
  room creator, forward UDP 27513). Early hello burst for NAT
  punch. Creator waiting message shows packets received too.
- ViGEmBus wording corrected: the driver is NOT in the pescoop
  download; install ViGEmBus 1.22.0 separately.

## 0.2.4 - 2026-12-30
- Fix a wrong setup without starting over: dashboard Setup card
  with Edit setup (prefilled form) and Reset setup (confirm first),
  CLI `pescoop setup`, `setup edit`, `setup reset --yes`. Edit and
  reset back up the old config first and never touch saves; edit
  keeps the install ID so a held turn lock stays yours.
- Setup validation: save/shared folders must exist, and a folder
  with no FL*.bin/EDIT.bin warns it is probably the wrong path.
- Frontend: all icons and emojis removed, plain text only.

## 0.2.3 - 2026-12-30
- CI fix: go.mod now requires Go 1.26.12. The workflows install
  Go from go.mod, which pinned 1.26.0, and govulncheck correctly
  failed the quality job on 24 standard-library vulnerabilities
  fixed in 1.26.1-1.26.12 (net/http, crypto/tls, crypto/x509).
  The released exe was also being built with that old stdlib.
  Verified: govulncheck clean under go1.26.12, failing under
  go1.26.0. VERSION bumped so the release workflow tags and
  publishes fresh instead of skipping on an existing v0.2.2 tag.

## 0.2.2 - 2026-12-30
- Adversarial review fixes (netplay/controller/session/web), TDD:
  dashboard refuses DNS-rebound hosts and foreign origins, token
  constant-time, mutations serialized, browser close cannot tear
  a session; lock identity is a per-install ID (same display name
  cannot bypass), atomic lock claim, release cannot delete a
  newer lock; session acquires before pulling, copies hash-verify
  before rename, deletions propagate with tombstones, backups
  never overwrite same-second and verify before landing, symlinked
  saves skipped, shared-folder files size-bounded; jitter buffer
  no longer drops ready frames or accepts far-future sequences,
  forged pongs cannot pollute RTT/lockstep delay, packet/name/
  recording bounds, fuzz targets for packet + room code;
  controller accepts friend sequence reset after reconnect and
  retries neutral until the driver accepts it.
- docs/two-pc-test.md: simple first test guide for both players.

## 0.2.1 - 2026-12-30
- Controller injection (ticket netplay/02): internal/controller —
  XInput local pad reading at 60Hz (xinput1_4/1_3 via stdlib
  syscall, deadzone/trigger normalization), virtual Xbox 360 pad
  via direct ViGEmBus DeviceIoControl protocol (no ViGEmClient.dll
  to bundle), friend frames fed to the virtual pad, neutral on
  disconnect/500ms silence/close (no stuck stick), bounded 60Hz
  engine goroutine with context cancel, each half degrades with a
  friendly problem+fix status. GUI room + CLI netplay run the
  bridge; `pescoop controller status|test` probes/mirrors pads.
  Untested on real Windows/PES yet — that test is next.
- CI fixes: staticcheck clean (S1000/U1000/SA4006), Windows
  rename-replace via MoveFileEx (os.Rename cannot replace an
  existing file on Windows; broke lock/session/save copies),
  GoReleaser repo name corrected to pes-p2p, VERSION 0.2.1 so the
  release workflow publishes instead of skipping on an existing
  v0.2.0 tag.
- Lowest-latency netplay: STUN binding client on the room socket
  (public servers configurable via `--stun` / `PESCOOP_STUN_SERVERS`,
  XOR-MAPPED-ADDRESS, timeout, local fallback with friendly fix),
  room code carries the public endpoint; joiner hello retransmit +
  creator hello reply (simultaneous hole punch, fixed a latent
  hello-storm), 250ms ping/NAT keepalive; RTT EWMA + RFC 3550
  jitter, jitter-aware delay frames, jitter in stats/GUI/CLI;
  DSCP EF marking (Linux/Windows, best-effort); socket buffers
  256K→64K (bufferbloat); adaptive redundancy 8→4 on fast clean
  paths. `docs/low-latency.md`: wired, SQM/bufferbloat, UDP 27513
  forward fallback, symmetric NAT relay future, distance floor.
- PIVOT to direct P2P netplay (Ali grill-with-docs, yes to all):
  no streaming/third party. Room code create/join over UDP,
  timestamped controller frames with redundancy, jitter buffer,
  delay lockstep, ping/RTT, recorder + checkpoint desync
  detection, GUI connect screen, CLI `netplay create/join`.
  Doctor now checks ViGEmBus/XInput/PES 2013. CONTEXT.md +
  ADR-0001 + spec/tickets .scratch/netplay. Determinism and
  virtual-pad injection are the next slices, honestly unproven.
- Session automation: one-click Start session (lock check, backup
  first, hash-guarded pull of the shared career, take turn,
  checklist) and Finish session (backup, hash-guarded push,
  baseline record, release turn, summary) in GUI + CLI
  (`start`/`finish`). Bounded worker pools (4), context
  cancellation through hashing/copying, goroutine-leak + race
  tests, benchmarks for start/finish/manifest/copy.
- Save-file intelligence (read-only): `inspect` (kind/size/age/
  SHA-256/header/warnings), `diff-saves` byte ranges,
  experimental `funds-scan` candidates, GUI career card with
  last backup + sync freshness. Never writes to a save.
- Streaming stack changed (Ali rejected Parsec): primary is now
  Rubylight (Rust host) + Nightjar (Rust guest) over Tailscale;
  Sunshine+Moonlight documented fallback. Doctor detection, GUI
  checklist/guidance, and README updated with friendly fix steps.

## 0.2.0 - 2026-12-30
- GUI dashboard: double-click the exe, setup form, giant turn button,
  backup, sync check, setup health, Parsec hint, session checklist.
- CI/CD: GitHub Actions (Ubuntu+Windows tests, race, staticcheck,
  govulncheck, coverage) and auto-release: bump VERSION on main and
  GoReleaser publishes the Windows .exe zip + checksums.txt.
- Parallel hashing/backup/doctor probes (bounded), friendly
  problem+fix error messages everywhere.

## 0.1.0 - 2026-12-30
- CLI companion: turn lock, dated backups, sync check, doctor.
