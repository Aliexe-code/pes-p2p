# Virtual controller injection design (Windows)

Goal: PES 2013 on each PC sees two pads — your real pad (P1 or P2)
and a virtual pad carrying your friend's synced inputs.

## How PES reads pads
PES 2013 (PC) reads controllers through XInput/DirectInput. XInput
only recognises XUSB (Xbox) devices. A virtual Xbox 360 pad
therefore appears to PES exactly like real hardware.

## ViGEmBus (chosen)
- Kernel driver presenting a virtual Xbox 360 (or DS4) USB device;
  games read it through XInput as genuine hardware.
- Upstream retired Nov 2023; final release 1.22.0 remains signed
  and loads on current Windows 10/11. No successor shipped.
  Accepted risk (ADR-0001): bundle 1.22.0 in our installer with a
  clear consent screen; doctor checks
  `C:\Windows\System32\drivers\ViGEmBus.sys`.
- Client side: talk to the bus device via IOCTLs (ViGEmClient
  protocol) from Go with `golang.org/x/sys/windows` or raw
  syscall — no cgo, keeps single static binary. Submit the 12-byte
  XUSB report (buttons, triggers, sticks) per frame; our PadState
  is already exactly that layout.
- Safety: on disconnect, timeout (>500ms no frames), or app exit,
  submit a neutral report first, then remove the virtual pad.
  A stuck deflected stick is the classic failure; never leave one.

## Reading the local pad
XInputGetState via xinput1_3.dll/xinput1_4.dll (syscall, 60Hz
ticker goroutine, context cancel). Deadzone + trigger threshold
applied once, identically on both PCs, before framing.

## Alternatives considered
- HIDMaestro / user-mode HID: newer, less proven with PES-era
  XInput expectations; keep as fallback if ViGEmBus breaks.
- DirectInput virtual devices: PES XInput path would not see P2
  reliably. Rejected.
- DLL injection into PES / hooking XInputGetState: fragile,
  anti-virus bait, version-specific. Rejected for v1.

## Implemented (2026-12-30, ticket 02)

`internal/controller`, stdlib only, no cgo/deps:

- **Mapping (pure, Linux-tested):** PadState <-> netplay frames,
  XInput deadzones (7849/8689) + trigger threshold (30), unknown
  button bits dropped, 12-byte XUSB report encode/decode.
  Normalization is idempotent, so both PCs may apply it safely.
- **Local pad (Windows):** XInputGetState via xinput1_4.dll, then
  xinput1_3.dll, then xinput9_1_0.dll, loaded by absolute System32
  path (no DLL planting next to the exe). Auto-scan slots 0-3
  happens BEFORE the virtual pad is created, so the scan can never
  pick our own virtual pad and feed the friend's inputs back.
  Plug the pad in before creating/joining the room.
- **Virtual pad (Windows):** direct ViGEmBus DeviceIoControl
  protocol (SetupAPI enumeration of GUID_DEVINTERFACE_BUSENUM_VIGEM,
  check-version, plugin serial 1-16 with real Xbox 360 VID/PID
  045E/028E, wait-device-ready, submit report, unplug) — the same
  IOCTLs ViGEmClient.dll issues, so no client DLL is bundled.
  Missing driver/version mismatch/no free slot all produce
  friendly problem+fix errors. Rumble/LED notifications are not
  requested in v1 (no pending-IOCTL goroutine to cancel).
- **Engine:** one bounded 60Hz goroutine, context cancel. Poll
  local -> send frame (neutral when disconnected/absent, so the
  friend's pad never sticks); drain remote frames (bounded,
  newest wins, duplicates dropped) -> submit on change only;
  >500ms remote silence -> neutral once, resumes automatically;
  close -> neutral, unplug, close. Either half missing degrades
  independently with a plain-language GUI/CLI status.
- **Surfaces:** GUI room create/join and CLI `netplay create|join`
  run the bridge (`--no-controller` for connection-only tests);
  `pescoop controller status` probes both halves;
  `pescoop controller test` mirrors your real pad onto the virtual
  pad for joy.cpl/PES verification without a friend.
- **Honest limits:** not yet run on real Windows/PES (protocol
  bytes are unit-tested, device calls are cross-compiled/vetted
  only). Own-pad input cannot be lockstep-delayed while PES reads
  the real pad directly; delay frames remain advisory until/unless
  both pads are virtualized. Installer bundling ViGEmBus with a
  consent screen is still future work.

## Open questions for ticket 02 spike
- Does PES 2013 enumerate a pad plugged in after launch, or must
  the virtual pad exist before starting the game? (Test both.)
- P1/P2 assignment order when real + virtual pads both present.
- Settings file (settings.exe) controller mapping for P2.
