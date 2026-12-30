# pes-p2p

Hi, I'm Ali. Me and my friend are big fans of PES 2013, and we
always wanted to play Master League together. Same team, same
career, making the transfers and tactics decisions together.

The problem is simple: we don't live in the same city, and PES 2013
has no online co-op for Master League. I didn't want streaming
apps where one of us watches the other one's screen. I want both
of us to open the game on our own PCs and connect to the same
career, from inside our own app. So I'm building that.

## The idea

- I create the Master League and pick our team.
- My friend joins from his PC with a room code.
- We play matches together, same team. I'm player 1, he's player 2.
- Between matches, either of us can play a week alone. The career
  save syncs, so the story continues for both of us.
- Transfers and tactics we discuss together when we're both online.

No streaming. No third-party app between us. The connection is
direct, PC to PC.

## How it works

Our app (`pescoop.exe`) does three jobs:

1. **Connects us.** One of us creates a room and sends the code,
   the other joins. It finds our public addresses and punches
   through the routers, so normally no port forwarding.
2. **Syncs our controllers.** During a match, both games get the
   same inputs every frame over UDP, with a small delay buffer so
   the match stays smooth. My friend's controller shows up in my
   game as a virtual Xbox 360 pad, and mine in his.
3. **Keeps the career safe.** The Master League save syncs between
   sessions. Only one of us advances the career at a time, the app
   backs up the save before touching anything, and if something
   conflicts it stops and tells us plainly instead of overwriting
   someone's week.

I wrote it in Go because I want one small Windows exe, fast
networking with goroutines, and no big runtime to install.

## Using it

Both of us need:

- PES 2013, exactly the same version and patch. This is not
  optional, different patches will break the shared career.
- `pescoop.exe` (the installer includes the virtual controller
  driver).
- The save folder synced between us, we use Syncthing.
- Wired internet if possible. Wi-Fi adds delay you can feel.

Then it's simple. Double-click `pescoop.exe`, a dashboard opens.
First time it asks your name and folders, one minute. After that:

- **Start session** when it's your turn to play the career.
- Play in PES, save in the game.
- **Finish session** and the career goes back to the shared folder.
- For a match together: one creates a room, sends the code, the
  other joins, we both load the same career and play.

No terminal, no commands to remember. There is a CLI too
(`pescoop start`, `finish`, `doctor`, `netplay create/join`,
`controller status/test`, ...)
if you like that, it does the same things.

## Honest status

This is early, and I want to be straight about what works:

- The app, the GUI, the career sync with backups and turn lock,
  and the direct connection with room codes are built and tested.
- Controller reading (XInput, 60Hz) and virtual Xbox 360 pad
  injection (ViGEmBus, talked to directly — no extra DLL) are
  built and unit-tested, with neutral-on-disconnect so a pad can
  never stick. They still need testing on real Windows PCs:
  `pescoop controller test` mirrors your pad onto the virtual pad
  so you can watch it in joy.cpl / PES settings.
- The big open question: does PES 2013 stay in sync on two PCs if
  both get identical inputs? We haven't proven that yet. If a
  match drifts apart, the app detects it and we restart the match.
  The two-PC test decides how far this design goes.
- NAT: creating a room now tries automatic router mapping
  (UPnP/NAT-PMP), and if packets stay 0 the joiner sends the
  creator a punch code so both sides punch at once. If both ISPs
  block that (CGNAT), `pescoop relay` on a reachable PC/VPS is
  the fallback. See `docs/nat-relay.md`.
- No voice chat in the app. We just use a normal call.

## Development

```sh
make ci      # gofmt, vet, race tests, build
make cross   # Windows + Linux binaries
```

CI runs on GitHub Actions (Ubuntu + Windows, race tests, coverage,
staticcheck, govulncheck). Releases are Windows exe only: bump
`VERSION`, merge to main, and it auto-tags and publishes the zip
with SHA-256 checksums.

The workflow files live on GitHub (added once through the web UI,
since the app I push with can't add them), so CI and releases run
on their own.

I build this with the Matt Pocock skills workflow:
grill-with-docs, to-spec, to-tickets, TDD, code review. Decisions
are in `CONTEXT.md` and `docs/adr/`, progress in `PROGRESS.md`.

## The two-PC test

Next step for us: [docs/two-pc-test.md](docs/two-pc-test.md) —
controller test, connect with a room code, friendly match on the
same team, desync check, career handover. Thirty minutes, and the
answers decide what I build next.

## Rules we play by

- Never both play the career at the same time.
- Back up before derbies, transfer deadlines, and season ends.
- Nobody edits the save with external tools mid-season unless we
  both agree.
- If sync says conflict, stop and sort it out. Backups make it
  boring, and boring is good.

That's it. Two friends, one team, one career. If it works the way
I hope, we finally get the Master League we always wanted.

## Entered the wrong save folder?

Open the dashboard, scroll to Setup, press Edit setup and fix the
path. Or press Reset setup to enter everything again. Both keep a
backup of the old setup and never touch your saves. Command line:
`pescoop setup edit --save-dir <folder>` or
`pescoop setup reset --yes`.
