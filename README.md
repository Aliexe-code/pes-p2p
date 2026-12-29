# pescoop — PES 2013 co-op Master League companion

Two friends, different cities, one Master League career, same team.
One player creates the career; the other joins matches and controls
players alongside them. This tool keeps the shared career safe
between sessions. It never modifies the game or the save format.

## Architecture

Direct connection, no streaming, no third-party app. Each PC runs
its own PES 2013; pescoop itself connects the two games.
Locked by grill-with-docs: see `CONTEXT.md` and
`docs/adr/0001-direct-p2p-input-sync.md`.

1. **Matches together — direct P2P input sync.** One player
   creates a room and sends the `PES-…` code; the friend joins.
   The code carries the creator's public address, discovered via
   STUN on the room socket, and both sides hole-punch NAT with
   simultaneous hellos — no port forwarding on most routers.
   Controller inputs sync per frame over small UDP packets
   (timestamped frames, adaptive redundancy, jitter buffer,
   jitter-aware delay lockstep, DSCP EF, 250ms NAT keepalive),
   and each PC
   feeds the friend's inputs to PES as a virtual Xbox 360 pad
   (ViGEmBus driver, bundled in the installer). Same team:
   creator player 1, joiner player 2. Checkpoint hashes detect
   desync; v1 answer is restart the match. No voice in v1.
   Honest limit: this needs PES 2013 to be deterministic for
   identical inputs — unproven until the two-PC spike in
   `docs/determinism-spike.md`. Injection design:
   `docs/virtual-controller.md`.

2. **Career between matches — save sync + turn lock.** The Master
   League save (`FL*.bin`) and option file (`EDIT.bin`) live in
   `Documents\KONAMI\Pro Evolution Soccer 2013\save`. Both players
   sync that folder (Syncthing recommended). Only one player
   advances the career at a time — Start/Finish session is the
   turn token, with backups and a hash conflict guard.

3. **Joint decisions.** Transfers and tactics: discuss live when
   both are online. Solo sessions follow whatever rules you agree.

Why Go: networking, goroutines, file sync, and a single static
Windows binary. Only pescoop.exe + PES 2013 (same patch) on each
PC; the friend installs nothing else.

## GUI (the simple way)

Double-click `pescoop.exe` (or run `pescoop gui`): a dashboard opens
in your browser. First run asks your name + folders once. After that:
one giant **Start session / Finish session** button, plus Backup, Sync check,
setup health, direct P2P room create/join with ping, a career card (save age/size/hash, last backup, sync freshness), and a session checklist. No terminal,
no commands to remember. The CLI below does the same things.

## Session flow

One click each way (GUI button or CLI):

```text
pescoop start    # checks the turn is free, backs up your save,
                 # pulls the latest shared career (hash-verified),
                 # takes the turn, shows the checklist
# play in PES 2013, save in-game, close PES
pescoop finish   # backs up, pushes your career to the shared
                 # folder (hash-verified), releases the turn,
                 # prints a summary
# wait for Syncthing/Drive to finish syncing; friend starts
```

Conflict guard: hashes of local vs shared vs the last-synced
baseline (`pescoop.session.json` in the shared folder) must agree,
or start/finish refuse with a plain-language fix instead of
overwriting anyone's session. `--force` only after you both agree
— your save is backed up before anything is overwritten either
way. Hashing/copying run on a bounded worker pool (4) with context
cancellation; benchmarks cover start/finish/manifest/copy.

## Setup (both players)

1. Same PES 2013 version and patch on both PCs. Non-negotiable:
   mismatched patches corrupt shared careers.
2. Install pescoop on both PCs (installer includes the ViGEmBus
   virtual controller driver). Allow pescoop through Windows
   Firewall. Across cities the room code's STUN public address +
   NAT hole punching usually just works; if your router/ISP is
   symmetric NAT/CGNAT, forward UDP 27513 on the creator's router.
   Wired Ethernet both sides — see `docs/low-latency.md`.
3. Sync the save folder with Syncthing (or Drive/Dropbox).
4. Build or download `pescoop.exe`, then:

```powershell
pescoop init --save-dir "$env:USERPROFILE\Documents\KONAMI\Pro Evolution Soccer 2013\save" --player Ali
pescoop doctor
```

5. One player creates the Master League, picks the team, saves,
   syncs. Friend confirms with `pescoop sync-check`. For a match:
   create a room in pescoop, send the code, friend joins, both
   load the same career and play same team P1/P2.

## Commands

| Command | What it does |
| --- | --- |
| `gui [--port N] [--no-open]` | Open the dashboard (also: no command at all) |
| `init --save-dir DIR --player NAME [--sync-dir DIR]` | Save local config |
| `start [--force]` | Start session: backup + pull shared career + take turn |
| `finish [--force]` | Finish session: backup + push career + release turn + summary |
| `lock [--force]` | Take the turn (stale locks auto-expire after 6h) |
| `unlock [--force]` | Release the turn |
| `status` | Turn holder, save files, short hashes |
| `backup [--label NAME]` | Dated copy of `FL*.bin`/`EDIT.bin` + manifest |
| `sync-check --against DIR` | Hash-compare save files with another folder |
| `doctor` | Check save dir, career files, ViGEmBus, XInput, PES 2013 |
| `netplay create [--stun off\|host:port,...]` / `join CODE` | Direct P2P room (STUN public code + hole punch), or join friend's room |
| `inspect` | Career files: size, age, hash, header, last backup, sync freshness (read-only) |
| `diff-saves A B` | Byte ranges changed between two save copies (read-only research) |
| `funds-scan FILE [MIN MAX]` | EXPERIMENTAL candidate money values; most are coincidence, nothing modified |

`--force` overrides the other player's lock. Only with their agreement.

## Safety rules

- Never both play the career at once. The lock exists for this.
- Back up before big moments (derby, transfer deadline, season end).
- Nobody edits the save with external editors mid-season unless both agree.
- If sync reports a conflict, stop, compare hashes, restore the
  newest backup, and replay the lost week. Backups make this boring.

## What Ali needs to do (once)

1. Create the GitHub repo `Aliexe-code/pes-coop` (private is fine).
2. Tell Muse it exists: Muse pushes everything and opens the PR.
   Note: Muse's GitHub app cannot push `.github/workflows/` files;
   if that blocks, Ali adds `ci.yml` + `release.yml` once via the
   GitHub web UI (copy from this repo), or grants the app workflow
   permission. Everything else is automated.
3. In repo Settings: enable Actions (default on). No secrets needed;
   releases use the built-in GITHUB_TOKEN. Do not add tag-protection
   rules that block github-actions[bot], or auto-tagging breaks.
4. Both players: sync the save folder (Syncthing), download
   `pescoop.exe` from Releases, double-click, 1-minute setup.
   Allow pescoop through Windows Firewall; forward UDP 27513 on
   the creator's router only if hole punching fails
   (`docs/low-latency.md`).
5. First release: VERSION is already 0.2.0, so the first push to main
   auto-tags v0.2.0 and publishes the .exe + checksums.txt.
   Future releases: bump VERSION, merge to main, done.

## Releases

Windows .exe only (both players are on Windows): GoReleaser builds
`pescoop_<version>_windows_amd64.zip` + `checksums.txt` (SHA-256).
Verify a download: `certutil -hashfile pescoop.exe SHA256` and
compare with checksums.txt. `pescoop version` prints the version.

## Development

```sh
make ci      # gofmt, vet, race tests, build
make cross   # Windows + Linux binaries
```

See `AGENTS.md` for the workflow and `PROGRESS.md` for the dated log.
